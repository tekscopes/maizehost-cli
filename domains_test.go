package main

import (
	"strings"
	"testing"
)

const domainPending = `{"domain":"api.example.com","status":"PENDING_DNS","url":"https://api.example.com","api":"shop","function":null,` +
	`"records":[{"type":"CNAME","name":"api.example.com","value":"domains.fn.maizehost.com","purpose":"points the domain at Maizehost"}],` +
	`"note":null,"error":null,"problem":null,"createdAt":"2026-12-06T10:00:00Z","activatedAt":null,"checkedAt":"2026-12-06T10:05:00Z",` +
	`"certificateExpiresAt":null}`

func TestDomainsAddByAPIPrintsTheRecords(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/domains", 201, domainPending)
	h.wantExit(h.run("domains", "add", "API.example.com", "--api", "shop"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"✓ Added api.example.com (API shop) · PENDING_DNS (waiting for the domain to point at MaizeHost)",
		"Add this DNS record at your DNS host:", "api.example.com", "domains.fn.maizehost.com", "points the domain at Maizehost"} {
		if !strings.Contains(out, want) {
			t.Fatalf("stdout lacks %q:\n%s", want, out)
		}
	}
	reqs := h.requests()
	if len(reqs) != 1 || reqs[0].Method != "POST" || string(reqs[0].Body) != `{"api":"shop","domain":"api.example.com"}` {
		t.Fatalf("requests %v %s", reqs, reqs[0].Body)
	}
	if strings.Count(out, "CNAME") != 1 {
		t.Fatalf("one record: %s", out)
	}
	h.noToken()
}

func TestDomainsAddByFunctionAndTheAPIAddressFlag(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/domains", 201, strings.Replace(strings.Replace(domainPending, `"api":"shop","function":null`, `"api":null,"function":"hook"`, 1),
		`"note":null`, `"note":"api.example.com looks like a bare domain. Use your DNS host's ALIAS record."`, 1))
	// --api with an address is the API address, as everywhere else; the function is the target.
	h.wantExit(h.run("domains", "add", "api.example.com", "--function", "hook", "--api", h.server.URL+"/v1"), exitOK)
	if !strings.Contains(h.stdout.String(), "(function hook)") || !strings.Contains(h.stdout.String(), "looks like a bare domain") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	if string(h.requests()[0].Body) != `{"domain":"api.example.com","function":"hook"}` {
		t.Fatalf("body %s", h.requests()[0].Body)
	}
}

func TestDomainsAddNeedsOneTarget(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("domains", "add", "api.example.com"), exitUsage)
	h.wantExit(h.run("domains", "add", "api.example.com", "--api", "shop", "--function", "hook"), exitUsage)
	if !strings.Contains(h.stderr.String(), "--api <slug> or --function <name>, one of them") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.wantExit(h.run("domains", "add"), exitUsage)
	h.wantExit(h.run("domains", "show", "api.example.com", "--api", "shop"), exitUsage)
	h.wantExit(h.run("domains", "list", "--function", "x"), exitUsage)
	h.wantExit(h.run("domains", "nope"), exitUsage)
	h.wantExit(h.run("domains"), exitUsage)
	if len(h.requests()) != 0 {
		t.Fatal("nothing should be sent")
	}
}

func TestDomainsAddRefusedInTheAPIsWords(t *testing.T) {
	h := newHarness(t)
	h.handle("POST", "/v1/domains", 409, `{"error":{"code":"conflict","message":"api.example.com is already in use on Maizehost. If it's yours, contact us."}}`)
	h.wantExit(h.run("domains", "add", "api.example.com", "--api", "shop"), exitFailed)
	if !strings.Contains(h.stderr.String(), "already in use on Maizehost") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestDomainsList(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/domains", 200, `{"domains":[`+domainPending+`,{"domain":"hook.example.com","status":"ACTIVE","url":"https://hook.example.com","api":null,"function":"hook","records":[]}]}`)
	h.wantExit(h.run("domains", "list"), exitOK)
	out := h.stdout.String()
	if !strings.HasPrefix(out, "DOMAIN") || !strings.Contains(out, "api.example.com") || !strings.Contains(out, "API shop") ||
		!strings.Contains(out, "function hook") || !strings.Contains(out, "ACTIVE") {
		t.Fatalf("stdout %q", out)
	}
	h.handle("GET", "/v1/domains", 200, `{"domains":[]}`)
	h.wantExit(h.run("domains", "ls"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "No domains yet.") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("domains", "list", "--json"), exitOK)
	if h.stdout.String() != `{"domains":[]}`+"\n" {
		t.Fatalf("json %q", h.stdout.String())
	}
}

func TestDomainsShowPrintsStatusAndRecords(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/domains/api.example.com", 200, domainPending)
	h.wantExit(h.run("domains", "show", "API.Example.com."), exitOK)
	out := h.stdout.String()
	for _, want := range []string{"Status", "PENDING_DNS (waiting for the domain to point at MaizeHost)", "Serves", "API shop", "Last checked",
		"2026-12-06T10:05:00Z", "Add this DNS record", "domains.fn.maizehost.com"} {
		if !strings.Contains(out, want) {
			t.Fatalf("stdout lacks %q:\n%s", want, out)
		}
	}
	failed := `{"domain":"old.example.com","status":"FAILED","api":"shop","records":[],` +
		`"error":"We didn't see your domain point at Maizehost within 72 hours."}`
	h.handle("GET", "/v1/domains/old.example.com", 200, failed)
	h.wantExit(h.run("domains", "show", "old.example.com"), exitOK)
	if !strings.Contains(h.stdout.String(), "! We didn't see your domain point at Maizehost") || strings.Contains(h.stdout.String(), "Add this") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	active := `{"domain":"api.example.com","status":"ACTIVE","api":"shop","records":[],"certificateExpiresAt":"2027-03-06T12:00:00Z"}`
	h.handle("GET", "/v1/domains/api.example.com", 200, active)
	h.wantExit(h.run("domains", "show", "api.example.com"), exitOK)
	if !strings.Contains(h.stdout.String(), "Certificate until") || !strings.Contains(h.stdout.String(), "2027-03-06T12:00:00Z") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("domains", "show", "nothing.example.com"), exitFailed)
}

func TestDomainsRemoveNeedsYes(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("domains", "remove", "api.example.com"), exitUsage)
	if !strings.Contains(h.stderr.String(), "--yes") || len(h.requests()) != 0 {
		t.Fatalf("stderr %q", h.stderr.String())
	}
	h.handle("DELETE", "/v1/domains/api.example.com", 204, "")
	h.wantExit(h.run("domains", "remove", "api.example.com", "--yes"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "✓ Removed api.example.com.") {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	h.wantExit(h.run("domains", "rm", "api.example.com", "-y", "--json"), exitOK)
	if h.stdout.String() != `{"domain":"api.example.com","removed":true}`+"\n" {
		t.Fatalf("json %q", h.stdout.String())
	}
}

func TestDomainsInHelp(t *testing.T) {
	h := newHarness(t)
	h.wantExit(h.run("--help"), exitOK)
	if !strings.Contains(h.stdout.String(), "domains") {
		t.Fatalf("help %q", h.stdout.String())
	}
	h.wantExit(h.run("domains", "--help"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "Usage: maizehost domains list") {
		t.Fatalf("domains help %q", h.stdout.String())
	}
}
