package manifest

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Container is one entry of containers: (8 Dec 2026): an app from an image that the workspace should run. maizehost
// deploy creates the ones that are missing (after showing the price; --yes confirms) and changes the image, the copies
// and the settings of the ones that are there. It never deletes a container.
type Container struct {
	Name string
	Line int
	// Image is the image to run, e.g. ghcr.io/acme/web:1.4.
	Image string
	// Port is the port the app listens on.
	Port int
	// Size is a size code from maizehost containers sizes; "" when CPU and Memory are given instead.
	Size   string
	CPU    *float64 // CPUs, e.g. 0.5
	Memory *int
	// Copies is how many copies run side by side; nil keeps what the container has (1 for a new one).
	Copies *int
	// Env are settings with their values; nil when the file has no env key.
	Env map[string]string
	// Secrets are names whose values come from the environment of the machine running deploy; never in the file.
	Secrets []string
	// Region is where to create it; "" for the file's region, else the workspace's.
	Region string
}

// HasSettings is true when the file says what the container's settings are (env or secrets given).
func (c Container) HasSettings() bool { return c.Env != nil || c.Secrets != nil }

// Container limits.
const (
	PortMin   = 1
	PortMax   = 65535
	CopiesMax = 20
)

var (
	containerKeys  = []string{"name", "image", "port", "size", "cpu", "memory", "copies", "env", "secrets", "region"}
	containerHints = map[string]string{
		"desiredCount":    "copies",
		"replicas":        "copies",
		"count":           "copies",
		"environment":     "env",
		"environmentVars": "env",
		"containerPort":   "port",
		"password":        "private images aren't supported yet: use a public image",
		"registryAuth":    "private images aren't supported yet: use a public image",
	}
	containerNameRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,39}$`)
)

// CheckContainerName says what's wrong with a container's name, or "" when it's fine.
func CheckContainerName(name string) string {
	if !containerNameRe.MatchString(name) {
		return "must be 2 to 40 lowercase letters, digits or -, starting with a letter"
	}
	return ""
}

// CheckEnvName says what's wrong with a setting's name, or "" when it's fine.
func CheckEnvName(name string) string {
	if !envNameRe.MatchString(name) {
		return "must be letters, digits and _, not starting with a digit"
	}
	return ""
}

const containersForm = "containers must list containers, e.g. containers: [{ name: web, image: ghcr.io/acme/web:1.4, port: 8080, size: small }]"

// containers reads containers: as a list of { name: … } (the documented form) or, like databases:, as settings by name.
func (p *parser) containers(v *yaml.Node) []Container {
	if isNull(v) {
		return nil
	}
	var out []Container
	seen := map[string]int{}
	add := func(c Container, ok bool) {
		if !ok {
			return
		}
		if first, dup := seen[c.Name]; dup {
			p.add(c.Line, "containers: %s is given twice (first on line %d)", c.Name, first)
			return
		}
		seen[c.Name] = c.Line
		out = append(out, c)
	}
	switch v.Kind {
	case yaml.SequenceNode:
		for _, it := range v.Content {
			it = resolve(it)
			if it.Kind != yaml.MappingNode {
				p.add(it.Line, "%s", containersForm)
				continue
			}
			add(p.container("", it.Line, it))
		}
	case yaml.MappingNode:
		p.pairs(v, "containers.", func(name string, k, val *yaml.Node) {
			if val.Kind != yaml.MappingNode {
				p.add(lineOf(k, val), "containers.%s must be the container's settings, e.g. { image: ghcr.io/acme/web:1.4, port: 8080, size: small }", name)
				return
			}
			add(p.container(name, k.Line, val))
		})
	default:
		p.add(v.Line, "%s", containersForm)
	}
	return out
}

func (p *parser) container(name string, line int, v *yaml.Node) (Container, bool) {
	before := len(p.problems)
	c := Container{Name: name, Line: line}
	where := "containers."
	if name != "" {
		where += name + "."
	} else {
		// The list form: the name first, so the other problems can say which container.
		for i := 0; i+1 < len(v.Content); i += 2 {
			if k := resolve(v.Content[i]); k.Value == "name" {
				if s, ok := p.text(k, resolve(v.Content[i+1]), "containers: name must be the container's name, e.g. web"); ok {
					c.Name = s
					where += s + "."
				}
				break
			}
		}
		if c.Name == "" && len(p.problems) == before {
			p.add(line, "containers: each container needs name: its name, e.g. web")
		}
	}
	if c.Name != "" {
		if msg := CheckContainerName(c.Name); msg != "" {
			p.add(line, "containers: %q: a container's name %s", c.Name, msg)
		}
	}
	var portSeen, cpuLine, memLine, sizeLine, envLine, secretsLine int
	p.pairs(v, where, func(key string, kk, vv *yaml.Node) {
		switch key {
		case "name":
			if name != "" {
				p.add(kk.Line, "unknown key %sname (the name is the key under containers)", where)
			}
		case "image":
			if s, ok := p.text(kk, vv, where+"image must be an image, e.g. ghcr.io/acme/web:1.4"); ok {
				if strings.ContainsAny(s, " \t") {
					p.add(vv.Line, "%simage must be an image, e.g. ghcr.io/acme/web:1.4", where)
				} else {
					c.Image = s
				}
			}
		case "port":
			portSeen = kk.Line
			if n := p.intIn(vv, PortMin, PortMax, where+"port must be the port the app listens on, from 1 to 65535, e.g. 8080"); n != nil {
				c.Port = *n
			}
		case "size":
			sizeLine = kk.Line
			c.Size, _ = p.text(kk, vv, where+"size must be a size code from maizehost containers sizes, e.g. small")
		case "cpu":
			cpuLine = kk.Line
			c.CPU = p.positiveNumber(vv, where+"cpu must be a number of CPUs, e.g. 0.5, as maizehost containers sizes lists it")
		case "memory":
			memLine = kk.Line
			c.Memory = p.positiveInt(vv, where+"memory must be a number of MB, e.g. 512")
		case "copies":
			c.Copies = p.intIn(vv, 0, CopiesMax, where+"copies must be how many copies run, from 0 to 20, e.g. 2")
		case "env":
			envLine = kk.Line
			if vv.Kind != yaml.MappingNode {
				p.add(lineOf(kk, vv), "%senv must be names and values, e.g. { NODE_ENV: production }", where)
				return
			}
			c.Env = map[string]string{}
			p.pairs(vv, where+"env.", func(ek string, ekn, ev *yaml.Node) {
				if CheckEnvName(ek) != "" {
					p.add(ekn.Line, "%senv name %q must be letters, digits and _, not starting with a digit", where, ek)
					return
				}
				if ev.Kind != yaml.ScalarNode || isNull(ev) {
					p.add(lineOf(ekn, ev), "%senv.%s must be a value (a word, number or quoted text)", where, ek)
					return
				}
				c.Env[ek] = ev.Value
			})
		case "secrets":
			secretsLine = kk.Line
			c.Secrets = p.containerSecrets(where, vv)
		case "region":
			c.Region, _ = p.text(kk, vv, where+"region must be a region code from the console's region list")
		default:
			p.unknownHint(kk, key, where, containerKeys, containerHints)
		}
	})
	if c.Name != "" {
		if c.Image == "" && len(p.problems) == before {
			p.add(line, "%simage is required: the image to run, e.g. ghcr.io/acme/web:1.4", where)
		}
		if portSeen == 0 {
			p.add(line, "%sport is required: the port the app listens on, e.g. 8080", where)
		}
		switch {
		case sizeLine > 0 && (cpuLine > 0 || memLine > 0):
			p.add(max(sizeLine, cpuLine, memLine), "%sgive size, or cpu and memory, not both", where)
		case (cpuLine > 0) != (memLine > 0):
			p.add(max(cpuLine, memLine), "%scpu and memory go together", where)
		case sizeLine == 0 && cpuLine == 0:
			p.add(line, "%ssize is required: a size code from maizehost containers sizes, e.g. small", where)
		}
		for _, s := range c.Secrets {
			if _, both := c.Env[s]; both {
				p.add(max(envLine, secretsLine), "%s%s is in both env and secrets: a name is a plain setting or a secret, not both", where, s)
			}
		}
	}
	return c, len(p.problems) == before
}

// positiveNumber is a number above 0, whole or not (0.25).
func (p *parser) positiveNumber(v *yaml.Node, msg string) *float64 {
	if v.Kind != yaml.ScalarNode || (v.Tag != "!!int" && v.Tag != "!!float") {
		p.add(v.Line, "%s", msg)
		return nil
	}
	f, err := strconv.ParseFloat(v.Value, 64)
	if err != nil || f <= 0 || math.IsInf(f, 0) || math.IsNaN(f) {
		p.add(v.Line, "%s", msg)
		return nil
	}
	return &f
}

// containerSecrets is a container's secrets: [DB_URL]: names only, read from deploy's own environment.
func (p *parser) containerSecrets(where string, v *yaml.Node) []string {
	form := where + "secrets must be a list of names, e.g. [DB_URL]: deploy reads each value from its own environment"
	if v.Kind != yaml.SequenceNode {
		if v.Kind == yaml.MappingNode {
			p.add(v.Line, "%ssecrets lists names only, e.g. [DB_URL]: never put a secret's value in this file. deploy reads it from its own environment", where)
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
			p.add(it.Line, "%ssecrets lists names: capital letters, digits and _, not starting with a digit, at most 64 characters, e.g. DB_URL (the entry is not shown, in case it is a value)", where)
			continue
		}
		if first, ok := seen[name]; ok {
			p.add(it.Line, "%ssecrets: %s is given twice (first on line %d)", where, name, first)
			continue
		}
		seen[name] = it.Line
		out = append(out, name)
	}
	return out
}
