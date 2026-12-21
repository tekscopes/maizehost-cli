package main

// A notice when a newer maizehost is out (7 Dec 2026).
//
// `maizehost version` always looks. Any other command looks at most once a day (the answer is kept next to the
// login) and, when there is a newer release, says so on standard error after the command has finished. It never
// changes what a command prints on standard output or its exit code, and it stays quiet when it can't tell: no
// network, a slow answer (2 s), a development build, --json, a pipeline (CI=true), output that isn't a terminal,
// or MAIZEHOST_NO_UPDATE_CHECK=1.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// latestReleaseURL is where the newest public release is read from.
const latestReleaseURL = "https://api.github.com/repos/tekscopes/maizehost-cli/releases/latest"

// installCommand is how to update on macOS and Linux.
const installCommand = "curl -fsSL https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.sh | sh"

// windowsInstallCommand is how to update on Windows, in PowerShell.
const windowsInstallCommand = "irm https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.ps1 | iex"

const (
	updateEvery   = 24 * time.Hour
	updateTimeout = 2 * time.Second
)

// updateState is kept in <config>/maizehost/update-check.json.
type updateState struct {
	CheckedAt time.Time `json:"checkedAt"`
	Latest    string    `json:"latest"`
}

func (a *app) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// updateCheckAllowed is false whenever a notice could get in someone's way or can't be trusted.
func (a *app) updateCheckAllowed() bool {
	if a.latestURL == "" || version == "dev" || a.g.json {
		return false
	}
	if a.getenv("MAIZEHOST_NO_UPDATE_CHECK") != "" || strings.EqualFold(a.getenv("CI"), "true") {
		return false
	}
	return true
}

func (a *app) updateStatePath() string {
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "maizehost", "update-check.json")
}

func (a *app) readUpdateState() updateState {
	var s updateState
	if p := a.updateStatePath(); p != "" {
		if b, err := os.ReadFile(p); err == nil {
			_ = json.Unmarshal(b, &s)
		}
	}
	return s
}

func (a *app) saveUpdateState(s updateState) {
	p := a.updateStatePath()
	if p == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return
	}
	if b, err := json.Marshal(s); err == nil {
		_ = os.WriteFile(p, b, 0o600)
	}
}

// fetchLatest reads the newest release's tag (e.g. "v0.4.0"), or "" when it can't within the timeout.
func (a *app) fetchLatest(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, updateTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.latestURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "maizehost-cli/"+version)
	client := a.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var body struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return ""
	}
	if _, ok := parseVersion(body.TagName); !ok {
		return ""
	}
	return body.TagName
}

// latestRelease is the newest release: asked now when [force] or the kept answer is over a day old, else the kept one.
func (a *app) latestRelease(ctx context.Context, force bool) string {
	state := a.readUpdateState()
	// Checked within the day (found or not): keep that answer, so an offline machine doesn't ask on every command.
	if !force && !state.CheckedAt.IsZero() && a.clock().Sub(state.CheckedAt) < updateEvery {
		return state.Latest
	}
	latest := a.fetchLatest(ctx)
	if latest == "" {
		// Don't ask again on every command while offline: try once more tomorrow.
		if !force {
			a.saveUpdateState(updateState{CheckedAt: a.clock(), Latest: state.Latest})
		}
		return state.Latest
	}
	a.saveUpdateState(updateState{CheckedAt: a.clock(), Latest: latest})
	return latest
}

// updateNotice is the message for [latest], or "" when this build is already that new.
func updateNotice(latest string) string { return updateNoticeFor(latest, runtime.GOOS) }

// updateNoticeFor is [updateNotice] for the system goos ("windows" gets the PowerShell command).
func updateNoticeFor(latest, goos string) string {
	if !newerThan(latest, version) {
		return ""
	}
	how := "Update: " + installCommand
	if goos == "windows" {
		how = "Update (in PowerShell): " + windowsInstallCommand
	}
	return fmt.Sprintf("A newer maizehost is available: %s (you have %s). %s", latest, "v"+strings.TrimPrefix(version, "v"), how)
}

// noticeAfterCommand prints the update notice after a command, at most once a day, to a terminal only.
func (a *app) noticeAfterCommand(ctx context.Context) {
	if !a.stderrTTY || !a.updateCheckAllowed() {
		return
	}
	if msg := updateNotice(a.latestRelease(ctx, false)); msg != "" {
		fmt.Fprintln(a.stderr, a.paint(a.colorErr, "33", msg))
	}
}

// parseVersion reads "v1.2.3" or "1.2.3".
func parseVersion(s string) ([3]int, bool) {
	var v [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(s), "v"), ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

// newerThan is true when [a] is a later version than [b]; false when either can't be read.
func newerThan(a, b string) bool {
	x, ok1 := parseVersion(a)
	y, ok2 := parseVersion(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}
