package manifest

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parse(t *testing.T, text string) (*Manifest, Problems) {
	t.Helper()
	m, err := Parse("maizehost.yaml", []byte(text))
	if err == nil {
		return m, nil
	}
	var ps Problems
	if !errors.As(err, &ps) {
		t.Fatalf("error isn't Problems: %T %v", err, err)
	}
	return nil, ps
}

func wantProblem(t *testing.T, text, want string) {
	t.Helper()
	_, ps := parse(t, text)
	if ps == nil {
		t.Fatalf("no problem for:\n%s", text)
	}
	if !strings.Contains(ps.Error(), want) {
		t.Fatalf("problems %q don't contain %q", ps.Error(), want)
	}
}

func TestFullFile(t *testing.T) {
	m, ps := parse(t, `
function: orders-webhook
runtime: nodejs20
handler: index.handler
size: small
timeout: 30
region: lagos-1
trigger:
  http: { public: true }
env:
  NODE_ENV: production
  PORT: 8080
  DEBUG: false
include: [dist/**, package.json, node_modules/**]
exclude: [.git/**, .env*, "*.zip"]
`)
	if ps != nil {
		t.Fatal(ps)
	}
	if m.Function != "orders-webhook" || m.Runtime != "nodejs20" || m.Handler != "index.handler" || m.Size != "small" || *m.Timeout != 30 || m.Region != "lagos-1" {
		t.Fatalf("got %+v", m)
	}
	if m.Trigger.Kind != "http" || m.Trigger.Access != "public" {
		t.Fatalf("trigger %+v", m.Trigger)
	}
	if m.Env["PORT"] != "8080" || m.Env["DEBUG"] != "false" || m.Env["NODE_ENV"] != "production" {
		t.Fatalf("env %v", m.Env)
	}
	if strings.Join(m.Include, ",") != "dist/**,package.json,node_modules/**" || len(m.Exclude) != 3 {
		t.Fatalf("include %v exclude %v", m.Include, m.Exclude)
	}
}

func TestMinimal(t *testing.T) {
	m, ps := parse(t, "function: a_b-1\n")
	if ps != nil {
		t.Fatal(ps)
	}
	if m.Env != nil || m.Trigger.Kind != "" || m.Memory != nil {
		t.Fatalf("defaults should be empty: %+v", m)
	}
}

func TestLineNumbers(t *testing.T) {
	text := "function: x\nruntime: nodejs20\nhandler: index.handler\ntimeout: thirty\n"
	_, ps := parse(t, text)
	if len(ps) != 1 || ps[0].Line != 4 || ps.Error() != "maizehost.yaml line 4: timeout must be a number of seconds, e.g. 30" {
		t.Fatalf("got %q", ps.Error())
	}
	wantProblem(t, "function: x\ntimeout: \"30\"\n", "line 2: timeout must be a number of seconds")
	wantProblem(t, "function: x\ntimeout: -5\n", "line 2: timeout")
	wantProblem(t, "function: x\nmemory: 256MB\n", "line 2: memory must be a number of MB")
}

func TestSeveralProblemsInLineOrder(t *testing.T) {
	_, ps := parse(t, "function: x\nhandler: [a]\ntimeout: no\nfoo: 1\n")
	if len(ps) != 3 || ps[0].Line != 2 || ps[1].Line != 3 || ps[2].Line != 4 {
		t.Fatalf("got %v", ps)
	}
}

func TestUnknownKeys(t *testing.T) {
	wantProblem(t, "function: x\ntimout: 30\n", `line 2: unknown key timout (did you mean timeout?)`)
	wantProblem(t, "function: x\nfrobnicate: 1\n", "line 2: unknown key frobnicate (known keys: function, runtime")
	wantProblem(t, "function: x\ntrigger:\n  http: { public: true, apikey: true }\n", "unknown key trigger.http.apikey (did you mean trigger.http.apiKey?)")
	wantProblem(t, "function: x\ntrigger:\n  schedule: { every: 5, units: minutes }\n", "unknown key trigger.schedule.units (did you mean trigger.schedule.unit?)")
	wantProblem(t, "function: x\ntrigger:\n  htp: {}\n", "line 3: unknown key trigger.htp (did you mean trigger.http?)")
}

