// Package nodesk reads public job listings from NoDesk
// (https://nodesk.co), a remote-jobs board. NoDesk is a static site with
// no JSON REST API of its own; its search box is Algolia InstantSearch,
// and that Algolia index is the read surface here. The contract was
// reverse-engineered from the site's own JavaScript (2026-07-19); see
// API.md for the recovery steps.
//
// # Search: the Algolia jobPosts index
//
// [Client.Search] POSTs to the standard Algolia query endpoint
//
//	POST {algolia}/1/indexes/jobPosts/query
//
// with the site's public application ID and search-only API key (both
// ship in nodesk.co's /js/search.min.js — they are page-visible by
// design, not secrets). The key is referer-locked: requests must carry a
// nodesk.co Referer header or Algolia answers 403 "Method not allowed
// with this referer". The client always sends it.
//
// This is real server-side search — full-text query, zero-based page,
// hitsPerPage (values above 100 are clamped to 100 by the index), and
// facetFilters over two facets:
//
//   - searchFilter: the site's category paths, e.g.
//     "remote-jobs/engineering", "remote-jobs/full-time",
//     "remote-jobs/golang". One job carries several.
//   - applicantLocationRegions: region labels, e.g. "Remote - Europe",
//     "Worldwide".
//
// [Client.Facets] enumerates both value sets with live job counts.
//
// The index also serves one injected advertisement record (is_ad: true, an
// external CTA with no role, date, or NoDesk job page). It is not a job
// posting, so [Client.Search] drops it from results.
//
// A hit's date field is a display label ("Featured", "Today", "1d"), kept
// in [Job.DateLabel]; datePublished is the real timestamp. Featured
// postings sort first and repeat the label on every page of results.
//
// # Job identity and detail
//
// A hit's permalink is the job page path, /remote-jobs/<slug>/; [Job.ID]
// is that slug. [Client.Detail] fetches the page and reads its schema.org
// JobPosting JSON-LD block (full HTML description, salary, employment
// types) plus the outbound apply link from the page's data-apply-url
// attribute. An unknown or expired slug is a clean HTTP 404.
//
// The JSON-LD applicantLocationRequirements is unreliable boilerplate: it
// says Country "Anywhere" even for postings whose index record restricts
// to a single region (verified against a "Remote - US"-only posting). Use
// the search hit's [Job.Regions] for location instead.
//
// # Verified but deliberately unsupported
//
//   - https://nodesk.co/api/jobs/ does not exist (404); a reference
//     scraper in circulation invents it.
//   - /remote-jobs/index.xml is a real RSS feed but carries only the ~10
//     newest postings — a digest, not the board.
//   - A second Algolia index, geographicRegions, backs the site's region
//     autocomplete; the applicantLocationRegions facet already covers the
//     same values with counts.
//   - Hit fields weight, index, highlight-markup (_highlightResult), and
//     the per-keyword site-navigation URLs are search-UI internals with no
//     job data beyond what [Job] already carries.
package nodesk

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

const (
	// DefaultAlgoliaBaseURL is the Algolia DSN host serving NoDesk's
	// search index.
	DefaultAlgoliaBaseURL = "https://0586L1SOK8-dsn.algolia.net"
	// DefaultSiteBaseURL is the site itself, serving the job detail pages.
	DefaultSiteBaseURL = "https://nodesk.co"

	// NoDesk's Algolia application ID and search-only API key. Both are
	// public: they ship in the site's own /js/search.min.js. The key only
	// works with a nodesk.co Referer header (see the package doc).
	algoliaAppID  = "0586L1SOK8"
	algoliaAPIKey = "8dacb58c6f375cba28e19ecf1f03e9e1"

	refererValue = "https://nodesk.co/"
)

// MaxHitsPerPage is the largest page size the index actually honors;
// larger requested values are clamped to this by Algolia.
const MaxHitsPerPage = 100

// Client reads NoDesk's Algolia search index and job detail pages.
type Client struct {
	httpClient     *http.Client
	algoliaBaseURL string
	siteBaseURL    string
}

// NewClient builds a Client. When httpClient is nil, http.DefaultClient
// is used. algoliaBaseURL and siteBaseURL exist for tests; production
// callers pass [DefaultAlgoliaBaseURL] and [DefaultSiteBaseURL].
func NewClient(algoliaBaseURL, siteBaseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient:     cmp.Or(httpClient, http.DefaultClient),
		algoliaBaseURL: strings.TrimSuffix(algoliaBaseURL, "/"),
		siteBaseURL:    strings.TrimSuffix(siteBaseURL, "/"),
	}
}

