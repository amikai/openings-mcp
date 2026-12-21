package synopsys

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"golang.org/x/net/html"
)

const (
	defaultBaseURL = "https://careers.synopsys.com"

	// orgID is Synopsys's company ID on the TalentBrew ATS platform (a multi-tenant
	// system shared across many employers' career sites). It identifies which
	// company's job data to query and is fixed, not user-supplied.
	orgID = "44408"
)

var (
	jsonHeaders = map[string]string{
		"User-Agent": httpx.BrowserUA,
		"Accept":     "application/json",
	}
	htmlHeaders = map[string]string{
		"User-Agent": httpx.BrowserUA,
		"Accept":     "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
	}
)

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// Config holds configuration for a Synopsys Client.
type Config struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewClient creates a new Synopsys client using the provided configuration.
// If BaseURL is empty, defaultBaseURL is used.
// If HTTPClient is nil, http.DefaultClient is used.
func NewClient(conf Config) *Client {
	return &Client{
		httpClient: cmp.Or(conf.HTTPClient, http.DefaultClient),
		baseURL:    strings.TrimRight(cmp.Or(conf.BaseURL, defaultBaseURL), "/"),
	}
}

type facetFilter struct {
	ID        string
	FacetType int
	Display   string
	Count     int
	IsApplied bool
	FieldName string
}

type JobsRequest struct {
	Keywords       string
	Location       *Location
	Page           int
	RecordsPerPage int
	SortCriteria   int // 0=Most Relevant, 13=Most Recent
	IsPagination   bool
	FacetFilters   []facetFilter
}

// Location filters search results to a geocoded place. Free-text alone does
// nothing on this API; all four fields must be sent together, resolved via
// Client.ResolveLocation. Build one from a LocationSuggestion with AsFilter.
type Location struct {
	Display   string // human-readable label, cosmetic only
	Latitude  float64
	Longitude float64
	Type      int    // suggestion's "lt" field
	Path      string // suggestion's "lp" field, dash-separated ancestor IDs
}

// LocationSuggestion is one geocoded candidate returned by
// Client.ResolveLocation for a partial place name typed by the user.
type LocationSuggestion struct {
	ID           int     `json:"id"`
	Value        string  `json:"value"`
	Latitude     float64 `json:"lat"`
	Longitude    float64 `json:"lon"`
	Type         int     `json:"type"`
	City         string  `json:"city"`
	Division1    string  `json:"division1"`
	Country      string  `json:"country"`
	Path         string  `json:"lp"`
	LocationType int     `json:"lt"`
	PostalCode   string  `json:"pc"`
}

// AsFilter converts a suggestion into the location filter accepted by
// JobsRequest.
func (s LocationSuggestion) AsFilter() *Location {
	return &Location{
		Display:   s.Value,
		Latitude:  s.Latitude,
		Longitude: s.Longitude,
		Type:      s.LocationType,
		Path:      s.Path,
	}
}

type Job struct {
	Title     string
	Location  string
	Category  string
	Posted    string
	DisplayID string
	JobID     string // numeric ID in URL
	City      string // URL segment
	Slug      string // URL segment
}

func (j Job) URL() string { return JobURL(j.City, j.Slug, j.JobID) }

// JobURL returns the public posting URL for the city, slug, and numeric job
// ID carried by a search result. It always points at the live careers site:
// the URL is for a human to open, not for this client to fetch.
func JobURL(city, slug, jobID string) string {
	return defaultBaseURL + "/job/" + city + "/" + slug + "/" + orgID + "/" + jobID
}

type JobsResponse struct {
	TotalResults int
	TotalPages   int
	CurrentPage  int
	Jobs         []Job
	HasJobs      bool
	HasContent   bool
}

type JobDetailResponse struct {
	Title          string
	DatePosted     string
	Locations      []string
	Category       string
	HireType       string
	RemoteEligible string
	Description    string
	DisplayID      string
}

// Jobs returns summaries whose [Job.City], [Job.Slug], and [Job.JobID]
// values identify postings for [Client.JobDetail].
func (c *Client) Jobs(ctx context.Context, p *JobsRequest) (*JobsResponse, error) {
	raw, err := httpx.GetJSON[struct {
		Results    string `json:"results"`
		HasJobs    bool   `json:"hasJobs"`
		HasContent bool   `json:"hasContent"`
	}](ctx, c.httpClient, c.baseURL+"/search-jobs/results?"+buildSearchQuery(p).Encode(), jsonHeaders)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	result, err := parseSearchResults(raw.Results)
	if err != nil {
		return nil, fmt.Errorf("search jobs: parse: %w", err)
	}
	// hasJobs is upstream's own signal; zero parsed cards despite it means
	// the results markup changed, not an empty search.
	if raw.HasJobs && len(result.Jobs) == 0 {
		return nil, errors.New("search jobs: upstream reports jobs but none parsed from results HTML")
	}
	result.HasJobs = raw.HasJobs
	result.HasContent = raw.HasContent
	return result, nil
}

