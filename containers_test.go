package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Containers (8 Dec 2026): maizehost containers and containers: in maizehost.yaml, against the /v1/containers contract.

const (
	webContainer = `{"containerId":"k-1","name":"web","image":"ghcr.io/acme/web:1.4","status":"RUNNING","size":"small","cpu":0.25,"memory":512,` +
		`"port":8080,"desiredCount":2,"runningCount":2,"region":"lagos","regionName":"Lagos","url":null,` +
		`"environmentKeys":["DB_URL","KEY"],"createdAt":"2026-12-08T09:00:00Z","updatedAt":"2026-12-08T09:30:00Z"}`
	containerSizes = `{"sizes":[{"code":"small","name":"Small","cpu":0.25,"memory":512,"hourlyUsd":0.0125,"monthlyUsd":9.13},` +
		`{"code":"medium","name":"Medium","cpu":0.5,"memory":1024,"hourlyUsd":0.025,"monthlyUsd":18.25}],` +
		`"region":"lagos","regionName":"Lagos","publicAddressHourlyUsd":0.005,"publicAddressMonthlyUsd":3.65}`
	noContainer = `{"error":{"code":"not_found","message":"There's no container web in this workspace."}}`
)

func bodyOf(t *testing.T, r recorded) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.Body, &m); err != nil {
		t.Fatalf("body %s: %v", r.Body, err)
	}
	return m
}

