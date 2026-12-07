package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// The value no output, error or --json answer may ever hold.
const secretValue = "fake_secret_51HxQz9ExampleValue"

// noSecret fails the test when the secret's value shows up in anything the CLI printed.
func (h *harness) noSecret() {
	h.t.Helper()
	for name, out := range map[string]string{"stdout": h.stdout.String(), "stderr": h.stderr.String()} {
		if strings.Contains(out, secretValue) {
			h.t.Fatalf("the secret's value was printed on %s:\n%s", name, out)
		}
	}
}

const secretSet = `{"deployId":"d-8","version":8}`

func TestSecretsSetReadsAPipeAndNeverPrintsTheValue(t *testing.T) {
	h := newHarness(t)
	h.handle("PUT", "/v1/functions/orders/secrets/STRIPE_KEY", 200, secretSet)
	h.app.stdin = strings.NewReader(secretValue + "\n")

	h.wantExit(h.run("secrets", "set", "orders", "STRIPE_KEY"), exitOK)
	h.noSecret()
	if got := h.stdout.String(); got != "✓ STRIPE_KEY set on orders · version 8 is live\n" {
		t.Fatalf("stdout %q", got)
	}
	req := h.requests()[0]
	var body map[string]string
	if err := json.Unmarshal(req.Body, &body); err != nil || body["value"] != secretValue || len(body) != 1 {
		t.Fatalf("body %q", req.Body)
	}
	if req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("content type %q", req.Header.Get("Content-Type"))
	}

	h.app.stdin = strings.NewReader(secretValue)
	h.wantExit(h.run("secrets", "set", "orders", "STRIPE_KEY", "--json"), exitOK)
	h.noSecret()
	var out map[string]any
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil || out["secret"] != "STRIPE_KEY" || out["version"] != float64(8) || out["deployId"] != "d-8" {
		t.Fatalf("json %q", h.stdout.String())
	}
}

