// Package httpx holds the HTTP request helpers shared by the HTML and JSON
// scraping providers: a browser User-Agent, status-checked GET and POST
// wrappers, and typed decoding of the response body.
package httpx

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// BrowserUA is the desktop-Chrome User-Agent sent to sites that reject the
// default Go client or serve bot challenges to it.
const BrowserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"

// StatusError is returned by [GetBytes], [GetJSON], [PostJSON], and [GetHTML]
// when the response status is outside 2xx. Code is the HTTP status; Body is
// the response body with surrounding whitespace trimmed, possibly empty.
// Detect it with errors.As to branch on specific codes such as 404.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("unexpected status %d: %s", e.Code, e.Body)
	}
	return fmt.Sprintf("unexpected status %d", e.Code)
}

// NewCookieClient returns a client that keeps cookies across requests, for
// sites that only answer once a prior request has set a session cookie.
func NewCookieClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

// Do sends one request and returns the full response body and status code
// without judging the status, so callers can handle non-2xx codes themselves.
// A nil hc means [http.DefaultClient], and headers are set on the request
// verbatim (overwriting any default of the same name). On a transport error
// the status is 0; if reading the body fails the status of the response
// already received is returned alongside the error.
func Do(ctx context.Context, hc *http.Client, method, rawURL string, body io.Reader, headers map[string]string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, 0, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := cmp.Or(hc, http.DefaultClient).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return data, resp.StatusCode, nil
}

// GetBytes issues a GET and returns the body of a 2xx response. Any other
// status is returned as a [*StatusError]. A nil hc means [http.DefaultClient].
func GetBytes(ctx context.Context, hc *http.Client, rawURL string, headers map[string]string) ([]byte, error) {
	data, code, err := Do(ctx, hc, http.MethodGet, rawURL, nil, headers)
	if err != nil {
		return nil, err
	}
	if code < 200 || code >= 300 {
		return nil, &StatusError{Code: code, Body: strings.TrimSpace(string(data))}
	}
	return data, nil
}

// GetJSON issues a GET like [GetBytes] and decodes the JSON body into a T.
// On any error the zero T is returned.
func GetJSON[T any](ctx context.Context, hc *http.Client, rawURL string, headers map[string]string) (T, error) {
	var zero T
	data, err := GetBytes(ctx, hc, rawURL, headers)
	if err != nil {
		return zero, err
	}
	if err := json.Unmarshal(data, &zero); err != nil {
		return zero, err
	}
	return zero, nil
}

// PostJSON marshals payload as the JSON request body and POSTs it with
// Content-Type application/json (headers may override it), then decodes a 2xx
// JSON response into a T. Non-2xx statuses are returned as a [*StatusError].
// On any error the zero T is returned.
func PostJSON[T any](ctx context.Context, hc *http.Client, rawURL string, payload any, headers map[string]string) (T, error) {
	var zero T
	b, err := json.Marshal(payload)
	if err != nil {
		return zero, err
	}
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	data, code, err := Do(ctx, hc, http.MethodPost, rawURL, bytes.NewReader(b), h)
	if err != nil {
		return zero, err
	}
	if code < 200 || code >= 300 {
		return zero, &StatusError{Code: code, Body: strings.TrimSpace(string(data))}
	}
	if err := json.Unmarshal(data, &zero); err != nil {
		return zero, err
	}
	return zero, nil
}

// GetHTML issues a GET like [GetBytes] and parses the body of a 2xx response
// as an HTML document.
func GetHTML(ctx context.Context, hc *http.Client, rawURL string, headers map[string]string) (*goquery.Document, error) {
	data, err := GetBytes(ctx, hc, rawURL, headers)
	if err != nil {
		return nil, err
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(data))
}
