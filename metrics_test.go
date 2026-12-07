package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// Logs by run, with each line's level and run beside it, and a function's metrics (6 Dec 2026).

func TestLogsRequestIDIsSentOnEveryPageAndShownBesideTheLines(t *testing.T) {
	h := newHarness(t)
	var queries []url.Values
	h.routes["GET /v1/functions/orders/logs"] = func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("next") == "" {
			w.Write([]byte(`{"lines":[{"at":"2026-12-05T10:00:00Z","requestId":"8f5c-11","level":"WARN","message":"low stock"}],"next":"n1"}`))
			return
		}
		w.Write([]byte(`{"lines":[{"at":"2026-12-05T10:00:01Z","requestId":"8f5c-11","level":"INFO","message":"Finished in 3 ms"},` +
			`{"at":"2026-12-05T10:00:02Z","requestId":null,"level":null,"message":"plain"}],"next":null}`))
	}
	h.wantExit(h.run("logs", "orders", "--request-id", "8f5c-11"), exitOK)
	want := "2026-12-05T10:00:00Z WARN  8f5c-11 low stock\n2026-12-05T10:00:01Z INFO  8f5c-11 Finished in 3 ms\n2026-12-05T10:00:02Z plain\n"
	if h.stdout.String() != want {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	if len(queries) != 2 || queries[0].Get("requestId") != "8f5c-11" || queries[1].Get("requestId") != "8f5c-11" || queries[1].Get("next") != "n1" {
		t.Fatalf("queries %v", queries)
	}
	h.wantExit(h.run("logs", "orders", "--request-id", "8f5c-11", "--json"), exitOK)
	if !strings.Contains(h.stdout.String(), `{"at":"2026-12-05T10:00:00Z","requestId":"8f5c-11","level":"WARN","message":"low stock"}`) ||
		!strings.Contains(h.stdout.String(), `{"at":"2026-12-05T10:00:02Z","message":"plain"}`) {
		t.Fatalf("stdout %q", h.stdout.String())
	}
	// Without the flag, no requestId is sent.
	queries = nil
	h.wantExit(h.run("logs", "orders"), exitOK)
	if queries[0].Has("requestId") {
		t.Fatalf("queries %v", queries)
	}
}

func TestLogsFollowKeepsTheRequestID(t *testing.T) {
	h := newHarness(t)
	var queries []url.Values
	h.routes["GET /v1/functions/orders/logs"] = func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		w.Write([]byte(`{"lines":[{"at":"2026-12-05T10:00:00Z","requestId":"r1","level":"ERROR","message":"boom"}],"next":null}`))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	polls := 0
	h.app.sleep = func(c context.Context, _ time.Duration) error {
		polls++
		if polls == 2 {
			cancel()
		}
		return c.Err()
	}
	h.wantExit(h.runCtx(ctx, "logs", "orders", "-f", "--request-id", "r1"), exitOK)
	if len(queries) < 2 || queries[1].Get("since") != "2026-12-05T10:00:00Z" {
		t.Fatalf("queries %v", queries)
	}
	for _, q := range queries {
		if q.Get("requestId") != "r1" {
			t.Fatalf("queries %v", queries)
		}
	}
	if strings.Count(h.stdout.String(), "boom") != 1 {
		t.Fatalf("stdout %q", h.stdout.String())
	}
}

const metricsBody = `{"range":"1h","version":null,"step":"1m","stepSeconds":60,
 "summary":{"invocations":12,"errors":1,"errorRate":8.33,"throttles":0,"durationP50":12.5,"durationP95":80.1,"durationMax":312},
 "series":[%s]}`

func metricsSeries(n int, every func(i int) string) string {
	var parts []string
	start := time.Date(2026, 12, 6, 11, 8, 0, 0, time.UTC)
	for i := 0; i < n; i++ {
		parts = append(parts, fmt.Sprintf(`{"at":"%s",%s}`, start.Add(time.Duration(i)*time.Minute).Format(time.RFC3339), every(i)))
	}
	return strings.Join(parts, ",")
}

func TestMetricsSummaryAndTable(t *testing.T) {
	h := newHarness(t)
	var query url.Values
	body := fmt.Sprintf(metricsBody, metricsSeries(60, func(i int) string {
		if i == 0 {
			return `"invocations":10,"errors":1,"throttles":0,"durationP50":10,"durationP95":70.5`
		}
		if i == 4 {
			return `"invocations":2,"errors":0,"throttles":0,"durationP50":10,"durationP95":80.1`
		}
		return `"invocations":0,"errors":0,"throttles":0,"durationP50":0,"durationP95":0`
	}))
	h.routes["GET /v1/functions/orders/metrics"] = func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		w.Write([]byte(body))
	}
	h.wantExit(h.run("metrics", "orders", "--range", "1h"), exitOK)
	out := h.stdout.String()
	for _, want := range []string{
		"orders · last 1h\n",
		"Runs       12\n",
		"Errors     1 (8.33%)\n",
		"Throttles  0\n",
		"Run time   p50 12.5 ms · p95 80.1 ms · max 312 ms\n",
		"FROM (UTC)  RUNS  ERRORS  THROTTLES  P95 MS\n",
		"11:08       12    1       0          80.1\n",
		"11:13       0     0       0          -\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if rows := strings.Count(out, "\n"); rows != 1+4+1+1+12 {
		t.Fatalf("%d lines:\n%s", rows, out)
	}
	if query.Get("range") != "1h" || query.Has("version") {
		t.Fatalf("query %v", query)
	}

	h.wantExit(h.run("metrics", "orders", "--version", "3", "--json"), exitOK)
	if strings.TrimSpace(h.stdout.String()) != strings.TrimSpace(body) || query.Get("range") != "24h" || query.Get("version") != "3" {
		t.Fatalf("query %v stdout %q", query, h.stdout.String())
	}
}