func TestSecretsSetFromAFileDropsOneLineBreak(t *testing.T) {
	h := newHarness(t)
	h.handle("PUT", "/v1/functions/orders/secrets/PEM", 200, secretSet)
	h.write("key.pem", "line one\nline two\r\n")

	h.wantExit(h.run("secrets", "set", "orders", "PEM", "--value-file", filepath.Join(h.dir, "key.pem")), exitOK)
	var body map[string]string
	json.Unmarshal(h.requests()[0].Body, &body)
	if body["value"] != "line one\nline two" {
		t.Fatalf("value %q", body["value"])
	}
	h.wantExit(h.run("secrets", "set", "orders", "PEM", "--value-file", filepath.Join(h.dir, "missing.pem")), exitUsage)
	if !strings.Contains(h.stderr.String(), "Couldn't read") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestSecretsSetRefusalsCallNothing(t *testing.T) {
	h := newHarness(t)
	// The value as an argument would stay in the shell history.
	h.wantExit(h.run("secrets", "set", "orders", "STRIPE_KEY", secretValue), exitUsage)
	h.noSecret()
	if !strings.Contains(h.stderr.String(), "Don't put the value on the command line") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.app.stdin = strings.NewReader("\n")
	h.wantExit(h.run("secrets", "set", "orders", "STRIPE_KEY"), exitUsage)
	if !strings.Contains(h.stderr.String(), "no value for STRIPE_KEY") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.app.stdin = strings.NewReader(strings.Repeat("x", 4097))
	h.wantExit(h.run("secrets", "set", "orders", "STRIPE_KEY"), exitUsage)
	if !strings.Contains(h.stderr.String(), "at most 4 KB") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.app.stdin = strings.NewReader(secretValue)
	// The value given where the name goes is refused without being shown.
	h.wantExit(h.run("secrets", "set", "orders", secretValue), exitUsage)
	h.noSecret()
	for _, bad := range []string{"stripe_key", "1KEY", "A-B", strings.Repeat("A", 65)} {
		h.wantExit(h.run("secrets", "set", "orders", bad), exitUsage)
		if !strings.Contains(h.stderr.String(), "isn't a secret's name") {
			t.Fatalf("%s: stderr %q", bad, h.stderr.String())
		}
	}
	h.wantExit(h.run("secrets", "set", "orders"), exitUsage)
	h.wantExit(h.run("secrets"), exitUsage)
	h.wantExit(h.run("secrets", "frob", "orders"), exitUsage)
	if n := len(h.requests()); n != 0 {
		t.Fatalf("%d requests", n)
	}
	// Exactly 4 KB is fine.
	h.handle("PUT", "/v1/functions/orders/secrets/STRIPE_KEY", 200, secretSet)
	h.app.stdin = strings.NewReader(strings.Repeat("x", 4096) + "\n")
	h.wantExit(h.run("secrets", "set", "orders", "STRIPE_KEY"), exitOK)
}

func TestSecretsSetRefusedByTheAPI(t *testing.T) {
	h := newHarness(t)
	h.handle("PUT", "/v1/functions/orders/secrets/STRIPE_KEY", 400,
		`{"error":{"code":"invalid_request","message":"A function can have at most 50 settings, secrets included.","deployId":"d-9"}}`)
	h.app.stdin = strings.NewReader(secretValue)
	h.wantExit(h.run("secrets", "set", "orders", "STRIPE_KEY"), exitFailed)
	h.noSecret()
	if !strings.Contains(h.stderr.String(), "✗ A function can have at most 50 settings") || !strings.Contains(h.stderr.String(), "d-9") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.app.stdin = strings.NewReader(secretValue)
	h.wantExit(h.run("secrets", "set", "orders", "STRIPE_KEY", "--json"), exitFailed)
	h.noSecret()
	if !strings.HasPrefix(h.stdout.String(), `{"error":{`) {
		t.Fatalf("json %q", h.stdout.String())
	}
}

func TestSecretsListAndDelete(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions/orders/secrets", 200,
		`{"secrets":[{"name":"DB_URL","updatedAt":"2026-12-06T08:30:00Z","updatedBy":{"userId":"u","name":"Ada"}},{"name":"STRIPE_KEY","updatedAt":null,"updatedBy":null}]}`)
	h.wantExit(h.run("secrets", "list", "orders"), exitOK)
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "NAME") || !strings.Contains(lines[1], "Ada") || !strings.HasPrefix(lines[2], "STRIPE_KEY") {
		t.Fatalf("table:\n%s", h.stdout.String())
	}
	h.wantExit(h.run("secrets", "list", "orders", "--json"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), `{"secrets":[{"name":"DB_URL"`) {
		t.Fatalf("json %q", h.stdout.String())
	}
	h.handle("GET", "/v1/functions/empty/secrets", 200, `{"secrets":[]}`)
	h.wantExit(h.run("secrets", "list", "empty"), exitOK)
	if !strings.Contains(h.stdout.String(), "empty has no secrets") {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	h.wantExit(h.run("secrets", "delete", "orders", "STRIPE_KEY"), exitUsage)
	if !strings.Contains(h.stderr.String(), "--yes") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.handle("DELETE", "/v1/functions/orders/secrets/STRIPE_KEY", 200, `{"deployId":"d-10","version":9}`)
	h.wantExit(h.run("secrets", "delete", "orders", "STRIPE_KEY", "--yes"), exitOK)
	if got := h.stdout.String(); got != "✓ STRIPE_KEY removed from orders · version 9 is live\n" {
		t.Fatalf("stdout %q", got)
	}
}

const securedYAML = ordersYAML + "secrets: [STRIPE_KEY, DB_URL]\narchitecture: arm\n"

