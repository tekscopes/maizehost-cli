package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/tekscopes/maizehost-cli/internal/manifest"
)

// The backend's copy of the templates, when the CLI is built inside the backend's repo; the published CLI repo has
// only its own copy, and then the comparison is skipped.
const backendTemplates = "../src/main/resources/function-templates"

func TestTemplatesAreTheBackendsByteForByte(t *testing.T) {
	if _, err := os.Stat(backendTemplates); err != nil {
		t.Skip("not inside the backend's repo")
	}
	ours := map[string][]byte{}
	fs.WalkDir(templateFiles, templatesRoot, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := templateFiles.ReadFile(p)
			ours[strings.TrimPrefix(p, templatesRoot+"/")] = b
		}
		return nil
	})
	theirs := map[string][]byte{}
	filepath.WalkDir(backendTemplates, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, _ := os.ReadFile(p)
			rel, _ := filepath.Rel(backendTemplates, p)
			theirs[filepath.ToSlash(rel)] = b
		}
		return nil
	})
	if len(ours) == 0 || len(ours) != len(theirs) {
		t.Fatalf("%d files here, %d in the backend: run scripts/sync-function-templates.sh", len(ours), len(theirs))
	}
	for name, b := range theirs {
		if !bytes.Equal(ours[name], b) {
			t.Errorf("%s differs from the backend's: run scripts/sync-function-templates.sh", name)
		}
	}
}

func TestTemplatesAreCompleteAndTheirYAMLPasses(t *testing.T) {
	all, err := loadTemplates()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, tp := range all {
		ids = append(ids, tp.ID)
		if tp.Name == "" || tp.Description == "" || tp.Handler == "" || tp.RuntimeName == "" {
			t.Errorf("%s: missing a field: %+v", tp.ID, tp)
		}
		code := strings.SplitN(tp.Handler, ".", 2)[0] + map[string]string{"nodejs20": ".js", "python3.12": ".py"}[tp.Runtime]
		has := map[string]bool{}
		for _, f := range tp.Files {
			if _, err := templateFile(tp, f); err != nil {
				t.Errorf("%s: %s is listed but not there", tp.ID, f)
			}
			has[f] = true
		}
		if !has[code] || !has[manifest.DefaultFile] {
			t.Errorf("%s: wants %s and %s, has %v", tp.ID, code, manifest.DefaultFile, tp.Files)
		}
		yaml, _ := templateFile(tp, manifest.DefaultFile)
		m, err := manifest.Parse(manifest.DefaultFile, yaml)
		if err != nil {
			t.Errorf("%s: %v", tp.ID, err)
			continue
		}
		if m.Function != tp.ID || m.Runtime != tp.Runtime || m.Handler != tp.Handler || m.Trigger.Kind != tp.Trigger {
			t.Errorf("%s: maizehost.yaml says %s %s %s %s", tp.ID, m.Function, m.Runtime, m.Handler, m.Trigger.Kind)
		}
	}
	want := []string{"hello-node", "hello-python", "webhook-node", "webhook-python", "schedule-node", "schedule-python", "queue-worker-node", "queue-worker-python"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("templates %v", ids)
	}
}

// The code parses where node and python3 are installed (skipped where they aren't).
func TestTemplateCodeParses(t *testing.T) {
	all, _ := loadTemplates()
	dir := t.TempDir()
	for _, tp := range all {
		for _, f := range tp.Files {
			ext := path.Ext(f)
			if ext != ".js" && ext != ".py" {
				continue
			}
			b, _ := templateFile(tp, f)
			p := filepath.Join(dir, tp.ID+"-"+f)
			os.WriteFile(p, b, 0o644)
			cmd := []string{"node", "--check", p}
			if ext == ".py" {
				cmd = []string{"python3", "-c", "import ast,sys; ast.parse(open(sys.argv[1]).read())", p}
			}
			if _, err := exec.LookPath(cmd[0]); err != nil {
				continue
			}
			if out, err := exec.Command(cmd[0], cmd[1:]...).CombinedOutput(); err != nil {
				t.Errorf("%s/%s: %v\n%s", tp.ID, f, err, out)
			}
		}
	}
}