func TestContainersListSizesShow(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/containers", 200, `{"containers":[`+webContainer+`]}`)
	h.wantExit(h.run("containers", "list"), exitOK)
	for _, want := range []string{"web", "RUNNING", "2 of 2 running", "small", "ghcr.io/acme/web:1.4", "Lagos"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("list %q lacks %q", h.stdout.String(), want)
		}
	}
	// container is the same command.
	h.wantExit(h.run("container", "ls", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"containers":[`+webContainer+`]}` {
		t.Fatalf("json %q", h.stdout.String())
	}
	h.handle("GET", "/v1/containers", 200, `{"containers":[]}`)
	h.wantExit(h.run("containers", "list"), exitOK)
	if !strings.Contains(h.stdout.String(), "No containers yet") {
		t.Fatalf("empty %q", h.stdout.String())
	}
	delete(h.routes, "GET /v1/containers")
	h.wantExit(h.run("containers", "list"), exitFailed)
	if !strings.Contains(h.stderr.String(), "doesn't offer containers yet") {
		t.Fatalf("stderr %q", h.stderr.String())
	}

	h.handle("GET", "/v1/container-sizes", 200, containerSizes)
	h.reqs = nil
	h.wantExit(h.run("containers", "sizes", "--region", "lagos"), exitOK)
	for _, want := range []string{"small", "0.25 CPU", "512 MB", "1 GB", "$0.01", "$9.13", "$18.25", "billed by the hour", "public address adds $3.65 a month"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("sizes %q lacks %q", h.stdout.String(), want)
		}
	}
	if r := h.requests(); r[0].RawQuery != "region=lagos" {
		t.Fatalf("query %q", r[0].RawQuery)
	}

	h.handle("GET", "/v1/containers/web", 200, webContainer)
	h.wantExit(h.run("containers", "show", "web"), exitOK)
	for _, want := range []string{"RUNNING", "2 of 2 running", "ghcr.io/acme/web:1.4",
		"small (0.25 CPU, 512 MB)", "8080", "DB_URL, KEY"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("show %q lacks %q", h.stdout.String(), want)
		}
	}
	if strings.Contains(h.stdout.String(), "\nURL") {
		t.Fatalf("a null url was shown: %q", h.stdout.String())
	}
	h.handle("GET", "/v1/containers/nope", 404, `{"error":{"code":"not_found","message":"There's no container nope in this workspace."}}`)
	h.wantExit(h.run("containers", "show", "nope"), exitFailed)
	if !strings.Contains(h.stderr.String(), "There's no container nope in this workspace.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestContainersDeployPricesFirstAndNeedsYes(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/containers/web", 404, noContainer)
	h.handle("GET", "/v1/container-sizes", 200, containerSizes)
	h.handle("POST", "/v1/containers", 201, strings.Replace(webContainer, `"RUNNING"`, `"PROVISIONING"`, 1))
	h.write("prod.env", "# settings\nexport KEY=\"from-file\"\nLOG_LEVEL=info\n\n")

	args := []string{"containers", "deploy", "web", "--image", "ghcr.io/acme/web:1.4", "--port", "8080", "--size", "small", "--copies", "2",
		"--env", "KEY=s3cr3t-value", "--env-file", "prod.env", "--region", "lagos"}
	h.wantExit(h.run(args...), exitUsage)
	for _, want := range []string{"web: ghcr.io/acme/web:1.4 · small (0.25 CPU, 512 MB) × 2 copies · about $18.26 a month ($0.01 an hour a copy",
		"  Public address: $3.65 a month", "  Together: about $21.91 a month"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("price %q lacks %q", h.stdout.String(), want)
		}
	}
	if !strings.Contains(h.stderr.String(), "Nothing was changed (about $21.91 a month). Run again with --yes to deploy it.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	for _, r := range h.requests() {
		if r.Method != "GET" {
			t.Fatalf("changed something without --yes: %+v", r)
		}
	}

	h.reqs = nil
	h.wantExit(h.run(append(args, "--yes")...), exitOK)
	reqs := h.requests()
	post := reqs[len(reqs)-1]
	if post.Method != "POST" || post.Header.Get("Idempotency-Key") == "" {
		t.Fatalf("requests %+v", reqs)
	}
	b := bodyOf(t, post)
	env, _ := b["env"].(map[string]any)
	if b["name"] != "web" || b["image"] != "ghcr.io/acme/web:1.4" || b["port"] != 8080.0 || b["size"] != "small" || b["copies"] != 2.0 ||
		b["region"] != "lagos" || env["KEY"] != "s3cr3t-value" || env["LOG_LEVEL"] != "info" || b["registryAuth"] != nil || b["cpu"] != nil {
		t.Fatalf("body %s", post.Body)
	}
	out := h.stdout.String() + h.stderr.String()
	if !strings.Contains(out, "✓ Container web deployed · PROVISIONING") || strings.Contains(out, "URL:") ||
		strings.Contains(out, "s3cr3t-value") || strings.Contains(out, "from-file") {
		t.Fatalf("out %q", out)
	}

	// CPU and memory instead of a size: CPUs (0.5) and MB.
	h.reqs = nil
	h.wantExit(h.run("containers", "deploy", "web", "--image", "nginx:1.27", "--port", "80", "--cpu", "0.5", "--memory", "1024", "--yes", "--json"), exitOK)
	b = bodyOf(t, h.requests()[len(h.requests())-1])
	if b["cpu"] != 0.5 || b["memory"] != 1024.0 || b["size"] != nil || b["copies"] != 1.0 || b["registryAuth"] != nil {
		t.Fatalf("body %v", b)
	}

	// The name taken between the check and the create: 409 says the same as the check.
	h.handle("POST", "/v1/containers", 409, `{"error":{"code":"conflict","message":"taken"}}`)
	h.wantExit(h.run(append(args, "--yes")...), exitFailed)
	if !strings.Contains(h.stderr.String(), "There's already a container web. Change it with maizehost containers update web") {
		t.Fatalf("409 %q", h.stderr.String())
	}

	// Already there: offers update instead, and changes nothing.
	h.handle("GET", "/v1/containers/web", 200, webContainer)
	h.reqs = nil
	h.wantExit(h.run(append(args, "--yes")...), exitFailed)
	if !strings.Contains(h.stderr.String(), "There's already a container web") || !strings.Contains(h.stderr.String(), "maizehost containers update web") ||
		len(h.requests()) != 1 {
		t.Fatalf("stderr %q requests %d", h.stderr.String(), len(h.requests()))
	}

	for line, want := range map[string]string{
		"containers deploy Web --image a --port 80 --size small":                       "must be 2 to 40 lowercase",
		"containers deploy web --port 80 --size small":                                 "give the image",
		"containers deploy web --image a --size small":                                 "give the port",
		"containers deploy web --image a --port 80":                                    "give a size",
		"containers deploy web --image a --port 80 --size s --cpu 1 --memory 2":        "not both",
		"containers deploy web --image a --port 80 --cpu 0.25":                         "go together",
		"containers deploy web --image a --port 80 --cpu -1 --memory 512":              "--cpu is a number of CPUs",
		"containers deploy web --image a --port 80 --size s --registry-user u":         "unknown flag -registry-user",
		"containers deploy web --image a --port 80 --size s --env KEY":                 "--env takes NAME=value",
		"containers deploy web --image a --port 80 --size s --env 1A=b":                "the name \"1A\"",
		"containers deploy web --image a --port 80 --size s --copies 50":               "--copies is 1 to 20",
		"containers update web":                                                        "say what to change",
		"containers update web --env A=1 --unset-env A":                                "pick one",
		"containers scale web":                                                         "give the number of copies",
		"containers scale web --copies 21":                                             "--copies is 0 to 20",
		"containers delete web":                                                        "Run again with --yes",
		"containers show":                                                              "give the container's name or id",
		"containers frob":                                                              "unknown containers command",
		"containers scale web --copies 2 --image x":                                    "doesn't take --image",
		"containers logs web --limit 5000":                                             "--limit is 1 to 1000",
		"containers deploy web --image a --port 80 --size s --registry-password-stdin": "unknown flag -registry-password-stdin",
	} {
		h.reqs = nil
		h.app.stdin = strings.NewReader("")
		code := h.run(strings.Fields(line)...)
		if code != exitUsage || !strings.Contains(h.stderr.String(), want) || len(h.requests()) != 0 {
			t.Fatalf("%s: exit %d, stderr %q, want %q, requests %d", line, code, h.stderr.String(), want, len(h.requests()))
		}
	}
}

func TestContainersDeployUnknownSize(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/containers/web", 404, noContainer)
	h.handle("GET", "/v1/container-sizes", 200, containerSizes)
	h.wantExit(h.run("containers", "deploy", "web", "--image", "a", "--port", "80", "--size", "huge", "--yes"), exitUsage)
	if !strings.Contains(h.stderr.String(), `there's no size "huge". Pick one of: small, medium`) {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestContainersUpdateScaleRestartDelete(t *testing.T) {
	h := newHarness(t)
	h.handle("PATCH", "/v1/containers/web", 200, strings.Replace(webContainer, `"RUNNING"`, `"UPDATING"`, 1))
	h.handle("POST", "/v1/containers/web/restart", 202, strings.Replace(webContainer, `"RUNNING"`, `"UPDATING"`, 1))
	h.handle("DELETE", "/v1/containers/web", 204, ``)

	h.wantExit(h.run("containers", "update", "web", "--image", "ghcr.io/acme/web:1.5", "--env", "KEY=new-secret", "--unset-env", "OLD,STALE"), exitOK)
	r := h.requests()[0]
	b := bodyOf(t, r)
	if r.Method != "PATCH" || b["image"] != "ghcr.io/acme/web:1.5" || b["env"].(map[string]any)["KEY"] != "new-secret" ||
		len(b["unsetEnv"].([]any)) != 2 || b["copies"] != nil {
		t.Fatalf("body %s", r.Body)
	}
	if !strings.Contains(h.stdout.String(), "✓ web updated · ghcr.io/acme/web:1.5 · UPDATING") || strings.Contains(h.stdout.String(), "new-secret") {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	h.reqs = nil
	h.wantExit(h.run("container", "scale", "web", "--copies", "0"), exitOK)
	if b := bodyOf(t, h.requests()[0]); len(b) != 1 || b["copies"] != 0.0 {
		t.Fatalf("scale body %v", b)
	}

	h.reqs = nil
	h.wantExit(h.run("containers", "restart", "web"), exitOK)
	if r := h.requests()[0]; r.Method != "POST" || r.Header.Get("Idempotency-Key") == "" || !strings.Contains(h.stdout.String(), "Starting fresh copies of web") {
		t.Fatalf("restart %+v %q", r, h.stdout.String())
	}

	h.reqs = nil
	h.wantExit(h.run("containers", "delete", "web", "--yes", "--json"), exitOK)
	if r := h.requests()[0]; r.Method != "DELETE" || strings.TrimSpace(h.stdout.String()) != `{"container":"web","deleted":true}` {
		t.Fatalf("delete %+v %q", r, h.stdout.String())
	}
}

func TestContainersWait(t *testing.T) {
	h := newHarness(t)
	h.handle("PATCH", "/v1/containers/web", 200, webContainer)
	h.handle("POST", "/v1/containers/web/restart", 202, webContainer)
	answers := []string{
		strings.Replace(strings.Replace(webContainer, `"RUNNING"`, `"UPDATING"`, 1), `"runningCount":2`, `"runningCount":1`, 1),
		strings.Replace(webContainer, `"runningCount":2`, `"runningCount":1`, 1),
		webContainer,
	}
	gets := 0
	h.routes["GET /v1/containers/web"] = func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(answers[min(gets, len(answers)-1)]))
		gets++
	}
	sleeps := 0
	h.app.sleep = func(ctx context.Context, d time.Duration) error {
		if d != 5*time.Second {
			t.Errorf("waits %s", d)
		}
		sleeps++
		return nil
	}
	h.wantExit(h.run("containers", "update", "web", "--image", "x:2", "--wait"), exitOK)
	if gets != 3 || sleeps != 2 || !strings.Contains(h.stdout.String(), "✓ web updated · 2 of 2 running") {
		t.Fatalf("gets %d sleeps %d stdout %q", gets, sleeps, h.stdout.String())
	}

	// 0 copies waits for PAUSED, through UNHEALTHY.
	paused := []string{strings.Replace(strings.Replace(webContainer, `"RUNNING"`, `"UNHEALTHY"`, 1), `"desiredCount":2`, `"desiredCount":0`, 1),
		strings.Replace(strings.Replace(webContainer, `"RUNNING"`, `"PAUSED"`, 1), `"desiredCount":2,"runningCount":2`, `"desiredCount":0,"runningCount":0`, 1)}
	gets = 0
	h.routes["GET /v1/containers/web"] = func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(paused[min(gets, 1)]))
		gets++
	}
	h.wantExit(h.run("containers", "scale", "web", "--copies", "0", "--wait"), exitOK)
	if gets != 2 || !strings.Contains(h.stdout.String(), "0 of 0 running") {
		t.Fatalf("gets %d stdout %q", gets, h.stdout.String())
	}

	// STOPPED stops the wait with exit 1.
	h.handle("GET", "/v1/containers/web", 200, strings.Replace(webContainer, `"RUNNING"`, `"STOPPED"`, 1))
	h.wantExit(h.run("containers", "restart", "web", "--wait"), exitFailed)

	// A failed state stops the wait with exit 1.
	h.handle("GET", "/v1/containers/web", 200, strings.Replace(webContainer, `"RUNNING"`, `"FAILED"`, 1))
	h.wantExit(h.run("containers", "restart", "web", "--wait"), exitFailed)
	if !strings.Contains(h.stderr.String(), "web is FAILED") || !strings.Contains(h.stderr.String(), "maizehost containers logs web") {
		t.Fatalf("stderr %q", h.stderr.String())
	}

	// It gives up after 10 minutes of looking.
	h.handle("GET", "/v1/containers/web", 200, strings.Replace(webContainer, `"RUNNING"`, `"PROVISIONING"`, 1))
	sleeps = 0
	h.wantExit(h.run("containers", "scale", "web", "--copies", "2", "--wait"), exitFailed)
	if sleeps != containerWaitTries || !strings.Contains(h.stderr.String(), "after 10 minutes") {
		t.Fatalf("sleeps %d stderr %q", sleeps, h.stderr.String())
	}
}

