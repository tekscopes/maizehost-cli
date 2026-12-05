package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "mzh_TESTabcdefghijklmnopqrstuvwxyz0123456789"

// recorded is one request the fake API got.
type recorded struct {
	Method, Path, RawQuery string
	Header                 http.Header
	Body                   []byte
}

// harness is the CLI wired to a fake /v1 API (an httptest server), temp folders and buffers.
type harness struct {
	t       *testing.T
	server  *httptest.Server
	app     *app
	stdout  *bytes.Buffer
	stderr  *bytes.Buffer
	env     map[string]string
	dir     string // working folder
	config  string // user config folder
	mu      sync.Mutex
	reqs    []recorded
	routes  map[string]http.HandlerFunc // "METHOD /path"
	gitRepo map[string]string           // fake git answers by first arg; nil = not a repo
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		t:      t,
		stdout: &bytes.Buffer{},
		stderr: &bytes.Buffer{},
		env:    map[string]string{"MAIZEHOST_TOKEN": testToken},
		dir:    t.TempDir(),
		config: t.TempDir(),
		routes: map[string]http.HandlerFunc{},
	}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.reqs = append(h.reqs, recorded{Method: r.Method, Path: r.URL.Path, RawQuery: r.URL.RawQuery, Header: r.Header.Clone(), Body: body})
		route := h.routes[r.Method+" "+r.URL.Path]
		h.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		if route == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"error":{"code":"not_found","message":"No such route in the fake."}}`)
			return
		}
		route(w, r)
	}))
	t.Cleanup(h.server.Close)
	h.env["MAIZEHOST_API"] = h.server.URL + "/v1"
	h.app = &app{
		stdout:     h.stdout,
		stderr:     h.stderr,
		stdin:      strings.NewReader(""),
		getenv:     func(k string) string { return h.env[k] },
		configDir:  func() (string, error) { return h.config, nil },
		workDir:    func() (string, error) { return h.dir, nil },
		httpClient: &http.Client{Timeout: 10 * time.Second},
		sleep: func(ctx context.Context, d time.Duration) error {
			return ctx.Err()
		},
		git: func(_ context.Context, _ string, args ...string) (string, error) {
			if h.gitRepo == nil {
				return "", errors.New("not a git repository")
			}
			return h.gitRepo[args[0]], nil
		},
		multipartMax: multipartMax,
		pollEvery:    time.Millisecond,
	}
	return h
}

// handle answers METHOD path with status and a JSON body.
func (h *harness) handle(method, path string, status int, body string) {
	h.routes[method+" "+path] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}
}

func (h *harness) run(args ...string) int {
	h.t.Helper()
	return h.runCtx(context.Background(), args...)
}

func (h *harness) runCtx(ctx context.Context, args ...string) int {
	h.t.Helper()
	h.stdout.Reset()
	h.stderr.Reset()
	h.app.g = globals{}
	return h.app.run(ctx, args)
}

func (h *harness) requests() []recorded {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]recorded(nil), h.reqs...)
}

func (h *harness) write(rel, content string) {
	h.t.Helper()
	p := filepath.Join(h.dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		h.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

// noToken fails the test when the token shows up in anything the CLI printed.
func (h *harness) noToken() {
	h.t.Helper()
	for name, out := range map[string]string{"stdout": h.stdout.String(), "stderr": h.stderr.String()} {
		if strings.Contains(out, testToken) || strings.Contains(out, testToken[4:]) {
			h.t.Fatalf("the token was printed on %s:\n%s", name, out)
		}
	}
}

func (h *harness) wantExit(got, want int) {
	h.t.Helper()
	if got != want {
		h.t.Fatalf("exit %d, want %d\nstdout: %s\nstderr: %s", got, want, h.stdout.String(), h.stderr.String())
	}
	h.noToken()
}
