package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestLoginStoresTokenPrivately(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "MAIZEHOST_TOKEN")
	h.handle("GET", "/v1/functions", 200, `{"functions":[{"name":"a"},{"name":"b"}]}`)
	h.wantExit(h.run("login", "--token", testToken), exitOK)
	if !strings.Contains(h.stdout.String(), "Logged in to "+h.server.URL+"/v1 (2 functions") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	req := h.requests()[0]
	if req.Header.Get("Authorization") != "Bearer "+testToken {
		t.Fatal("login didn't check the token")
	}
	path := filepath.Join(h.config, "maizehost", "credentials.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("credentials mode %v", info.Mode().Perm())
		}
		dir, _ := os.Stat(filepath.Dir(path))
		if dir.Mode().Perm() != 0o700 {
			t.Fatalf("folder mode %v", dir.Mode().Perm())
		}
	}
	var c credentials
	b, _ := os.ReadFile(path)
	json.Unmarshal(b, &c)
	if c.Token != testToken || c.API != h.server.URL+"/v1" {
		t.Fatalf("stored %+v", c)
	}

	// The stored login is used, with its address, when nothing else is given.
	delete(h.env, "MAIZEHOST_API")
	h.wantExit(h.run("functions", "list"), exitOK)
	last := h.requests()[len(h.requests())-1]
	if last.Header.Get("Authorization") != "Bearer "+testToken {
		t.Fatal("stored token not used")
	}

	// An existing file with loose permissions is tightened on the next login.
	if runtime.GOOS != "windows" {
		os.Chmod(path, 0o644)
		h.env["MAIZEHOST_API"] = h.server.URL + "/v1"
		h.wantExit(h.run("login", "--token", testToken, "--json"), exitOK)
		info, _ = os.Stat(path)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode after second login %v", info.Mode().Perm())
		}
	}

	h.wantExit(h.run("logout"), exitOK)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("logout left the file")
	}
	h.wantExit(h.run("logout"), exitOK)
	if !strings.Contains(h.stdout.String(), "Not logged in.") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestLoginRefusals(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "MAIZEHOST_TOKEN")
	h.handle("GET", "/v1/functions", 401, `{"error":{"code":"unauthorized","message":"That access token isn't valid. It may have been revoked or expired."}}`)
	h.wantExit(h.run("login", "--token", testToken), exitFailed)
	if !strings.Contains(h.stderr.String(), "✗ That access token isn't valid.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	if _, err := os.Stat(filepath.Join(h.config, "maizehost", "credentials.json")); !os.IsNotExist(err) {
		t.Fatal("a refused token was stored")
	}
	h.wantExit(h.run("login", "--token", testToken, "--json"), exitFailed)
	h.wantExit(h.run("login"), exitUsage)
	h.wantExit(h.run("login", "--token", "eyJhbGciOi.jwt"), exitUsage)
	if !strings.Contains(h.stderr.String(), "start with mzh_") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestLoginFromStdin(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "MAIZEHOST_TOKEN")
	h.handle("GET", "/v1/functions", 200, `{"functions":[]}`)
	h.app.stdin = strings.NewReader(testToken + "\n")
	h.wantExit(h.run("login", "--token", "-"), exitOK)
	if h.requests()[0].Header.Get("Authorization") != "Bearer "+testToken {
		t.Fatal("token from stdin not used")
	}
}

func TestCIHeader(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions", 200, `{"functions":[]}`)
	h.env["CI"] = "true"
	h.wantExit(h.run("functions", "list"), exitOK)
	h.env["CI"] = ""
	h.wantExit(h.run("functions", "list"), exitOK)
	reqs := h.requests()
	if reqs[0].Header.Get("X-Maizehost-Client") != "ci" || reqs[1].Header.Get("X-Maizehost-Client") != "cli" {
		t.Fatalf("headers %q %q", reqs[0].Header.Get("X-Maizehost-Client"), reqs[1].Header.Get("X-Maizehost-Client"))
	}
	if !strings.HasPrefix(reqs[0].Header.Get("User-Agent"), "maizehost-cli/") {
		t.Fatalf("user agent %q", reqs[0].Header.Get("User-Agent"))
	}
}

