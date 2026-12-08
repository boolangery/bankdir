// Package updater fetches the registries from their official sources and writes them to
// data/. It only uses the standard library.
package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// UserAgent identifies the updater to the sources. Some sources reject requests without one.
var UserAgent = "bankdir registry updater (+https://github.com/hector-finance/bankdir)"

// Client fetches documents over HTTP with retries.
type Client struct {
	http    *http.Client
	Retries int
	Header  http.Header
}

// MaxResponseSize bounds the size of a fetched document, so that a misbehaving source
// can't exhaust the memory of the updater. The largest source, the GLEIF mapping, is
// about 10 MB.
const MaxResponseSize = 256 << 20

// maxRedirects bounds the redirects followed for a request.
const maxRedirects = 10

// NewClient returns a client with a cookie jar and the given timeout per request. It only
// fetches documents over HTTPS, redirects included.
func NewClient(timeout time.Duration) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{http: &http.Client{
		Timeout:       timeout,
		Jar:           jar,
		Transport:     testTransport,
		CheckRedirect: checkRedirect,
	}, Retries: 3, Header: http.Header{}}
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	if req.URL.Scheme != "https" {
		return fmt.Errorf("refusing to follow a redirect to %s: only HTTPS is allowed", req.URL.Redacted())
	}
	return nil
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
	if req.URL.Scheme != "https" {
		return nil, false, fmt.Errorf("%s %s: only HTTPS is allowed", method, req.URL.Redacted())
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
	data, err := ReadLimited(resp.Body, MaxResponseSize)
	if err != nil {
		return nil, true, fmt.Errorf("%s %s: %w", method, rawURL, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, resp.StatusCode >= 500 || resp.StatusCode == 429,
			fmt.Errorf("%s %s: HTTP %d", method, rawURL, resp.StatusCode)
	}
	return &Response{URL: resp.Request.URL.String(), ContentType: resp.Header.Get("Content-Type"), Body: data}, false, nil
}

// ReadLimited reads r to the end, failing if it holds more than limit bytes.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("more than %d bytes", limit)
	}
	return data, nil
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

// page fetches an HTML page as text.
func (r *Run) page(ctx context.Context, url string) (string, error) {
	resp, err := r.Client.Get(ctx, url)
	if err != nil {
		return "", err
	}
	return UTF8(resp.Body), nil
}

// link fetches a page and returns the first link matching re.
func (r *Run) link(ctx context.Context, url string, re *regexp.Regexp) (string, error) {
	page, err := r.page(ctx, url)
	if err != nil {
		return "", err
	}
	l, ok := FindLink(page, url, re)
	if !ok {
		return "", fmt.Errorf("download link %s not found on %s", re, url)
	}
	return l.Href, nil
}

// getJSON fetches url and decodes it into v.
func (r *Run) getJSON(ctx context.Context, url string, v any) error {
	resp, err := r.Client.Get(ctx, url)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(resp.Body, v); err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	return nil
}

// xlsx fetches and reads a spreadsheet.
func (r *Run) xlsx(ctx context.Context, url string) ([][]string, error) {
	resp, err := r.Client.Get(ctx, url)
	if err != nil {
		return nil, err
	}
	rows, err := ReadXLSX(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	return rows, nil
}
