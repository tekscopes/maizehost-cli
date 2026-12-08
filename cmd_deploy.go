package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/tekscopes/maizehost-cli/internal/api"
	"github.com/tekscopes/maizehost-cli/internal/manifest"
	"github.com/tekscopes/maizehost-cli/internal/pack"
)

const deployUsage = `Usage: maizehost deploy [-f maizehost.yaml] [--message TEXT] [--commit ID] [--only function|apis|queues|databases|containers] [--dry-run] [--yes]

Reads and checks maizehost.yaml and packs the included files into a zip (the same files always give the same zip).
First creates each database under databases: that the workspace doesn't have yet: it prints each one's price and
creates nothing without --yes. An existing database is never changed. Then deploys each container under
containers: that's missing (priced first; --yes confirms) and changes the image, copies and settings of the ones
that are there; it never deletes a container. A container's secrets: are names: each value is read from this
machine's environment, and deploy stops before changing anything when one isn't set. Then makes each queue under queues: match the file (a queue the function runs on must be there before it), then
uploads and deploys the function and prints the live version and address. Then makes each API under apis: match
the file. Queues and APIs go in the file's order, stopping at the first one that's refused.

When the file lists secrets:, each must already be set on the function (maizehost secrets set): deploy checks
before it changes anything and stops, naming the first one missing. A function that doesn't exist yet can't hold
secrets: it's deployed, and the secrets still to set are listed.

  -f, --file FILE    the yaml to read (default maizehost.yaml); its folder is what gets packed
  -m, --message TEXT what this deploy is (default: the last commit's subject, in a git repo)
  --commit ID        the commit it's built from (default: git rev-parse HEAD, when there are no uncommitted
                     changes). Deploying the live version's commit with the same settings makes no new version.
  --only WHAT        function: only the function; apis: only the APIs; queues: only the queues; databases: only
                     the databases; containers: only the containers
  --dry-run          only check the yaml, build the zip (at .maizehost/build.zip) and print what the databases,
                     queues and APIs would be
  --yes              creates the databases under databases: that are missing (they're billed monthly) and the
                     containers under containers: that are missing (billed by the hour)

With --json, prints {"function","version","url","deployId","unchanged","apis"}; apis is a list of
{"slug","url","created","changes"}. For a file without a function, the function's keys are null. A file with
queues: adds "queues": [{"name","created","changed"}], and one with databases: adds
"databases": [{"name","created","status","host","paymentUrl"?}] (never a password), and one with containers: adds
"containers": [{"name","created","changes","status","url"}] (never a setting's value). A first deploy whose secrets aren't set yet adds
"secretsToSet": [names].`

const (
	maxMessage = 200
	maxCommit  = 64
)

// deployBody is the deploy's JSON (and the multipart settings part, without uploadId).
type deployBody struct {
	UploadID   string             `json:"uploadId,omitempty"`
	Runtime    string             `json:"runtime,omitempty"`
	Handler    string             `json:"handler,omitempty"`
	Size       string             `json:"size,omitempty"`
	MemoryMb   *int               `json:"memoryMb,omitempty"`
	TimeoutSec *int               `json:"timeoutSec,omitempty"`
	Env        *map[string]string `json:"env,omitempty"` // a pointer, so env: {} is sent (removes them all)
	Trigger    string             `json:"trigger,omitempty"`
	Schedule   *manifest.Schedule `json:"schedule,omitempty"`
	// For trigger queue: the queue's name, messages a run and seconds to wait.
	Queue   *manifest.QueueTrigger `json:"queue,omitempty"`
	Access  string                 `json:"access,omitempty"`
	Region  string                 `json:"region,omitempty"`
	Message string                 `json:"message,omitempty"`
	Commit  string                 `json:"commit,omitempty"`
	// "x86" or "arm"; left out for the API's default (x86) or what the function has.
	Architecture string `json:"architecture,omitempty"`
	// The network to join, { name, subnets }; null (network: null) leaves it; left out changes nothing.
	Network json.RawMessage `json:"network,omitempty"`
}

