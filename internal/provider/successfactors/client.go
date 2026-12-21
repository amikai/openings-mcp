// Package successfactors is a client for the SAP SuccessFactors Career Site
// Builder (Jobs2Web) public career-site pages, documented in openapi.yaml.
package successfactors

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

var (
	// ErrJobNotFound indicates the requested job ID redirected to the platform's
	// /errorpage/. A 200 page with an unrecognized template remains a distinct
	// parsing error so outages and bot/login pages aren't mislabeled as missing
	// jobs.
	ErrJobNotFound = errors.New("successfactors: job not found")

	// jobHrefID extracts the trailing numeric ID from a /job/{slug}/{id}/
	// detail link (see openapi.yaml: the slug is cosmetic, only the ID
	// resolves the posting).
	jobHrefID = regexp.MustCompile(`/job/[^/]+/(\d+)/?$`)

	// resultsTotalPattern extracts every bold number in the pagination label,
	// e.g. `Results <b>1 – 25</b> of <b>633</b>` (English) or
	// `Ergebnisse <b>1 – 25</b> von <b>205</b>` (German, observed on RWE's
	// default-German site). The connector word between the two <b> tags is
	// locale text ("of", "von", ...) that isn't worth matching per-locale; the
	// total is always the last <b>-tagged number regardless of language.
	resultsTotalPattern = regexp.MustCompile(`<b>([\d,]+)</b>`)

	// jobDetailsTitleSuffix matches SuccessFactors' "… Job Details | Company"
	// document-title suffix, including the localized "Détails du poste" /
	// "Jobdetails" forms, so titleFromDocumentTitle can strip it.
	jobDetailsTitleSuffix = regexp.MustCompile(`(?i)\s+(?:job\s+details|détails\s+du\s+poste|jobdetails|stellenangebotsdetails)\s*\|.*$`)
)

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// NewClient uses [http.DefaultClient] when httpClient is nil.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{cmp.Or(httpClient, http.DefaultClient), baseURL}
}

// SearchRequest mirrors the /search/ query parameters documented in
// openapi.yaml.
type SearchRequest struct {
	Query          string
	LocationSearch string
	// Filters maps a facet dimension name (e.g. "department", "country",
	// or any tenant-defined dimension reported by FacetValuesResponse) to
	// a single raw facet `name` value (e.g. a country code like "DE", not
	// a translated label), sent as optionsFacetsDD_<dimension>=<value>.
	// Each dimension is a single-select dropdown upstream, so this holds
	// at most one value per dimension per request.
	Filters  map[string]string
	StartRow int
}

type SearchResponse struct {
	Jobs       []Job
	TotalCount int
}

type Job struct {
	// ID is the numeric job posting ID, extracted from the row's
	// /job/{slug}/{id}/ link.
	ID       string
	Title    string
	Location string
}

// JobDetailResponse fields beyond ID/Title/Description are best-effort:
// SuccessFactors tenants configure detail-page templates independently of
// the search-results table, and a tenant may omit them entirely. See
// openapi.yaml's "Key Behaviors" section.
type JobDetailResponse struct {
	ID              string
	Title           string
	Location        string
	Employer        string
	PostedAtRaw     string
	DescriptionHTML string
}

// FacetValuesResponse is keyed by facet dimension name (e.g. "country",
// "department"); dimensions this tenant hasn't configured are simply
// absent.
type FacetValuesResponse struct {
	Facets map[string][]FacetOption
}

type FacetOption struct {
	// Name is the raw value to send back as optionsFacetsDD_<dimension>.
	Name string
	// Translated is the display label when the platform localizes this
	// dimension (populated for "country"; empty for tenant-defined
	// dimensions, whose Name already is the display label).
	Translated string
	Count      int
}

