// Package icims is a client for public iCIMS career-portal HTML pages,
// documented in openapi.yaml.
package icims

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

var (
	// ErrJobNotFound indicates the requested job ID returned HTTP 410 or a
	// body without JobPosting JSON-LD (expired IDs fall back to the listing).
	ErrJobNotFound = errors.New("icims: job not found")
	// ErrCompanyNotFound indicates the career-portal host does not exist
	// (HTTP 404 on /jobs/search).
	ErrCompanyNotFound = errors.New("icims: company not found")

	icimsHeaders = map[string]string{
		"User-Agent":      httpx.BrowserUA,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-US,en;q=0.9",
	}
)

// Client talks to one iCIMS career-portal origin.
type Client struct {
	httpClient *http.Client
	baseURL    string
}

// NewClient builds a client for baseURL (e.g. "https://careers-peraton.icims.com").
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

// SearchRequest mirrors the /jobs/search query parameters.
type SearchRequest struct {
	Keyword string
	// Locations are location inputs ORed by the server via repeated
	// searchLocation parameters. Encoded option values (e.g.
	// "12781-12827-Austin") pass through; free-text entries are resolved
	// against the portal's location options first (one probe request), and
	// an entry that matches nothing contributes nothing.
	Locations []string
	// Categories and PositionTypes are encoded option values from the
	// portal's searchCategory / searchPositionType selects, sent as repeated
	// query parameters (the server ORs values within one field). The server
	// silently ignores unknown values — returning unfiltered results — so
	// callers must resolve labels against SearchResponse options first.
	Categories    []string
	PositionTypes []string
	// Page is the zero-based upstream pr index.
	Page int
}

// SearchResponse holds one upstream page of cards plus pagination metadata.
type SearchResponse struct {
	Jobs []Job
	// TotalPages comes from the "Page X of Y" label (at least 1).
	TotalPages int
	// PageSize is len(Jobs) on this response. On a full upstream page this
	// equals the tenant's configured page size; on a partial last page it is
	// smaller. Callers that translate unified offsets must discover the
	// stable size from a known full page (typically pr=0 when TotalPages > 1),
	// not from an arbitrary response. Empty result pages leave this 0.
	PageSize int
	// Locations, Categories, and PositionTypes are the portal's search-form
	// <option> entries, for the selects the tenant renders.
	Locations     []SelectOption
	Categories    []SelectOption
	PositionTypes []SelectOption
}

// Job is one listing card.
type Job struct {
	ID       string
	Slug     string
	Title    string
	Location string
	// PostedAt is the card's raw posted-date text (e.g. "6/25/2026 4:15 PM"),
	// empty when the tenant does not display posted dates.
	PostedAt string
}

// JobDetailResponse is the JSON-LD-backed detail payload.
type JobDetailResponse struct {
	ID              string
	Title           string
	Location        string
	Employer        string
	PostedAtRaw     string
	EmploymentType  string
	Category        string
	DescriptionHTML string
	URL             string
}

// Search fetches one upstream results page.
//
// Location entries may be encoded portal option values (e.g.
// "12781-12827-Austin") or free text matched against option labels/values
// (e.g. "Austin"). Free text is resolved via one probe request before the
// real search; every match is kept and the server ORs the resolved values
// in a single query. Location input that resolves to nothing never falls
// back to an unfiltered result set.
func (c *Client) Search(ctx context.Context, req *SearchRequest) (*SearchResponse, error) {
	var r SearchRequest
	if req != nil {
		r = *req // shallow copy so resolution never mutates the caller's request
	}
	r.Keyword, r.Locations, r.Page = strings.TrimSpace(r.Keyword), dedupTrim(r.Locations), max(r.Page, 0)
	if slices.ContainsFunc(r.Locations, func(l string) bool { return !LooksLikeLocationValue(l) }) {
		probeReq := r
		probeReq.Locations, probeReq.Page = nil, 0
		probe, err := c.doSearch(ctx, &probeReq)
		if err != nil {
			return nil, err
		}
		var resolved []string
		for _, l := range r.Locations {
			if LooksLikeLocationValue(l) {
				resolved = append(resolved, l)
			} else {
				resolved = append(resolved, MatchLocationOptions(probe.Locations, l)...)
			}
		}
		if r.Locations = dedupTrim(resolved); len(r.Locations) == 0 {
			probe.Jobs, probe.TotalPages, probe.PageSize = nil, 1, 0
			return probe, nil
		}
	}
	return c.doSearch(ctx, &r)
}

func dedupTrim(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// doSearch issues one upstream request. req's location and category /
// position-type values must already be encoded option values — free text is
// resolved in Search.
func (c *Client) doSearch(ctx context.Context, req *SearchRequest) (*SearchResponse, error) {
	u, err := url.Parse(c.baseURL + "/jobs/search")
	if err != nil {
		return nil, fmt.Errorf("parse base url %q: %w", c.baseURL, err)
	}
	q := url.Values{
		"ss":        {"1"},
		"in_iframe": {"1"},
		"pr":        {strconv.Itoa(max(req.Page, 0))},
	}
	if req.Keyword != "" {
		q.Set("searchKeyword", req.Keyword)
	}
	for k, vs := range map[string][]string{
		"searchLocation":     req.Locations,
		"searchCategory":     req.Categories,
		"searchPositionType": req.PositionTypes,
	} {
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	u.RawQuery = q.Encode()
	doc, err := c.getHTML(ctx, u.String(), ErrCompanyNotFound, http.StatusNotFound)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	res, err := parseSearchHTML(doc)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	return res, nil
}

// JobDetail expects a [Job.ID] returned by [Client.Search]. The path slug is
// cosmetic (see openapi.yaml); this always uses "job" as the slug segment.
func (c *Client) JobDetail(ctx context.Context, id string) (*JobDetailResponse, error) {
	if id = strings.TrimSpace(id); id == "" {
		return nil, errors.New("icims: empty job id")
	}
	if _, err := strconv.Atoi(id); err != nil {
		return nil, fmt.Errorf("icims: job id %q must be numeric", id)
	}
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base url %q: %w", c.baseURL, err)
	}
	u = u.JoinPath("jobs", id, "job", "job")
	u.RawQuery = "in_iframe=1"
	doc, err := c.getHTML(ctx, u.String(), ErrJobNotFound, http.StatusGone, http.StatusNotFound)
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", id, err)
	}
	if detail, ok := parseJobDetailHTML(doc, id); ok {
		return detail, nil
	}
	if isSearchLikeDetailBody(doc) {
		return nil, fmt.Errorf("job detail %q: %w", id, ErrJobNotFound)
	}
	return nil, fmt.Errorf("job detail %q: unrecognized detail page", id)
}

// JobURL builds the public (non-iframe) posting URL for id.
func JobURL(host, id string) string {
	return fmt.Sprintf("https://%s/jobs/%s/job/job", host, id)
}

func (c *Client) getHTML(ctx context.Context, rawURL string, notFoundErr error, notFoundCodes ...int) (*goquery.Document, error) {
	doc, err := httpx.GetHTML(ctx, c.httpClient, rawURL, icimsHeaders)
	var se *httpx.StatusError
	if errors.As(err, &se) {
		if slices.Contains(notFoundCodes, se.Code) {
			return nil, notFoundErr
		}
		return nil, fmt.Errorf("HTTP %d", se.Code)
	}
	return doc, err
}