func TestTokenPrecedence(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions", 200, `{"functions":[]}`)
	writeCredentials(filepath.Join(h.config, "maizehost", "credentials.json"), credentials{Token: "mzh_stored"})
	h.wantExit(h.run("functions", "list", "--token", "mzh_flag"), exitOK)
	h.wantExit(h.run("functions", "list"), exitOK)
	delete(h.env, "MAIZEHOST_TOKEN")
	h.wantExit(h.run("functions", "list"), exitOK)
	reqs := h.requests()
	got := []string{reqs[0].Header.Get("Authorization"), reqs[1].Header.Get("Authorization"), reqs[2].Header.Get("Authorization")}
	if got[0] != "Bearer mzh_flag" || got[1] != "Bearer "+testToken || got[2] != "Bearer mzh_stored" {
		t.Fatalf("got %v", got)
	}
	h.wantExit(h.run("functions", "list", "--api", "ftp://x"), exitUsage)
}

func TestNetworkErrorsInPlainWords(t *testing.T) {
	h := newHarness(t)
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close() // nothing listens there now
	h.env["MAIZEHOST_API"] = "http://" + addr + "/v1"
	h.wantExit(h.run("functions", "list"), exitFailed)
	if got := h.stderr.String(); got != "✗ "+addr+" refused the connection. Check the address and try again.\n" {
		t.Fatalf("stderr %q", got)
	}
	h.wantExit(h.run("functions", "list", "--json"), exitFailed)
	if !strings.HasPrefix(h.stdout.String(), `{"error":{"code":"network"`) {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	// An upload address that can't be reached is named by its host only (its query holds a secret).
	h2 := newHarness(t)
	h2.app.multipartMax = 1
	h2.write("maizehost.yaml", "function: orders\n")
	h2.write("index.js", "x")
	h2.handle("POST", "/v1/functions/orders/uploads", 200, `{"uploadId":"c-1","uploadUrl":"http://`+addr+`/v1/code/c-1?token=SEALED","maxBytes":100000,"expiresAt":"x"}`)
	h2.wantExit(h2.run("deploy"), exitFailed)
	if strings.Contains(h2.stderr.String(), "SEALED") || strings.Contains(h2.stderr.String(), "/v1/code") || !strings.Contains(h2.stderr.String(), "refused the connection") {
		t.Fatalf("stderr %q", h2.stderr.String())
	}
}

func TestTokenIsNeverPrinted(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", "function: orders\n")
	h.write("index.js", "x")
	// A server that (wrongly) echoes the token in its messages and answers.
	echo := `{"error":{"code":"unauthorized","message":"Token ` + testToken + ` isn't valid.","deployId":"d"}}`
	for _, route := range []string{"GET /v1/functions", "GET /v1/functions/orders", "GET /v1/functions/orders/versions", "POST /v1/functions/orders/deploy",
		"POST /v1/functions/orders/rollback", "POST /v1/functions/orders/invoke", "GET /v1/functions/orders/logs", "DELETE /v1/functions/orders"} {
		parts := strings.SplitN(route, " ", 2)
		h.handle(parts[0], parts[1], 401, echo)
	}
	commands := [][]string{
		{"functions", "list"}, {"functions", "show", "orders"}, {"versions", "orders"}, {"deploy"}, {"rollback", "orders", "2"},
		{"invoke", "orders"}, {"logs", "orders"}, {"delete", "orders", "--yes"}, {"login", "--token", testToken},
	}
	for _, c := range commands {
		for _, extra := range [][]string{nil, {"--json"}, {"--token", testToken}, {"--token", testToken, "--json"}} {
			args := append(append([]string{}, c...), extra...)
			h.run(args...)
			h.noToken()
			if !strings.Contains(h.stdout.String()+h.stderr.String(), "mzh_…") {
				t.Fatalf("%v: the echoed token wasn't replaced: %q %q", args, h.stdout.String(), h.stderr.String())
			}
		}
	}
	// Usage errors and help too.
	for _, args := range [][]string{{"--token", testToken, "nope"}, {"deploy", "--token", testToken, "--bad"}, {"--token", testToken, "--help"}} {
		h.run(args...)
		h.noToken()
	}
}

func TestFunctionsListAndShow(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions", 200, `{"functions":[{"name":"zeta","id":"2","runtime":"Python 3.12","url":null,"access":null,"liveVersion":null,"status":"ACTIVE"},{"name":"alpha","id":"1","runtime":"Node.js 20","url":"https://1aaaaaaaaa.fn.maizehost.com","access":"public","liveVersion":4,"status":"ACTIVE"}]}`)
	h.wantExit(h.run("functions", "list"), exitOK)
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "NAME") || !strings.HasPrefix(lines[1], "alpha") || !strings.Contains(lines[1], "v4") || !strings.HasPrefix(lines[2], "zeta") {
		t.Fatalf("table:\n%s", h.stdout.String())
	}
	h.wantExit(h.run("functions", "list", "--json"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), `{"functions":[{"name":"zeta"`) {
		t.Fatalf("json %q", h.stdout.String())
	}
	h.handle("GET", "/v1/functions", 200, `{"functions":[]}`)
	h.wantExit(h.run("functions", "list"), exitOK)
	if !strings.Contains(h.stdout.String(), "No functions yet") {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	h.handle("GET", "/v1/functions/alpha", 200, `{"name":"alpha","id":"1","runtime":"Node.js 20","url":"https://1aaaaaaaaa.fn.maizehost.com","access":"public","liveVersion":4,"status":"ACTIVE","handler":"index.handler","memoryMb":256,"timeoutSec":30,"trigger":"http","schedule":null,"region":"lagos-1","regionName":"Lagos","envKeys":["A","B"]}`)
	h.wantExit(h.run("functions", "show", "alpha"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"Handler", "index.handler", "256 MB", "30 s", "Lagos", "Settings", "A, B", "Live version"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show lacks %q:\n%s", want, out)
		}
	}
	h.wantExit(h.run("functions"), exitUsage)
	h.wantExit(h.run("functions", "show"), exitUsage)
	h.wantExit(h.run("functions", "frob"), exitUsage)
	h.wantExit(h.run("functions", "show", "missing"), exitFailed)
	if !strings.Contains(h.stderr.String(), "✗ No such route in the fake.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestVersionsRollbackDelete(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions/orders/versions", 200, `{"versions":[{"number":3,"live":true,"source":"CLI","commit":"0123456789abcdef","message":"Fix","createdAt":"2026-12-05T10:00:00Z","deployedBy":{"name":"Ada"}},{"number":2,"live":false}]}`)
	h.wantExit(h.run("versions", "orders"), exitOK)
	out := h.stdout.String()
	if !strings.Contains(out, "0123456789ab ") || !strings.Contains(out, "live") || !strings.Contains(out, "Ada") {
		t.Fatalf("versions:\n%s", out)
	}

	h.handle("POST", "/v1/functions/orders/rollback", 200, `{"deployId":"d-5","version":2,"status":"LIVE"}`)
	h.wantExit(h.run("rollback", "orders", "2", "--message", "Back"), exitOK)
	if h.stdout.String() != "✓ orders version 2 is live\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	reqs := h.requests()
	if string(reqs[len(reqs)-1].Body) != `{"message":"Back","version":2}` {
		t.Fatalf("body %s", reqs[len(reqs)-1].Body)
	}
	h.wantExit(h.run("rollback", "orders", "v2", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"deployId":"d-5","version":2,"status":"LIVE"}` {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("rollback", "orders", "two"), exitUsage)
	h.wantExit(h.run("rollback", "orders"), exitUsage)

	h.routes["DELETE /v1/functions/orders"] = func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }
	before := len(h.requests())
	h.wantExit(h.run("delete", "orders"), exitUsage)
	if len(h.requests()) != before || !strings.Contains(h.stderr.String(), "--yes") {
		t.Fatal("delete without --yes called the API")
	}
	h.wantExit(h.run("delete", "orders", "--yes"), exitOK)
	if h.stdout.String() != "✓ Deleted orders\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("delete", "--yes", "orders", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"deleted":true,"function":"orders"}` {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestInvoke(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/functions/orders/invoke", 200, `{"statusCode":201,"body":"{\"ok\":true}","logTail":"Started\nFinished in 12.5 ms","durationMs":12.5}`)
	h.wantExit(h.run("invoke", "orders", "--data", `{"name":"Ada"}`), exitOK)
	if h.stdout.String() != `{"ok":true}`+"\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	if !strings.Contains(h.stderr.String(), "status 201 · 12.5 ms") || !strings.Contains(h.stderr.String(), "Finished in 12.5 ms") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	reqs := h.requests()
	if string(reqs[0].Body) != `{"name":"Ada"}` || reqs[0].Header.Get("Content-Type") != "application/json" {
		t.Fatalf("body %s", reqs[0].Body)
	}
	file := filepath.Join(h.dir, "p.json")
	os.WriteFile(file, []byte(`{"from":"file"}`), 0o644)
	h.wantExit(h.run("invoke", "orders", "--data-file", file), exitOK)
	h.wantExit(h.run("invoke", "orders"), exitOK)
	reqs = h.requests()
	if string(reqs[1].Body) != `{"from":"file"}` || string(reqs[2].Body) != `{}` {
		t.Fatalf("bodies %s %s", reqs[1].Body, reqs[2].Body)
	}
	h.wantExit(h.run("invoke", "orders", "--data", "{not json"), exitUsage)
	h.wantExit(h.run("invoke", "orders", "--data", "{}", "--data-file", file), exitUsage)
	h.wantExit(h.run("invoke", "orders", "--json"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), `{"statusCode":201`) {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestLogsPagesWithNext(t *testing.T) {
	h := newHarness(t)
	h.routes["GET /v1/functions/orders/logs"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("next") {
		case "":
			w.Write([]byte(`{"lines":[{"at":"2026-12-05T10:00:00Z","message":"one"}],"next":"n1"}`))
		case "n1":
			w.Write([]byte(`{"lines":[{"at":"2026-12-05T10:00:01Z","message":"two"}],"next":null}`))
		}
	}
	h.wantExit(h.run("logs", "orders", "--since", "1h", "--limit", "50"), exitOK)
	if h.stdout.String() != "2026-12-05T10:00:00Z one\n2026-12-05T10:00:01Z two\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	reqs := h.requests()
	q0, _ := url.ParseQuery(reqs[0].RawQuery)
	q1, _ := url.ParseQuery(reqs[1].RawQuery)
	if q0.Get("since") != "1h" || q0.Get("limit") != "50" || q1.Get("next") != "n1" || q1.Get("since") != "" {
		t.Fatalf("queries %q %q", reqs[0].RawQuery, reqs[1].RawQuery)
	}
	h.wantExit(h.run("logs", "orders", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"lines":[{"at":"2026-12-05T10:00:00Z","message":"one"},{"at":"2026-12-05T10:00:01Z","message":"two"}],"next":null}` {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("logs", "orders", "--limit", "5000"), exitUsage)
}

func TestLogsFollowPollsWithNextThenFromTheLastLine(t *testing.T) {
	h := newHarness(t)
	var queries []url.Values
	pages := []string{
		`{"lines":[{"at":"2026-12-05T10:00:00Z","message":"a"},{"at":"2026-12-05T10:00:01.5Z","message":"b"}],"next":"n1"}`,
		`{"lines":[{"at":"2026-12-05T10:00:02Z","message":"c"}],"next":null}`,
		// A poll from the last line's time answers that line again, plus new ones.
		`{"lines":[{"at":"2026-12-05T10:00:02Z","message":"c"},{"at":"2026-12-05T10:00:02Z","message":"c2"},{"at":"2026-12-05T10:00:03Z","message":"d"}],"next":null}`,
		`{"lines":[],"next":null}`,
		`{"lines":[{"at":"2026-12-05T10:00:03Z","message":"d"},{"at":"2026-12-05T10:00:04Z","message":"e"}],"next":null}`,
	}
	h.routes["GET /v1/functions/orders/logs"] = func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		i := len(queries) - 1
		if i >= len(pages) {
			i = len(pages) - 1
		}
		w.Write([]byte(pages[i]))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sleeps := 0
	h.app.sleep = func(c context.Context, _ time.Duration) error {
		sleeps++
		if sleeps == 4 { // bounded: stop as Ctrl-C would
			cancel()
		}
		return c.Err()
	}
	h.wantExit(h.runCtx(ctx, "logs", "orders", "-f", "--since", "5m"), exitOK)
	want := []string{"a", "b", "c", "c2", "d", "e"}
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(h.stdout.String()), "\n") {
		got = append(got, l[strings.LastIndex(l, " ")+1:])
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("printed %v, want %v\n%s", got, want, h.stdout.String())
	}
	if queries[0].Get("since") != "5m" || queries[1].Get("next") != "n1" || queries[2].Get("since") != "2026-12-05T10:00:02Z" ||
		queries[3].Get("since") != "2026-12-05T10:00:03Z" {
		t.Fatalf("queries %v", queries)
	}
	if len(queries) != 5 {
		t.Fatalf("%d requests", len(queries))
	}
}
