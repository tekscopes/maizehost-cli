package main

import (
	"context"
	"encoding/json"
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

const deployUsage = `Usage: maizehost deploy [-f maizehost.yaml] [--message TEXT] [--commit ID] [--only function|apis] [--dry-run]

Reads and checks maizehost.yaml, packs the included files into a zip (the same files always give the same zip),
uploads it, deploys it and prints the live version and address. Then makes each API under apis: match the file,
in the file's order, stopping at the first one that's refused.

  -f, --file FILE    the yaml to read (default maizehost.yaml); its folder is what gets packed
  -m, --message TEXT what this deploy is (default: the last commit's subject, in a git repo)
  --commit ID        the commit it's built from (default: git rev-parse HEAD, when there are no uncommitted
                     changes). Deploying the live version's commit with the same settings makes no new version.
  --only WHAT        function: only the function; apis: only the APIs
  --dry-run          only check the yaml, build the zip (at .maizehost/build.zip) and print what the APIs would be

With --json, prints {"function","version","url","deployId","unchanged","apis"}; apis is a list of
{"slug","url","created","changes"}. For a file with only apis:, the function's keys are null.`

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
	Access     string             `json:"access,omitempty"`
	Region     string             `json:"region,omitempty"`
	Message    string             `json:"message,omitempty"`
	Commit     string             `json:"commit,omitempty"`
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
		Access:     m.Trigger.Access,
		Region:     m.Region,
	}
	if m.Env != nil {
		env := m.Env
		b.Env = &env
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
	var dryRun bool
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
	case "", "function", "apis":
	default:
		return usageErr("--only is function or apis (got %q).", only)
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
		return configErr("%s has no function to deploy, only apis:. Leave out --only function.", name)
	}
	if only == "apis" && len(m.APIs) == 0 {
		return configErr("%s has no apis: to apply. Leave out --only apis.", name)
	}
	doFunction := m.Function != "" && only != "apis"
	apis := m.APIs
	if only == "function" {
		apis = nil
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
		return a.dryRun(m, built, apis)
	}

	out := deployOutput{APIs: []apiOutput{}}
	var fn *functionOutput
	if built != nil {
		if fn, err = a.deployFunction(ctx, client, m, built); err != nil {
			return err
		}
		out.Function, out.Version, out.URL, out.DeployID, out.Unchanged = &fn.Function, fn.Version, fn.URL, fn.DeployID, &fn.Unchanged
		if !a.g.json {
			a.printFunction(fn)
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
	if int64(len(zip)) <= a.multipartMax {
		settings, _ := json.Marshal(body)
		a.progress("Deploying %s…", name)
		raw, _, err = client.Multipart(ctx, api.Path("functions", name, "deploy"), settings, "code.zip", zip)
	} else {
		var linkRaw []byte
		var req any
		if m.Region != "" {
			req = map[string]string{"region": m.Region}
		}
		linkRaw, _, err = client.JSON(ctx, http.MethodPost, api.Path("functions", name, "uploads"), req)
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
		raw, _, err = client.JSON(ctx, http.MethodPost, api.Path("functions", name, "deploy"), body)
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

func (a *app) dryRun(m *manifest.Manifest, b *build, apis []manifest.API) error {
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
		res := map[string]any{"dryRun": true, "function": nil, "files": []string{}, "bytes": 0, "zip": nil, "settings": nil, "apis": plan}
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
	for _, spec := range apis {
		a.printPlan(spec)
	}
	file := filepath.Base(m.File)
	checked := fmt.Sprintf("%d %s", len(apis), plural(len(apis), "API", "APIs"))
	switch {
	case b != nil && len(apis) == 0:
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