// Secrets (6 Dec 2026): names the function needs, never values; checked like every other key.
func TestSecrets(t *testing.T) {
	m, ps := parse(t, "function: x\nsecrets: [STRIPE_KEY, DB_URL]\nenv:\n  MODE: live\n")
	if ps != nil || strings.Join(m.Secrets, ",") != "STRIPE_KEY,DB_URL" {
		t.Fatalf("secrets %v %v", m, ps)
	}
	m, ps = parse(t, "function: x\nsecrets:\n  - STRIPE_KEY\n")
	if ps != nil || len(m.Secrets) != 1 {
		t.Fatalf("secrets as a block list: %v %v", m, ps)
	}
	m, ps = parse(t, "function: x\n")
	if ps != nil || m.Secrets != nil {
		t.Fatalf("no secrets key should be nil: %v", m.Secrets)
	}
	wantProblem(t, "function: x\nsecrets: STRIPE_KEY\n", "line 2: secrets must be a list of names")
	wantProblem(t, "function: x\nsecrets:\n  STRIPE_KEY: fake_secret_abc\n", "never put a secret's value in this file")
	wantProblem(t, "function: x\nsecrets: [stripe_key]\n", "line 2: secrets lists names: capital letters")
	wantProblem(t, "function: x\nsecrets: [1KEY]\n", "secrets lists names")
	// A value put there by mistake is never echoed back.
	if _, ps := parse(t, "function: x\nsecrets: [fake_secret_abc123]\n"); ps == nil || strings.Contains(ps.Error(), "fake_secret_abc123") {
		t.Fatalf("problems %v", ps)
	}
	wantProblem(t, "function: x\nsecrets: ["+strings.Repeat("A", 65)+"]\n", "at most 64 characters")
	wantProblem(t, "function: x\nsecrets: [A, A]\n", "secrets: A is given twice")
	wantProblem(t, "function: x\nenv:\n  DB_URL: x\nsecrets: [DB_URL]\n", "line 4: DB_URL is in both env and secrets")
	wantProblem(t, "secrets: [A]\napis: []\n", "secrets describes a function")
}

func TestArchitecture(t *testing.T) {
	for text, want := range map[string]string{"arm": "arm", "x86": "x86", "ARM": "arm"} {
		m, ps := parse(t, "function: x\narchitecture: "+text+"\n")
		if ps != nil || m.Architecture != want {
			t.Fatalf("architecture %q: %v %v", text, m, ps)
		}
	}
	m, _ := parse(t, "function: x\n")
	if m.Architecture != "" {
		t.Fatalf("default should be empty (the API's x86), got %q", m.Architecture)
	}
	wantProblem(t, "function: x\narchitecture: risc\n", "line 2: architecture must be x86 or arm")
	wantProblem(t, "function: x\narchitecture: [arm]\n", "architecture must be x86 or arm")
	wantProblem(t, "function: x\narchitectre: arm\n", "did you mean architecture?")
}

func TestRequiredAndName(t *testing.T) {
	wantProblem(t, "runtime: nodejs20\n", "maizehost.yaml: function is required")
	wantProblem(t, "function: has space\n", "line 1: function must be 1 to 64 letters, digits, - or _")
	wantProblem(t, "function: "+strings.Repeat("a", 65)+"\n", "function must be 1 to 64")
	wantProblem(t, "", "is empty")
	wantProblem(t, "- a\n- b\n", "must be a list of keys and values")
}