// networkBody is the deploy's network for n: { name, subnets: "private" | "public" | [ids] }, subnets left out for the
// API's default (private).
func networkBody(n *manifest.Network) json.RawMessage {
	body := map[string]any{"name": n.Name}
	switch {
	case len(n.SubnetIDs) > 0:
		body["subnets"] = n.SubnetIDs
	case n.Subnets != "":
		body["subnets"] = n.Subnets
	}
	b, _ := json.Marshal(body)
	return b
}

// bodyFor maps maizehost.yaml to the deploy's JSON.
func bodyFor(m *manifest.Manifest) deployBody {
	b := deployBody{
		Runtime:    runtimeForAPI(m.Runtime),
		Handler:    m.Handler,
		Size:       sizeForAPI(m.Size),
		MemoryMb:   m.Memory,
		TimeoutSec: m.Timeout,
		Trigger:    m.Trigger.Kind,
		Schedule:   m.Trigger.Schedule,
		Queue:      m.Trigger.Queue,
		Access:     m.Trigger.Access,
		Region:     m.Region,

		Architecture: m.Architecture,
	}
	if m.Env != nil {
		env := m.Env
		b.Env = &env
	}
	switch {
	case m.LeaveNetwork:
		b.Network = json.RawMessage("null")
	case m.Network != nil:
		b.Network = networkBody(m.Network)
	}
	return b
}

// deployAnswer is the API's answer to a deploy.
type deployAnswer struct {
	DeployID  *string `json:"deployId"`
	Function  string  `json:"function"`
	Version   *int    `json:"version"`
	Status    string  `json:"status"`
	URL       *string `json:"url"`
	Unchanged bool    `json:"unchanged"`
}

// deployOutput is what deploy --json prints; the GitHub Action reads it. Keep the five function keys as they are
// (null when no function was deployed); apis is always a list.
type deployOutput struct {
	Function  *string     `json:"function"`
	Version   *int        `json:"version"`
	URL       *string     `json:"url"`
	DeployID  *string     `json:"deployId"`
	Unchanged *bool       `json:"unchanged"`
	APIs      []apiOutput `json:"apis"`
	// Queues: each queue under queues:, made or changed before the function; a list when the file has queues:, else left out.
	Queues []queueOutput `json:"queues,omitempty"`
	// Databases: each database under databases:, created first when missing; a list when the file has databases:.
	Databases []databaseOutput `json:"databases,omitempty"`
	// Containers: each container under containers:, created or updated after the databases; a list when the file has
	// containers:, else left out (8 Dec 2026).
	Containers []containerOutput `json:"containers,omitempty"`
	// SecretsToSet: a first deploy's secrets (from secrets:) that still need a value; left out otherwise.
	SecretsToSet []string `json:"secretsToSet,omitempty"`
}

// functionOutput is the function's part of deployOutput.
type functionOutput struct {
	Function  string  `json:"function"`
	Version   *int    `json:"version"`
	URL       *string `json:"url"`
	DeployID  *string `json:"deployId"`
	Unchanged bool    `json:"unchanged"`
}

type uploadLink struct {
	UploadID  string `json:"uploadId"`
	UploadURL string `json:"uploadUrl"`
	MaxBytes  int64  `json:"maxBytes"`
	ExpiresAt string `json:"expiresAt"`
}

