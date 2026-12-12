// Package mokahr provides a MokaHR careers-site API client and curated
// tenant roster. Response bodies arrive obfuscated; [Transport] unwraps them
// so the generated client decodes the payloads openapi.yaml describes.
package mokahr

import (
	"bytes"
	"cmp"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// DefaultBaseURL hosts every MokaHR careers site; tenants are path segments,
// not subdomains.
const DefaultBaseURL = "https://app.mokahr.com"

// defaultLocale is sent on every request. It selects the language of place
// names only, and picking one explicitly is what keeps the job endpoints and
// the filter endpoint from disagreeing: with no locale, jobs come back with
// Chinese place names while the aggregations come back with English ones.
const defaultLocale = "en-US"

// aesIV is the fixed initialization vector MokaHR obfuscates responses with.
// Every careers page publishes it in its server-rendered state as `aesIv`,
// and it was identical on every tenant and session checked, so the client
// treats it as a constant rather than bootstrapping it from HTML. A tenant
// that ever ships a different one shows up as a decode failure naming this
// constant, not as silently wrong data.
const aesIV = "de7c21ed8d6f50fe"

// Error codes MokaHR returns inside an HTTP 200 body. There is no status-code
// signal at all, so callers distinguish outcomes on these.
const (
	// CodeSiteNotFound reports an orgId/siteId pair that names no careers site.
	CodeSiteNotFound = 703002
	// CodeJobNotFound reports a jobId that is unknown, closed, or belongs to
	// another site.
	CodeJobNotFound = 703015
)

// APIError is an unsuccessful MokaHR response. Msg is upstream's own wording
// and is written in Chinese. It carries no package prefix: callers in
// internal/ats and cmd/mokahr add their own, and two would read as one
// doubled.
type APIError struct {
	Code int
	Msg  string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("upstream error %d: %s", e.Code, e.Msg)
}

// JobsClient reads MokaHR careers sites. It exists so the response
// deobfuscation in [Transport] and the locale default cannot be forgotten,
// and so unsuccessful envelopes surface as Go errors rather than as an empty
// payload.
type JobsClient struct {
	api *Client
}

func NewJobsClient(baseURL string, hc *http.Client) (*JobsClient, error) {
	c := *cmp.Or(hc, &http.Client{})
	c.Transport = Transport{Base: c.Transport}
	api, err := NewClient(baseURL, WithClient(&c))
	if err != nil {
		return nil, fmt.Errorf("create api client: %w", err)
	}
	return &JobsClient{api: api}, nil
}

func unwrap[T any](op string, success bool, code int, msg OptString, data interface{ Get() (T, bool) }) (*T, error) {
	if !success {
		return nil, &APIError{Code: code, Msg: msg.Or("")}
	}
	v, ok := data.Get()
	if !ok {
		return nil, fmt.Errorf("%s: successful response carried no data", op)
	}
	return &v, nil
}

// ListJobs returns one page of a site's postings, each carrying its full HTML
// description. Set NeedStat to learn the board's total size.
func (c *JobsClient) ListJobs(ctx context.Context, req ListJobsRequest) (*JobList, error) {
	if !req.Locale.IsSet() {
		req.Locale = NewOptString(defaultLocale)
	}
	rsp, err := c.api.ListJobs(ctx, &req)
	if err != nil {
		return nil, fmt.Errorf("list jobs for %q/%q: %w", req.OrgId, req.SiteId, err)
	}
	return unwrap(fmt.Sprintf("list jobs for %q/%q", req.OrgId, req.SiteId), rsp.Success, rsp.Code, rsp.Msg, rsp.Data)
}

// GetJob returns one posting with the fields the list endpoint omits, notably
// its department and employment type.
func (c *JobsClient) GetJob(ctx context.Context, req GetJobRequest) (*JobDetail, error) {
	if !req.Locale.IsSet() {
		req.Locale = NewOptString(defaultLocale)
	}
	rsp, err := c.api.GetJob(ctx, &req)
	if err != nil {
		return nil, fmt.Errorf("get job %q: %w", req.JobId, err)
	}
	return unwrap(fmt.Sprintf("get job %q", req.JobId), rsp.Success, rsp.Code, rsp.Msg, rsp.Data)
}

// ListFilterAggregations returns the site's filterable dimensions: the
// locations and 职能 (job functions) it groups postings under, with the ids
// [JobsClient.ListJobs] accepts.
func (c *JobsClient) ListFilterAggregations(ctx context.Context, req SiteRef) (*FilterAggregations, error) {
	if !req.Locale.IsSet() {
		req.Locale = NewOptString(defaultLocale)
	}
	rsp, err := c.api.ListFilterAggregations(ctx, &req)
	if err != nil {
		return nil, fmt.Errorf("list filters for %q/%q: %w", req.OrgId, req.SiteId, err)
	}
	return unwrap(fmt.Sprintf("list filters for %q/%q", req.OrgId, req.SiteId), rsp.Success, rsp.Code, rsp.Msg, rsp.Data)
}

// CareersURL returns a site's public job-listing page.
func CareersURL(orgID, siteID string) string {
	return fmt.Sprintf("%s/social-recruitment/%s/%s",
		DefaultBaseURL, url.PathEscape(orgID), url.PathEscape(siteID))
}

// JobURL returns a posting's public page. The site is a single-page app, so
// the posting is addressed in the fragment.
func JobURL(orgID, siteID, jobID string) string {
	return fmt.Sprintf("%s#/job/%s", CareersURL(orgID, siteID), url.PathEscape(jobID))
}

// Transport deobfuscates MokaHR response bodies so the generated client
// decodes the payload described by openapi.yaml. Requests are untouched:
// they are ordinary JSON and need no authentication, cookies, or Referer.
type Transport struct {
	Base http.RoundTripper
}

func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	rsp, err := cmp.Or(t.Base, http.DefaultTransport).RoundTrip(req)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(rsp.Body)
	rsp.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("read response body: %w", err)
	}
	plain, err := deobfuscate(body)
	if err != nil {
		return nil, err
	}
	rsp.Body = io.NopCloser(bytes.NewReader(plain))
	rsp.ContentLength = int64(len(plain))
	rsp.Header.Del("Content-Length")
	return rsp, nil
}