func TestMetricsWithNoRunsAndRefusals(t *testing.T) {
	h := newHarness(t)
	h.handle("GET", "/v1/functions/quiet/metrics", 200, `{"range":"7d","version":2,"step":"1h","stepSeconds":3600,
	 "summary":{"invocations":0,"errors":0,"errorRate":0,"throttles":0,"durationP50":0,"durationP95":0,"durationMax":0},"series":[]}`)
	h.wantExit(h.run("metrics", "quiet", "--range", "7D"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "quiet · last 7d · version 2\n") || !strings.Contains(h.stdout.String(), "Run time   -\n") ||
		strings.Contains(h.stdout.String(), "FROM") || !strings.Contains(h.stderr.String(), "No runs in that time.") {
		t.Fatalf("stdout %q stderr %q", h.stdout.String(), h.stderr.String())
	}

	// Turned away every time: still a table, so the throttles show when they happened.
	h.handle("GET", "/v1/functions/busy/metrics", 200, `{"range":"1h","version":null,"step":"1m","stepSeconds":60,
	 "summary":{"invocations":0,"errors":0,"errorRate":0,"throttles":3,"durationP50":0,"durationP95":0,"durationMax":0},
	 "series":[{"at":"2026-12-06T11:08:00Z","invocations":0,"errors":0,"throttles":3,"durationP50":0,"durationP95":0}]}`)
	h.wantExit(h.run("metrics", "busy", "--range", "1h"), exitOK)
	if !strings.Contains(h.stdout.String(), "11:08       0     0       3          -\n") || h.stderr.String() != "" {
		t.Fatalf("stdout %q stderr %q", h.stdout.String(), h.stderr.String())
	}

	before := len(h.requests())
	h.wantExit(h.run("metrics", "quiet", "--range", "90d"), exitUsage)
	h.wantExit(h.run("metrics", "quiet", "--version", "-1"), exitUsage)
	h.wantExit(h.run("metrics"), exitUsage)
	if len(h.requests()) != before {
		t.Fatalf("a refused command called the API")
	}

	h.handle("GET", "/v1/functions/gone/metrics", 404, `{"error":{"code":"not_found","message":"There's no version 9 of gone. See its versions for the numbers."}}`)
	h.wantExit(h.run("metrics", "gone", "--version", "9"), exitFailed)
	if !strings.Contains(h.stderr.String(), "There's no version 9 of gone.") {
		t.Fatalf("stderr %q", h.stderr.String())
	}

	h.wantExit(h.run("help", "metrics"), exitOK)
	if !strings.HasPrefix(h.stdout.String(), "Usage: maizehost metrics") {
		t.Fatalf("help %q", h.stdout.String())
	}
	h.wantExit(h.run("--help"), exitOK)
	if !strings.Contains(h.stdout.String(), "metrics") {
		t.Fatalf("help %q", h.stdout.String())
	}
}

func TestMetricsRowsFoldTheSeries(t *testing.T) {
	var series []metricsPoint
	start := time.Date(2026, 11, 6, 18, 0, 0, 0, time.UTC)
	for i := 0; i < 120; i++ {
		series = append(series, metricsPoint{At: start.Add(time.Duration(i) * 6 * time.Hour).Format(time.RFC3339), Invocations: 1, DurationP95: float64(i)})
	}
	rows := metricsRows("30d", series)
	if len(rows) != 30 || rows[0].At != "Nov 06 18:00" || rows[0].Invocations != 4 || rows[0].DurationP95 != 3 || rows[29].DurationP95 != 119 {
		t.Fatalf("rows %+v", rows[:2])
	}
	if got := len(metricsRows("24h", make([]metricsPoint, 288))); got != 12 {
		t.Fatalf("24h rows %d", got)
	}
	if got := len(metricsRows("7d", make([]metricsPoint, 168))); got != 7 {
		t.Fatalf("7d rows %d", got)
	}
	// A range it doesn't know: about 12 rows.
	if got := len(metricsRows("2w", make([]metricsPoint, 100))); got != 12 {
		t.Fatalf("other rows %d", got)
	}
}