func (a *app) cmdDeploy(ctx context.Context, args []string) error {
	fs := a.flags("deploy")
	var file, message, commit, only string
	var dryRun, yes bool
	fs.BoolVar(&yes, "yes", false, "")
	fs.BoolVar(&yes, "y", false, "")
	fs.StringVar(&file, "f", manifest.DefaultFile, "")
	fs.StringVar(&file, "file", manifest.DefaultFile, "")
	fs.StringVar(&message, "m", "", "")
	fs.StringVar(&message, "message", "", "")
	fs.StringVar(&commit, "commit", "", "")
	fs.StringVar(&only, "only", "", "")
	fs.BoolVar(&dryRun, "dry-run", false, "")
	pos, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if err := noArgs("deploy", pos); err != nil {
		return err
	}
	message, commit = strings.TrimSpace(message), strings.TrimSpace(commit)
	if utf8.RuneCountInString(message) > maxMessage {
		return usageErr("--message can be at most %d characters.", maxMessage)
	}
	if utf8.RuneCountInString(commit) > maxCommit {
		return usageErr("--commit can be at most %d characters.", maxCommit)
	}
	only = strings.ToLower(strings.TrimSpace(only))
	switch only {
	case "", "function", "functions", "apis", "queues", "databases", "containers":
	default:
		return usageErr("--only is function, apis, queues, databases or containers (got %q).", only)
	}
	if only == "functions" {
		only = "function"
	}

	wd, err := a.workDir()
	if err != nil {
		return failedErr("failed", "Couldn't tell which folder this is.")
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(wd, file)
	}
	m, err := manifest.Load(file)
	if err != nil {
		return err
	}
	name := filepath.Base(m.File)
	if only == "function" && m.Function == "" {
		return configErr("%s has no function to deploy. Leave out --only function.", name)
	}
	if only == "apis" && len(m.APIs) == 0 {
		return configErr("%s has no apis: to apply. Leave out --only apis.", name)
	}
	if only == "queues" && len(m.Queues) == 0 {
		return configErr("%s has no queues: to apply. Leave out --only queues.", name)
	}
	if only == "databases" && len(m.Databases) == 0 {
		return configErr("%s has no databases: to create. Leave out --only databases.", name)
	}
	if only == "containers" && len(m.Containers) == 0 {
		return configErr("%s has no containers: to deploy. Leave out --only containers.", name)
	}
	containers := m.Containers
	if only != "" && only != "containers" {
		containers = nil
	}
	doFunction := m.Function != "" && (only == "" || only == "function")
	apis := m.APIs
	if only != "" && only != "apis" {
		apis = nil
	}
	queues := m.Queues
	if only != "" && only != "queues" {
		queues = nil
	}
	databases := m.Databases
	if only != "" && only != "databases" {
		databases = nil
	}

	var client *api.Client
	if !dryRun {
		if client, err = a.client(); err != nil {
			return err
		}
	}

	var built *build
	if doFunction {
		if built, err = a.pack(ctx, m, message, commit); err != nil {
			return err
		}
	}
	if dryRun {
		return a.dryRun(m, built, apis, queues, databases, containers)
	}

	out := deployOutput{APIs: []apiOutput{}}
	if len(queues) > 0 {
		out.Queues = []queueOutput{}
	}
	var fn *functionOutput
	// Every secret the file needs is set, checked before anything changes.
	var toSet []string
	if built != nil {
		if toSet, err = a.checkSecrets(ctx, client, m); err != nil {
			return err
		}
	}
	// The containers' secrets are read and the new ones priced before anything changes (8 Dec 2026).
	var cplan *containerPlan
	if len(containers) > 0 {
		if cplan, err = a.planContainers(ctx, client, containers, m.Region); err != nil {
			return err
		}
	}
	// The databases before anything: priced, and created only with --yes (8 Dec 2026).
	var dplan *databasePlan
	if len(databases) > 0 {
		if dplan, err = a.planDatabases(ctx, client, databases, m.Region); err != nil {
			return err
		}
		if err := dplan.confirm(yes); err != nil {
			return err
		}
	}
	if cplan != nil {
		if err := cplan.confirm(containers, yes); err != nil {
			return err
		}
	}
	if dplan != nil {
		if out.Databases, err = a.applyDatabases(ctx, client, databases, dplan); err != nil {
			return err
		}
	}
	// Then the containers: created when missing, else made to match the file; never deleted.
	if cplan != nil {
		if out.Containers, err = a.applyContainers(ctx, client, containers, m.Region, cplan); err != nil {
			return err
		}
	}
	// The queues first: a function that runs on one needs it there (6 Dec 2026).
	var made []string
	for _, spec := range queues {
		a.progress("Applying queue %s…", spec.Name)
		res, err := a.applyQueue(ctx, client, spec, m.Region)
		if err != nil {
			return &applyError{slug: spec.Name, applied: made, err: err, queue: true}
		}
		made = append(made, spec.Name)
		out.Queues = append(out.Queues, res)
		if !a.g.json {
			a.printQueue(res)
		}
	}
	if built != nil {
		if fn, err = a.deployFunction(ctx, client, m, built); err != nil {
			return err
		}
		out.Function, out.Version, out.URL, out.DeployID, out.Unchanged = &fn.Function, fn.Version, fn.URL, fn.DeployID, &fn.Unchanged
		out.SecretsToSet = toSet
		if !a.g.json {
			a.printFunction(fn)
			for _, name := range toSet {
				a.progress("! %s needs the secret %s. Run: maizehost secrets set %s %s", m.Function, name, m.Function, name)
			}
		}
	}

	var applied []string
	for _, spec := range apis {
		a.progress("Applying API %s…", spec.Slug)
		res, err := a.applyAPI(ctx, client, spec)
		if err != nil {
			return &applyError{slug: spec.Slug, applied: applied, deployed: fn, err: err}
		}
		applied = append(applied, spec.Slug)
		out.APIs = append(out.APIs, res)
		if !a.g.json {
			a.printAPI(res)
		}
	}
	if a.g.json {
		writeJSON(a.stdout, out)
	}
	return nil
}