// ResolveLocation geocodes a partial place name typed by the user. Its result
// must be passed as JobsRequest.Location (via LocationSuggestion.AsFilter) for
// location filtering to have any effect on Jobs — see package docs.
func (c *Client) ResolveLocation(ctx context.Context, term string) ([]LocationSuggestion, error) {
	q := url.Values{"term": {term}, "countryCodes": {""}, "lat": {""}, "lon": {""}}
	s, err := httpx.GetJSON[[]LocationSuggestion](ctx, c.httpClient, c.baseURL+"/search-jobs/locations?"+q.Encode(), jsonHeaders)
	if err != nil {
		return nil, fmt.Errorf("resolve location: %w", err)
	}
	return s, nil
}

// JobDetail expects city, slug, and jobID from one [Job] returned by
// [Client.Jobs].
func (c *Client) JobDetail(ctx context.Context, city, slug, jobID string) (*JobDetailResponse, error) {
	doc, err := httpx.GetHTML(ctx, c.httpClient, fmt.Sprintf("%s/job/%s/%s/%s/%s", c.baseURL, city, slug, orgID, jobID), htmlHeaders)
	if err != nil {
		return nil, fmt.Errorf("job detail: %w", err)
	}
	result, err := parseJobDetail(doc)
	if err != nil {
		return nil, fmt.Errorf("job detail: parse: %w", err)
	}
	return result, nil
}

func buildSearchQuery(p *JobsRequest) url.Values {
	// Fixed params the TalentBrew /search-jobs/results endpoint expects on every
	// call, regardless of query; not user-controllable.
	q := url.Values{
		"SearchType":              {"5"},
		"ResultsType":             {"0"},
		"SortDirection":           {"0"},
		"Distance":                {"50"},
		"RadiusUnitType":          {"0"},
		"ShowRadius":              {"False"},
		"SearchResultsModuleName": {"Search Results"},
		"SearchFiltersModuleName": {"Search Filters"},
		"CurrentPage":             {strconv.Itoa(cmp.Or(p.Page, 1))},
		"RecordsPerPage":          {strconv.Itoa(cmp.Or(p.RecordsPerPage, 15))},
		"SortCriteria":            {strconv.Itoa(p.SortCriteria)},
		"IsPagination":            {map[bool]string{false: "False", true: "True"}[p.IsPagination]},
	}
	if p.Keywords != "" {
		q.Set("Keywords", p.Keywords)
	}
	if p.Location != nil {
		q.Set("Location", p.Location.Display)
		q.Set("Latitude", strconv.FormatFloat(p.Location.Latitude, 'f', -1, 64))
		q.Set("Longitude", strconv.FormatFloat(p.Location.Longitude, 'f', -1, 64))
		q.Set("LocationType", strconv.Itoa(p.Location.Type))
		q.Set("LocationPath", p.Location.Path)
	}
	for i, f := range p.FacetFilters {
		px := "FacetFilters[" + strconv.Itoa(i) + "]."
		q.Set(px+"ID", f.ID)
		q.Set(px+"FacetType", strconv.Itoa(f.FacetType))
		q.Set(px+"Display", f.Display)
		q.Set(px+"Count", strconv.Itoa(f.Count))
		q.Set(px+"IsApplied", strconv.FormatBool(f.IsApplied))
		q.Set(px+"FieldName", f.FieldName)
		if f.ID != "" {
			q.Set("ActiveFacetID", f.ID)
		}
	}
	return q
}

func parseSearchResults(resultsHTML string) (*JobsResponse, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(resultsHTML))
	if err != nil {
		return nil, err
	}
	var res JobsResponse
	if sec := doc.Find("section#search-results").First(); sec.Length() > 0 {
		res.TotalResults, _ = strconv.Atoi(sec.AttrOr("data-total-results", ""))
		res.TotalPages, _ = strconv.Atoi(sec.AttrOr("data-total-pages", ""))
		res.CurrentPage, _ = strconv.Atoi(sec.AttrOr("data-current-page", ""))
	}
	for _, li := range doc.Find("li.search-results-list__list-item").EachIter() {
		var j Job
		// href = /job/{city}/{slug}/44408/{jobID}
		href := li.Find("a.sr-job-link").First().AttrOr("href", "")
		if parts := strings.Split(strings.TrimPrefix(href, "/job/"), "/"); len(parts) >= 4 {
			j.City, j.Slug, j.JobID = parts[0], parts[1], parts[3]
		}
		text := func(sel, prefix string) string {
			return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(li.Find(sel).First().Text()), prefix))
		}
		j.Title = text("h2", "")
		j.Location = text("span.job-location", "")
		j.Category = text("span.category", "Category:")
		j.Posted = text("span.job-date-posted", "Posted:")
		j.DisplayID = text("span.jobId", "Job ID:")
		if j.JobID != "" {
			res.Jobs = append(res.Jobs, j)
		}
	}
	return &res, nil
}