// Search returns summaries whose [Job.ID] values are accepted by [Client.JobDetail].
func (c *Client) Search(ctx context.Context, req *SearchRequest) (*SearchResponse, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base url %q: %w", c.baseURL, err)
	}
	u = u.JoinPath("/search/")
	q := u.Query()
	q.Set("q", req.Query)
	q.Set("locationsearch", req.LocationSearch)
	for dim, val := range req.Filters {
		q.Set("optionsFacetsDD_"+dim, val)
	}
	q.Set("startrow", strconv.Itoa(max(req.StartRow, 0)))
	u.RawQuery = q.Encode()
	doc, _, err := c.getHTML(ctx, u.String())
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	jobs, total, err := parseSearchHTML(doc)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	return &SearchResponse{Jobs: jobs, TotalCount: total}, nil
}

// JobDetail expects a [Job.ID] returned by [Client.Search]. The slug half
// of the /job/{slug}/{id}/ path is cosmetic (see openapi.yaml); this always
// repeats id in its place.
func (c *Client) JobDetail(ctx context.Context, id string) (*JobDetailResponse, error) {
	if id == "" {
		return nil, errors.New("successfactors: empty job id")
	}
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base url %q: %w", c.baseURL, err)
	}
	u = u.JoinPath("job", id, id)
	u.Path += "/"
	doc, finalURL, err := c.getHTML(ctx, u.String())
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", id, err)
	}
	if finalURL != nil && strings.EqualFold(strings.Trim(finalURL.Path, "/"), "errorpage") {
		return nil, fmt.Errorf("job detail %q: %w", id, ErrJobNotFound)
	}
	detail, ok := parseJobDetailHTML(doc, id)
	if !ok {
		return nil, fmt.Errorf("job detail %q: unrecognized detail page", id)
	}
	return detail, nil
}

func (c *Client) FacetValues(ctx context.Context, req *SearchRequest) (*FacetValuesResponse, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base url %q: %w", c.baseURL, err)
	}
	u = u.JoinPath("/services/jobs/options/facetValues/")
	u.Path += "/"
	fields := map[string]string{"q": req.Query, "locationsearch": req.LocationSearch}
	for dim, val := range req.Filters {
		fields["optionsFacetsDD_"+dim] = val
	}
	raw, err := httpx.PostJSON[facetValuesJSON](ctx, c.httpClient, u.String(), fields, map[string]string{"Accept": "application/json", "User-Agent": httpx.BrowserUA})
	if err != nil {
		return nil, fmt.Errorf("facetValues: %w", err)
	}
	return raw.toResponse(), nil
}

func (c *Client) getHTML(ctx context.Context, rawURL string) (*goquery.Document, *url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", httpx.BrowserUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.Request.URL, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, resp.Request.URL, fmt.Errorf("parse html: %w", err)
	}
	return doc, resp.Request.URL, nil
}

// parseSearchHTML parses the results table (tr.data-row) and the
// "Results X – Y of N" pagination label. A page with the search form but no
// rows and no label is a genuine zero-result search, not a parse failure; a
// page missing the search form entirely is unrecognized and must error.
//
// The sentinel for "the search form rendered" is the keyword box's icon
// (span.keywordsearch-icon), not any one optionsFacetsDD_* filter dropdown:
// which filter dimensions a tenant configures is arbitrary (observed:
// Borealis and E.ON have no department dropdown at all), but every tenant's
// search form keeps the keyword box.
func parseSearchHTML(doc *goquery.Document) ([]Job, int, error) {
	var jobs []Job
	for _, row := range doc.Find("tr.data-row").EachIter() {
		link := row.Find("a.jobTitle-link").First()
		title := strings.TrimSpace(link.Text())
		if m := jobHrefID.FindStringSubmatch(link.AttrOr("href", "")); title != "" && m != nil {
			jobs = append(jobs, Job{
				ID:       m[1],
				Title:    title,
				Location: strings.TrimSpace(row.Find("td.colLocation span.jobLocation").First().Text()),
			})
		}
	}
	var total int
	if html, err := doc.Find("span.paginationLabel").First().Html(); err == nil {
		if ms := resultsTotalPattern.FindAllStringSubmatch(html, -1); len(ms) > 0 {
			total, _ = strconv.Atoi(strings.ReplaceAll(ms[len(ms)-1][1], ",", ""))
		}
	}
	if len(jobs) == 0 && total == 0 && doc.Find(".keywordsearch-icon").Length() == 0 {
		return nil, 0, errors.New("unrecognized search page: no job rows, no results count, and no search form")
	}
	return jobs, total, nil
}

