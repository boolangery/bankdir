// Package updater fetches the registries from their official sources and writes them to
// data/. It only uses the standard library.
package updater

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

// UserAgent identifies the updater to the sources. Some sources reject requests without one.
var UserAgent = "schwifty-go registry updater (+https://github.com/example/schwifty-go)"

// Client fetches documents over HTTP with retries.
type Client struct {
	http    *http.Client
	Retries int
	Header  http.Header
}

// NewClient returns a client with a cookie jar and the given timeout per request.
func NewClient(timeout time.Duration) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{http: &http.Client{Timeout: timeout, Jar: jar, Transport: testTransport}, Retries: 3, Header: http.Header{}}
}

// testTransport replaces the network in tests.
var testTransport http.RoundTripper

// Response is a fetched document.
type Response struct {
	URL         string
	ContentType string
	Body        []byte
}

// Get fetches url and fails on a non-2xx status.
func (c *Client) Get(ctx context.Context, rawURL string) (*Response, error) {
	return c.Do(ctx, http.MethodGet, rawURL, nil, nil)
}

// Post sends body to url.
func (c *Client) Post(ctx context.Context, rawURL string, body []byte, header http.Header) (*Response, error) {
	return c.Do(ctx, http.MethodPost, rawURL, body, header)
}

// Do sends a request, retrying transport errors and 5xx responses.
func (c *Client) Do(ctx context.Context, method, rawURL string, body []byte, header http.Header) (*Response, error) {
	var lastErr error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(1<<attempt) * time.Second):
			}
		}
		resp, retry, err := c.do(ctx, method, rawURL, body, header)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if !retry {
			break
		}
	}
	return nil, lastErr
}

func (c *Client) do(ctx context.Context, method, rawURL string, body []byte, header http.Header) (*Response, bool, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, reader)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", UserAgent)
	for k, v := range c.Header {
		req.Header[k] = v
	}
	for k, v := range header {
		req.Header[k] = v
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, true, fmt.Errorf("%s %s: %w", method, rawURL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, true, fmt.Errorf("%s %s: %w", method, rawURL, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, resp.StatusCode >= 500 || resp.StatusCode == 429,
			fmt.Errorf("%s %s: HTTP %d", method, rawURL, resp.StatusCode)
	}
	return &Response{URL: resp.Request.URL.String(), ContentType: resp.Header.Get("Content-Type"), Body: data}, false, nil
}

// Resolve resolves ref relative to base.
func Resolve(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// Latin1 decodes ISO 8859-1.
func Latin1(b []byte) string {
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

func decodeTable(b []byte, table *[128]rune) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		if c < 0x80 {
			sb.WriteByte(c)
		} else {
			sb.WriteRune(table[c-0x80])
		}
	}
	return sb.String()
}

// CP852 decodes the DOS Central European code page.
func CP852(b []byte) string { return decodeTable(b, &cp852) }

// CP1250 decodes the Windows Central European code page.
func CP1250(b []byte) string { return decodeTable(b, &cp1250) }

// UTF8 decodes UTF-8 and drops a byte order mark.
func UTF8(b []byte) string {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(b) {
		return strings.ToValidUTF8(string(b), "�")
	}
	return string(b)
}