// checkSecrets makes sure every name under secrets: is set on the function before the deploy changes anything: the
// first one missing stops it. A function that doesn't exist yet can't hold secrets, so its deploy goes ahead and the
// names to set are answered (there's no live version they could break). Only names are ever read.
func (a *app) checkSecrets(ctx context.Context, client *api.Client, m *manifest.Manifest) ([]string, error) {
	if len(m.Secrets) == 0 {
		return nil, nil
	}
	raw, _, err := client.Do(ctx, http.MethodGet, api.Path("functions", m.Function, "secrets"), nil, nil, "")
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		// Not found: a new function, unless the function is there (then the refusal stands).
		if _, _, ferr := client.Do(ctx, http.MethodGet, api.Path("functions", m.Function), nil, nil, ""); ferr == nil {
			return nil, err
		} else if !errors.As(ferr, &apiErr) || apiErr.Status != http.StatusNotFound {
			return nil, ferr
		}
		return append([]string(nil), m.Secrets...), nil
	}
	if err != nil {
		return nil, err
	}
	var list secretList
	if json.Unmarshal(raw, &list) != nil {
		return nil, failedErr("internal", "The API's answer couldn't be read. Try again in a moment.")
	}
	set := map[string]bool{}
	for _, s := range list.Secrets {
		set[s.Name] = true
	}
	for _, name := range m.Secrets {
		if !set[name] {
			return nil, failedErr("secret_missing", "%s isn't set. Run: maizehost secrets set %s %s", name, m.Function, name)
		}
	}
	return nil, nil
}

// build is the function's packed code and its deploy settings.
type build struct {
	files []pack.File
	zip   []byte
	body  deployBody
}

func (a *app) pack(ctx context.Context, m *manifest.Manifest, message, commit string) (*build, error) {
	self, _ := filepath.Rel(m.Dir, m.File)
	files, err := pack.Collect(m.Dir, m.Include, m.Exclude, []string{filepath.ToSlash(self)})
	if err != nil {
		return nil, failedErr("failed", "%s", err.Error())
	}
	if len(files) == 0 {
		return nil, configErr("No files to deploy in %s: check include and exclude in %s.", m.Dir, filepath.Base(m.File))
	}
	zip, err := pack.ZipBytes(files)
	if err != nil {
		return nil, failedErr("failed", "Couldn't pack the files: %s", err.Error())
	}
	a.progress("Packing %d %s (%s)", len(files), plural(len(files), "file", "files"), pack.HumanSize(int64(len(zip))))

	body := bodyFor(m)
	body.Message, body.Commit = message, commit
	if commit == "" || message == "" {
		head, subject, dirty := a.gitDefaults(ctx, m.Dir)
		if commit == "" && head != "" {
			if dirty {
				a.progress("Uncommitted changes in %s: deploying without a commit id.", m.Dir)
			} else {
				body.Commit = head
			}
		}
		if message == "" {
			body.Message = truncate(subject, maxMessage)
		}
	}
	return &build{files: files, zip: zip, body: body}, nil
}

