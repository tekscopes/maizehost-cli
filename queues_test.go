package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const workerYAML = `function: orders-worker
runtime: nodejs20
handler: index.handler
region: lagos
trigger:
  queue: { name: orders, batchSize: 5 }
queues:
  orders:
    visibilityTimeout: 90
  audit: {}
`

const (
	ordersMade    = `{"name":"orders","created":true,"changed":false,"queue":{}}`
	auditSame     = `{"name":"audit","created":false,"changed":false,"queue":{}}`
	workerLive    = `{"deployId":"d-2","function":"orders-worker","version":1,"status":"LIVE","url":null,"unchanged":false}`
	ordersDetails = `{"name":"orders","id":"q-1","region":"lagos","regionName":"Lagos","visibilityTimeoutSec":90,"retentionHours":96,` +
		`"maxReceives":5,"status":"ACTIVE","functions":["orders-worker"],"messages":12,"inFlight":3,"held":2,"processed24h":400,"failed24h":7}`
)

func TestDeployMakesQueuesBeforeTheFunction(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", workerYAML)
	h.write("index.js", "x")
	h.handle("PUT", "/v1/queues/orders", 201, ordersMade)
	h.handle("PUT", "/v1/queues/audit", 200, auditSame)
	h.handle("POST", "/v1/functions/orders-worker/deploy", 201, workerLive)

	h.wantExit(h.run("deploy"), exitOK)
	want := "✓ Queue orders made\n✓ Queue audit unchanged\n✓ orders-worker version 1 is live\n"
	if h.stdout.String() != want {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	reqs := h.requests()
	if len(reqs) != 3 || reqs[0].Path != "/v1/queues/orders" || reqs[1].Path != "/v1/queues/audit" || reqs[2].Path != "/v1/functions/orders-worker/deploy" {
		t.Fatalf("requests %v", reqs)
	}
	// Only what the file gives, and the function's region for a queue that's made.
	if string(reqs[0].Body) != `{"region":"lagos","visibilityTimeoutSec":90}` || string(reqs[1].Body) != `{"region":"lagos"}` {
		t.Fatalf("queue bodies %s %s", reqs[0].Body, reqs[1].Body)
	}
	if !strings.Contains(string(reqs[2].Body), `"trigger":"queue","queue":{"name":"orders","batchSize":5}`) {
		t.Fatalf("deploy settings %s", reqs[2].Body)
	}

	h.wantExit(h.run("deploy", "--json"), exitOK)
	var out map[string]any
	if err := json.Unmarshal(h.stdout.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	qs, _ := json.Marshal(out["queues"])
	if string(qs) != `[{"changed":false,"created":true,"name":"orders"},{"changed":false,"created":false,"name":"audit"}]` || out["function"] != "orders-worker" {
		t.Fatalf("json %s", h.stdout.String())
	}
}

func TestARefusedQueueStopsTheDeploy(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", workerYAML)
	h.write("index.js", "x")
	h.handle("PUT", "/v1/queues/orders", 200, ordersMade)
	h.handle("PUT", "/v1/queues/audit", 400, `{"error":{"code":"limit_reached","message":"You can have up to 20 queues."}}`)

	h.wantExit(h.run("deploy"), exitFailed)
	if !strings.Contains(h.stderr.String(), "✗ Queue audit: You can have up to 20 queues.") ||
		!strings.Contains(h.stderr.String(), "Applied before it: orders. The queues after it, the function and the APIs weren't tried.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	for _, r := range h.requests() {
		if strings.Contains(r.Path, "/functions/") {
			t.Fatalf("the function was deployed: %v", r)
		}
	}
	h.wantExit(h.run("deploy", "--json"), exitFailed)
	if !strings.Contains(h.stdout.String(), `"queue":"audit"`) || !strings.Contains(h.stdout.String(), `"applied":["orders"]`) {
		t.Fatalf("json %s", h.stdout.String())
	}
}

func TestDeployOnlyQueuesAndDryRun(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", workerYAML)
	h.write("index.js", "x")
	h.handle("PUT", "/v1/queues/orders", 200, `{"name":"orders","created":false,"changed":true}`)
	h.handle("PUT", "/v1/queues/audit", 200, auditSame)
	h.wantExit(h.run("deploy", "--only", "queues"), exitOK)
	if h.stdout.String() != "✓ Queue orders updated\n✓ Queue audit unchanged\n" || len(h.requests()) != 2 {
		t.Fatalf("stdout %q requests %v", h.stdout.String(), h.requests())
	}

	before := len(h.requests())
	h.wantExit(h.run("deploy", "--dry-run"), exitOK)
	if !strings.Contains(h.stdout.String(), "Queue orders · visibility timeout 90 s (the rest: as it is, or the defaults when made)") ||
		!strings.Contains(h.stdout.String(), "checked 2 queues and 0 APIs") || len(h.requests()) != before {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	h.write("maizehost.yaml", ordersYAML)
	h.wantExit(h.run("deploy", "--only", "queues"), exitUsage)
	if !strings.Contains(h.stderr.String(), "has no queues: to apply") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestQueuesCommands(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/queues", 200, `{"queues":[{"name":"orders","visibilityTimeoutSec":90,"retentionHours":96,"maxReceives":5,"functions":["orders-worker"]}]}`)
	h.wantExit(h.run("queues", "list"), exitOK)
	if !strings.Contains(h.stdout.String(), "orders") || !strings.Contains(h.stdout.String(), "90 s") || !strings.Contains(h.stdout.String(), "orders-worker") {
		t.Fatalf("list %q", h.stdout.String())
	}

	h.handle("GET", "/v1/queues/orders", 200, ordersDetails)
	h.wantExit(h.run("queues", "show", "orders"), exitOK)
	for _, s := range []string{"Lagos", "Waiting", "12", "Being handled", "Held", "400 handled, 7 failed", "2 messages are held. Fix the function, then run maizehost queues redrive orders."} {
		if !strings.Contains(h.stdout.String(), s) {
			t.Fatalf("show: no %q in %q", s, h.stdout.String())
		}
	}

	h.handle("POST", "/v1/queues", 201, `{"name":"jobs"}`)
	h.wantExit(h.run("queues", "create", "jobs", "--visibility-timeout", "0", "--max-receives", "9"), exitOK)
	reqs := h.requests()
	if last := reqs[len(reqs)-1]; string(last.Body) != `{"maxReceives":9,"name":"jobs","visibilityTimeoutSec":0}` {
		t.Fatalf("create body %s", last.Body)
	}
	h.wantExit(h.run("queues", "create", "jobs", "--max-receives", "51"), exitUsage)
	h.wantExit(h.run("queues", "create", "Jobs"), exitUsage)
	h.wantExit(h.run("queues", "show", "orders", "--yes"), exitUsage)

	h.handle("POST", "/v1/queues/orders/messages", 200, `{"sent":1,"ids":["m-1"]}`)
	h.wantExit(h.run("queues", "send", "orders", "--body", `{"orderId":7}`, "--delay", "5"), exitOK)
	reqs = h.requests()
	if last := reqs[len(reqs)-1]; string(last.Body) != `{"body":"{\"orderId\":7}","delaySec":5}` || h.stdout.String() != "✓ Sent to orders · m-1\n" {
		t.Fatalf("send body %s stdout %q", last.Body, h.stdout.String())
	}
	h.app.stdin = strings.NewReader("from a pipe\n")
	h.wantExit(h.run("queues", "send", "orders"), exitOK)
	reqs = h.requests()
	if last := reqs[len(reqs)-1]; string(last.Body) != `{"body":"from a pipe"}` {
		t.Fatalf("stdin body %s", last.Body)
	}
	h.write("msg.json", `{"a":1}`)
	h.wantExit(h.run("queues", "send", "orders", "--file", h.dir+"/msg.json"), exitOK)
	h.app.stdin = strings.NewReader("")
	h.wantExit(h.run("queues", "send", "orders"), exitUsage)
	h.wantExit(h.run("queues", "send", "orders", "--body", "x", "--delay", "901"), exitUsage)

	h.handle("POST", "/v1/queues/orders/redrive", 200, `{"name":"orders","held":2,"moving":true}`)
	h.wantExit(h.run("queues", "redrive", "orders"), exitOK)
	if h.stdout.String() != "✓ Moving 2 held messages back to orders\n" {
		t.Fatalf("redrive %q", h.stdout.String())
	}

	h.handle("POST", "/v1/queues/orders/purge", 200, `{"name":"orders","purged":true}`)
	n := len(h.requests())
	h.wantExit(h.run("queues", "purge", "orders"), exitUsage)
	h.handle("DELETE", "/v1/queues/orders", 204, ``)
	h.wantExit(h.run("queues", "delete", "orders"), exitUsage)
	if len(h.requests()) != n {
		t.Fatal("purge or delete without --yes reached the API")
	}
	h.wantExit(h.run("queues", "purge", "orders", "--yes"), exitOK)
	h.wantExit(h.run("queues", "delete", "orders", "--yes", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != `{"deleted":true,"queue":"orders"}` {
		t.Fatalf("delete json %q", h.stdout.String())
	}

	h.handle("DELETE", "/v1/queues/busy", 400, `{"error":{"code":"invalid_request","message":"Detach it from orders-worker first: that function runs on this queue."}}`)
	h.wantExit(h.run("queues", "delete", "busy", "--yes"), exitFailed)
	if !strings.Contains(h.stderr.String(), "Detach it from orders-worker first") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("queues", "frobnicate", "x"), exitUsage)
	h.wantExit(h.run("queues"), exitUsage)
}
