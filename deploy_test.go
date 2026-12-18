package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const ordersYAML = `function: orders
runtime: nodejs20
handler: index.handler
size: small
timeout: 30
trigger:
  http: { public: true }
env:
  NODE_ENV: production
exclude: ["*.zip"]
`

const deployed = `{"deployId":"d-1","function":"orders","version":7,"status":"LIVE","url":"https://7k3x9p2mqa.fn.maizehost.com","unchanged":false}`

func zipNames(t *testing.T, b []byte) []string {
	t.Helper()
	r, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	var names []string
	for _, f := range r.File {
		names = append(names, f.Name)
	}
	return names
}

// multipartParts reads a multipart request's parts by name.
func multipartParts(t *testing.T, req recorded) map[string][]byte {
	t.Helper()
	mt, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		t.Fatalf("not multipart: %q", req.Header.Get("Content-Type"))
	}
	mr := multipart.NewReader(bytes.NewReader(req.Body), params["boundary"])
	parts := map[string][]byte{}
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		parts[p.FormName()] = b
		if p.FormName() == "code" && p.Header.Get("Content-Type") != "application/zip" {
			t.Fatalf("code part type %q", p.Header.Get("Content-Type"))
		}
	}
	return parts
}

func TestDeploySmallZipIsOneMultipartRequest(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", ordersYAML)
	h.write("index.js", "exports.handler = async () => ({})")
	h.write("old.zip", "PK")
	h.gitRepo = map[string]string{"rev-parse": "abc123", "status": "", "log": "Fix the totals"}
	h.handle("POST", "/v1/functions/orders/deploy", 201, deployed)

	h.wantExit(h.run("deploy"), exitOK)
	if got := h.stdout.String(); got != "✓ orders version 7 is live · https://7k3x9p2mqa.fn.maizehost.com\n" {
		t.Fatalf("stdout %q", got)
	}
	if !strings.Contains(h.stderr.String(), "Packing 1 file (") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	reqs := h.requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests", len(reqs))
	}
	req := reqs[0]
	if req.Header.Get("Authorization") != "Bearer "+testToken || req.Header.Get("X-Maizehost-Client") != "cli" {
		t.Fatalf("headers %v", req.Header)
	}
	parts := multipartParts(t, req)
	if names := zipNames(t, parts["code"]); strings.Join(names, ",") != "index.js" {
		t.Fatalf("zip has %v", names)
	}
	var settings map[string]any
	if err := json.Unmarshal(parts["settings"], &settings); err != nil {
		t.Fatalf("settings %q", parts["settings"])
	}
	want := map[string]any{
		"runtime": "Node.js 20", "handler": "index.handler", "size": "small-function", "timeoutSec": float64(30),
		"trigger": "http", "access": "public", "env": map[string]any{"NODE_ENV": "production"},
		"commit": "abc123", "message": "Fix the totals",
	}
	if len(settings) != len(want) {
		t.Fatalf("settings %v", settings)
	}
	for k, v := range want {
		if b1, _ := json.Marshal(settings[k]); string(b1) != mustJSON(v) {
			t.Fatalf("settings[%s] = %v, want %v", k, settings[k], v)
		}
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestDeployLargeZipUploadsThenDeploysJSON(t *testing.T) {
	h := newHarness(t)
	h.app.multipartMax = 10 // anything is "large"
	h.write("maizehost.yaml", ordersYAML+"region: lagos-1\n")
	h.write("index.js", strings.Repeat("x", 500))
	uploadURL := h.server.URL + "/upload/v1/code/c-1?token=SEALED-UPLOAD-SECRET"
	h.handle("POST", "/v1/functions/orders/uploads", 200, `{"uploadId":"c-1","uploadUrl":"`+uploadURL+`","maxBytes":104857600,"expiresAt":"2026-12-05T10:15:00Z"}`)
	h.handle("PUT", "/upload/v1/code/c-1", 200, `{"codeId":"c-1","size":1}`)
	h.handle("POST", "/v1/functions/orders/deploy", 200, deployed)

	h.wantExit(h.run("deploy", "--message", "Big one", "--commit", "c0ffee"), exitOK)
	reqs := h.requests()
	if len(reqs) != 3 {
		t.Fatalf("%d requests", len(reqs))
	}
	if reqs[0].Method != "POST" || reqs[0].Path != "/v1/functions/orders/uploads" || string(reqs[0].Body) != `{"region":"lagos-1"}` {
		t.Fatalf("uploads %+v %s", reqs[0], reqs[0].Body)
	}
	put := reqs[1]
	if put.Method != "PUT" || put.RawQuery != "token=SEALED-UPLOAD-SECRET" || put.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("put %+v", put)
	}
	if put.Header.Get("Authorization") != "" {
		t.Fatal("the access token was sent to the upload address")
	}
	if names := zipNames(t, put.Body); strings.Join(names, ",") != "index.js" {
		t.Fatalf("zip has %v", names)
	}
	dep := reqs[2]
	if dep.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("deploy type %q", dep.Header.Get("Content-Type"))
	}
	var body map[string]any
	json.Unmarshal(dep.Body, &body)
	if body["uploadId"] != "c-1" || body["commit"] != "c0ffee" || body["message"] != "Big one" || body["region"] != "lagos-1" || body["runtime"] != "Node.js 20" {
		t.Fatalf("deploy body %s", dep.Body)
	}
	if strings.Contains(h.stderr.String()+h.stdout.String(), "SEALED") {
		t.Fatal("the upload address was printed")
	}
}

