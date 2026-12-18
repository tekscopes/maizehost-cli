package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const shopYAML = `function: orders-read
runtime: nodejs20
handler: index.handler
apis:
  shop:
    name: Shop API
    rateLimit: 100
    cors: { allowOrigins: [https://shop.example], allowCredentials: false }
    ipAllow: [41.58.0.0/16]
    routes:
      "GET /orders/{id}": { auth: key }
      "POST /orders": { function: orders-create, auth: jwt, scopes: [orders:write] }
      "GET /v2/orders/{id}": { target: 3, staging: live, rateLimit: 20 }
  admin-api:
    cors: null
    routes: {}
`

const shopBody = `{"cors":{"allowOrigins":["https://shop.example"],"allowCredentials":false},"ipAllow":["41.58.0.0/16"],"name":"Shop API","rateLimitRps":100,"routes":[` +
	`{"method":"GET","path":"/orders/{id}","function":"orders-read","target":"live","stagingTarget":null,"auth":"key","scopes":[],"rateLimitRps":null},` +
	`{"method":"POST","path":"/orders","function":"orders-create","target":"live","stagingTarget":null,"auth":"jwt","scopes":["orders:write"],"rateLimitRps":null},` +
	`{"method":"GET","path":"/v2/orders/{id}","function":"orders-read","target":3,"stagingTarget":"live","auth":"none","scopes":[],"rateLimitRps":20}]}`

const (
	shopMade      = `{"slug":"shop","url":"https://shop.fn.maizehost.com","stagingUrl":"https://staging-shop.fn.maizehost.com","created":true,"changes":{"added":3,"updated":0,"removed":0,"settings":true},"api":{}}`
	adminSame     = `{"slug":"admin-api","url":"https://admin-api.fn.maizehost.com","created":false,"changes":{"added":0,"updated":0,"removed":0,"settings":false},"api":{}}`
	adminSomeDone = `{"slug":"admin-api","url":"https://admin-api.fn.maizehost.com","created":false,"changes":{"added":0,"updated":1,"removed":2,"settings":false},"api":{}}`
)

