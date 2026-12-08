// Package manifest reads and checks maizehost.yaml, the file in a customer's repo that describes one function: its
// name, runtime, handler, size, timeout, architecture, trigger, settings (env), the secrets it needs (names only) and
// which files make up its code; the APIs (apis:) that put functions behind one address; and the queues (queues:) its
// code sends messages to; the managed databases (databases:) it uses; and the containers (containers:) to run. A file
// may describe only APIs, queues, databases and containers.
//
// Every problem names the key and its line ("maizehost.yaml line 4: timeout must be a number of seconds"), and keys
// we don't know are refused, so a typo never deploys silently with a default.
package manifest

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultFile is the file the CLI reads when none is named.
const DefaultFile = "maizehost.yaml"

// Manifest is a checked maizehost.yaml.
type Manifest struct {
	// File is the path it was read from; Dir is its folder, where the code is collected from.
	File string
	Dir  string

	Function string
	Runtime  string
	Handler  string
	Size     string
	Memory   *int // MB
	Timeout  *int // seconds
	Region   string
	Trigger  Trigger
	// Architecture is "x86", "arm" or "" (the API's default: x86).
	Architecture string
	// Env is nil when the file has no env key; an empty map means "remove them all".
	Env map[string]string
	// Secrets are the names of the secrets the function needs, in file order: their values are never in the file.
	// Deploy checks each is set before it changes anything.
	Secrets []string
	Include []string
	Exclude []string
	// Network is the workspace network the function joins (network:); nil when the file has no network key.
	// LeaveNetwork is true for network: null, which takes the function out of the network it's in.
	Network      *Network
	LeaveNetwork bool

	// APIs are the file's apis:, in file order; nil when it has none.
	APIs []API
	// Queues are the file's queues:, in file order; nil when it has none. Deploy makes them match before the function.
	Queues []Queue
	// Databases are the file's databases:, in file order; nil when it has none. Deploy creates the missing ones first.
	Databases []Database
	// Containers are the file's containers:, in file order; nil when it has none. Deploy creates the missing ones and
	// updates the others; it never deletes one (8 Dec 2026).
	Containers []Container
}

// Network is one of the workspace's networks, by name, and which of its subnets the function goes in: Subnets is
// "private" (the API's default when both are empty) or "public", or SubnetIDs names them.
type Network struct {
	Name      string
	Subnets   string
	SubnetIDs []string
}

// Trigger is how the function is started. Kind is "" when the file has no trigger (the API's default: http).
type Trigger struct {
	Kind     string // "http", "schedule" or "queue"
	Access   string // for http: "public", "private" or "" (the API's default: private)
	Schedule *Schedule
	Queue    *QueueTrigger // for queue: the queue it handles messages from
}

// Schedule is our schedule form, as the console and the API take it: every+unit, daily (+timezone), or cron.
type Schedule struct {
	Every    *int   `json:"every,omitempty"`
	Unit     string `json:"unit,omitempty"`
	Daily    string `json:"daily,omitempty"`
	Timezone string `json:"timezone,omitempty"`
	Cron     string `json:"cron,omitempty"`
}

// Problem is one thing wrong with the file. Line is 0 when it isn't about one line.
type Problem struct {
	File    string
	Line    int
	Message string
}

func (p Problem) Error() string {
	if p.Line > 0 {
		return fmt.Sprintf("%s line %d: %s", p.File, p.Line, p.Message)
	}
	return fmt.Sprintf("%s: %s", p.File, p.Message)
}

// Problems is everything wrong with the file, in line order.
type Problems []Problem

func (ps Problems) Error() string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.Error()
	}
	return strings.Join(lines, "\n")
}

