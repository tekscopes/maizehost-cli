package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const alertList = `{"alerts":[` +
	`{"alertId":"a-1","name":"Checkout errors","metric":"errors","threshold":5,"windowMin":15,"emails":["ops@example.com","dev@example.com"],"webhookUrl":"https://hooks.example.com/x","status":"ACTIVE","state":"FIRING","lastValue":7,"lastFiredAt":"2026-12-06T10:05:00Z"},` +
	`{"alertId":"a-2","name":"Slow","metric":"duration_p95","threshold":1500.5,"windowMin":60,"emails":[],"webhookUrl":null,"status":"PAUSED","state":"OK","lastValue":null,"lastFiredAt":null}]}`

func TestAlertsList(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions/orders/alerts", 200, alertList)
	h.wantExit(h.run("alerts", "list", "orders"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"ID", "RULE", "a-1", "Checkout errors", "errors >= 5 in 15 min", "FIRING", "2 emails, webhook",
		"a-2", "duration_p95 >= 1500.5 ms in 60 min", "PAUSED", "never", "owner only"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}

	h.wantExit(h.run("alerts", "list", "orders", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != alertList {
		t.Fatalf("json %q", h.stdout.String())
	}

	h.handle("GET", "/v1/functions/empty/alerts", 200, `{"alerts":[]}`)
	h.wantExit(h.run("alerts", "list", "empty"), exitOK)
	if !strings.Contains(h.stdout.String(), "empty has no alerts yet") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

func TestAlertsCreateSendsTheBodyAndPrintsTheSecretOnce(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/functions/orders/alerts", 201,
		`{"alertId":"a-9","name":"5 or more errors in 15 minutes","metric":"errors","threshold":5,"windowMin":15,"webhookSecret":"whsec_ABCDEFGHIJKLMNOPQRSTUVWXYZ012345"}`)
	h.wantExit(h.run("alerts", "create", "orders", "--metric", "errors", "--threshold", "5", "--window", "15",
		"--email", "ops@example.com", "--email", "a@b.co, c@d.co", "--webhook", "https://hooks.example.com/alerts"), exitOK)

	reqs := h.requests()
	var body map[string]any
	if err := json.Unmarshal(reqs[len(reqs)-1].Body, &body); err != nil {
		t.Fatal(err)
	}
	if body["metric"] != "errors" || body["threshold"] != 5.0 || body["windowMin"] != 15.0 || body["webhookUrl"] != "https://hooks.example.com/alerts" {
		t.Fatalf("body %v", body)
	}
	if emails := body["emails"].([]any); len(emails) != 3 || emails[0] != "ops@example.com" || emails[2] != "c@d.co" {
		t.Fatalf("emails %v", body["emails"])
	}
	if _, sent := body["name"]; sent {
		t.Fatalf("name sent though not given: %v", body)
	}
	// The secret alone on stdout, the note on stderr.
	if h.stdout.String() != "whsec_ABCDEFGHIJKLMNOPQRSTUVWXYZ012345\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	if !strings.Contains(h.stderr.String(), "Alert a-9 made on orders") || !strings.Contains(h.stderr.String(), "shown only this once") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	if strings.Contains(h.stderr.String(), "whsec_") {
		t.Fatalf("the secret was printed on stderr: %q", h.stderr.String())
	}

	// Without a webhook: one line, no secret; the window left to the default.
	h.handle("POST", "/v1/functions/orders/alerts", 201, `{"alertId":"a-10","name":"Rate","metric":"error_rate","threshold":2.5,"windowMin":15}`)
	h.wantExit(h.run("alerts", "create", "orders", "--metric", "error_rate", "--threshold", "2.5", "--name", "Rate"), exitOK)
	if h.stdout.String() != "✓ Alert a-10 made on orders: Rate\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	reqs = h.requests()
	if string(reqs[len(reqs)-1].Body) != `{"metric":"error_rate","name":"Rate","threshold":2.5}` {
		t.Fatalf("body %s", reqs[len(reqs)-1].Body)
	}

	// --json: the answer as it came, the secret in it.
	h.wantExit(h.run("alerts", "create", "orders", "--metric", "errors", "--threshold", "1", "--json"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), `{"alertId":"a-10"`) {
		t.Fatalf("json %q", h.stdout.String())
	}
}

func TestAlertsCreateRefusesBeforeCalling(t *testing.T) {
	h := newHarness(t)
	for _, args := range [][]string{
		{"alerts", "create", "orders", "--threshold", "5"},
		{"alerts", "create", "orders", "--metric", "latency", "--threshold", "5"},
		{"alerts", "create", "orders", "--metric", "errors"},
		{"alerts", "create", "orders", "--metric", "errors", "--threshold", "0"},
		{"alerts", "create", "orders", "--metric", "errors", "--threshold", "5", "--window", "10"},
		{"alerts", "create", "orders", "--metric", "errors", "--threshold", "5", "--webhook", "http://hooks.example.com"},
		{"alerts", "create", "--metric", "errors", "--threshold", "5"},
		{"alerts", "create", "orders", "--metric", "errors", "--threshold", "5", "--yes"},
		{"alerts", "list"},
		{"alerts", "list", "orders", "--metric", "errors"},
		{"alerts", "delete", "orders"},
		{"alerts", "test", "orders"},
		{"alerts", "frob", "orders"},
		{"alerts"},
	} {
		h.wantExit(h.run(args...), exitUsage)
	}
	many := []string{"alerts", "create", "orders", "--metric", "errors", "--threshold", "5"}
	for i := 0; i < 11; i++ {
		many = append(many, "--email", "u"+string(rune('a'+i))+"@example.com")
	}
	h.wantExit(h.run(many...), exitUsage)
	if len(h.requests()) != 0 {
		t.Fatalf("called the API: %v", h.requests())
	}
}

func TestAlertsDeleteNeedsYes(t *testing.T) {
	h := newHarness(t)
	h.handle("DELETE", "/v1/functions/orders/alerts/a-1", 204, "")
	h.wantExit(h.run("alerts", "delete", "orders", "a-1"), exitUsage)
	if !strings.Contains(h.stderr.String(), "--yes") || len(h.requests()) != 0 {
		t.Fatalf("stderr %q, requests %v", h.stderr.String(), h.requests())
	}
	h.wantExit(h.run("alerts", "delete", "orders", "a-1", "--yes"), exitOK)
	if h.stdout.String() != "✓ Deleted alert a-1 of orders\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("alerts", "delete", "orders", "a-1", "--yes", "--json"), exitOK)
	if h.stdout.String() != `{"alertId":"a-1","deleted":true,"function":"orders"}`+"\n" {
		t.Fatalf("json %q", h.stdout.String())
	}
}

func TestAlertsTest(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/functions/orders/alerts/a-1/test", 200,
		`{"alertId":"a-1","state":"TEST","emailsSent":2,"ownerNotified":true,"webhook":{"delivered":true,"status":200,"attempts":1,"reason":null}}`)
	h.wantExit(h.run("alerts", "test", "orders", "a-1"), exitOK)
	if h.stdout.String() != "✓ Test sent for alert a-1 of orders: 2 emails, the owner's notice, the webhook (200)\n" {
		t.Fatalf("stdout %q", h.stdout.String())
	}

	h.handle("POST", "/v1/functions/orders/alerts/a-1/test", 200,
		`{"alertId":"a-1","state":"TEST","emailsSent":0,"ownerNotified":true,"webhook":{"delivered":false,"status":500,"attempts":2,"reason":"The webhook answered 500."}}`)
	h.wantExit(h.run("alerts", "test", "orders", "a-1"), exitFailed)
	if !strings.Contains(h.stderr.String(), "The webhook didn't take the test: The webhook answered 500.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("alerts", "test", "orders", "a-1", "--json"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), `{"alertId":"a-1","state":"TEST"`) {
		t.Fatalf("json %q", h.stdout.String())
	}

	h.handle("POST", "/v1/functions/orders/alerts/a-2/test", 404, `{"error":{"code":"not_found","message":"There's no alert a-2 on orders."}}`)
	h.wantExit(h.run("alerts", "test", "orders", "a-2"), exitFailed)
	if !strings.Contains(h.stderr.String(), "There's no alert a-2 on orders.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestAlertsInHelp(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("--help"), exitOK)
	if !strings.Contains(h.stdout.String(), "alerts") {
		t.Fatalf("help %q", h.stdout.String())
	}
	h.wantExit(h.run("alerts", "--help"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "Usage: maizehost alerts list <function>") {
		t.Fatalf("alerts help %q", h.stdout.String())
	}
}
