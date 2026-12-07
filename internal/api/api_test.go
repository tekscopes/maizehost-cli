package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParseError(t *testing.T) {
	cases := []struct {
		status                int
		body                  string
		code, message, deploy string
	}{
		{400, `{"error":{"code":"invalid_request","message":"Nope.","deployId":"d-1"}}`, "invalid_request", "Nope.", "d-1"},
		{403, `{"error":{"code":"forbidden","message":"This token can't deploy."}}`, "forbidden", "This token can't deploy.", ""},
		{413, `{"error":"The zip is too big."}`, "too_large", "The zip is too big.", ""},
		{502, `<html>`, "internal", "The API answered 502 Bad Gateway.", ""},
		{429, ``, "rate_limited", "The API answered 429 Too Many Requests.", ""},
	}
	for _, c := range cases {
		e := parseError(c.status, []byte(c.body))
		if e.Code != c.code || e.Message != c.message || e.DeployID != c.deploy || e.Status != c.status {
			t.Errorf("%d %s: got %+v", c.status, c.body, e)
		}
	}
}

func TestPathEscapes(t *testing.T) {
	if got := Path("functions", "a b/c", "deploy"); got != "/functions/a%20b%2Fc/deploy" {
		t.Fatalf("got %q", got)
	}
}

func TestTimeoutInPlainWords(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(200 * time.Millisecond) }))
	defer s.Close()
	c := &Client{Base: s.URL + "/v1", Token: "mzh_x", HTTP: &http.Client{Timeout: 20 * time.Millisecond}}
	_, _, err := c.Do(context.Background(), http.MethodGet, "/functions?secret=1", nil, nil, "")
	var ne *NetworkError
	if !errors.As(err, &ne) || !strings.Contains(ne.Message, "didn't answer in time") || strings.Contains(ne.Message, "secret") {
		t.Fatalf("got %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, err = c.Do(ctx, http.MethodGet, "/functions", nil, nil, "")
	if !errors.As(err, &ne) || !ne.Canceled {
		t.Fatalf("got %v", err)
	}
}

func TestOnceSendsAKeyOnWritesOnlyAndLeavesTheClientAlone(t *testing.T) {
	got := map[string]string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got[r.Method] = r.Header.Get(IdempotencyHeader) }))
	defer s.Close()
	c := &Client{Base: s.URL + "/v1"}
	once := c.Once()
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
		if _, _, err := once.Do(context.Background(), m, "/x", nil, nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	if got[http.MethodPost] == "" || got[http.MethodPost] != got[http.MethodPut] || got[http.MethodGet] != "" || got[http.MethodDelete] != "" {
		t.Fatalf("headers %v", got)
	}
	if c.IdempotencyKey != "" || c.Once().IdempotencyKey == once.IdempotencyKey {
		t.Fatal("Once changed the client, or gave the same key twice")
	}
}

func TestUnknownHost(t *testing.T) {
	c := &Client{Base: "http://no-such-host.invalid/v1", HTTP: &http.Client{Timeout: 5 * time.Second}}
	_, _, err := c.Do(context.Background(), http.MethodGet, "/functions", nil, nil, "")
	var ne *NetworkError
	if !errors.As(err, &ne) || !strings.Contains(ne.Message, "no-such-host.invalid") {
		t.Fatalf("got %v", err)
	}
}
