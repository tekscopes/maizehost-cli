package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

func TestInitWritesYAMLAndHello(t *testing.T) {
	h := newHarness(t)
	h.dir = filepath.Join(t.TempDir(), "My Orders!")
	os.MkdirAll(filepath.Join(h.dir, ".git"), 0o755) // a fresh repo still counts as empty
	delete(h.env, "MAIZEHOST_TOKEN")                 // not logged in: the hint starts with login
	h.wantExit(h.run("init"), exitOK)
	if h.stdout.String() != "✓ Wrote maizehost.yaml\n✓ Wrote index.js\nNext: maizehost login --token mzh_…, then maizehost deploy\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	// Already logged in (here: a token in the environment): the hint skips the login step.
	h2 := newHarness(t)
	h2.dir = t.TempDir()
	h2.wantExit(h2.run("init"), exitOK)
	if !strings.HasSuffix(h2.stdout.String(), "\nNext: maizehost deploy\n") {
		t.Fatalf("logged-in hint %q", h2.stdout.String())
	}
	m, err := manifest.Load(filepath.Join(h.dir, "maizehost.yaml"))
	if err != nil {
		t.Fatalf("init wrote a yaml deploy refuses: %v", err)
	}
	if m.Function != "My-Orders" || m.Runtime != "nodejs20" || m.Handler != "index.handler" || m.Trigger.Access != "public" {
		t.Fatalf("got %+v", m)
	}
	if b, _ := os.ReadFile(filepath.Join(h.dir, "index.js")); !strings.Contains(string(b), "exports.handler") {
		t.Fatalf("index.js %q", b)
	}
	// No overwrite without --force.
	h.wantExit(h.run("init"), exitFailed)
	if !strings.Contains(h.stderr.String(), "already exists. Use --force") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	// Not empty any more: --force rewrites the yaml only.
	h.wantExit(h.run("init", "--force", "--runtime", "python3.12", "--name", "nightly", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"function":"nightly","wrote":["maizehost.yaml"]}` {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	if _, err := os.Stat(filepath.Join(h.dir, "main.py")); !os.IsNotExist(err) {
		t.Fatal("a hello handler was written into a folder with files")
	}
	h.wantExit(h.run("init", "--force", "--name", "bad name"), exitUsage)
}

func TestInitPython(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("init", "--runtime", "python3.12", "--name", "py"), exitOK)
	m, err := manifest.Load(filepath.Join(h.dir, "maizehost.yaml"))
	if err != nil || m.Handler != "main.handler" || m.Runtime != "python3.12" {
		t.Fatalf("got %+v %v", m, err)
	}
	if b, _ := os.ReadFile(filepath.Join(h.dir, "main.py")); !strings.Contains(string(b), "def handler(event, context)") {
		t.Fatalf("main.py %q", b)
	}
	h2 := newHarness(t)
	h2.wantExit(h2.run("init", "--runtime", "Node.js 20"), exitOK)
	if m, err := manifest.Load(filepath.Join(h2.dir, "maizehost.yaml")); err != nil || m.Runtime != "Node.js 20" {
		t.Fatalf("got %+v %v", m, err)
	}
}

func TestRuntimeAndSizeForAPI(t *testing.T) {
	for in, want := range map[string]string{"nodejs20": "Node.js 20", "NodeJS18": "Node.js 18", "python3.12": "Python 3.12", "dotnet8": ".NET 8",
		"custom": "Custom runtime", "Node.js 20": "Node.js 20", "node-js-20": "node-js-20"} {
		if got := runtimeForAPI(in); got != want {
			t.Errorf("runtimeForAPI(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{"tiny": "tiny-function", "small": "small-function", "x-large": "x-large-function", "medium-function": "medium-function"} {
		if got := sizeForAPI(in); got != want {
			t.Errorf("sizeForAPI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHelpVersionAndUsage(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("--help"), exitOK)
	if !strings.Contains(h.stdout.String(), "deploy") || !strings.Contains(h.stdout.String(), "Exit codes") {
		t.Fatalf("help %q", h.stdout.String())
	}
	h.wantExit(h.run("deploy", "--help"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "Usage: maizehost deploy") {
		t.Fatalf("deploy help %q", h.stdout.String())
	}
	h.wantExit(h.run("help", "logs"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "Usage: maizehost logs") {
		t.Fatalf("help logs %q", h.stdout.String())
	}
	h.wantExit(h.run(), exitUsage)
	h.wantExit(h.run("frobnicate"), exitUsage)
	if !strings.Contains(h.stderr.String(), `unknown command "frobnicate"`) {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("version"), exitOK)
	if h.stdout.String() != "maizehost dev\n" {
		t.Fatalf("version %q", h.stdout.String())
	}
	h.wantExit(h.run("--version", "--json"), exitOK)
	if h.stdout.String() != `{"version":"dev"}`+"\n" {
		t.Fatalf("version %q", h.stdout.String())
	}
	h.wantExit(h.run("--json", "frobnicate"), exitUsage)
	if !strings.HasPrefix(h.stdout.String(), `{"error":{"code":"usage"`) {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("logs"), exitUsage)
	h.wantExit(h.run("logs", "a", "b"), exitUsage)
}

func TestFlagsAnywhere(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions/orders/versions", 200, `{"versions":[]}`)
	h.wantExit(h.run("--json", "versions", "orders"), exitOK)
	h.wantExit(h.run("versions", "--json", "orders"), exitOK)
	h.wantExit(h.run("versions", "orders", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"versions":[]}` {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("versions", "--", "orders"), exitOK)
}

func TestFlagMessages(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("logs", "orders", "--since"), exitUsage)
	if !strings.Contains(h.stderr.String(), "-since needs a value") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("logs", "orders", "--limit", "many"), exitUsage)
	if !strings.Contains(h.stderr.String(), "-limit has an invalid value") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

// The CLI may move to a public repo: nothing under cli/ may name the cloud provider behind us.
func TestNoProviderWordsInCLI(t *testing.T) {
	words := regexp.MustCompile(`(?i)` + strings.Join([]string{"lam" + "bda", "ama" + "zon", "cloud" + "watch", `\ba` + "ws"}, "|"))
	root, _ := filepath.Abs(".")
	checked := 0
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == "dist" || d.Name() == ".maizehost" {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		checked++
		for i, line := range strings.Split(string(b), "\n") {
			if words.MatchString(line) {
				rel, _ := filepath.Rel(root, p)
				t.Errorf("%s line %d names the provider: %s", rel, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if checked < 10 {
		t.Fatalf("only %d files checked", checked)
	}
}