// SearchOptions parameterizes one server-side query. The zero value asks
// for the first page of everything.
type SearchOptions struct {
	// Query is full-text matched by Algolia against titles, companies,
	// keywords, and regions. Empty matches every posting.
	Query string
	// Page is zero-based.
	Page int
	// HitsPerPage defaults to 20 when <= 0 and is clamped to
	// [MaxHitsPerPage] by the index.
	HitsPerPage int
	// Filter narrows to one site category path from the searchFilter
	// facet, e.g. "remote-jobs/engineering" or "remote-jobs/full-time"
	// (enumerate them with [Client.Facets]).
	Filter string
	// Region narrows to one applicantLocationRegions label, e.g.
	// "Remote - Europe". Combined with Filter, both must match.
	Region string
}

// SearchResult is one page of hits plus the index's pagination totals.
type SearchResult struct {
	Jobs        []Job
	NbHits      int // total matches across all pages (ad records included)
	Page        int
	NbPages     int
	HitsPerPage int
}

// FacetCounts maps each filterable value to its current number of live
// postings.
type FacetCounts struct {
	// SearchFilters holds the site's category paths, usable as
	// [SearchOptions.Filter].
	SearchFilters map[string]int
	// Regions holds the applicantLocationRegions labels, usable as
	// [SearchOptions.Region].
	Regions map[string]int
}

// Job is one search hit from the jobPosts index.
type Job struct {
	ID          string // permalink slug, e.g. "sticker-mule-software-engineer"; pass to [Client.Detail]
	ObjectID    string // Algolia record ID, an opaque hash; ID is the durable identifier
	Title       string
	Company     string
	CompanyURL  string   // NoDesk company profile page; often empty
	URL         string   // job page URL
	Role        string   // site role category, e.g. "Engineering"
	Types       []string // employment types, e.g. "Full-Time", "Contract"
	Keywords    []string // tags, e.g. "Golang", "Backend"
	Locations   []string // applicant location display names, e.g. "Worldwide", "USA Only"
	Regions     []string // applicantLocationRegions labels, e.g. "Remote - Europe"; the reliable location signal
	BaseSalary  string   // display range, e.g. "$150K – $250K"; empty when unlisted
	DateLabel   string   // site display label: "Featured", "Today", "1d", …
	PublishedAt time.Time
	LogoURL     string
	Featured    bool
}

// JobDetail is one job page: the JobPosting JSON-LD block plus the
// page's outbound apply link.
type JobDetail struct {
	ID              string
	URL             string
	Title           string
	Company         string
	CompanyLinks    []string // employer sites/socials from sameAs
	CompanyLogoURL  string
	DescriptionHTML string
	Types           []string // schema.org codes, e.g. "FULL_TIME", "CONTRACTOR"
	LocationType    string   // "TELECOMMUTE" on every posting observed
	Locations       []string // from JSON-LD; boilerplate "Anywhere" even on region-locked postings — prefer [Job.Regions]
	Salary          *Salary  // nil when unlisted
	DatePosted      time.Time
	ValidThrough    time.Time
	ApplyURL        string // outbound application link (employer site)
}

// Salary is a JSON-LD MonetaryAmount range.
type Salary struct {
	Currency string
	Min      float64
	Max      float64
	Unit     string // e.g. "YEAR"
}

// Search runs one server-side query against the jobPosts index.
// Advertisement records (see the package doc) are dropped from Jobs;
// NbHits is the index's raw total and may count them.
func (c *Client) Search(ctx context.Context, opts SearchOptions) (*SearchResult, error) {
	hpp := opts.HitsPerPage
	if hpp <= 0 {
		hpp = 20
	}
	params := url.Values{
		"query":       {opts.Query},
		"hitsPerPage": {strconv.Itoa(hpp)},
		"page":        {strconv.Itoa(opts.Page)},
	}
	// Facet narrowing is Algolia's JSON-array syntax; top-level entries AND
	// together.
	var filters []string
	if opts.Filter != "" {
		filters = append(filters, "searchFilter:"+opts.Filter)
	}
	if opts.Region != "" {
		filters = append(filters, "applicantLocationRegions:"+opts.Region)
	}
	if len(filters) > 0 {
		b, _ := json.Marshal(filters)
		params.Set("facetFilters", string(b))
	}
	var rsp searchResponse
	if err := c.query(ctx, params, &rsp); err != nil {
		return nil, err
	}
	jobs := make([]Job, 0, len(rsp.Hits))
	for _, h := range rsp.Hits {
		if !h.IsAd {
			jobs = append(jobs, h.toJob(c.siteBaseURL))
		}
	}
	return &SearchResult{
		Jobs:        jobs,
		NbHits:      rsp.NbHits,
		Page:        rsp.Page,
		NbPages:     rsp.NbPages,
		HitsPerPage: rsp.HitsPerPage,
	}, nil
}