// deobfuscate returns body's plaintext, or body itself when the response is
// already in the clear.
func deobfuscate(body []byte) ([]byte, error) {
	// MokaHR's obfuscated response wrapper. Necromancer is the AES key for
	// this very response — the site's own frontend decrypts exactly this way —
	// so the scheme hides the payload from casual inspection and from nothing
	// else. An endpoint may also answer in the clear, in which case both
	// fields are empty and the body passes through untouched.
	var env struct {
		Data        string `json:"data"`
		Necromancer string `json:"necromancer"`
	}
	if json.Unmarshal(body, &env) != nil || env.Necromancer == "" || env.Data == "" {
		return body, nil
	}
	ct, err := base64.StdEncoding.DecodeString(env.Data)
	if err != nil {
		return nil, fmt.Errorf("decode response payload: %w", err)
	}
	block, err := aes.NewCipher([]byte(env.Necromancer))
	if err != nil {
		return nil, fmt.Errorf("response key is not a valid AES key: %w", err)
	}
	// AES-128-CBC + PKCS#7.
	bs := block.BlockSize()
	if len(aesIV) != bs {
		return nil, fmt.Errorf("response IV %q is %d bytes, want %d", aesIV, len(aesIV), bs)
	}
	if len(ct) == 0 || len(ct)%bs != 0 {
		return nil, fmt.Errorf("response payload is %d bytes, not a whole number of %d-byte blocks", len(ct), bs)
	}
	plain := make([]byte, len(ct))
	cipher.NewCBCDecrypter(block, []byte(aesIV)).CryptBlocks(plain, ct)
	pad := int(plain[len(plain)-1])
	if pad == 0 || pad > bs || pad > len(plain) {
		return nil, fmt.Errorf("response padding byte is %d, outside 1..%d", pad, min(bs, len(plain)))
	}
	for _, c := range plain[len(plain)-pad:] {
		if int(c) != pad {
			return nil, fmt.Errorf("response padding is inconsistent; wrong key or IV %q", aesIV)
		}
	}
	return plain[:len(plain)-pad], nil
}
