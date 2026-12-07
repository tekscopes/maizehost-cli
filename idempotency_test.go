package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/tekscopes/maizehost-cli/internal/api"
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// keysOn is the Idempotency-Key of each request to METHOD path, in order.
func keysOn(h *harness, method, path string) []string {
	var keys []string
	for _, r := range h.requests() {
		if r.Method == method && r.Path == path {
			keys = append(keys, r.Header.Get(api.IdempotencyHeader))
		}
	}
	return keys
}

func checkFresh(t *testing.T, keys []string, want int) {
	t.Helper()
	if len(keys) != want {
		t.Fatalf("%d requests, want %d", len(keys), want)
	}
	seen := map[string]bool{}
	for _, k := range keys {
		if !uuidV4.MatchString(k) {
			t.Fatalf("key %q is not a UUID", k)
		}
		if seen[k] {
			t.Fatalf("key %q sent by two invocations", k)
		}
		seen[k] = true
	}
}

func TestDeploySendsAFreshIdempotencyKeyEachTime(t *testing.T) {
	h := newHarness(t)
	h.write("maizehost.yaml", ordersYAML)
	h.write("index.js", "exports.handler = async () => ({})")
	h.handle("POST", "/v1/functions/orders/deploy", 201, deployed)

	h.wantExit(h.run("deploy"), exitOK)
	h.wantExit(h.run("deploy"), exitOK)
	checkFresh(t, keysOn(h, "POST", "/v1/functions/orders/deploy"), 2)
}

func TestLargeDeployStepsEachHaveTheirOwnKeyAndTheUploadNone(t *testing.T) {
	h := newHarness(t)
	h.app.multipartMax = 10
	h.write("maizehost.yaml", ordersYAML)
	h.write("index.js", strings.Repeat("x", 500))
	h.handle("POST", "/v1/functions/orders/uploads", 200, `{"uploadId":"c-1","uploadUrl":"`+h.server.URL+`/upload/v1/code/c-1?token=S","maxBytes":104857600}`)
	h.handle("PUT", "/upload/v1/code/c-1", 200, `{}`)
	h.handle("POST", "/v1/functions/orders/deploy", 200, deployed)

	h.wantExit(h.run("deploy"), exitOK)
	uploads := keysOn(h, "POST", "/v1/functions/orders/uploads")
	deploys := keysOn(h, "POST", "/v1/functions/orders/deploy")
	checkFresh(t, append(uploads, deploys...), 2)
	if put := keysOn(h, "PUT", "/upload/v1/code/c-1"); len(put) != 1 || put[0] != "" {
		t.Fatalf("the upload address got a key: %q", put)
	}
}

func TestQueueSendAndKeyCreateSendAKeyButReadsDoNot(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/queues/orders/messages", 200, `{"sent":1,"ids":["m-1"]}`)
	h.wantExit(h.run("queues", "send", "orders", "--body", "a"), exitOK)
	h.wantExit(h.run("queues", "send", "orders", "--body", "a"), exitOK)
	checkFresh(t, keysOn(h, "POST", "/v1/queues/orders/messages"), 2)

	h.handle("POST", "/v1/apis/shop/keys", 201, `{"keyId":"k-2","name":"ci","key":"mzk_x","prefix":"mzk_x"}`)
	h.wantExit(h.run("apis", "keys", "create", "shop", "--name", "ci"), exitOK)
	checkFresh(t, keysOn(h, "POST", "/v1/apis/shop/keys"), 1)

	h.handle("GET", "/v1/queues", 200, `{"queues":[]}`)
	h.wantExit(h.run("queues", "list"), exitOK)
	if got := keysOn(h, "GET", "/v1/queues"); len(got) != 1 || got[0] != "" {
		t.Fatalf("a read sent a key: %q", got)
	}
}
