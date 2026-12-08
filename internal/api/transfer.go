package api

import (
	"context"
	"io"
	"net/http"
)

// Transfers (8 Dec 2026): a drive's upload and download links are addresses the API hands out, each carrying its own
// permission. They're called as they are, without the access token or an idempotency key, and nothing about them
// (path or query) goes into an error.

// Raw sends body (nil for none) of size bytes to target, an address from the API, and answers the answer's body, its
// headers and status. A status of 400 or more is answered as *Error.
func (c *Client) Raw(ctx context.Context, method, target string, body io.Reader, size int64, contentType string) ([]byte, http.Header, int, error) {
	req, err := c.rawRequest(ctx, method, target, body, size, contentType)
	if err != nil {
		return nil, nil, 0, err
	}
	res, err := c.httpClient().Do(req)
	if err != nil {
		return nil, nil, 0, networkError(req.URL.Host, err)
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, res.Header, res.StatusCode, networkError(req.URL.Host, err)
	}
	if res.StatusCode >= 400 {
		return answer, res.Header, res.StatusCode, parseError(res.StatusCode, answer)
	}
	return answer, res.Header, res.StatusCode, nil
}

// Stream GETs target, an address from the API, and answers its open body (the caller closes it) and its length (-1
// when it isn't known). A status of 400 or more is answered as *Error.
func (c *Client) Stream(ctx context.Context, target string) (io.ReadCloser, int64, error) {
	req, err := c.rawRequest(ctx, http.MethodGet, target, nil, 0, "")
	if err != nil {
		return nil, 0, err
	}
	res, err := c.httpClient().Do(req)
	if err != nil {
		return nil, 0, networkError(req.URL.Host, err)
	}
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		answer, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		return nil, 0, parseError(res.StatusCode, answer)
	}
	return res.Body, res.ContentLength, nil
}

// StreamError turns a failure while reading a streamed body into words, without the address.
func StreamError(host string, err error) error { return networkError(host, err) }

func (c *Client) rawRequest(ctx context.Context, method, target string, body io.Reader, size int64, contentType string) (*http.Request, error) {
	if body == nil && (method == http.MethodPut || method == http.MethodPost) {
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, &NetworkError{Message: "The link from the API isn't valid."}
	}
	if body != nil && body != http.NoBody {
		req.ContentLength = size
		if size == 0 {
			req.Body, req.ContentLength = http.NoBody, 0
		}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	return req, nil
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}
