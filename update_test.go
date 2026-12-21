package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// releases is a stand-in for the releases endpoint: it answers [tag] and counts the asks.
type releases struct {
	srv  *httptest.Server
	asks atomic.Int32
	tag  atomic.Value
	down atomic.Bool
}

func newReleases(t *testing.T, tag string) *releases {
	t.Helper()
	r := &releases{}
	r.tag.Store(tag)
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		r.asks.Add(1)
		if r.down.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"` + r.tag.Load().(string) + `"}`))
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// withVersion runs the test as a build of [v].
func withVersion(t *testing.T, v string) {
	t.Helper()
	old := version
	version = v
	t.Cleanup(func() { version = old })
}

// updateHarness is a harness whose app checks [rel] for updates, at a clock the test moves, on a terminal.
func updateHarness(t *testing.T, rel *releases) (*harness, *time.Time) {
	h := newHarness(t)
	clock := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	h.app.latestURL = rel.srv.URL
	h.app.now = func() time.Time { return clock }
	h.app.stderrTTY = true
	h.handle("GET", "/v1/functions", 200, `{"functions":[]}`)
	return h, &clock
}

func TestVersionSaysWhenANewerReleaseIsOut(t *testing.T) {
	withVersion(t, "0.3.1")
	rel := newReleases(t, "v0.4.0")
	h, _ := updateHarness(t, rel)

	h.wantExit(h.run("version"), exitOK)

	out := h.stdout.String()
	if !strings.Contains(out, "maizehost 0.3.1") || !strings.Contains(out, "A newer maizehost is available: v0.4.0 (you have v0.3.1)") {
		t.Fatalf("version output = %q", out)
	}
	if !strings.Contains(out, "install.sh | sh") {
		t.Fatalf("no update command in %q", out)
	}
}

func TestVersionSaysUpToDate(t *testing.T) {
	withVersion(t, "0.4.0")
	rel := newReleases(t, "v0.4.0")
	h, _ := updateHarness(t, rel)

	h.wantExit(h.run("version"), exitOK)

	if !strings.Contains(h.stdout.String(), "You have the latest version.") {
		t.Fatalf("version output = %q", h.stdout.String())
	}
}

func TestOtherCommandsNoticeOnStderrAtMostOnceADay(t *testing.T) {
	withVersion(t, "0.3.1")
	rel := newReleases(t, "v0.4.0")
	h, clock := updateHarness(t, rel)

	h.wantExit(h.run("functions", "list"), exitOK)
	if !strings.Contains(h.stderr.String(), "A newer maizehost is available: v0.4.0") {
		t.Fatalf("stderr = %q", h.stderr.String())
	}
	if strings.Contains(h.stdout.String(), "newer maizehost") {
		t.Fatalf("the notice leaked into stdout: %q", h.stdout.String())
	}

	// Within a day: the kept answer, no new ask (the notice still shows from it).
	*clock = clock.Add(5 * time.Hour)
	h.wantExit(h.run("functions", "list"), exitOK)
	if rel.asks.Load() != 1 {
		t.Fatalf("asked %d times within a day, want 1", rel.asks.Load())
	}

	// A day later: asked again, and a newer tag is picked up.
	rel.tag.Store("v0.5.0")
	*clock = clock.Add(20 * time.Hour)
	h.wantExit(h.run("functions", "list"), exitOK)
	if rel.asks.Load() != 2 || !strings.Contains(h.stderr.String(), "v0.5.0") {
		t.Fatalf("asks = %d, stderr = %q", rel.asks.Load(), h.stderr.String())
	}
}

func TestNoNoticeWhenItWouldGetInTheWay(t *testing.T) {
	withVersion(t, "0.3.1")
	rel := newReleases(t, "v0.4.0")

	cases := map[string]func(h *harness){
		"json":         func(h *harness) {},
		"CI":           func(h *harness) { h.env["CI"] = "true" },
		"switched off": func(h *harness) { h.env["MAIZEHOST_NO_UPDATE_CHECK"] = "1" },
		"not a tty":    func(h *harness) { h.app.stderrTTY = false },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			h, _ := updateHarness(t, rel)
			setup(h)
			args := []string{"functions", "list"}
			if name == "json" {
				args = append(args, "--json")
			}
			h.wantExit(h.run(args...), exitOK)
			if strings.Contains(h.stderr.String()+h.stdout.String(), "newer maizehost") {
				t.Fatalf("%s: notice shown: stderr %q", name, h.stderr.String())
			}
		})
	}
}

func TestDevelopmentBuildNeverAsks(t *testing.T) {
	withVersion(t, "dev")
	rel := newReleases(t, "v0.4.0")
	h, _ := updateHarness(t, rel)
	h.wantExit(h.run("functions", "list"), exitOK)
	h.wantExit(h.run("version"), exitOK)
	if rel.asks.Load() != 0 {
		t.Fatalf("a dev build asked %d times", rel.asks.Load())
	}
}

func TestOfflineIsQuietAndDoesNotAskOnEveryCommand(t *testing.T) {
	withVersion(t, "0.3.1")
	rel := newReleases(t, "v0.4.0")
	rel.down.Store(true)
	h, clock := updateHarness(t, rel)

	h.wantExit(h.run("functions", "list"), exitOK)
	if h.stderr.String() != "" {
		t.Fatalf("offline stderr = %q", h.stderr.String())
	}
	*clock = clock.Add(time.Hour)
	h.wantExit(h.run("functions", "list"), exitOK)
	if rel.asks.Load() != 1 {
		t.Fatalf("asked %d times while offline, want 1 (once a day)", rel.asks.Load())
	}
}

func TestAFailedCommandKeepsItsExitCode(t *testing.T) {
	withVersion(t, "0.3.1")
	rel := newReleases(t, "v0.4.0")
	h, _ := updateHarness(t, rel)
	h.handle("GET", "/v1/functions", 401, `{"error":{"code":"unauthorized","message":"That access token isn't valid."}}`)

	h.wantExit(h.run("functions", "list"), exitFailed)
}

func TestNewerThan(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"v0.4.0", "0.3.1", true},
		{"v0.3.1", "0.3.1", false},
		{"v0.3.0", "0.3.1", false},
		{"v1.0.0", "0.99.99", true},
		{"v0.10.0", "0.9.0", true},
		{"latest", "0.3.1", false},
		{"v0.4.0", "dev", false},
		{"", "0.3.1", false},
	}
	for _, c := range cases {
		if got := newerThan(c.a, c.b); got != c.want {
			t.Errorf("newerThan(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestUpdateNoticeOnWindowsIsThePowerShellCommand(t *testing.T) {
	withVersion(t, "0.3.1")
	got := updateNoticeFor("v0.4.0", "windows")
	if !strings.Contains(got, "Update (in PowerShell): irm https://github.com/tekscopes/maizehost-cli/releases/latest/download/install.ps1 | iex") {
		t.Fatalf("windows notice = %q", got)
	}
	if got := updateNoticeFor("v0.4.0", "linux"); !strings.Contains(got, "install.sh | sh") {
		t.Fatalf("linux notice = %q", got)
	}
}