func TestContainersLogsAndFollow(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/containers/web/logs", 200, `{"lines":[{"time":"2026-12-08T10:00:00Z","message":"listening on 8080"}]}`)
	h.wantExit(h.run("containers", "logs", "web", "--since", "1h", "--search", "listen", "--limit", "50"), exitOK)
	if q, _ := url.ParseQuery(h.requests()[0].RawQuery); q.Get("since") != "1h" || q.Get("search") != "listen" || q.Get("limit") != "50" ||
		!strings.Contains(h.stdout.String(), "2026-12-08T10:00:00Z listening on 8080") {
		t.Fatalf("query %v stdout %q", q, h.stdout.String())
	}

	var queries []url.Values
	pages := []string{
		`{"lines":[{"time":"2026-12-08T10:00:00Z","message":"a"},{"time":"2026-12-08T10:00:01Z","message":"b"}]}`,
		// From the last line's time: that line again, plus a twin at the same time and a new one.
		`{"lines":[{"time":"2026-12-08T10:00:01Z","message":"b"},{"time":"2026-12-08T10:00:01Z","message":"b"},{"time":"2026-12-08T10:00:02Z","message":"c"}]}`,
		`{"lines":[]}`,
		`{"lines":[{"time":"2026-12-08T10:00:02Z","message":"c"},{"time":"2026-12-08T10:00:03Z","message":"d"}]}`,
	}
	h.routes["GET /v1/containers/web/logs"] = func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		w.Write([]byte(pages[min(len(queries)-1, len(pages)-1)]))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleeps := 0
	h.app.sleep = func(c context.Context, d time.Duration) error {
		if d != 3*time.Second {
			t.Errorf("follows every %s", d)
		}
		if sleeps++; sleeps == 4 {
			cancel()
		}
		return c.Err()
	}
	h.wantExit(h.runCtx(ctx, "containers", "logs", "web", "--follow", "--since", "5m"), exitOK)
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(h.stdout.String()), "\n") {
		got = append(got, l[strings.LastIndex(l, " ")+1:])
	}
	if strings.Join(got, ",") != "a,b,b,c,d" {
		t.Fatalf("printed %v\n%s", got, h.stdout.String())
	}
	if queries[0].Get("since") != "5m" || queries[1].Get("since") != "2026-12-08T10:00:01Z" || queries[3].Get("since") != "2026-12-08T10:00:02Z" {
		t.Fatalf("queries %v", queries)
	}
}