func TestDeployChecksSecretsBeforeChangingAnything(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", securedYAML)
	h.write("index.js", "exports.handler = async () => ({})")
	h.handle("GET", "/v1/functions/orders/secrets", 200, `{"secrets":[{"name":"STRIPE_KEY"}]}`)
	h.handle("POST", "/v1/functions/orders/deploy", 200, deployed)

	h.wantExit(h.run("deploy"), exitFailed)
	if !strings.Contains(h.stderr.String(), "✗ DB_URL isn't set. Run: maizehost secrets set orders DB_URL") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	for _, r := range h.requests() {
		if r.Method != "GET" {
			t.Fatalf("changed something: %s %s", r.Method, r.Path)
		}
	}
	h.wantExit(h.run("deploy", "--json"), exitFailed)
	if !strings.Contains(h.stdout.String(), `"code":"secret_missing"`) {
		t.Fatalf("json %q", h.stdout.String())
	}

	// All set: it deploys, with the architecture.
	h.handle("GET", "/v1/functions/orders/secrets", 200, `{"secrets":[{"name":"DB_URL"},{"name":"STRIPE_KEY"},{"name":"EXTRA"}]}`)
	h.wantExit(h.run("deploy"), exitOK)
	reqs := h.requests()
	last := reqs[len(reqs)-1]
	if last.Path != "/v1/functions/orders/deploy" {
		t.Fatalf("last request %s", last.Path)
	}
	var settings map[string]any
	json.Unmarshal(multipartParts(t, last)["settings"], &settings)
	if settings["architecture"] != "arm" {
		t.Fatalf("settings %v", settings)
	}
	if _, has := settings["secrets"]; has {
		t.Fatalf("the secrets list went into the deploy: %v", settings)
	}
}

func TestDeployOfANewFunctionListsTheSecretsToSet(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", securedYAML)
	h.write("index.js", "exports.handler = async () => ({})")
	h.handle("POST", "/v1/functions/orders/deploy", 201, deployed)

	h.wantExit(h.run("deploy"), exitOK)
	if !strings.Contains(h.stderr.String(), "orders needs the secret STRIPE_KEY. Run: maizehost secrets set orders STRIPE_KEY") ||
		!strings.Contains(h.stderr.String(), "maizehost secrets set orders DB_URL") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("deploy", "--json"), exitOK)
	var out map[string]any
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
		t.Fatalf("json %q", h.stdout.String())
	}
	if got, _ := json.Marshal(out["secretsToSet"]); string(got) != `["STRIPE_KEY","DB_URL"]` {
		t.Fatalf("secretsToSet %s", got)
	}

	// A function that's there but whose secrets can't be listed: the refusal stands, nothing is deployed.
	h.handle("GET", "/v1/functions/orders", 200, `{"name":"orders"}`)
	before := len(h.requests())
	h.wantExit(h.run("deploy"), exitFailed)
	for _, r := range h.requests()[before:] {
		if r.Method != "GET" {
			t.Fatalf("changed something: %s %s", r.Method, r.Path)
		}
	}
}

func TestFunctionsShowArchitectureAndSecretNames(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions/alpha", 200, `{"name":"alpha","id":"1","architecture":"arm","envKeys":["MODE"],"secrets":["DB_URL","STRIPE_KEY"]}`)
	h.wantExit(h.run("functions", "show", "alpha"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"Architecture", "arm", "Secrets", "DB_URL, STRIPE_KEY", "Settings", "MODE"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show lacks %q:\n%s", want, out)
		}
	}
	h.handle("GET", "/v1/functions/alpha/versions", 200, `{"versions":[{"number":2,"live":true,"architecture":"arm"},{"number":1,"live":false,"architecture":"x86"}]}`)
	h.wantExit(h.run("versions", "alpha"), exitOK)
	if !strings.Contains(h.stdout.String(), "ARCH") || !strings.Contains(h.stdout.String(), "arm") || !strings.Contains(h.stdout.String(), "x86") {
		t.Fatalf("versions:\n%s", h.stdout.String())
	}
}

func TestSecretsHelp(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("--help"), exitOK)
	if !strings.Contains(h.stdout.String(), "secrets") {
		t.Fatalf("help %q", h.stdout.String())
	}
	h.wantExit(h.run("secrets", "--help"), exitOK)
	if !strings.Contains(h.stdout.String(), "--value-file") {
		t.Fatalf("help %q", h.stdout.String())
	}
}