func (a *app) deployFunction(ctx context.Context, client *api.Client, m *manifest.Manifest, b *build) (*functionOutput, error) {
	name, zip, body := m.Function, b.zip, b.body
	var raw []byte
	var err error
	// Each step sends its own Idempotency-Key (client.Once), so a repeat of a step is answered, not done twice.
	if int64(len(zip)) <= a.multipartMax {
		settings, _ := json.Marshal(body)
		a.progress("Deploying %s…", name)
		raw, _, err = client.Once().Multipart(ctx, api.Path("functions", name, "deploy"), settings, "code.zip", zip)
	} else {
		var linkRaw []byte
		var req any
		if m.Region != "" {
			req = map[string]string{"region": m.Region}
		}
		linkRaw, _, err = client.Once().JSON(ctx, http.MethodPost, api.Path("functions", name, "uploads"), req)
		if err != nil {
			return nil, err
		}
		var link uploadLink
		if json.Unmarshal(linkRaw, &link) != nil || link.UploadID == "" || link.UploadURL == "" {
			return nil, failedErr("internal", "The API didn't give an upload link. Try again in a moment.")
		}
		if link.MaxBytes > 0 && int64(len(zip)) > link.MaxBytes {
			return nil, failedErr("too_large", "The zip is %s; a function's code can be at most %s. Leave out what it doesn't need with exclude in %s.",
				pack.HumanSize(int64(len(zip))), pack.HumanSize(link.MaxBytes), filepath.Base(m.File))
		}
		a.progress("Uploading %s…", pack.HumanSize(int64(len(zip))))
		if err := client.Upload(ctx, link.UploadURL, zip); err != nil {
			return nil, err
		}
		body.UploadID = link.UploadID
		a.progress("Deploying %s…", name)
		raw, _, err = client.Once().JSON(ctx, http.MethodPost, api.Path("functions", name, "deploy"), body)
	}
	if err != nil {
		return nil, err
	}
	var ans deployAnswer
	if json.Unmarshal(raw, &ans) != nil {
		return nil, failedErr("internal", "The API's answer couldn't be read. Check the deploy with maizehost versions %s.", name)
	}
	if ans.Function == "" {
		ans.Function = name
	}
	return &functionOutput{Function: ans.Function, Version: ans.Version, URL: ans.URL, DeployID: ans.DeployID, Unchanged: ans.Unchanged}, nil
}

func (a *app) printFunction(fn *functionOutput) {
	switch {
	case fn.Unchanged && fn.Version != nil:
		a.ok("unchanged (version %d is live)", *fn.Version)
	case fn.Unchanged:
		a.ok("unchanged")
	default:
		line := fn.Function
		if fn.Version != nil {
			line += fmt.Sprintf(" version %d", *fn.Version)
		}
		line += " is live"
		if fn.URL != nil && *fn.URL != "" {
			line += " · " + *fn.URL
		}
		a.ok("%s", line)
	}
}