// Facets enumerates every live searchFilter path and region label with
// its job count, via a zero-hit faceted query.
func (c *Client) Facets(ctx context.Context) (*FacetCounts, error) {
	var rsp searchResponse
	params := url.Values{
		"query":       {""},
		"hitsPerPage": {"0"},
		"facets":      {`["searchFilter","applicantLocationRegions"]`},
	}
	if err := c.query(ctx, params, &rsp); err != nil {
		return nil, err
	}
	return &FacetCounts{SearchFilters: rsp.Facets.SearchFilter, Regions: rsp.Facets.ApplicantLocationRegions}, nil
}

// Detail fetches the job page for id (a [Job.ID] slug) and parses its
// JobPosting JSON-LD block and apply link. An unknown or expired slug is
// an error (the site answers 404).
func (c *Client) Detail(ctx context.Context, id string) (*JobDetail, error) {
	pageURL := c.siteBaseURL + "/remote-jobs/" + url.PathEscape(id) + "/"
	data, code, err := httpx.Do(ctx, c.httpClient, http.MethodGet, pageURL, nil, map[string]string{"User-Agent": "Mozilla/5.0"})
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound {
		return nil, fmt.Errorf("job %q not found; it may have expired", id)
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d fetching %s", code, pageURL)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parse job page %s: %w", pageURL, err)
	}
	var ld *jobPostingLD
	for _, s := range doc.Find(`script[type="application/ld+json"]`).EachIter() {
		var cand jobPostingLD
		if json.Unmarshal([]byte(s.Text()), &cand) == nil && cand.Type == "JobPosting" {
			ld = &cand
			break
		}
	}
	if ld == nil {
		return nil, fmt.Errorf("parse job page %s: no JobPosting JSON-LD block in page", pageURL)
	}
	detail := &JobDetail{
		ID:              id,
		URL:             pageURL,
		Title:           ld.Title,
		Company:         ld.HiringOrganization.Name,
		CompanyLinks:    ld.HiringOrganization.SameAs,
		CompanyLogoURL:  ld.HiringOrganization.Logo,
		DescriptionHTML: ld.Description,
		Types:           ld.EmploymentType,
		LocationType:    ld.JobLocationType,
		Locations:       names(ld.ApplicantLocationRequirements),
		DatePosted:      parseTime("2006-01-02", ld.DatePosted),
		ValidThrough:    parseTime("2006-01-02", ld.ValidThrough),
		ApplyURL:        doc.Find("a[data-apply-url]").AttrOr("data-apply-url", ""),
	}
	if ld.BaseSalary != nil {
		detail.Salary = &Salary{
			Currency: ld.BaseSalary.Currency,
			Min:      ld.BaseSalary.Value.Min,
			Max:      ld.BaseSalary.Value.Max,
			Unit:     ld.BaseSalary.Value.Unit,
		}
	}
	return detail, nil
}

// query POSTs one Algolia query with the public credentials and required
// Referer, decoding the JSON response into out.
func (c *Client) query(ctx context.Context, params url.Values, out *searchResponse) error {
	body, err := json.Marshal(map[string]string{"params": params.Encode()})
	if err != nil {
		return err
	}
	data, code, err := httpx.Do(ctx, c.httpClient, http.MethodPost, c.algoliaBaseURL+"/1/indexes/jobPosts/query", bytes.NewReader(body), map[string]string{
		"Content-Type":             "application/json",
		"X-Algolia-Application-Id": algoliaAppID,
		"X-Algolia-API-Key":        algoliaAPIKey,
		"Referer":                  refererValue,
	})
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		var apiErr struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(data, &apiErr) == nil && apiErr.Message != "" {
			return fmt.Errorf("algolia HTTP %d: %s", code, apiErr.Message)
		}
		return fmt.Errorf("algolia HTTP %d", code)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("parse search response: %w", err)
	}
	return nil
}