func parseJobDetail(doc *goquery.Document) (*JobDetailResponse, error) {
	// jobPostingLD is the JSON-LD JobPosting subset the detail parser reads.
	// @type is any because JSON-LD allows both a string and a list of strings.
	type jobPostingLD struct {
		Type        any    `json:"@type"`
		Title       string `json:"title"`
		DatePosted  string `json:"datePosted"`
		Identifier  string `json:"identifier"`
		JobLocation []struct {
			Address struct {
				Locality string `json:"addressLocality"`
				Country  string `json:"addressCountry"`
			} `json:"address"`
		} `json:"jobLocation"`
	}
	isJP := func(t any) bool {
		switch v := t.(type) {
		case string:
			return v == "JobPosting"
		case []any:
			return slices.Contains(v, any("JobPosting"))
		}
		return false
	}
	// xq -q "script[type='application/ld+json']" --html | jq '{title, datePosted, identifier, jobLocation}'
	// Pages may carry other JSON-LD blocks (Organization, WebSite) before
	// the posting, so select by @type instead of taking the first block.
	var ld *jobPostingLD
	for _, s := range doc.Find(`script[type="application/ld+json"]`).EachIter() {
		var cand jobPostingLD
		if json.Unmarshal([]byte(s.Text()), &cand) == nil && isJP(cand.Type) && cand.Title != "" {
			ld = &cand
			break
		}
	}
	if ld == nil {
		return nil, errors.New("no JobPosting JSON-LD found")
	}
	var locs []string
	for _, l := range ld.JobLocation {
		if l.Address.Locality != "" {
			locs = append(locs, l.Address.Locality+", "+l.Address.Country)
		}
	}
	res := &JobDetailResponse{
		Title:      ld.Title,
		DatePosted: ld.DatePosted,
		Locations:  locs,
		DisplayID:  ld.Identifier,
	}
	// xq -q "div.ats-description" --html
	if ats := doc.Find("div.ats-description").First(); ats.Length() > 0 {
		var h3Seen bool
		var sb strings.Builder
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.TextNode {
				sb.WriteString(n.Data)
				return
			}
			isBlk := n.Type == html.ElementNode &&
				(n.Data == "h1" || n.Data == "h2" || n.Data == "h3" || n.Data == "h4" || n.Data == "h5" || n.Data == "p")
			if n.Type == html.ElementNode && (isBlk || n.Data == "li" || n.Data == "br") {
				sb.WriteByte('\n')
				if n.Data == "br" {
					return
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			if isBlk {
				sb.WriteByte('\n')
			}
		}
		// The h3 metadata spans carry category, hire type and remote eligibility:
		//   xq -q "span.job-category.job-info" --html
		//   xq -q "span.job-type.job-info" --html
		//   xq -q "span.job-remote.job-info" --html
		targets := []struct {
			cls, pre string
			dst      *string
		}{
			{"job-category", "Category", &res.Category},
			{"job-type", "Hire Type", &res.HireType},
			{"job-remote", "Remote Eligible", &res.RemoteEligible},
		}
		// Direct children:
		//   1. skip leading span.job-info
		//   2. first h3 = metadata container → extract category/hireType/remote
		//   3. rest = job description
		for _, c := range ats.Contents().EachIter() {
			n := c.Nodes[0]
			if n.Type == html.ElementNode && n.Data == "span" && strings.Contains(c.AttrOr("class", ""), "job-info") {
				continue
			}
			if n.Type == html.ElementNode && n.Data == "h3" && !h3Seen {
				h3Seen = true
				for _, s := range c.Find("span").EachIter() {
					cls, txt := s.AttrOr("class", ""), strings.TrimSpace(s.Text())
					for _, t := range targets {
						if strings.Contains(cls, t.cls) {
							*t.dst = strings.TrimSpace(strings.TrimPrefix(txt, t.pre))
						}
					}
				}
				continue
			}
			walk(n)
		}
		res.Description = strings.TrimSpace(strings.ReplaceAll(sb.String(), "\r", ""))
	}
	return res, nil
}
