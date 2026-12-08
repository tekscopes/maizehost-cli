package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// Caches (8 Dec 2026): maizehost cache against the /v1/caches contract.

const (
	sessionsCache = `{"cacheId":"c-1","name":"sessions","engine":"REDIS","engineLabel":"Redis","version":"7.1","planCode":"cache-small",` +
		`"plan":{"name":"Small","memoryGb":1.4},"region":"lagos","status":"AVAILABLE","host":"sessions-k2p9.cache.maizehost.com","port":6379,` +
		`"tls":true,"allowedCidrs":["203.0.113.7"],"connection":{"host":"sessions-k2p9.cache.maizehost.com","port":6379,"tls":true},` +
		`"connectionStrings":{"url":"rediss://default:<token>@sessions-k2p9.cache.maizehost.com:6379"},"createdAt":"2026-12-08T09:00:00Z"}`
	cacheQuoteJSON = `{"planCode":"cache-small","planName":"Small","memoryGb":1.4,"change":"CREATE","monthlyUsd":37.38,"frontMonthlyUsd":25.00,` +
		`"frontChargedNowUsd":19.35,"currency":"USD","chargedNowUsd":48.29,"nextChargeOn":"2027-01-01"}`
	cacheCreated = `{"cacheId":"c-1","name":"sessions","status":"PROVISIONING","host":"sessions-k2p9.cache.maizehost.com",` +
		`"token":"redis-Token-Once-1","tokenNote":"Copy this token now."}`
)

func TestCacheListAndPlans(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/caches", 200, `{"caches":[`+sessionsCache+`]}`)
	h.wantExit(h.run("cache", "list"), exitOK)
	for _, want := range []string{"sessions", "Redis 7.1", "cache-small", "AVAILABLE", "sessions-k2p9.cache.maizehost.com"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("list %q lacks %q", h.stdout.String(), want)
		}
	}
	h.handle("GET", "/v1/caches", 200, `{"caches":[]}`)
	h.wantExit(h.run("cache", "ls"), exitOK)
	if !strings.Contains(h.stdout.String(), "No caches yet") {
		t.Fatalf("empty %q", h.stdout.String())
	}
	h.handle("GET", "/v1/cache-plans", 200, `{"plans":[{"planCode":"cache-micro","name":"Micro","memoryGb":0.5,"monthlyPriceUsd":18.69}],"versions":["7.1"],"maxPerWorkspace":10}`)
	h.wantExit(h.run("cache", "plans"), exitOK)
	for _, want := range []string{"Redis (--version): 7.1", "cache-micro", "0.5 GB", "$18.69", "connection gateway", "At most 10 caches"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("plans %q lacks %q", h.stdout.String(), want)
		}
	}
	delete(h.routes, "GET /v1/caches")
	h.wantExit(h.run("cache", "list"), exitFailed)
	if !strings.Contains(h.stderr.String(), "doesn't offer caches yet") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestCacheCreateShowsTheGatewayAndNeedsYes(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/cache-quote", 200, cacheQuoteJSON)
	h.handle("GET", "/v1/my-ip", 200, `{"ip":"198.51.100.4"}`)
	h.handle("POST", "/v1/caches", 201, cacheCreated)

	h.wantExit(h.run("cache", "create", "sessions", "--plan", "cache-small", "--region", "lagos"), exitUsage)
	out := h.stdout.String()
	for _, want := range []string{"sessions: Redis, cache-small · $37.38 a month", "Connection gateway (shared by your caches in this region): $25.00 a month",
		"Together: $62.38 a month", "Pay now: $48.29, for the rest of this month", "Next charge on 2027-01-01"} {
		if !strings.Contains(out, want) {
			t.Fatalf("quote %q lacks %q", out, want)
		}
	}
	if !strings.Contains(h.stderr.String(), "Nothing was changed ($62.38 a month, $48.29 now). Run again with --yes to create it.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	if r := h.requests(); len(r) != 1 || r[0].RawQuery != "planCode=cache-small&region=lagos" {
		t.Fatalf("requests %+v", r)
	}

	h.reqs = nil
	h.wantExit(h.run("cache", "create", "sessions", "--plan", "cache-small", "--version", "7.1", "--yes"), exitOK)
	reqs := h.requests()
	if len(reqs) != 3 || reqs[2].Method != "POST" || reqs[2].Header.Get("Idempotency-Key") == "" ||
		string(reqs[2].Body) != `{"allowedCidrs":["198.51.100.4"],"name":"sessions","planCode":"cache-small","version":"7.1"}` {
		t.Fatalf("requests %+v body %s", reqs, reqs[len(reqs)-1].Body)
	}
	out = h.stdout.String()
	if !strings.Contains(out, "✓ Cache sessions created · PROVISIONING (setting up, up to 15 minutes) · sessions-k2p9.cache.maizehost.com") ||
		!strings.Contains(out, "Token: redis-Token-Once-1") {
		t.Fatalf("stdout %q", out)
	}

	h.reqs = nil
	h.wantExit(h.run("cache", "create", "sessions", "--plan", "cache-small", "--allow", "anywhere", "--yes", "--json"), exitOK)
	if r := h.requests(); len(r) != 2 || !strings.Contains(string(r[1].Body), `"allowedCidrs":[]`) || strings.TrimSpace(h.stdout.String()) != cacheCreated {
		t.Fatalf("requests %+v stdout %q", r, h.stdout.String())
	}

	for args, want := range map[string]string{
		"cache create":                                 "give the cache a name",
		"cache create Sessions --plan p":               "must be 3 to 40 lowercase letters",
		"cache create sessions":                        "give a plan",
		"cache create sessions --plan p --allow 1.2.3": "isn't an IPv4 address",
		"cache create sessions --plan p --remove":      "doesn't take --remove",
		"cache frob":                                   "unknown cache command",
		"cache show":                                   "give the cache's name or id",
		"cache list -- -n 2":                           "only maizehost cache connect",
		"cache token sessions":                         "Run again with --yes",
		"cache delete sessions --no-final-snapshot":    "No final snapshot is kept",
		"cache plan sessions":                          "give the new plan",
	} {
		h.reqs = nil
		code := h.run(strings.Fields(args)...)
		if code != exitUsage || !strings.Contains(h.stderr.String(), want) || len(h.requests()) != 0 {
			t.Fatalf("%s: exit %d, stderr %q, want %q, requests %d", args, code, h.stderr.String(), want, len(h.requests()))
		}
	}
}