func TestDeployRefusesZipOverUploadLimit(t *testing.T) {
	h := newHarness(t)
	h.app.multipartMax = 10
	h.write("maizehost.yaml", "function: orders\n")
	h.write("index.js", strings.Repeat("x", 500))
	h.handle("POST", "/v1/functions/orders/uploads", 200, `{"uploadId":"c-1","uploadUrl":"`+h.server.URL+`/up","maxBytes":20,"expiresAt":"x"}`)
	h.wantExit(h.run("deploy"), exitFailed)
	if !strings.Contains(h.stderr.String(), "a function's code can be at most 20 B") || len(h.requests()) != 1 {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

// The Action reads the five function keys: they stay exactly as they were, with apis after them.
func TestDeployJSONOutputKeepsTheFiveKeys(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", ordersYAML)
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders/deploy", 201, deployed)
	h.wantExit(h.run("deploy", "--json"), exitOK)
	want := `{"function":"orders","version":7,"url":"https://7k3x9p2mqa.fn.maizehost.com","deployId":"d-1","unchanged":false,"apis":[]}` + "\n"
	if h.stdout.String() != want {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	// A scheduled function has no address: url is null, still there.
	h.handle("POST", "/v1/functions/orders/deploy", 200, `{"deployId":null,"function":"orders","version":3,"status":"LIVE","url":null,"unchanged":true}`)
	h.wantExit(h.run("--json", "deploy"), exitOK)
	if h.stdout.String() != `{"function":"orders","version":3,"url":null,"deployId":null,"unchanged":true,"apis":[]}`+"\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestDeployUnchanged(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", ordersYAML)
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders/deploy", 200, `{"deployId":"d-0","function":"orders","version":7,"status":"LIVE","url":"https://7k3x9p2mqa.fn.maizehost.com","unchanged":true}`)
	h.wantExit(h.run("deploy"), exitOK)
	if h.stdout.String() != "✓ unchanged (version 7 is live)\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestDeployFailedNamesTheDeploy(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", ordersYAML)
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders/deploy", 400, `{"error":{"code":"invalid_request","message":"The handler index.handler wasn't found in the code.","deployId":"d-9"}}`)
	h.wantExit(h.run("deploy"), exitFailed)
	if h.stdout.String() != "" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	if !strings.Contains(h.stderr.String(), "✗ The handler index.handler wasn't found in the code.\n") || !strings.Contains(h.stderr.String(), "deploy d-9") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("deploy", "--json"), exitFailed)
	want := `{"error":{"code":"invalid_request","deployId":"d-9","message":"The handler index.handler wasn't found in the code."}}` + "\n"
	if h.stdout.String() != want {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestDeployErrorWithoutOurShape(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", "function: orders\n")
	h.write("index.js", "x")
	h.routes["POST /v1/functions/orders/deploy"] = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		io.WriteString(w, "<html>bad gateway</html>")
	}
	h.wantExit(h.run("deploy"), exitFailed)
	if !strings.Contains(h.stderr.String(), "✗ The API answered 502 Bad Gateway.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDeployConfigErrorsExit2WithoutCalling(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", "function: orders\ntimeout: soon\nsecrets: [a]\n")
	h.wantExit(h.run("deploy"), exitUsage)
	errs := h.stderr.String()
	if !strings.Contains(errs, "✗ maizehost.yaml line 2: timeout must be a number of seconds") ||
		!strings.Contains(errs, "✗ maizehost.yaml line 3: secrets lists names: capital letters") {
		t.Fatalf("stderr %q", errs)
	}
	if len(h.requests()) != 0 {
		t.Fatal("called the API")
	}
	os.Remove(filepath.Join(h.dir, "maizehost.yaml"))
	h.wantExit(h.run("deploy"), exitUsage)
	if !strings.Contains(h.stderr.String(), "maizehost.yaml: not found") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("deploy", "stray"), exitUsage)
	h.wantExit(h.run("deploy", "--nope"), exitUsage)
	if !strings.Contains(h.stderr.String(), "unknown flag -nope") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDeployWithoutTokenIsAConfigError(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "MAIZEHOST_TOKEN")
	h.write("maizehost.yaml", "function: orders\n")
	h.write("index.js", "x")
	h.wantExit(h.run("deploy"), exitUsage)
	if !strings.Contains(h.stderr.String(), "Not logged in") || len(h.requests()) != 0 {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDeployNoFiles(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", "function: orders\ninclude: [dist/**]\n")
	h.wantExit(h.run("deploy"), exitUsage)
	if !strings.Contains(h.stderr.String(), "No files to deploy") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDeployNoTriggerSendsNoTriggerAndEnvEmptyIsSent(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", "function: orders\nenv: {}\nruntime: Node.js 20\nsize: x-large-function\n")
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders/deploy", 200, deployed)
	h.wantExit(h.run("deploy"), exitOK)
	var s map[string]any
	json.Unmarshal(multipartParts(t, h.requests()[0])["settings"], &s)
	if _, ok := s["trigger"]; ok {
		t.Fatalf("trigger sent: %v", s)
	}
	if _, ok := s["access"]; ok {
		t.Fatalf("access sent: %v", s)
	}
	if env, ok := s["env"].(map[string]any); !ok || len(env) != 0 {
		t.Fatalf("env {} not sent: %v", s)
	}
	if s["runtime"] != "Node.js 20" || s["size"] != "x-large-function" {
		t.Fatalf("names and codes should pass through: %v", s)
	}
}

func TestDeployScheduleBody(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", "function: nightly\ntrigger:\n  schedule: { every: 5, unit: minutes }\nmemory: 256\n")
	h.write("main.py", "x")
	h.handle("POST", "/v1/functions/nightly/deploy", 200, `{"function":"nightly","version":2,"status":"LIVE","url":null}`)
	h.wantExit(h.run("deploy"), exitOK)
	var s map[string]any
	json.Unmarshal(multipartParts(t, h.requests()[0])["settings"], &s)
	if s["trigger"] != "schedule" || mustJSON(s["schedule"]) != `{"every":5,"unit":"minutes"}` || s["memoryMb"] != float64(256) {
		t.Fatalf("settings %v", s)
	}
	if h.stdout.String() != "✓ nightly version 2 is live\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestDeployGitDefaults(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", "function: orders\n")
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders/deploy", 200, deployed)
	settings := func() map[string]any {
		reqs := h.requests()
		var s map[string]any
		json.Unmarshal(multipartParts(t, reqs[len(reqs)-1])["settings"], &s)
		return s
	}

	// Uncommitted changes: the commit would claim code it doesn't match, so none is sent.
	h.gitRepo = map[string]string{"rev-parse": "abc123", "status": " M index.js", "log": "Subject"}
	h.wantExit(h.run("deploy"), exitOK)
	if s := settings(); s["commit"] != nil || s["message"] != "Subject" {
		t.Fatalf("dirty: %v", s)
	}
	if !strings.Contains(h.stderr.String(), "Uncommitted changes") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	// Flags win.
	h.wantExit(h.run("deploy", "--commit", "mine", "-m", "Mine"), exitOK)
	if s := settings(); s["commit"] != "mine" || s["message"] != "Mine" {
		t.Fatalf("flags: %v", s)
	}
	// Outside a repo: neither.
	h.gitRepo = nil
	h.wantExit(h.run("deploy"), exitOK)
	if s := settings(); s["commit"] != nil || s["message"] != nil {
		t.Fatalf("no repo: %v", s)
	}
	h.wantExit(h.run("deploy", "--commit", strings.Repeat("a", 65)), exitUsage)
}

func TestDeployOtherFileAndFolder(t *testing.T) {
	h := newHarness(t)
	h.write("svc/fn.yaml", "function: orders\n")
	h.write("svc/index.js", "x")
	h.write("other.js", "not packed")
	h.handle("POST", "/v1/functions/orders/deploy", 200, deployed)
	h.wantExit(h.run("deploy", "-f", "svc/fn.yaml"), exitOK)
	if names := zipNames(t, multipartParts(t, h.requests()[0])["code"]); strings.Join(names, ",") != "index.js" {
		t.Fatalf("zip has %v", names)
	}
}

func TestDryRunBuildsTheZipAndCallsNothing(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "MAIZEHOST_TOKEN") // not needed
	h.write("maizehost.yaml", ordersYAML)
	h.write("index.js", "x")
	h.write("lib/a.js", "y")
	h.wantExit(h.run("deploy", "--dry-run"), exitOK)
	if len(h.requests()) != 0 {
		t.Fatal("dry run called the API")
	}
	zipPath := filepath.Join(h.dir, ".maizehost", "build.zip")
	first, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(zipNames(t, first), ",") != "index.js,lib/a.js" {
		t.Fatalf("zip has %v", zipNames(t, first))
	}
	if !strings.Contains(h.stdout.String(), "Nothing was deployed") || !strings.Contains(h.stdout.String(), "  lib/a.js") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	// Again: the earlier build.zip isn't packed, and the zip is the same bytes.
	h.wantExit(h.run("deploy", "--dry-run", "--json"), exitOK)
	second, _ := os.ReadFile(zipPath)
	if !bytes.Equal(first, second) {
		t.Fatal("the same files gave a different zip")
	}
	var out map[string]any
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil || out["dryRun"] != true || out["function"] != "orders" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	if strings.Count(strings.TrimSpace(h.stdout.String()), "\n") != 0 {
		t.Fatalf("--json should print one line: %q", h.stdout.String())
	}
}