// searchResponse mirrors the subset of Algolia's query response the
// client consumes.
type searchResponse struct {
	Hits        []hit `json:"hits"`
	NbHits      int   `json:"nbHits"`
	Page        int   `json:"page"`
	NbPages     int   `json:"nbPages"`
	HitsPerPage int   `json:"hitsPerPage"`
	Facets      struct {
		SearchFilter             map[string]int `json:"searchFilter"`
		ApplicantLocationRegions map[string]int `json:"applicantLocationRegions"`
	} `json:"facets"`
}

// hit is one raw jobPosts record. Fields that render as `false` instead
// of null when absent use falsible types.
type hit struct {
	ObjectID string `json:"objectID"`
	Title    string `json:"title"`
	Company  struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"company"`
	Permalink       string         `json:"permalink"`
	Role            named          `json:"role"`
	EmploymentTypes []named        `json:"employmentTypes"`
	Keywords        []named        `json:"keywords"`
	Locations       []named        `json:"applicantLocations"`
	Regions         []string       `json:"applicantLocationRegions"`
	BaseSalary      falsibleString `json:"baseSalary"`
	Date            string         `json:"date"`
	DatePublished   string         `json:"datePublished"`
	Logo            string         `json:"logo"`
	Highlight       bool           `json:"highlight"`
	IsAd            bool           `json:"is_ad"`
}

// named is the index's recurring {name, url, comma} shape; only the name
// carries job data (url is site navigation, comma is list rendering).
type named struct {
	Name string `json:"name"`
}

// falsibleString decodes fields the index publishes as either a string or
// literal false, mapping false to "".
type falsibleString string

func (f *falsibleString) UnmarshalJSON(b []byte) error {
	if string(b) == "false" {
		*f = ""
		return nil
	}
	return json.Unmarshal(b, (*string)(f))
}

func (h *hit) toJob(siteBaseURL string) Job {
	// abs resolves the index's site-relative paths ("/remote-jobs/…") against
	// the site base URL, passing through absolute URLs and "".
	abs := func(p string) string {
		if p == "" || strings.Contains(p, "://") {
			return p
		}
		return siteBaseURL + p
	}
	return Job{
		ID:          strings.Trim(strings.TrimPrefix(h.Permalink, "/remote-jobs/"), "/"),
		ObjectID:    h.ObjectID,
		Title:       h.Title,
		Company:     h.Company.Name,
		CompanyURL:  abs(h.Company.URL),
		URL:         abs(h.Permalink),
		Role:        h.Role.Name,
		Types:       names(h.EmploymentTypes),
		Keywords:    names(h.Keywords),
		Locations:   names(h.Locations),
		Regions:     h.Regions,
		BaseSalary:  string(h.BaseSalary),
		DateLabel:   h.Date,
		PublishedAt: parseTime("2006-01-02T15:04:05", h.DatePublished),
		LogoURL:     abs(h.Logo),
		Featured:    h.Highlight,
	}
}

func names(ns []named) []string {
	if len(ns) == 0 {
		return nil
	}
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.Name
	}
	return out
}

// parseTime parses a zone-less timestamp in layout; an unparseable value
// yields the zero time.
func parseTime(layout, s string) time.Time {
	t, _ := time.Parse(layout, s)
	return t
}

// jobPostingLD mirrors the page's schema.org JobPosting block.
type jobPostingLD struct {
	Type               string            `json:"@type"`
	Title              string            `json:"title"`
	Description        string            `json:"description"`
	DatePosted         string            `json:"datePosted"`
	ValidThrough       string            `json:"validThrough"`
	EmploymentType     oneOrMany[string] `json:"employmentType"`
	JobLocationType    string            `json:"jobLocationType"`
	HiringOrganization struct {
		Name   string            `json:"name"`
		SameAs oneOrMany[string] `json:"sameAs"`
		Logo   string            `json:"logo"`
	} `json:"hiringOrganization"`
	ApplicantLocationRequirements oneOrMany[named] `json:"applicantLocationRequirements"`
	BaseSalary                    *struct {
		Currency string `json:"currency"`
		Value    struct {
			Min  float64 `json:"minValue"`
			Max  float64 `json:"maxValue"`
			Unit string  `json:"unitText"`
		} `json:"value"`
	} `json:"baseSalary"`
}

// oneOrMany decodes schema.org fields that are a bare object for one
// value and an array for several.
type oneOrMany[T any] []T

func (o *oneOrMany[T]) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '[' {
		return json.Unmarshal(b, (*[]T)(o))
	}
	var one T
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*o = []T{one}
	return nil
}