const containersYAML = `containers:
  - name: web
    image: ghcr.io/acme/web:1.5
    port: 8080
    size: small
    copies: 3
    env: { KEY: value }
    secrets: [DB_URL]
  - name: worker
    image: acme/worker:1
    port: 9000
    size: medium
`

func TestDeployContainers(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", containersYAML)
	other := strings.Replace(strings.Replace(webContainer, `"web"`, `"old-site"`, 1), `"k-1"`, `"k-9"`, 1)
	h.handle("GET", "/v1/containers", 200, `{"containers":[`+webContainer+`,`+other+`]}`)
	h.handle("GET", "/v1/container-sizes", 200, containerSizes)
	h.handle("PATCH", "/v1/containers/web", 200, strings.Replace(webContainer, `"RUNNING"`, `"UPDATING"`, 1))
	h.handle("POST", "/v1/containers", 201, `{"containerId":"k-2","name":"worker","status":"PROVISIONING"}`)

	// A secret that isn't set stops deploy before anything.
	h.wantExit(h.run("deploy"), exitUsage)
	if !strings.Contains(h.stderr.String(), "containers.web.secrets: DB_URL is not set in this machine's environment") || len(h.requests()) != 0 {
		t.Fatalf("stderr %q requests %d", h.stderr.String(), len(h.requests()))
	}

	h.env["DB_URL"] = "postgres://u:pw-very-secret@db/x"
	h.wantExit(h.run("deploy"), exitUsage)
	if !strings.Contains(h.stdout.String(), "Container worker (to create): acme/worker:1 · medium (0.5 CPU, 1 GB) × 1 copy · about $18.25 a month") ||
		!strings.Contains(h.stderr.String(), "deploy would create the container worker (about $21.90 a month in all). Nothing was changed.") ||
		!strings.Contains(h.stderr.String(), "Container old-site isn't in the file: deploy leaves it") {
		t.Fatalf("stdout %q stderr %q", h.stdout.String(), h.stderr.String())
	}
	for _, r := range h.requests() {
		if r.Method != "GET" {
			t.Fatalf("changed something without --yes: %+v", r)
		}
	}

	h.reqs = nil
	h.wantExit(h.run("deploy", "--yes", "--json"), exitOK)
	var patch, post *recorded
	for i, r := range h.requests() {
		switch r.Method {
		case "PATCH":
			patch = &h.requests()[i]
		case "POST":
			post = &h.requests()[i]
		case "DELETE":
			t.Fatalf("deploy deleted something: %+v", r)
		}
	}
	if patch == nil || post == nil {
		t.Fatalf("requests %+v", h.requests())
	}
	pb := bodyOf(t, *patch)
	env := pb["env"].(map[string]any)
	if pb["image"] != "ghcr.io/acme/web:1.5" || pb["copies"] != 3.0 || env["KEY"] != "value" || env["DB_URL"] != "postgres://u:pw-very-secret@db/x" || pb["unsetEnv"] != nil {
		t.Fatalf("patch %s", patch.Body)
	}
	cb := bodyOf(t, *post)
	if cb["name"] != "worker" || cb["size"] != "medium" || cb["copies"] != 1.0 || cb["env"] != nil || post.Header.Get("Idempotency-Key") == "" {
		t.Fatalf("post %s", post.Body)
	}
	var out struct {
		Containers []containerOutput `json:"containers"`
		APIs       []any             `json:"apis"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil || len(out.Containers) != 2 ||
		strings.Join(out.Containers[0].Changes, ",") != "image,copies,settings" || !out.Containers[1].Created || out.APIs == nil {
		t.Fatalf("json %q", h.stdout.String())
	}
	if strings.Contains(h.stdout.String()+h.stderr.String(), "pw-very-secret") {
		t.Fatalf("a secret's value was printed")
	}
}

func TestDeployContainersUnchangedAndUnset(t *testing.T) {
	h := newHarness(t)
	h.env["DB_URL"] = "x"
	settings := map[string]string{"KEY": "value", "DB_URL": "x"}
	hashed := strings.Replace(webContainer, `"environmentKeys"`, `"environmentHash":"`+settingsHash(settings)+`","environmentKeys"`, 1)
	h.write("maizehost.yaml", `containers:
  - { name: web, image: ghcr.io/acme/web:1.4, port: 8080, size: small, copies: 2, env: { KEY: value }, secrets: [DB_URL] }
`)
	h.handle("GET", "/v1/containers", 200, `{"containers":[`+hashed+`]}`)
	h.wantExit(h.run("deploy", "--only", "containers"), exitOK)
	if !strings.Contains(h.stdout.String(), "✓ Container web unchanged · 2 of 2 running") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	for _, r := range h.requests() {
		if r.Method != "GET" {
			t.Fatalf("unchanged deploy sent %+v", r)
		}
	}

	// Without the fingerprint the values can't be compared, so they're sent; a name gone from the file is unset.
	h.write("maizehost.yaml", `containers:
  - { name: web, image: ghcr.io/acme/web:1.4, port: 8080, size: small, env: { KEY: value } }
`)
	h.handle("GET", "/v1/containers", 200, `{"containers":[`+webContainer+`]}`)
	h.handle("PATCH", "/v1/containers/web", 200, webContainer)
	h.reqs = nil
	h.wantExit(h.run("deploy"), exitOK)
	var b map[string]any
	for _, r := range h.requests() {
		if r.Method == "PATCH" {
			b = bodyOf(t, r)
		}
	}
	if b == nil || b["image"] != nil || b["copies"] != nil || len(b["unsetEnv"].([]any)) != 1 || b["unsetEnv"].([]any)[0] != "DB_URL" {
		t.Fatalf("patch %v", b)
	}
	if !strings.Contains(h.stdout.String(), "Container web updated (settings)") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestDeployContainersDryRunAndOnly(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", containersYAML)
	h.wantExit(h.run("deploy", "--dry-run", "--json"), exitOK)
	var res struct {
		Containers []map[string]any `json:"containers"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &res); err != nil || len(res.Containers) != 2 || len(h.requests()) != 0 {
		t.Fatalf("dry run %q", h.stdout.String())
	}
	if res.Containers[0]["envKeys"].([]any)[0] != "KEY" || res.Containers[0]["secrets"].([]any)[0] != "DB_URL" ||
		strings.Contains(h.stdout.String(), `"value"`) {
		t.Fatalf("dry run %q", h.stdout.String())
	}
	h.wantExit(h.run("deploy", "--dry-run"), exitOK)
	if !strings.Contains(h.stdout.String(), "Container web: ghcr.io/acme/web:1.5, port 8080, small, 3 copies (created if missing, else updated); settings: KEY, DB_URL (secret, from the environment)") ||
		!strings.Contains(h.stdout.String(), "checked 2 containers and 0 APIs") {
		t.Fatalf("dry run %q", h.stdout.String())
	}
	h.write("maizehost.yaml", "function: orders\nruntime: nodejs20\nhandler: index.handler\n")
	h.write("index.js", "exports.handler = async () => ({})\n")
	h.wantExit(h.run("deploy", "--only", "containers"), exitUsage)
	if !strings.Contains(h.stderr.String(), "has no containers: to deploy") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestInitContainerTemplate(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("init", "--template", "container", "--name", "shop-web"), exitOK)
	b, err := os.ReadFile(filepath.Join(h.dir, "maizehost.yaml"))
	if err != nil || !strings.Contains(string(b), "  - name: shop-web\n") || !strings.Contains(string(b), "secrets: [DATABASE_URL]") {
		t.Fatalf("yaml %q %v", b, err)
	}
	h.wantExit(h.run("init", "--template", "container"), exitFailed)
	h.wantExit(h.run("init", "--template", "container", "--name", "Bad_Name", "--force"), exitUsage)
	h.wantExit(h.run("deploy", "--dry-run"), exitOK)
	if !strings.Contains(h.stdout.String(), "Container shop-web: nginx:1.27, port 80, small, 1 copy") {
		t.Fatalf("dry run %q", h.stdout.String())
	}
}
