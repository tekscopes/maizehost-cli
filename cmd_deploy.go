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

const deployUsage = `Usage: maizehost deploy [-f maizehost.yaml] [--message TEXT] [--commit ID] [--dry-run]

Reads and checks maizehost.yaml, packs the included files into a zip (the same files always give the same zip),
uploads it, deploys it and prints the live version and address.

  -f, --file FILE    the yaml to read (default maizehost.yaml); its folder is what gets packed
  -m, --message TEXT what this deploy is (default: the last commit's subject, in a git repo)
  --commit ID        the commit it's built from (default: git rev-parse HEAD, when there are no uncommitted
                     changes). Deploying the live version's commit with the same settings makes no new version.
  --dry-run          only check the yaml and build the zip, at .maizehost/build.zip

With --json, prints {"function","version","url","deployId","unchanged"}.`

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

// deployOutput is what deploy --json prints; the GitHub Action reads it. Keep these five keys.
type deployOutput struct {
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
	var file, message, commit string
	var dryRun bool
	fs.StringVar(&file, "f", manifest.DefaultFile, "")
	fs.StringVar(&file, "file", manifest.DefaultFile, "")
	fs.StringVar(&message, "m", "", "")
	fs.StringVar(&message, "message", "", "")
	fs.StringVar(&commit, "commit", "", "")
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
	var client *api.Client
	if !dryRun {
		if client, err = a.client(); err != nil {
			return err
		}
	}

	// Pack.
	self, _ := filepath.Rel(m.Dir, m.File)
	files, err := pack.Collect(m.Dir, m.Include, m.Exclude, []string{filepath.ToSlash(self)})
	if err != nil {
		return failedErr("failed", "%s", err.Error())
	}
	if len(files) == 0 {
		return configErr("No files to deploy in %s: check include and exclude in %s.", m.Dir, filepath.Base(m.File))
	}
	zip, err := pack.ZipBytes(files)
	if err != nil {
		return failedErr("failed", "Couldn't pack the files: %s", err.Error())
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

	if dryRun {
		return a.dryRun(m, files, zip, body)
	}

	name := m.Function
	var raw []byte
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
			return err
		}
		var link uploadLink
		if json.Unmarshal(linkRaw, &link) != nil || link.UploadID == "" || link.UploadURL == "" {
			return failedErr("internal", "The API didn't give an upload link. Try again in a moment.")
		}
		if link.MaxBytes > 0 && int64(len(zip)) > link.MaxBytes {
			return failedErr("too_large", "The zip is %s; a function's code can be at most %s. Leave out what it doesn't need with exclude in %s.",
				pack.HumanSize(int64(len(zip))), pack.HumanSize(link.MaxBytes), filepath.Base(m.File))
		}
		a.progress("Uploading %s…", pack.HumanSize(int64(len(zip))))
		if err := client.Upload(ctx, link.UploadURL, zip); err != nil {
			return err
		}
		body.UploadID = link.UploadID
		a.progress("Deploying %s…", name)
		raw, _, err = client.JSON(ctx, http.MethodPost, api.Path("functions", name, "deploy"), body)
	}
	if err != nil {
		return err
	}
	var ans deployAnswer
	if json.Unmarshal(raw, &ans) != nil {
		return failedErr("internal", "The API's answer couldn't be read. Check the deploy with maizehost versions %s.", name)
	}
	if ans.Function == "" {
		ans.Function = name
	}
	if a.g.json {
		writeJSON(a.stdout, deployOutput{Function: ans.Function, Version: ans.Version, URL: ans.URL, DeployID: ans.DeployID, Unchanged: ans.Unchanged})
		return nil
	}
	switch {
	case ans.Unchanged && ans.Version != nil:
		a.ok("unchanged (version %d is live)", *ans.Version)
	case ans.Unchanged:
		a.ok("unchanged")
	default:
		line := ans.Function
		if ans.Version != nil {
			line += fmt.Sprintf(" version %d", *ans.Version)
		}
		line += " is live"
		if ans.URL != nil && *ans.URL != "" {
			line += " · " + *ans.URL
		}
		a.ok("%s", line)
	}
	return nil
}

func (a *app) dryRun(m *manifest.Manifest, files []pack.File, zip []byte, body deployBody) error {
	out := filepath.Join(m.Dir, ".maizehost", "build.zip")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return failedErr("failed", "Couldn't make %s.", filepath.Dir(out))
	}
	if err := os.WriteFile(out, zip, 0o644); err != nil {
		return failedErr("failed", "Couldn't write %s.", out)
	}
	if a.g.json {
		paths := make([]string, len(files))
		for i, f := range files {
			paths[i] = f.Path
		}
		writeJSON(a.stdout, map[string]any{
			"dryRun": true, "function": m.Function, "files": paths, "bytes": len(zip), "zip": out, "settings": body,
		})
		return nil
	}
	const shown = 200
	for i, f := range files {
		if i == shown {
			fmt.Fprintf(a.stdout, "  …and %d more\n", len(files)-shown)
			break
		}
		fmt.Fprintln(a.stdout, "  "+f.Path)
	}
	a.ok("%s is fine. Built %s (%d %s, %s). Nothing was deployed.", filepath.Base(m.File), relTo(m.Dir, out),
		len(files), plural(len(files), "file", "files"), pack.HumanSize(int64(len(zip))))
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