func metaContent(doc *goquery.Document, sel string) string {
	return strings.TrimSpace(doc.Find(sel).First().AttrOr("content", ""))
}

// titleFromDocumentTitle strips SuccessFactors' "… Job Details | Company"
// (and localized "Détails du poste" / "Jobdetails") suffix so the bare
// posting title remains. Returns "" when the document title is empty or is
// only a site chrome string (no " | " separator with a job-details marker).
func titleFromDocumentTitle(raw string) string {
	if s := strings.TrimSpace(jobDetailsTitleSuffix.ReplaceAllString(raw, "")); raw != "" && s != "" && s != raw {
		return s
	}
	return ""
}

// parseJobDetailHTML parses one detail page. Only title and description are
// guaranteed present across tenants (see openapi.yaml); location, employer,
// and posted date are read best-effort and left empty when the tenant's
// template omits them.
//
// Templates vary per tenant: the title element is usually a <span
// itemprop="title"> but some tenants (e.g. jobs.telefonica.com) render an
// <h1 itemprop="title">, and multi-brand tenants (Endress+Hauser,
// Knorr-Bremse, MediaMarktSaturn) omit itemprop="title" entirely while
// still setting og:title / <title>. Those same tenants put the
// jobdescription class on the itemprop="description" element itself rather
// than on a nested span, so both selectors match on itemprop alone.
func parseJobDetailHTML(doc *goquery.Document, id string) (*JobDetailResponse, bool) {
	// Preference order mirrors how reliably each source is present across the
	// observed tenant templates.
	title := cmp.Or(
		strings.TrimSpace(doc.Find(`[itemprop="title"]`).First().Text()),
		metaContent(doc, `meta[property="og:title"]`),
		metaContent(doc, `meta[name="twitter:title"]`),
		titleFromDocumentTitle(strings.TrimSpace(doc.Find("title").First().Text())),
	)
	if title == "" {
		return nil, false
	}
	desc := doc.Find(`[itemprop="description"]`).First()
	if nested := desc.Find(".jobdescription").First(); nested.Length() > 0 {
		desc = nested
	}
	descHTML, _ := desc.Html()
	if strings.TrimSpace(descHTML) == "" {
		return nil, false
	}
	loc := metaContent(doc, `meta[itemprop="streetAddress"]`)
	if loc == "" {
		// Tenants whose template has no streetAddress meta (e.g.
		// jobs.telefonica.com) split the address across these metas. The
		// comma-joined form matches their visible jobGeoLocation span.
		var parts []string
		for _, prop := range []string{"addressLocality", "addressRegion", "addressCountry"} {
			if v := metaContent(doc, `meta[itemprop="`+prop+`"]`); v != "" {
				parts = append(parts, v)
			}
		}
		loc = strings.Join(parts, ", ")
	}
	return &JobDetailResponse{
		ID:              id,
		Title:           title,
		Location:        loc,
		Employer:        metaContent(doc, `meta[itemprop="hiringOrganization"]`),
		PostedAtRaw:     metaContent(doc, `meta[itemprop="datePosted"]`),
		DescriptionHTML: strings.TrimSpace(descHTML),
	}, true
}

// facetValuesJSON mirrors the facetValues response body; see
// FacetValuesResponse.Facets for the exported shape.
type facetValuesJSON struct {
	Facets struct {
		Map map[string][]struct {
			Translated string `json:"translated"`
			Name       string `json:"name"`
			Count      int    `json:"count"`
		} `json:"map"`
	} `json:"facets"`
}

func (r *facetValuesJSON) toResponse() *FacetValuesResponse {
	out := make(map[string][]FacetOption, len(r.Facets.Map))
	for dim, options := range r.Facets.Map {
		opts := make([]FacetOption, len(options))
		for i, o := range options {
			opts[i] = FacetOption{o.Name, o.Translated, o.Count}
		}
		out[dim] = opts
	}
	return &FacetValuesResponse{Facets: out}
}