func TestCacheShow(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/caches/sessions", 200, sessionsCache)
	h.wantExit(h.run("cache", "show", "sessions"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"Redis 7.1", "cache-small (1.4 GB)", "sessions-k2p9.cache.maizehost.com", "6379", "TLS", "203.0.113.7",
		"maizehost cache connect sessions", "rediss://default:<token>@sessions-k2p9.cache.maizehost.com:6379"} {
		if !strings.Contains(out, want) {
			t.Fatalf("show %q lacks %q", out, want)
		}
	}
	h.handle("GET", "/v1/caches/nope", 404, `{"error":{"code":"not_found","message":"There's no cache nope in this workspace."}}`)
	h.wantExit(h.run("cache", "show", "nope"), exitFailed)
	if !strings.Contains(h.stderr.String(), "There's no cache nope in this workspace.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestCacheConnect(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/caches/sessions", 200, sessionsCache)
	f := &fakeClient{}
	f.install(h)
	h.app.stdin = strings.NewReader("redis-Secret-2\nPING\n")
	h.wantExit(h.run("cache", "connect", "sessions", "--token-stdin", "--", "-n", "2"), exitOK)
	want := "--tls|--sni|sessions-k2p9.cache.maizehost.com|-h|sessions-k2p9.cache.maizehost.com|-p|6379|-n|2"
	if f.path != "/usr/bin/redis-cli" || strings.Join(f.args, "|") != want {
		t.Fatalf("ran %s %q", f.path, f.args)
	}
	if len(f.env) != 1 || f.env[0] != "REDISCLI_AUTH=redis-Secret-2" || f.stdinAfter != "PING\n" {
		t.Fatalf("env %q stdin left %q", f.env, f.stdinAfter)
	}
	if strings.Contains(h.stdout.String()+h.stderr.String(), "redis-Secret-2") {
		t.Fatal("the cache's token was printed")
	}

	// Without --token-stdin redis-cli asks for it, and nothing goes in its environment.
	h.app.stdin = strings.NewReader("")
	h.wantExit(h.run("cache", "connect", "sessions"), exitOK)
	if len(f.env) != 0 || f.args[len(f.args)-1] != "--askpass" {
		t.Fatalf("env %q args %q", f.env, f.args)
	}

	// No redis-cli: how to get it, and the address apps use, without any token.
	f.missing = true
	h.wantExit(h.run("cache", "connect", "sessions"), exitFailed)
	if s := h.stderr.String(); !strings.Contains(s, "redis-cli isn't installed") || !strings.Contains(s, "rediss://default:<token>@sessions-k2p9.cache.maizehost.com:6379") {
		t.Fatalf("stderr %q", s)
	}
	h.app.stdin = strings.NewReader("\n")
	h.wantExit(h.run("cache", "connect", "sessions", "--token-stdin"), exitUsage)
}

func TestCacheAllowPlanTokenDelete(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/caches/sessions", 200, sessionsCache)
	h.handle("GET", "/v1/my-ip", 200, `{"ip":"198.51.100.4"}`)
	h.handle("PUT", "/v1/caches/sessions/allowed-ips", 200, sessionsCache)
	h.wantExit(h.run("cache", "allow", "sessions", "me"), exitOK)
	reqs := h.requests()
	if last := reqs[len(reqs)-1]; last.Method != "PUT" || string(last.Body) != `{"allowedCidrs":["203.0.113.7","198.51.100.4"]}` {
		t.Fatalf("allow %s %s", last.Method, last.Body)
	}
	h.reqs = nil
	h.wantExit(h.run("cache", "allow", "sessions", "203.0.113.7", "--remove"), exitOK)
	reqs = h.requests()
	if last := reqs[len(reqs)-1]; string(last.Body) != `{"allowedCidrs":[]}` || !strings.Contains(h.stdout.String(), "the list is empty") {
		t.Fatalf("remove %s %q", last.Body, h.stdout.String())
	}
	h.wantExit(h.run("cache", "allow", "sessions", "192.0.2.1", "--remove"), exitFailed)

	h.handle("GET", "/v1/cache-quote", 200, `{"planCode":"cache-medium","change":"UP","monthlyUsd":75.92,"frontMonthlyUsd":0,"chargedNowUsd":20.00}`)
	h.handle("PUT", "/v1/caches/sessions/plan", 200, `{"cacheId":"c-1","name":"sessions","planCode":"cache-medium","status":"MODIFYING","applied":true,"chargedNowUsd":20.00}`)
	h.reqs = nil
	h.wantExit(h.run("cache", "plan", "sessions", "--plan", "cache-medium"), exitUsage)
	if out := h.stdout.String(); !strings.Contains(out, "sessions: cache-small → cache-medium (bigger) · $75.92 a month") || strings.Contains(out, "gateway") {
		t.Fatalf("plan quote %q", out)
	}
	if r := h.requests(); r[1].RawQuery != "cacheId=c-1&planCode=cache-medium" {
		t.Fatalf("quote query %q", r[1].RawQuery)
	}
	h.reqs = nil
	h.wantExit(h.run("cache", "plan", "sessions", "--plan", "cache-medium", "--yes"), exitOK)
	reqs = h.requests()
	if last := reqs[len(reqs)-1]; last.Method != "PUT" || string(last.Body) != `{"planCode":"cache-medium"}` || !strings.Contains(h.stdout.String(), "plan cache-medium") {
		t.Fatalf("plan %s %q", last.Body, h.stdout.String())
	}

	h.handle("POST", "/v1/caches/sessions/token", 200, `{"token":"new-Token-3","tokenNote":"Copy it now."}`)
	h.wantExit(h.run("cache", "token", "sessions", "--yes"), exitOK)
	if !strings.Contains(h.stdout.String(), "new-Token-3") {
		t.Fatalf("token %q", h.stdout.String())
	}

	h.handle("DELETE", "/v1/caches/sessions", 204, ``)
	h.reqs = nil
	h.wantExit(h.run("cache", "delete", "sessions", "--no-final-snapshot", "--yes", "--json"), exitOK)
	var ans map[string]any
	if r := h.requests(); r[0].RawQuery != "finalSnapshot=false" || json.Unmarshal(h.stdout.Bytes(), &ans) != nil || ans["deleted"] != true {
		t.Fatalf("delete %q %q", r[0].RawQuery, h.stdout.String())
	}
}

func TestHelpNamesEveryProduct(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("--help"), exitOK)
	out := h.stdout.String()
	if !strings.HasPrefix(out, "maizehost deploys and manages MaizeHost functions, containers, databases, storage and caches.") ||
		!strings.Contains(out, "storage") || !strings.Contains(out, "cache ") || !strings.Contains(out, "containers ") {
		t.Fatalf("help %q", out)
	}
	h.wantExit(h.run("storage", "--help"), exitOK)
	if !strings.Contains(h.stdout.String(), "maizehost storage cp") {
		t.Fatalf("storage help %q", h.stdout.String())
	}
}