func TestTemplatesCommand(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("templates"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"ID", "hello-node", "Node.js 20", "queue-worker-python", "Python 3.12", "schedule", "maizehost init --template"} {
		if !strings.Contains(out, want) {
			t.Fatalf("templates lacks %q:\n%s", want, out)
		}
	}
	h.wantExit(h.run("templates", "--json"), exitOK)
	var list struct {
		Templates []functionTemplate `json:"templates"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &list); err != nil || len(list.Templates) != 8 || list.Templates[0].ID != "hello-node" {
		t.Fatalf("json %q", h.stdout.String())
	}
	h.wantExit(h.run("templates", "extra"), exitUsage)
	if len(h.requests()) != 0 {
		t.Fatal("templates called the API")
	}
}

func TestInitFromATemplate(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("init", "--template", "webhook-node", "--name", "hooks"), exitOK)
	var wrote []string
	entries, _ := os.ReadDir(h.dir)
	for _, e := range entries {
		wrote = append(wrote, e.Name())
	}
	sort.Strings(wrote)
	if strings.Join(wrote, ",") != "index.js,maizehost.yaml" {
		t.Fatalf("wrote %v", wrote)
	}
	tp, _ := findTemplate("webhook-node")
	code, _ := os.ReadFile(filepath.Join(h.dir, "index.js"))
	want, _ := templateFile(tp, "index.js")
	if !bytes.Equal(code, want) {
		t.Fatal("index.js isn't the template's")
	}
	yaml, _ := os.ReadFile(filepath.Join(h.dir, manifest.DefaultFile))
	m, err := manifest.Parse(manifest.DefaultFile, yaml)
	if err != nil || m.Function != "hooks" || m.Trigger.Access != "public" {
		t.Fatalf("maizehost.yaml: %v %+v\n%s", err, m, yaml)
	}
	if !strings.Contains(h.stdout.String(), "Webhook receiver (Node.js)") || !strings.Contains(h.stdout.String(), "Next: maizehost deploy") {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	// Files already there are kept unless --force; nothing is written when one is there.
	os.WriteFile(filepath.Join(h.dir, "index.js"), []byte("mine"), 0o644)
	h.wantExit(h.run("init", "--template", "webhook-node"), exitFailed)
	if !strings.Contains(h.stderr.String(), "index.js, maizehost.yaml are already there. Use --force to overwrite them.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	if b, _ := os.ReadFile(filepath.Join(h.dir, "index.js")); string(b) != "mine" {
		t.Fatal("index.js was overwritten without --force")
	}
	h.wantExit(h.run("init", "--template", "webhook-node", "--force", "--json"), exitOK)
	var answer map[string]any
	json.Unmarshal(h.stdout.Bytes(), &answer)
	if answer["template"] != "webhook-node" || answer["function"] != filepath.Base(h.dir) && answer["function"] != defaultName(filepath.Base(h.dir)) {
		t.Fatalf("json %v", answer)
	}
	if b, _ := os.ReadFile(filepath.Join(h.dir, "index.js")); !bytes.Equal(b, want) {
		t.Fatal("--force didn't write the template's index.js")
	}

	h2 := newHarness(t)
	h2.write("main.py", "mine")
	h2.wantExit(h2.run("init", "--template", "schedule-python"), exitFailed)
	if !strings.Contains(h2.stderr.String(), "main.py is already there. Use --force to overwrite it.") {
		t.Fatalf("stderr %q", h2.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(h2.dir, manifest.DefaultFile)); err == nil {
		t.Fatal("maizehost.yaml was written though main.py was there")
	}
}

func TestInitTemplateRefusals(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("init", "--template", "nope"), exitUsage)
	if !strings.Contains(h.stderr.String(), `there's no template "nope". Pick one of: hello-node, hello-python`) {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("init", "--template", "hello-node", "--runtime", "python3.12"), exitUsage)
	h.wantExit(h.run("init", "--template", ""), exitUsage)
	h.wantExit(h.run("init", "--template", "hello-node", "--name", "bad name"), exitUsage)
	entries, _ := os.ReadDir(h.dir)
	if len(entries) != 0 {
		t.Fatalf("wrote %v", entries)
	}

	// A queue worker is written like any template, its maizehost.yaml with a queue trigger (6 Dec 2026).
	q := newHarness(t)
	q.wantExit(q.run("init", "--template", "queue-worker-node", "--name", "orders"), exitOK)
	if _, err := os.Stat(filepath.Join(q.dir, "index.js")); err != nil {
		t.Fatal("index.js not written")
	}
	if b, _ := os.ReadFile(filepath.Join(q.dir, "maizehost.yaml")); !strings.Contains(string(b), "queue") {
		t.Fatalf("maizehost.yaml has no queue trigger:\n%s", b)
	}
}

func TestDeploySendsTheNetwork(t *testing.T) {
	for _, c := range []struct{ yaml, want string }{
		{"network: { name: main }\n", `{"name":"main"}`},
		{"network: { name: main, subnets: public }\n", `{"name":"main","subnets":"public"}`},
		{"network:\n  name: main\n  subnets: [s-1, s-2]\n", `{"name":"main","subnets":["s-1","s-2"]}`},
		{"network: null\n", `null`},
		{"", ``},
	} {
		h := newHarness(t)
		h.write("maizehost.yaml", ordersYAML+c.yaml)
		h.write("index.js", "exports.handler = async () => ({})")
		h.handle("POST", "/v1/functions/orders/deploy", 200, deployed)
		h.wantExit(h.run("deploy"), exitOK)
		parts := multipartParts(t, h.requests()[0])
		var settings map[string]json.RawMessage
		if err := json.Unmarshal(parts["settings"], &settings); err != nil {
			t.Fatal(err)
		}
		got, has := settings["network"]
		if c.want == "" {
			if has {
				t.Fatalf("network sent without network: in the file: %s", got)
			}
			continue
		}
		if string(got) != c.want {
			t.Fatalf("%q: network %s, want %s", c.yaml, got, c.want)
		}
	}
}

func TestFunctionsShowTheNetwork(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions/api", 200, `{"name":"api","id":"1","status":"ACTIVE","network":{"networkId":"n-1","name":"main","subnets":["a","b"],"subnetType":"private","internet":"none","warning":"This function can reach your servers but not the internet. Add an internet gateway to the network to change that."}}`)
	h.wantExit(h.run("functions", "show", "api"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"Network", "main (private subnets; no internet)", "Add an internet gateway"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show lacks %q:\n%s", want, out)
		}
	}
	h.handle("GET", "/v1/functions/api", 200, `{"name":"api","id":"1","network":{"name":"main","subnets":["a"],"subnetType":"ids","internet":"via gateway","warning":null}}`)
	h.wantExit(h.run("functions", "show", "api"), exitOK)
	if !strings.Contains(h.stdout.String(), "main (1 subnet; internet via gateway)") {
		t.Fatalf("show:\n%s", h.stdout.String())
	}
	h.handle("GET", "/v1/functions/api", 200, `{"name":"api","id":"1","network":null}`)
	h.wantExit(h.run("functions", "show", "api"), exitOK)
	if strings.Contains(h.stdout.String(), "Network") {
		t.Fatalf("show:\n%s", h.stdout.String())
	}
}