var (
	nameRe     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	envNameRe  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	secretRe   = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}$`)
	dailyRe    = regexp.MustCompile(`^([01]?[0-9]|2[0-3]):[0-5][0-9]$`)
	yamlLineRe = regexp.MustCompile(`^yaml: line (\d+): (.*)$`)
)

// The keys a maizehost.yaml can have, in the order the docs list them.
var topKeys = []string{"function", "runtime", "handler", "size", "memory", "timeout", "architecture", "region", "network", "trigger", "env", "secrets", "include", "exclude", "apis", "queues", "databases", "containers"}

// Load reads and checks the file at file.
func Load(file string) (*Manifest, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, Problems{{File: filepath.Base(file), Message: "not found. Run maizehost init to write one, or point to it with -f."}}
		}
		return nil, Problems{{File: filepath.Base(file), Message: "couldn't be read: " + plainFileError(err)}}
	}
	m, err := Parse(filepath.Base(file), data)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, Problems{{File: filepath.Base(file), Message: "couldn't find its folder"}}
	}
	m.File = abs
	m.Dir = filepath.Dir(abs)
	return m, nil
}

func plainFileError(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// Parse checks data, the text of a maizehost.yaml named name (for messages).
func Parse(name string, data []byte) (*Manifest, error) {
	p := &parser{file: name}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, Problems{p.syntaxProblem(err)}
	}
	if doc.Kind == 0 || len(doc.Content) == 0 || isNull(doc.Content[0]) {
		return nil, Problems{{File: name, Message: "is empty. It needs at least function: <name> (or apis:)."}}
	}
	root := resolve(doc.Content[0])
	if root.Kind != yaml.MappingNode {
		return nil, Problems{{File: name, Line: root.Line, Message: "must be a list of keys and values, e.g. function: orders-webhook"}}
	}
	m := &Manifest{}
	p.top(root, m)
	if len(p.problems) > 0 {
		sort.SliceStable(p.problems, func(i, j int) bool { return p.problems[i].Line < p.problems[j].Line })
		return nil, p.problems
	}
	return m, nil
}

type parser struct {
	file     string
	problems Problems
}

func (p *parser) add(line int, format string, args ...any) {
	p.problems = append(p.problems, Problem{File: p.file, Line: line, Message: fmt.Sprintf(format, args...)})
}

func (p *parser) syntaxProblem(err error) Problem {
	msg := err.Error()
	if m := yamlLineRe.FindStringSubmatch(msg); m != nil {
		line, _ := strconv.Atoi(m[1])
		return Problem{File: p.file, Line: line, Message: "isn't valid YAML: " + m[2]}
	}
	return Problem{File: p.file, Message: "isn't valid YAML: " + strings.TrimPrefix(msg, "yaml: ")}
}

// pairs walks a mapping's keys and values, refusing repeated keys and keys that aren't plain words.
func (p *parser) pairs(n *yaml.Node, where string, each func(key string, k, v *yaml.Node)) {
	seen := map[string]int{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := resolve(n.Content[i]), resolve(n.Content[i+1])
		if k.Kind != yaml.ScalarNode {
			p.add(k.Line, "%skeys must be plain words", where)
			continue
		}
		if first, ok := seen[k.Value]; ok {
			p.add(k.Line, "%s%s is given twice (first on line %d)", where, k.Value, first)
			continue
		}
		seen[k.Value] = k.Line
		each(k.Value, k, v)
	}
}

func (p *parser) top(root *yaml.Node, m *Manifest) {
	var sizeLine, memoryLine, apisLine, queuesLine, databasesLine, containersLine, envLine, secretsLine int
	var apisFine, queuesFine, databasesFine, containersFine bool
	functionKeys := map[string]int{} // the keys that describe the function, and their lines: they need function
	p.pairs(root, "", func(key string, k, v *yaml.Node) {
		switch key {
		case "runtime", "handler", "size", "memory", "timeout", "architecture", "region", "network", "trigger", "env", "secrets", "include", "exclude":
			functionKeys[key] = k.Line
		}
		switch key {
		case "function":
			if s, ok := p.text(k, v, "function must be a name, e.g. orders-webhook"); ok {
				if !nameRe.MatchString(s) {
					p.add(v.Line, "function must be 1 to 64 letters, digits, - or _")
				} else {
					m.Function = s
				}
			}
		case "runtime":
			m.Runtime, _ = p.text(k, v, "runtime must be a runtime id or name, e.g. nodejs20")
		case "handler":
			m.Handler, _ = p.text(k, v, "handler must be the entry point, e.g. index.handler")
		case "size":
			m.Size, _ = p.text(k, v, "size must be tiny, small, medium, large or x-large (or a size code from the console's list)")
			sizeLine = k.Line
		case "memory":
			m.Memory = p.positiveInt(v, "memory must be a number of MB, e.g. 256")
			memoryLine = k.Line
		case "timeout":
			m.Timeout = p.positiveInt(v, "timeout must be a number of seconds, e.g. 30")
		case "region":
			m.Region, _ = p.text(k, v, "region must be a region code from the console's region list")
		case "trigger":
			p.trigger(v, &m.Trigger)
		case "architecture":
			if s, ok := p.text(k, v, "architecture must be x86 or arm"); ok {
				switch strings.ToLower(s) {
				case "x86", "arm":
					m.Architecture = strings.ToLower(s)
				default:
					p.add(v.Line, "architecture must be x86 or arm")
				}
			}
		case "env":
			m.Env = p.env(v)
			envLine = k.Line
		case "include":
			m.Include = p.patterns(v, "include")
		case "exclude":
			m.Exclude = p.patterns(v, "exclude")
		case "apis":
			apisLine = k.Line
			before := len(p.problems)
			m.APIs = p.apis(v)
			apisFine = len(p.problems) == before
		case "secrets":
			m.Secrets = p.secrets(v)
			secretsLine = k.Line
		case "network":
			p.network(k, v, m)
		case "queues":
			queuesLine = k.Line
			before := len(p.problems)
			m.Queues = p.queues(v)
			queuesFine = len(p.problems) == before
		case "databases":
			databasesLine = k.Line
			before := len(p.problems)
			m.Databases = p.databases(v)
			databasesFine = len(p.problems) == before
		case "containers":
			containersLine = k.Line
			before := len(p.problems)
			m.Containers = p.containers(v)
			containersFine = len(p.problems) == before
		default:
			p.unknown(k, key, "", topKeys)
		}
	})
	if sizeLine > 0 && memoryLine > 0 {
		p.add(max(sizeLine, memoryLine), "give size or memory, not both")
	}
	for _, name := range m.Secrets {
		if _, both := m.Env[name]; both {
			p.add(max(envLine, secretsLine), "%s is in both env and secrets: a name is a plain setting or a secret, not both", name)
		}
	}
	switch {
	case m.Function != "" || p.hasProblemAbout("function"):
	case apisLine == 0 && queuesLine == 0 && databasesLine == 0 && containersLine == 0:
		p.add(0, "function is required: the function's name, e.g. function: orders-webhook (or describe only APIs with apis:, queues with queues:, databases with databases: or containers with containers:)")
	default:
		// A file of APIs and queues only: nothing about a function, and every route names its function.
		for key, line := range functionKeys {
			p.add(line, "%s describes a function, but the file has no function: add function: <name>, or take %s out", key, key)
		}
		switch {
		case len(m.APIs) > 0 || len(m.Queues) > 0 || len(m.Databases) > 0 || len(m.Containers) > 0:
		case queuesLine == 0 && databasesLine == 0 && containersLine == 0 && apisFine:
			p.add(apisLine, "apis lists no APIs and the file has no function: there's nothing to deploy")
		case (apisLine == 0 || apisFine) && (queuesLine == 0 || queuesFine) && (databasesLine == 0 || databasesFine) && (containersLine == 0 || containersFine):
			p.add(max(apisLine, queuesLine, databasesLine, containersLine), "the file has no function, and lists no APIs, queues, databases or containers: there's nothing to deploy")
		}
	}
	p.routeFunctions(m)
}

func (p *parser) hasProblemAbout(key string) bool {
	for _, pr := range p.problems {
		if strings.HasPrefix(pr.Message, key+" ") {
			return true
		}
	}
	return false
}

func (p *parser) unknown(k *yaml.Node, key, where string, known []string) {
	msg := fmt.Sprintf("unknown key %s%s", where, key)
	if s := closest(key, known); s != "" {
		msg += fmt.Sprintf(" (did you mean %s%s?)", where, s)
	} else {
		msg += fmt.Sprintf(" (known keys: %s)", strings.Join(known, ", "))
	}
	p.add(k.Line, "%s", msg)
}

// text is a non-empty scalar's text; a mapping, a list or nothing is refused with msg.
func (p *parser) text(k, v *yaml.Node, msg string) (string, bool) {
	if v.Kind != yaml.ScalarNode || isNull(v) || strings.TrimSpace(v.Value) == "" {
		p.add(lineOf(k, v), "%s", msg)
		return "", false
	}
	return strings.TrimSpace(v.Value), true
}

func (p *parser) positiveInt(v *yaml.Node, msg string) *int {
	if v.Kind != yaml.ScalarNode || v.Tag != "!!int" {
		p.add(v.Line, "%s", msg)
		return nil
	}
	n, err := strconv.Atoi(v.Value)
	if err != nil || n <= 0 {
		p.add(v.Line, "%s", msg)
		return nil
	}
	return &n
}

func (p *parser) boolean(v *yaml.Node, msg string) (bool, bool) {
	if v.Kind != yaml.ScalarNode || v.Tag != "!!bool" {
		p.add(v.Line, "%s", msg)
		return false, false
	}
	b, _ := strconv.ParseBool(v.Value)
	return b, true
}

const triggerForms = "trigger must be one of: http: { public: true }, http: { apiKey: true }, schedule: { every: 5, unit: minutes }, schedule: { cron: \"0 9 * * 1-5\" }, queue: { name: orders }"

func (p *parser) trigger(v *yaml.Node, t *Trigger) {
	if v.Kind != yaml.MappingNode || len(v.Content) == 0 {
		p.add(v.Line, "%s", triggerForms)
		return
	}
	if len(v.Content) > 2 {
		p.add(resolve(v.Content[2]).Line, "trigger takes exactly one of http, schedule or queue")
		return
	}
	p.pairs(v, "trigger.", func(key string, k, val *yaml.Node) {
		switch key {
		case "http":
			t.Kind = "http"
			p.httpTrigger(k, val, t)
		case "schedule":
			t.Kind = "schedule"
			t.Schedule = p.schedule(k, val)
		case "queue":
			t.Kind = "queue"
			t.Queue = p.queueTrigger(k, val)
		default:
			p.unknown(k, key, "trigger.", []string{"http", "schedule", "queue"})
		}
	})
}

func (p *parser) httpTrigger(k, v *yaml.Node, t *Trigger) {
	if isNull(v) {
		return // http: with nothing → the API's default access (private)
	}
	if v.Kind != yaml.MappingNode {
		p.add(lineOf(k, v), "trigger.http must be { public: true } or { apiKey: true }")
		return
	}
	var public, apiKey *bool
	var lastLine int
	p.pairs(v, "trigger.http.", func(key string, kk, val *yaml.Node) {
		switch key {
		case "public":
			if b, ok := p.boolean(val, "trigger.http.public must be true or false"); ok {
				public = &b
			}
		case "apiKey":
			if b, ok := p.boolean(val, "trigger.http.apiKey must be true or false"); ok {
				apiKey = &b
			}
		default:
			p.unknown(kk, key, "trigger.http.", []string{"public", "apiKey"})
		}
		lastLine = kk.Line
	})
	switch {
	case public != nil && apiKey != nil && *public == *apiKey:
		p.add(lastLine, "trigger.http: a public address needs no API key; give public: true or apiKey: true")
	case public != nil && *public, apiKey != nil && !*apiKey:
		t.Access = "public"
	case public != nil, apiKey != nil:
		t.Access = "private"
	}
}

func (p *parser) schedule(k, v *yaml.Node) *Schedule {
	if v.Kind != yaml.MappingNode || len(v.Content) == 0 {
		p.add(lineOf(k, v), "trigger.schedule must be { every: 5, unit: minutes }, { daily: \"09:00\" } or { cron: \"0 9 * * 1-5\" }")
		return nil
	}
	s := &Schedule{}
	before := len(p.problems)
	p.pairs(v, "trigger.schedule.", func(key string, kk, val *yaml.Node) {
		switch key {
		case "every":
			s.Every = p.positiveInt(val, "trigger.schedule.every must be a whole number, e.g. 5")
		case "unit":
			if u, ok := p.text(kk, val, "trigger.schedule.unit must be minutes, hours or days"); ok {
				switch u {
				case "minutes", "hours", "days":
					s.Unit = u
				default:
					p.add(val.Line, "trigger.schedule.unit must be minutes, hours or days")
				}
			}
		case "daily":
			if d, ok := p.text(kk, val, "trigger.schedule.daily must be a time of day, e.g. \"09:00\""); ok {
				if !dailyRe.MatchString(d) {
					p.add(val.Line, "trigger.schedule.daily must be a time of day, e.g. \"09:00\"")
				} else {
					s.Daily = d
				}
			}
		case "timezone":
			s.Timezone, _ = p.text(kk, val, "trigger.schedule.timezone must be a time zone, e.g. Africa/Lagos")
		case "cron":
			s.Cron, _ = p.text(kk, val, "trigger.schedule.cron must be 5 fields, e.g. \"0 9 * * 1-5\"")
			if s.Cron != "" && len(strings.Fields(s.Cron)) != 5 {
				p.add(val.Line, "trigger.schedule.cron must be 5 fields (minute hour day month weekday), e.g. \"0 9 * * 1-5\"")
			}
		default:
			p.unknown(kk, key, "trigger.schedule.", []string{"every", "unit", "daily", "timezone", "cron"})
		}
	})
	if len(p.problems) > before {
		return nil
	}
	forms := 0
	if s.Every != nil || s.Unit != "" {
		forms++
		if s.Every == nil || s.Unit == "" {
			p.add(k.Line, "trigger.schedule: every and unit go together, e.g. { every: 5, unit: minutes }")
		}
	}
	if s.Daily != "" {
		forms++
	}
	if s.Cron != "" {
		forms++
	}
	switch {
	case forms == 0:
		p.add(k.Line, "trigger.schedule needs every and unit, daily, or cron")
	case forms > 1:
		p.add(k.Line, "trigger.schedule takes one form: every and unit, daily, or cron")
	case s.Timezone != "" && s.Daily == "":
		p.add(k.Line, "trigger.schedule.timezone goes with daily")
	}
	return s
}

func (p *parser) env(v *yaml.Node) map[string]string {
	if v.Kind != yaml.MappingNode {
		p.add(v.Line, "env must be names and values, e.g. NODE_ENV: production (env: {} removes them all)")
		return nil
	}
	env := map[string]string{}
	p.pairs(v, "env.", func(key string, k, val *yaml.Node) {
		if !envNameRe.MatchString(key) {
			p.add(k.Line, "env name %q must be letters, digits and _, not starting with a digit", key)
			return
		}
		if val.Kind != yaml.ScalarNode || isNull(val) {
			p.add(lineOf(k, val), "env.%s must be a value (a word, number or quoted text)", key)
			return
		}
		env[key] = val.Value
	})
	return env
}

// secrets is the list of secret names the function needs: [STRIPE_KEY, DB_URL]. Values never go in the file.
func (p *parser) secrets(v *yaml.Node) []string {
	const form = "secrets must be a list of names, e.g. [STRIPE_KEY, DB_URL]. Set their values with maizehost secrets set"
	if v.Kind != yaml.SequenceNode {
		if v.Kind == yaml.MappingNode {
			p.add(v.Line, "secrets lists names only, e.g. [STRIPE_KEY]: never put a secret's value in this file. Set it with maizehost secrets set")
			return nil
		}
		p.add(v.Line, "%s", form)
		return nil
	}
	out := []string{}
	seen := map[string]int{}
	for _, it := range v.Content {
		it = resolve(it)
		if it.Kind != yaml.ScalarNode || isNull(it) || strings.TrimSpace(it.Value) == "" {
			p.add(it.Line, "%s", form)
			continue
		}
		name := strings.TrimSpace(it.Value)
		if !secretRe.MatchString(name) {
			p.add(it.Line, "secrets lists names: capital letters, digits and _, not starting with a digit, at most 64 characters, e.g. STRIPE_KEY (the entry is not shown, in case it is a value)")
			continue
		}
		if first, ok := seen[name]; ok {
			p.add(it.Line, "secrets: %s is given twice (first on line %d)", name, first)
			continue
		}
		seen[name] = it.Line
		out = append(out, name)
	}
	return out
}

const subnetsForm = "network.subnets must be private, public or a list of the network's subnet ids"

// network is network: { name: main, subnets: private }, or network: null to leave the network the function is in.
func (p *parser) network(k, v *yaml.Node, m *Manifest) {
	if isNull(v) {
		m.LeaveNetwork = true
		return
	}
	if v.Kind != yaml.MappingNode {
		p.add(lineOf(k, v), "network must be { name: <network>, subnets: private }, or null to leave the network")
		return
	}
	n := &Network{}
	before := len(p.problems)
	p.pairs(v, "network.", func(key string, kk, val *yaml.Node) {
		switch key {
		case "name":
			n.Name, _ = p.text(kk, val, "network.name must be one of your networks' names, e.g. main")
		case "subnets":
			switch {
			case val.Kind == yaml.ScalarNode && !isNull(val):
				s := strings.ToLower(strings.TrimSpace(val.Value))
				if s != "private" && s != "public" {
					p.add(val.Line, "%s", subnetsForm)
					return
				}
				n.Subnets = s
			case val.Kind == yaml.SequenceNode && len(val.Content) > 0:
				for _, it := range val.Content {
					it = resolve(it)
					if it.Kind != yaml.ScalarNode || isNull(it) || strings.TrimSpace(it.Value) == "" {
						p.add(it.Line, "%s", subnetsForm)
						continue
					}
					n.SubnetIDs = append(n.SubnetIDs, strings.TrimSpace(it.Value))
				}
			default:
				p.add(lineOf(kk, val), "%s", subnetsForm)
			}
		default:
			p.unknown(kk, key, "network.", []string{"name", "subnets"})
		}
	})
	if n.Name == "" && len(p.problems) == before {
		p.add(k.Line, "network needs name: the network's name, e.g. network: { name: main, subnets: private }")
	}
	m.Network = n
}

func (p *parser) patterns(v *yaml.Node, key string) []string {
	var items []*yaml.Node
	switch {
	case v.Kind == yaml.ScalarNode && !isNull(v):
		items = []*yaml.Node{v}
	case v.Kind == yaml.SequenceNode:
		for _, it := range v.Content {
			items = append(items, resolve(it))
		}
	default:
		p.add(v.Line, "%s must be a list of paths, e.g. [dist/**, package.json]", key)
		return nil
	}
	out := []string{}
	for _, it := range items {
		if it.Kind != yaml.ScalarNode || isNull(it) || strings.TrimSpace(it.Value) == "" {
			p.add(it.Line, "%s entries must be paths, e.g. dist/**", key)
			continue
		}
		pat := strings.TrimSpace(it.Value)
		if msg := CheckPattern(pat); msg != "" {
			p.add(it.Line, "%s: %q %s", key, pat, msg)
			continue
		}
		out = append(out, pat)
	}
	return out
}

// CheckPattern says what's wrong with an include/exclude pattern, or "" when it's fine.
func CheckPattern(pat string) string {
	clean := strings.ReplaceAll(pat, "\\", "/")
	if strings.HasPrefix(clean, "/") || filepath.IsAbs(pat) {
		return "must be a path inside the folder of the yaml, not from the root"
	}
	for _, seg := range strings.Split(clean, "/") {
		if seg == ".." {
			return "can't reach outside the folder of the yaml (..)"
		}
		if _, err := path.Match(seg, ""); err != nil {
			return "isn't a valid pattern"
		}
	}
	return ""
}

func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

// lineOf is the value's line, or the key's when the value is empty (yaml puts it on the key's line anyway).
func lineOf(k, v *yaml.Node) int {
	if v.Line > 0 {
		return v.Line
	}
	return k.Line
}

// closest is the known key within two edits of key, for "did you mean".
func closest(key string, known []string) string {
	best, bestD := "", 3
	for _, k := range known {
		if d := distance(strings.ToLower(key), strings.ToLower(k)); d < bestD {
			best, bestD = k, d
		}
	}
	return best
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}