func TestDeployFunctionThenEachAPI(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", shopYAML)
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders-read/deploy", 200, strings.ReplaceAll(deployed, `"orders"`, `"orders-read"`))
	h.handle("PUT", "/v1/apis/shop", 201, shopMade)
	h.handle("PUT", "/v1/apis/admin-api", 200, adminSame)

	h.wantExit(h.run("deploy"), exitOK)
	want := "✓ orders-read version 7 is live · https://7k3x9p2mqa.fn.maizehost.com\n" +
		"✓ API shop made · https://shop.fn.maizehost.com · 3 routes added, settings changed\n" +
		"✓ API admin-api unchanged\n"
	if h.stdout.String() != want {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	reqs := h.requests()
	if len(reqs) != 3 || reqs[0].Path != "/v1/functions/orders-read/deploy" || reqs[1].Path != "/v1/apis/shop" || reqs[2].Path != "/v1/apis/admin-api" {
		t.Fatalf("requests %v", reqs)
	}
	if string(reqs[1].Body) != shopBody {
		t.Fatalf("shop body\n%s\nwant\n%s", reqs[1].Body, shopBody)
	}
	// Left out keeps (not sent), null clears (sent as null), routes always.
	if string(reqs[2].Body) != `{"cors":null,"routes":[]}` {
		t.Fatalf("admin body %s", reqs[2].Body)
	}
	if reqs[1].Header.Get("Authorization") != "Bearer "+testToken || reqs[1].Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", reqs[1].Header)
	}
	if !strings.Contains(h.stderr.String(), "Applying API shop…") {
		t.Fatalf("stderr %q", h.stderr.String())
	}

	// Some changes, not made: the counts after the first say only what happened.
	h.handle("PUT", "/v1/apis/admin-api", 200, adminSomeDone)
	h.wantExit(h.run("deploy", "--only", "apis"), exitOK)
	if !strings.HasSuffix(h.stdout.String(), "✓ API admin-api · https://admin-api.fn.maizehost.com · 1 route updated, 2 removed\n") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestDeployJSONWithAPIs(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", shopYAML)
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders-read/deploy", 200, deployed)
	h.handle("PUT", "/v1/apis/shop", 201, strings.Replace(shopMade, `"created":true`, `"created":false`, 1)) // 201 alone says made
	h.handle("PUT", "/v1/apis/admin-api", 200, adminSame)
	h.wantExit(h.run("deploy", "--json"), exitOK)
	want := `{"function":"orders","version":7,"url":"https://7k3x9p2mqa.fn.maizehost.com","deployId":"d-1","unchanged":false,"apis":[` +
		`{"slug":"shop","url":"https://shop.fn.maizehost.com","created":true,"changes":{"added":3,"updated":0,"removed":0,"settings":true}},` +
		`{"slug":"admin-api","url":"https://admin-api.fn.maizehost.com","created":false,"changes":{"added":0,"updated":0,"removed":0,"settings":false}}]}` + "\n"
	if h.stdout.String() != want {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

const apisOnlyYAML = `apis:
  shop:
    routes:
      "GET /orders/{id}": { function: orders-read }
`

func TestDeployAPIsOnlyFile(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", apisOnlyYAML) // no code at all: nothing is packed
	h.handle("PUT", "/v1/apis/shop", 200, `{"slug":"shop","url":"https://shop.fn.maizehost.com","created":false,"changes":{"added":0,"updated":1,"removed":0,"settings":false}}`)
	h.wantExit(h.run("deploy", "--json"), exitOK)
	want := `{"function":null,"version":null,"url":null,"deployId":null,"unchanged":null,"apis":[{"slug":"shop","url":"https://shop.fn.maizehost.com","created":false,"changes":{"added":0,"updated":1,"removed":0,"settings":false}}]}` + "\n"
	if h.stdout.String() != want {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	if reqs := h.requests(); len(reqs) != 1 || reqs[0].Method != "PUT" {
		t.Fatalf("requests %v", reqs)
	}
	if strings.Contains(h.stderr.String(), "Packing") {
		t.Fatalf("packed for an APIs-only file: %q", h.stderr.String())
	}
	h.wantExit(h.run("deploy", "--only", "function"), exitUsage)
	if !strings.Contains(h.stderr.String(), "has no function to deploy") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	// A route with no function, in a file with no function, is refused before anything is called.
	h.write("maizehost.yaml", "apis:\n  shop:\n    routes:\n      GET /a: {}\n")
	before := len(h.requests())
	h.wantExit(h.run("deploy"), exitUsage)
	if !strings.Contains(h.stderr.String(), `maizehost.yaml line 4: apis.shop.routes."GET /a" needs function`) || len(h.requests()) != before {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDeployOnly(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", shopYAML)
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders-read/deploy", 200, deployed)
	h.handle("PUT", "/v1/apis/shop", 200, shopMade)
	h.handle("PUT", "/v1/apis/admin-api", 200, adminSame)

	h.wantExit(h.run("deploy", "--only", "function", "--json"), exitOK)
	if reqs := h.requests(); len(reqs) != 1 || reqs[0].Method != "POST" || !strings.HasSuffix(h.stdout.String(), `"apis":[]}`+"\n") {
		t.Fatalf("requests %v stdout %q", reqs, h.stdout.String())
	}
	h.wantExit(h.run("deploy", "--only", "apis"), exitOK)
	reqs := h.requests()
	if len(reqs) != 3 || reqs[1].Method != "PUT" || reqs[2].Method != "PUT" || strings.Contains(h.stdout.String(), "orders") {
		t.Fatalf("requests %v stdout %q", reqs, h.stdout.String())
	}
	h.wantExit(h.run("deploy", "--only", "everything"), exitUsage)
	if !strings.Contains(h.stderr.String(), "--only is function, apis, queues, databases or containers") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.write("maizehost.yaml", ordersYAML)
	h.wantExit(h.run("deploy", "--only", "apis"), exitUsage)
	if !strings.Contains(h.stderr.String(), "has no apis: to apply") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDeployStopsAtTheFirstRefusedAPI(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", shopYAML+"  third-api:\n    routes: {}\n")
	h.write("index.js", "x")
	h.handle("POST", "/v1/functions/orders-read/deploy", 200, deployed)
	h.handle("PUT", "/v1/apis/shop", 200, shopMade)
	h.handle("PUT", "/v1/apis/admin-api", 400, `{"error":{"code":"invalid_request","message":"No function named orders-old in this tenant (route GET /x)."}}`)
	h.handle("PUT", "/v1/apis/third-api", 200, adminSame)

	h.wantExit(h.run("deploy"), exitFailed)
	if !strings.Contains(h.stdout.String(), "✓ API shop made") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	errs := h.stderr.String()
	if !strings.Contains(errs, "✗ API admin-api: No function named orders-old in this tenant (route GET /x).\n") ||
		!strings.Contains(errs, "Applied before it: shop. The APIs after it weren't tried.") || strings.Contains(errs, "deploy d-") {
		t.Fatalf("stderr %q", errs)
	}
	for _, r := range h.requests() {
		if r.Path == "/v1/apis/third-api" {
			t.Fatal("an API after the refused one was tried")
		}
	}

	h.wantExit(h.run("deploy", "--json"), exitFailed)
	var out struct {
		Error struct {
			Code     string          `json:"code"`
			Message  string          `json:"message"`
			API      string          `json:"api"`
			Applied  []string        `json:"applied"`
			Deployed json.RawMessage `json:"deployed"`
			DeployID *string         `json:"deployId"`
		} `json:"error"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	e := out.Error
	if e.Code != "invalid_request" || e.API != "admin-api" || strings.Join(e.Applied, ",") != "shop" || e.DeployID != nil ||
		!strings.HasPrefix(e.Message, "API admin-api: No function named") || !strings.Contains(string(e.Deployed), `"version":7`) {
		t.Fatalf("error %+v %s", e, e.Deployed)
	}

	// The first API refused: none applied.
	h.handle("PUT", "/v1/apis/shop", 409, `{"error":{"code":"conflict","message":"The address shop is taken."}}`)
	h.wantExit(h.run("deploy", "--only", "apis"), exitFailed)
	if !strings.Contains(h.stderr.String(), "✗ API shop: The address shop is taken.") || !strings.Contains(h.stderr.String(), "No API was applied.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDryRunPrintsTheAPIsPlan(t *testing.T) {
	h := newHarness(t)
	delete(h.env, "MAIZEHOST_TOKEN")
	h.write("maizehost.yaml", shopYAML)
	h.write("index.js", "x")
	h.wantExit(h.run("deploy", "--dry-run"), exitOK)
	if len(h.requests()) != 0 {
		t.Fatal("dry run called the API")
	}
	out := h.stdout.String()
	for _, want := range []string{
		"API shop · 3 routes (the whole set: routes not listed are removed)",
		"  POST  /orders ",
		"orders-create",
		"jwt orders:write",
		"3 (staging live)",
		"20/s",
		"  sets: name, rateLimit, cors, ipAllow\n",
		"  keeps as they are: ipDeny, jwt\n",
		"API admin-api · 0 routes",
		"  clears: cors\n",
		"✓ maizehost.yaml is fine. Built .maizehost/build.zip (1 file, ",
		"and checked 2 APIs. Nothing was deployed.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("dry run lacks %q:\n%s", want, out)
		}
	}
	h.wantExit(h.run("deploy", "--dry-run", "--json"), exitOK)
	var res struct {
		Function string `json:"function"`
		APIs     []struct {
			Slug string          `json:"slug"`
			Body json.RawMessage `json:"body"`
		} `json:"apis"`
	}
	if err := json.Unmarshal(h.stdout.Bytes(), &res); err != nil || res.Function != "orders-read" || len(res.APIs) != 2 || string(res.APIs[0].Body) != shopBody {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	h2 := newHarness(t)
	h2.write("maizehost.yaml", apisOnlyYAML)
	h2.wantExit(h2.run("deploy", "--dry-run"), exitOK)
	if !strings.HasSuffix(h2.stdout.String(), "✓ maizehost.yaml is fine: checked 1 API. Nothing was applied.\n") {
		t.Fatalf("stdout %q", h2.stdout.String())
	}
	if _, err := os.Stat(filepath.Join(h2.dir, ".maizehost", "build.zip")); !os.IsNotExist(err) {
		t.Fatal("built a zip for an APIs-only file")
	}
	h2.wantExit(h2.run("deploy", "--dry-run", "--json"), exitOK)
	if !strings.HasPrefix(h2.stdout.String(), `{"apis":[{"body":{"routes":[`) || !strings.Contains(h2.stdout.String(), `"function":null`) {
		t.Fatalf("stdout %q", h2.stdout.String())
	}
}

func TestAPIsListShowDelete(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/apis", 200, `{"apis":[{"slug":"shop","name":"Shop API","status":"ACTIVE","url":"https://shop.fn.maizehost.com","stagingUrl":"https://staging-shop.fn.maizehost.com","routes":3,"updatedAt":"2026-12-05T10:00:00Z"}]}`)
	h.wantExit(h.run("apis", "list"), exitOK)
	lines := strings.Split(strings.TrimSpace(h.stdout.String()), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "SLUG") || !strings.Contains(lines[1], "Shop API") || !strings.Contains(lines[1], " 3 ") {
		t.Fatalf("table:\n%s", h.stdout.String())
	}
	h.wantExit(h.run("apis", "list", "--json"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), `{"apis":[{"slug":"shop"`) {
		t.Fatalf("json %q", h.stdout.String())
	}
	h.handle("GET", "/v1/apis", 200, `{"apis":[]}`)
	h.wantExit(h.run("apis", "ls"), exitOK)
	if !strings.Contains(h.stdout.String(), "No APIs yet") {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	h.handle("GET", "/v1/apis/shop", 200, `{"slug":"shop","name":"Shop API","status":"ACTIVE","url":"https://shop.fn.maizehost.com","stagingUrl":"https://staging-shop.fn.maizehost.com",`+
		`"cors":{"allowOrigins":["https://shop.example"],"allowMethods":["GET"],"allowHeaders":[],"exposeHeaders":[],"allowCredentials":false,"maxAgeSec":600},`+
		`"ipAllow":[],"ipDeny":["10.0.0.0/8"],"jwt":null,"rateLimitRps":null,"routes":[`+
		`{"method":"GET","path":"/orders/{id}","function":"orders-read","target":"live","stagingTarget":"3","auth":"key","scopes":[],"rateLimitRps":20,"problem":null},`+
		`{"method":"POST","path":"/orders","function":null,"target":"live","stagingTarget":null,"auth":"none","scopes":[],"rateLimitRps":null,"problem":"Its function was deleted."}],"updatedAt":"2026-12-05T10:00:00Z"}`)
	h.wantExit(h.run("apis", "show", "shop"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"Staging URL", "https://staging-shop.fn.maizehost.com", "the platform's default", "https://shop.example", "any address", "10.0.0.0/8",
		"Sign-in tokens  off", "METHOD", "/orders/{id}", "orders-read", "20/s", "! POST /orders: Its function was deleted."} {
		if !strings.Contains(out, want) {
			t.Fatalf("show lacks %q:\n%s", want, out)
		}
	}

	h.routes["DELETE /v1/apis/shop"] = func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }
	before := len(h.requests())
	h.wantExit(h.run("apis", "delete", "shop"), exitUsage)
	if len(h.requests()) != before || !strings.Contains(h.stderr.String(), "--yes") {
		t.Fatal("delete without --yes called the API")
	}
	h.wantExit(h.run("apis", "delete", "shop", "--yes"), exitOK)
	if h.stdout.String() != "✓ Deleted API shop\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("apis", "delete", "--yes", "shop", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"api":"shop","deleted":true}` {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	h.wantExit(h.run("apis"), exitUsage)
	h.wantExit(h.run("apis", "show"), exitUsage)
	h.wantExit(h.run("apis", "frob"), exitUsage)
	h.wantExit(h.run("apis", "show", "shop", "--name", "x"), exitUsage)
	if !strings.Contains(h.stderr.String(), "maizehost apis show doesn't take -name") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("apis", "--help"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "Usage: maizehost apis list") {
		t.Fatalf("help %q", h.stdout.String())
	}
}

const apiKeyValue = "mzk_SECRETkeyvalue0123456789abcdefghij"

func TestAPIsKeys(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/apis/shop/keys", 200, `{"keys":[{"keyId":"k-1","name":"web","prefix":"mzk_SECR","quotaPerDay":10000,"rateLimitRps":null,"callsToday":42,"createdAt":"2026-12-01T00:00:00Z","lastUsedAt":null,"status":"ACTIVE"}]}`)
	h.wantExit(h.run("apis", "keys", "shop"), exitOK)
	out := h.stdout.String()
	if !strings.Contains(out, "k-1") || !strings.Contains(out, "10000") || !strings.Contains(out, "42") || !strings.Contains(out, "never") {
		t.Fatalf("keys:\n%s", out)
	}
	h.wantExit(h.run("apis", "keys", "list", "shop", "--json"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), `{"keys":[{"keyId":"k-1"`) {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	made := `{"keyId":"k-2","name":"ci","key":"` + apiKeyValue + `","prefix":"mzk_SECR","quotaPerDay":500,"rateLimitRps":5}`
	h.handle("POST", "/v1/apis/shop/keys", 201, made)
	h.wantExit(h.run("apis", "keys", "create", "shop", "--name", "ci", "--quota-per-day", "500", "--rate-limit", "5"), exitOK)
	if h.stdout.String() != apiKeyValue+"\n" {
		t.Fatalf("stdout should be the key alone: %q", h.stdout.String())
	}
	if strings.Contains(h.stderr.String(), apiKeyValue) || !strings.Contains(h.stderr.String(), "✓ Key ci (k-2) made for shop. It's shown only this once") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	reqs := h.requests()
	if string(reqs[len(reqs)-1].Body) != `{"name":"ci","quotaPerDay":500,"rateLimitRps":5}` {
		t.Fatalf("body %s", reqs[len(reqs)-1].Body)
	}
	h.wantExit(h.run("apis", "keys", "create", "shop", "--name", "ci", "--json"), exitOK)
	if strings.Count(h.stdout.String(), apiKeyValue) != 1 || h.stderr.String() != "" {
		t.Fatalf("--json should print the key once, on stdout: %q %q", h.stdout.String(), h.stderr.String())
	}
	if reqs := h.requests(); string(reqs[len(reqs)-1].Body) != `{"name":"ci"}` {
		t.Fatalf("body %s", reqs[len(reqs)-1].Body)
	}
	h.wantExit(h.run("apis", "keys", "create", "shop"), exitUsage)
	h.wantExit(h.run("apis", "keys", "create", "shop", "--name", "x", "--rate-limit", "-1"), exitUsage)
	h.wantExit(h.run("apis", "keys", "create", "--name", "x"), exitUsage)
	h.wantExit(h.run("apis", "keys", "shop", "--name", "x"), exitUsage)

	h.routes["DELETE /v1/apis/shop/keys/k-2"] = func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }
	h.wantExit(h.run("apis", "keys", "revoke", "shop", "k-2"), exitOK)
	if h.stdout.String() != "✓ Revoked key k-2 of shop\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("apis", "keys", "revoke", "shop", "k-2", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"api":"shop","keyId":"k-2","revoked":true}` {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("apis", "keys", "revoke", "shop"), exitUsage)
}

func TestAPIsUsage(t *testing.T) {
	h := newHarness(t)
	var queries []url.Values
	h.routes["GET /v1/apis/shop/usage"] = func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		switch r.URL.Query().Get("by") {
		case "route":
			w.Write([]byte(`{"from":"2026-12-01T00","to":"2026-12-05T23","by":"route","totals":{"calls":12,"errors":1,"throttled":2},"rows":[` +
				`{"method":"GET","path":"/orders/{id}","deleted":false,"calls":10,"errors":1,"throttled":2},{"method":"GET","path":"/old","deleted":true,"calls":2,"errors":0,"throttled":0}]}`))
		case "key":
			w.Write([]byte(`{"from":"a","to":"b","by":"key","totals":{"calls":3,"errors":0,"throttled":0},"rows":[{"keyId":"k-1","name":"web","prefix":"mzk_SECR","calls":2,"errors":0,"throttled":0},{"keyId":null,"calls":1,"errors":0,"throttled":0}]}`))
		default:
			w.Write([]byte(`{"from":"2026-11-29T00","to":"2026-12-05T14","by":"hour","totals":{"calls":5,"errors":0,"throttled":0},"rows":[{"hour":"2026-12-05T13","calls":5,"errors":0,"throttled":0}]}`))
		}
	}
	h.wantExit(h.run("apis", "usage", "shop"), exitOK)
	out := h.stdout.String()
	if !strings.HasPrefix(out, "shop · 2026-11-29T00 to 2026-12-05T14 (UTC) · by hour\n") || !strings.Contains(out, "2026-12-05T13") || !strings.Contains(out, "TOTAL") {
		t.Fatalf("usage:\n%s", out)
	}
	h.wantExit(h.run("apis", "usage", "shop", "--by", "route", "--from", "2026-12-01", "--to", "2026-12-05"), exitOK)
	out = h.stdout.String()
	if !strings.Contains(out, "GET /orders/{id}") || !strings.Contains(out, "GET /old (deleted)") {
		t.Fatalf("usage:\n%s", out)
	}
	if q := queries[1]; q.Get("by") != "route" || q.Get("from") != "2026-12-01" || q.Get("to") != "2026-12-05" {
		t.Fatalf("query %v", q)
	}
	if len(queries[0]) != 0 {
		t.Fatalf("defaults should send nothing: %v", queries[0])
	}
	h.wantExit(h.run("apis", "usage", "shop", "--by", "key"), exitOK)
	if !strings.Contains(h.stdout.String(), "web (mzk_SECR…)") || !strings.Contains(h.stdout.String(), "(no key)") {
		t.Fatalf("usage:\n%s", h.stdout.String())
	}
	h.wantExit(h.run("apis", "usage", "shop", "--json"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), `{"from":"2026-11-29T00"`) {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("apis", "usage", "shop", "--by", "day"), exitUsage)
}

func TestAPIsCommandsNeverPrintTheToken(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", apisOnlyYAML)
	echo := `{"error":{"code":"unauthorized","message":"Token ` + testToken + ` isn't valid."}}`
	for _, route := range []string{"GET /v1/apis", "GET /v1/apis/shop", "DELETE /v1/apis/shop", "GET /v1/apis/shop/keys", "POST /v1/apis/shop/keys",
		"DELETE /v1/apis/shop/keys/k-1", "GET /v1/apis/shop/usage", "PUT /v1/apis/shop"} {
		parts := strings.SplitN(route, " ", 2)
		h.handle(parts[0], parts[1], 401, echo)
	}
	for _, c := range [][]string{{"apis", "list"}, {"apis", "show", "shop"}, {"apis", "delete", "shop", "--yes"}, {"apis", "keys", "shop"},
		{"apis", "keys", "create", "shop", "--name", "x"}, {"apis", "keys", "revoke", "shop", "k-1"}, {"apis", "usage", "shop"}, {"deploy"}} {
		for _, extra := range [][]string{nil, {"--json"}, {"--token", testToken}} {
			args := append(append([]string{}, c...), extra...)
			h.wantExit(h.run(args...), exitFailed)
			if !strings.Contains(h.stdout.String()+h.stderr.String(), "mzh_…") {
				t.Fatalf("%v: the echoed token wasn't replaced: %q %q", args, h.stdout.String(), h.stderr.String())
			}
		}
	}
}