func TestSyntaxErrorHasLine(t *testing.T) {
	_, ps := parse(t, "function: x\nruntime: [nodejs20\nhandler: y\n")
	if ps == nil || ps[0].Line == 0 || !strings.Contains(ps.Error(), "isn't valid YAML") {
		t.Fatalf("got %v", ps)
	}
	if !strings.HasPrefix(ps.Error(), "maizehost.yaml line ") {
		t.Fatalf("no line: %q", ps.Error())
	}
}

func TestDuplicateKey(t *testing.T) {
	wantProblem(t, "function: x\ntimeout: 3\ntimeout: 4\n", "line 3: timeout is given twice (first on line 2)")
}

func TestSizeOrMemory(t *testing.T) {
	wantProblem(t, "function: x\nsize: small\nmemory: 256\n", "line 3: give size or memory, not both")
	m, ps := parse(t, "function: x\nmemory: 256\n")
	if ps != nil || *m.Memory != 256 {
		t.Fatal(ps)
	}
}

func TestTriggerForms(t *testing.T) {
	cases := []struct {
		yaml, kind, access string
		sched              *Schedule
	}{
		{"http: { public: true }", "http", "public", nil},
		{"http: { apiKey: true }", "http", "private", nil},
		{"http: { public: false }", "http", "private", nil},
		{"http: { apiKey: false }", "http", "public", nil},
		{"http:", "http", "", nil},
		{"http: {}", "http", "", nil},
		{"schedule: { every: 5, unit: minutes }", "schedule", "", &Schedule{Every: ptr(5), Unit: "minutes"}},
		{`schedule: { cron: "0 9 * * MON-FRI" }`, "schedule", "", &Schedule{Cron: "0 9 * * MON-FRI"}},
		{`schedule: { daily: "09:00", timezone: Africa/Lagos }`, "schedule", "", &Schedule{Daily: "09:00", Timezone: "Africa/Lagos"}},
	}
	for _, c := range cases {
		m, ps := parse(t, "function: x\ntrigger:\n  "+c.yaml+"\n")
		if ps != nil {
			t.Fatalf("%s: %v", c.yaml, ps)
		}
		if m.Trigger.Kind != c.kind || m.Trigger.Access != c.access {
			t.Fatalf("%s: got %+v", c.yaml, m.Trigger)
		}
		if c.sched != nil {
			s := m.Trigger.Schedule
			if s == nil || s.Unit != c.sched.Unit || s.Cron != c.sched.Cron || s.Daily != c.sched.Daily || s.Timezone != c.sched.Timezone ||
				(c.sched.Every != nil && (s.Every == nil || *s.Every != *c.sched.Every)) {
				t.Fatalf("%s: schedule %+v", c.yaml, s)
			}
		}
	}
}

func TestTriggerProblems(t *testing.T) {
	bad := map[string]string{
		"trigger: http": "trigger must be one of",
		"trigger:\n  http: { public: true }\n  schedule: { cron: \"* * * * *\" }": "line 4: trigger takes exactly one of http, schedule or queue",
		"trigger:\n  http: { public: true, apiKey: true }":                        "a public address needs no API key",
		"trigger:\n  http: { public: yes please }":                                "trigger.http.public must be true or false",
		"trigger:\n  http: public":                                                "trigger.http must be",
		"trigger:\n  schedule: { every: 5 }":                                      "every and unit go together",
		"trigger:\n  schedule: { every: 5, unit: weeks }":                         "unit must be minutes, hours or days",
		"trigger:\n  schedule: { every: 5, unit: minutes, cron: \"* * * * *\" }":  "takes one form",
		"trigger:\n  schedule: { cron: \"* * *\" }":                               "cron must be 5 fields",
		"trigger:\n  schedule: { daily: \"25:00\" }":                              "daily must be a time of day",
		"trigger:\n  schedule: { cron: \"* * * * *\", timezone: UTC }":            "timezone goes with daily",
		"trigger:\n  schedule: {}":                                                "trigger.schedule must be",
		"trigger: {}":                                                             "trigger must be one of",
	}
	for text, want := range bad {
		wantProblem(t, "function: x\n"+text+"\n", want)
	}
}