func (a *app) dryRun(m *manifest.Manifest, b *build, apis []manifest.API, queues []manifest.Queue, databases []manifest.Database, containers []manifest.Container) error {
	var out string
	if b != nil {
		out = filepath.Join(m.Dir, ".maizehost", "build.zip")
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return failedErr("failed", "Couldn't make %s.", filepath.Dir(out))
		}
		if err := os.WriteFile(out, b.zip, 0o644); err != nil {
			return failedErr("failed", "Couldn't write %s.", out)
		}
	}
	if a.g.json {
		plan := []map[string]any{}
		for _, spec := range apis {
			plan = append(plan, map[string]any{"slug": spec.Slug, "body": apiBody(spec)})
		}
		queuePlan := []map[string]any{}
		for _, spec := range queues {
			queuePlan = append(queuePlan, map[string]any{"name": spec.Name, "body": queueBody(spec, m.Region)})
		}
		res := map[string]any{"dryRun": true, "function": nil, "files": []string{}, "bytes": 0, "zip": nil, "settings": nil, "apis": plan, "queues": queuePlan}
		if len(databases) > 0 {
			dbPlan := []map[string]any{}
			for _, spec := range databases {
				if spec.Region == "" {
					spec.Region = m.Region
				}
				dbPlan = append(dbPlan, map[string]any{"name": spec.Name, "body": createBody(spec, spec.AllowedIPs)})
			}
			res["databases"] = dbPlan
		}
		if len(containers) > 0 {
			cPlan := []map[string]any{}
			for _, spec := range containers {
				cPlan = append(cPlan, containerDryRun(spec, m.Region))
			}
			res["containers"] = cPlan
		}
		if b != nil {
			paths := make([]string, len(b.files))
			for i, f := range b.files {
				paths[i] = f.Path
			}
			res["function"], res["files"], res["bytes"], res["zip"], res["settings"] = m.Function, paths, len(b.zip), out, b.body
		}
		writeJSON(a.stdout, res)
		return nil
	}
	if b != nil {
		const shown = 200
		for i, f := range b.files {
			if i == shown {
				fmt.Fprintf(a.stdout, "  …and %d more\n", len(b.files)-shown)
				break
			}
			fmt.Fprintln(a.stdout, "  "+f.Path)
		}
	}
	for _, spec := range databases {
		a.printDatabasePlan(spec)
	}
	for _, spec := range containers {
		a.printContainerPlan(spec)
	}
	for _, spec := range queues {
		a.printQueuePlan(spec)
	}
	for _, spec := range apis {
		a.printPlan(spec)
	}
	file := filepath.Base(m.File)
	checked := fmt.Sprintf("%d %s", len(apis), plural(len(apis), "API", "APIs"))
	if len(queues) > 0 {
		checked = fmt.Sprintf("%d %s and %s", len(queues), plural(len(queues), "queue", "queues"), checked)
	}
	if len(databases) > 0 {
		sep := ", "
		if len(queues) == 0 {
			sep = " and "
		}
		checked = fmt.Sprintf("%d %s%s%s", len(databases), plural(len(databases), "database", "databases"), sep, checked)
	}
	if len(containers) > 0 {
		sep := ", "
		if len(queues) == 0 && len(databases) == 0 {
			sep = " and "
		}
		checked = fmt.Sprintf("%d %s%s%s", len(containers), plural(len(containers), "container", "containers"), sep, checked)
	}
	switch {
	case b != nil && len(apis) == 0 && len(queues) == 0 && len(databases) == 0 && len(containers) == 0:
		a.ok("%s is fine. Built %s (%d %s, %s). Nothing was deployed.", file, relTo(m.Dir, out),
			len(b.files), plural(len(b.files), "file", "files"), pack.HumanSize(int64(len(b.zip))))
	case b != nil:
		a.ok("%s is fine. Built %s (%d %s, %s) and checked %s. Nothing was deployed.", file, relTo(m.Dir, out),
			len(b.files), plural(len(b.files), "file", "files"), pack.HumanSize(int64(len(b.zip))), checked)
	default:
		a.ok("%s is fine: checked %s. Nothing was applied.", file, checked)
	}
	return nil
}

// gitDefaults is HEAD's id and subject in dir, and whether dir has uncommitted changes; empty outside a git repo.
func (a *app) gitDefaults(ctx context.Context, dir string) (head, subject string, dirty bool) {
	head, err := a.git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", "", false
	}
	status, err := a.git(ctx, dir, "status", "--porcelain", "--", ".")
	dirty = err != nil || strings.TrimSpace(status) != ""
	subject, _ = a.git(ctx, dir, "log", "-1", "--pretty=%s")
	return head, strings.TrimSpace(subject), dirty
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func relTo(dir, p string) string {
	if r, err := filepath.Rel(dir, p); err == nil {
		return filepath.ToSlash(r)
	}
	return p
}
