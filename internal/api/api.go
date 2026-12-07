// Package api talks to the MaizeHost /v1 API with a workspace access token.
//
// Refusals come back as *Error (the API's { "error": { "code", "message", "deployId"? } }); a call that never got an
// answer comes back as *NetworkError, in plain words. Neither ever carries the token or an upload address (which holds
// its own secret).
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"syscall"
)

// DefaultBase is the API used when neither --api nor MAIZEHOST_API is given.
const DefaultBase = "https://api.maizehost.com/v1"

// Client calls the /v1 API.
type Client struct {
	Base      string // e.g. https://api.maizehost.com/v1, no trailing slash
	Token     string
	Source    string // X-Maizehost-Client: "cli" or "ci"
	UserAgent string
	HTTP      *http.Client
	// IdempotencyKey, when set, goes with each POST or PUT as the Idempotency-Key header: the API answers a repeat of
	// the same call (a retry after the answer was lost) with the first call's answer instead of doing it twice. Set it
	// with Once, one key per step of a command.
	IdempotencyKey string
}

// IdempotencyHeader is the header the API reads the key from.
const IdempotencyHeader = "Idempotency-Key"

// Once is a copy of the client that sends a fresh Idempotency-Key: one per step of a command, the same on any retry of
// that step.
func (c *Client) Once() *Client {
	cp := *c
	cp.IdempotencyKey = NewIdempotencyKey()
	return &cp
}

// NewIdempotencyKey is a random UUID (version 4).
func NewIdempotencyKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("no random source: " + err.Error())
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Error is a refusal from the API (or the upload address), in its words.
type Error struct {
	Status   int
	Code     string
	Message  string
	DeployID string
}

func (e *Error) Error() string { return e.Message }

// NetworkError is a call that got no answer.
type NetworkError struct {
	Host     string
	Canceled bool
	Message  string
}

func (e *NetworkError) Error() string { return e.Message }

// Path joins the base and path parts, escaping each part (function names, deploy ids).
func Path(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString("/")
		b.WriteString(url.PathEscape(p))
	}
	return b.String()
}

// Do calls method base+path with body (nil for none) and answers the answer's body. A status of 400 or more is
// answered as *Error.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body []byte, contentType string) ([]byte, int, error) {
	target := strings.TrimRight(c.Base, "/") + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return nil, 0, &NetworkError{Message: "The API address isn't valid. Check --api or MAIZEHOST_API."}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.Source != "" {
		req.Header.Set("X-Maizehost-Client", c.Source)
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if c.IdempotencyKey != "" && (method == http.MethodPost || method == http.MethodPut) {
		req.Header.Set(IdempotencyHeader, c.IdempotencyKey)
	}
	return c.send(req)
}

// JSON calls with a JSON body (in may be nil) and answers the raw answer.
func (c *Client) JSON(ctx context.Context, method, path string, in any) ([]byte, int, error) {
	var body []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, 0, err
		}
		body = b
	}
	ct := ""
	if body != nil {
		ct = "application/json"
	}
	return c.Do(ctx, method, path, nil, body, ct)
}

// Multipart posts the parts: settings as a form field holding JSON, code as a zip file.
func (c *Client) Multipart(ctx context.Context, path string, settings []byte, zipName string, code []byte) ([]byte, int, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("settings", string(settings)); err != nil {
		return nil, 0, err
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="code"; filename=%q`, zipName))
	h.Set("Content-Type", "application/zip")
	pw, err := mw.CreatePart(h)
	if err != nil {
		return nil, 0, err
	}
	if _, err := pw.Write(code); err != nil {
		return nil, 0, err
	}
	if err := mw.Close(); err != nil {
		return nil, 0, err
	}
	return c.Do(ctx, http.MethodPost, path, nil, buf.Bytes(), mw.FormDataContentType())
}

// Upload PUTs the zip to an upload address from POST …/uploads. The address carries its own permission, so the access
// token is not sent there.
func (c *Client) Upload(ctx context.Context, uploadURL string, zip []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL, bytes.NewReader(zip))
	if err != nil {
		return &NetworkError{Message: "The upload address from the API isn't valid."}
	}
	req.ContentLength = int64(len(zip))
	req.Header.Set("Content-Type", "application/zip")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	_, _, err = c.send(req)
	return err
}

func (c *Client) send(req *http.Request) ([]byte, int, error) {
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	host := req.URL.Host
	res, err := client.Do(req)
	if err != nil {
		return nil, 0, networkError(host, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, res.StatusCode, networkError(host, err)
	}
	if res.StatusCode >= 400 {
		return body, res.StatusCode, parseError(res.StatusCode, body)
	}
	return body, res.StatusCode, nil
}

// parseError reads { error: { code, message, deployId } }, or the upload address's { error: "…" }.
func parseError(status int, body []byte) *Error {
	e := &Error{Status: status}
	var shaped struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &shaped) == nil && len(shaped.Error) > 0 {
		var obj struct {
			Code     string `json:"code"`
			Message  string `json:"message"`
			DeployID string `json:"deployId"`
		}
		var text string
		if json.Unmarshal(shaped.Error, &obj) == nil {
			e.Code, e.Message, e.DeployID = obj.Code, obj.Message, obj.DeployID
		} else if json.Unmarshal(shaped.Error, &text) == nil {
			e.Message = text
		}
	}
	if e.Code == "" {
		e.Code = codeFor(status)
	}
	if strings.TrimSpace(e.Message) == "" {
		e.Message = fmt.Sprintf("The API answered %d %s.", status, http.StatusText(status))
	}
	return e
}

func codeFor(status int) string {
	switch status {
	case 400:
		return "invalid_request"
	case 401:
		return "unauthorized"
	case 402:
		return "payment_required"
	case 403:
		return "forbidden"
	case 404:
		return "not_found"
	case 409:
		return "conflict"
	case 413:
		return "too_large"
	case 429:
		return "rate_limited"
	default:
		if status >= 500 {
			return "internal"
		}
		return "invalid_request"
	}
}

// networkError says what went wrong without the address's path or query (an upload address holds a secret).
func networkError(host string, err error) *NetworkError {
	if errors.Is(err, context.Canceled) {
		return &NetworkError{Host: host, Canceled: true, Message: "Stopped."}
	}
	var dns *net.DNSError
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	var timeout interface{ Timeout() bool }
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()):
		return &NetworkError{Host: host, Message: fmt.Sprintf("%s didn't answer in time. Try again in a moment.", host)}
	case errors.As(err, &dns):
		return &NetworkError{Host: host, Message: fmt.Sprintf("Couldn't find %s. Check the address and your internet connection.", host)}
	case errors.Is(err, syscall.ECONNREFUSED):
		return &NetworkError{Host: host, Message: fmt.Sprintf("%s refused the connection. Check the address and try again.", host)}
	case errors.As(err, &unknownAuthority), errors.As(err, &hostname), errors.As(err, &invalid):
		return &NetworkError{Host: host, Message: fmt.Sprintf("Couldn't make a secure connection to %s: its certificate isn't trusted.", host)}
	default:
		return &NetworkError{Host: host, Message: fmt.Sprintf("Couldn't reach %s. Check your internet connection and try again.", host)}
	}
}