func TestEnvProblems(t *testing.T) {
	wantProblem(t, "function: x\nenv: [A]\n", "line 2: env must be names and values")
	wantProblem(t, "function: x\nenv:\n", "env must be names and values")
	wantProblem(t, "function: x\nenv:\n  1BAD: x\n", `line 3: env name "1BAD"`)
	wantProblem(t, "function: x\nenv:\n  A:\n", "line 3: env.A must be a value")
	wantProblem(t, "function: x\nenv:\n  A: { b: c }\n", "line 3: env.A must be a value")
	m, ps := parse(t, "function: x\nenv: {}\n")
	if ps != nil || m.Env == nil || len(m.Env) != 0 {
		t.Fatalf("env: {} should be an empty, non-nil map: %v %v", m, ps)
	}
}

func TestPatternProblems(t *testing.T) {
	wantProblem(t, "function: x\ninclude: { a: b }\n", "line 2: include must be a list of paths")
	wantProblem(t, "function: x\ninclude: [../secret]\n", "can't reach outside")
	wantProblem(t, "function: x\nexclude: [/etc/**]\n", "not from the root")
	wantProblem(t, "function: x\nexclude: [\"[a\"]\n", "isn't a valid pattern")
	m, ps := parse(t, "function: x\ninclude: dist/**\n")
	if ps != nil || len(m.Include) != 1 || m.Include[0] != "dist/**" {
		t.Fatalf("a single pattern should be a list of one: %v %v", m, ps)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "maizehost.yaml")); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("got %v", err)
	}
	p := filepath.Join(dir, "maizehost.yaml")
	os.WriteFile(p, []byte("function: x\n"), 0o644)
	m, err := Load(p)
	if err != nil || m.Dir != dir || m.File != p {
		t.Fatalf("got %+v %v", m, err)
	}
}

func TestNetwork(t *testing.T) {
	m, ps := parse(t, "function: x\nnetwork: { name: main }\n")
	if ps != nil || m.Network == nil || m.Network.Name != "main" || m.Network.Subnets != "" || m.LeaveNetwork {
		t.Fatalf("got %+v %v", m, ps)
	}
	m, ps = parse(t, "function: x\nnetwork:\n  name: main\n  subnets: PUBLIC\n")
	if ps != nil || m.Network.Subnets != "public" {
		t.Fatalf("got %+v %v", m.Network, ps)
	}
	m, ps = parse(t, "function: x\nnetwork: { name: main, subnets: [a, b] }\n")
	if ps != nil || strings.Join(m.Network.SubnetIDs, ",") != "a,b" || m.Network.Subnets != "" {
		t.Fatalf("got %+v %v", m.Network, ps)
	}
	m, ps = parse(t, "function: x\nnetwork: null\n")
	if ps != nil || m.Network != nil || !m.LeaveNetwork {
		t.Fatalf("network: null should leave: %+v %v", m, ps)
	}
	m, ps = parse(t, "function: x\n")
	if ps != nil || m.Network != nil || m.LeaveNetwork {
		t.Fatalf("no network key is no change: %+v %v", m, ps)
	}

	wantProblem(t, "function: x\nnetwork: main\n", "line 2: network must be { name: <network>, subnets: private }, or null")
	wantProblem(t, "function: x\nnetwork: { subnets: private }\n", "line 2: network needs name")
	wantProblem(t, "function: x\nnetwork: { name: main, subnets: all }\n", "network.subnets must be private, public or a list")
	wantProblem(t, "function: x\nnetwork: { name: main, subnets: [] }\n", "network.subnets must be private, public or a list")
	wantProblem(t, "function: x\nnetwork: { name: main, subnet: private }\n", "unknown key network.subnet (did you mean network.subnets?)")
	wantProblem(t, "network: { name: main }\napis: {}\n", "network describes a function, but the file has no function")
}

func ptr(n int) *int { return &n }
