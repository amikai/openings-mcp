// Package avature is a client for public Avature career-portal HTML pages.
//
// Avature hosts one or more portals per tenant at
// https://<tenant>.avature.net/<portal> (custom domains exist, e.g.
// careers.unifiservice.com). The customer REST API is auth-gated and the
// portal RSS feed (SearchJobs/feed/) is capped at 20 items with empty
// descriptions, so the server-rendered HTML is the only public surface.
//
// Surface:
//
//   - GET <base>/SearchJobs?search=<kw>&jobOffset=<n> — one listing page.
//     "search" is a platform-level full-text query (honored even on portals
//     without a visible keyword box); it covers titles and descriptions but
//     is not a location filter. "jobOffset" is a true arbitrary zero-based
//     offset. Page size is portal-configured (6-20 observed) and cannot be
//     raised via jobRecordsPerPage.
//   - GET <base>/JobDetail/<slug>/<id> — one posting. The slug segment is
//     cosmetic; only the numeric id matters. An unknown id 302s to
//     <base>/Error, which itself serves HTTP 404.
//
// A locale path segment (e.g. /en_US) is optional: locale-less URLs 302 to
// the portal's default locale with the query string preserved, so base URLs
// omit it.
//
// Quirks:
//
//   - The "1-12 of 436 results" legend is optional per portal; when hidden,
//     [SearchResponse.Total] is -1 and callers fall back to
//     [SearchResponse.HasNext].
//   - Facet filters (location, category, ...) use per-tenant numeric field
//     ids whose options load only via JS autocomplete — there is no portable
//     server-side facet surface.
//   - List-item markup varies by portal theme (article--result,
//     article--jobs, list__item, ...); parsing anchors on JobDetail links
//     and applies per-theme location heuristics, so [Job.Location] can be
//     empty on unrecognized themes.
//   - Posted dates are not rendered on list or detail pages in the observed
//     themes.
//   - Bot protection varies by tenant: some portals answer non-browser
//     clients with an empty HTTP 202 challenge (e.g. Delta) or require
//     login (e.g. Maximus). Roster entries must be verified live.
package avature

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

//go:embed companies.yaml
var companiesYAML []byte

//go:embed testdata/*
var testdataFS embed.FS

func td(name string) []byte {
	b, _ := testdataFS.ReadFile("testdata/" + name)
	return b
}

var (
	// ErrJobNotFound indicates the requested job id redirected to the portal's
	// Error page (Avature's response to unknown or expired ids).
	ErrJobNotFound = errors.New("avature: job not found")
	// ErrCompanyNotFound indicates the portal path does not exist on the host
	// (HTTP 404 on SearchJobs).
	ErrCompanyNotFound = errors.New("avature: company not found")

	// jobDetailPathRE matches a portal JobDetail link and captures the numeric
	// job id in its final path segment. Social-share links never match: they
	// carry the posting URL percent-encoded inside a query string, so the
	// literal "/JobDetail/" segment does not appear.
	jobDetailPathRE = regexp.MustCompile(`/JobDetail/[^/?#]+/(\d+)(?:[?#]|$)`)
	totalOfRE       = regexp.MustCompile(`of\s+([\d,]+)`)
	totalResultsRE  = regexp.MustCompile(`([\d,]+)\s+results?`)
	// localeSegmentRE matches an Avature locale path segment such as "en_US".
	// Roster URLs must omit it: the portal 302s to its default locale itself.
	localeSegmentRE = regexp.MustCompile(`^[a-z]{2}_[A-Z]{2}$`)

	Companies       = roster.MustLoadWith("avature", companiesYAML, companySpec)
	CompaniesBySlug = roster.Index(Companies, func(c Company) string { return c.Slug() })
	companySpec     = roster.Spec[Company]{
		Name:        func(c Company) string { return c.Name },
		Key:         func(c Company) string { return c.Slug() },
		KeyLabel:    "portal",
		UniqueName:  true,
		RequireSort: true,
		Validate: func(c *Company) error {
			if c.Name == "" {
				return fmt.Errorf("company with url %q has empty name", c.URL)
			}
			u, err := url.Parse(c.URL)
			if err != nil {
				return fmt.Errorf("company %q: parse url: %w", c.Name, err)
			}
			if u.Scheme != "https" ||
				u.Host == "" ||
				u.RawQuery != "" ||
				u.Fragment != "" ||
				strings.HasSuffix(u.Path, "/") {
				return fmt.Errorf("company %q: url %q must be https://<host>/<portal>", c.Name, c.URL)
			}
			segs := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
			if len(segs) != 1 || segs[0] == "" || localeSegmentRE.MatchString(segs[0]) {
				return fmt.Errorf("company %q: invalid portal path in url %q", c.Name, c.URL)
			}
			return nil
		},
	}
)

type (
	// Company is a confirmed organization with a public Avature career portal.
	// URL is the portal base without a locale segment
	// (e.g. "https://koch.avature.net/careers").
	Company struct {
		Name string `yaml:"company" json:"company"`
		URL  string `yaml:"url" json:"url"`
	}

	Client struct {
		httpClient *http.Client
		baseURL    string
	}

	// SearchRequest mirrors the SearchJobs query parameters.
	SearchRequest struct {
		// Search is the platform-level full-text query over titles and
		// descriptions. Empty lists the whole board.
		Search string
		// Offset is the zero-based index of the first job. The server honors
		// arbitrary offsets; the page size is portal-configured.
		Offset int
	}

	// SearchResponse holds one portal listing page.
	SearchResponse struct {
		Jobs []Job
		// Total comes from the "1-12 of 436 results" legend, or -1 when the
		// portal hides it.
		Total int
		// HasNext reports whether a next-page pagination link is present.
		HasNext bool
	}

	// Job is one listing item.
	Job struct {
		// ID is the numeric final segment of the posting URL, the only stable
		// job key.
		ID    string
		Title string
		// Location is best-effort per portal theme; empty when the theme
		// renders none that the parser recognizes.
		Location string
		// URL is the posting link as rendered (slug-full, locale-full).
		URL string
	}

	// Field is one label/value metadata pair from a detail page. Labels are
	// portal-specific (e.g. "Location(s)", "Business Area", "Ref #").
	Field struct {
		Label string
		Value string
	}

	JobDetailResponse struct {
		ID    string
		Title string
		// DescriptionHTML is the posting body: every details section minus the
		// label/value fields reported in Fields.
		DescriptionHTML string
		URL             string
		Fields          []Field
	}
)

// Slug returns the portal's roster key: the base URL without its scheme
// (e.g. "koch.avature.net/careers"). Host plus portal name stays unique
// even when one tenant hosts several portals.
func (c Company) Slug() string { return strings.TrimPrefix(c.URL, "https://") }

func (c Company) CareersURL() string { return c.URL + "/SearchJobs" }

func loadCompanies(data []byte) ([]Company, error) { return roster.Load(data, companySpec) }

// NewClient builds a client for one portal base URL without a locale
// segment (e.g. "https://koch.avature.net/careers").
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

func (d *JobDetailResponse) fieldVal(match func(string) bool) string {
	for _, f := range d.Fields {
		if match(f.Label) {
			return f.Value
		}
	}
	return ""
}

func (d *JobDetailResponse) Location() string {
	return d.fieldVal(func(l string) bool { return strings.Contains(strings.ToLower(l), "location") })
}

// Company returns the portal's "Company" field, set by tenants that host
// several brands on one portal (e.g. Koch subsidiaries).
func (d *JobDetailResponse) Company() string {
	return d.fieldVal(func(l string) bool { return strings.EqualFold(l, "Company") })
}

func (c *Client) JobURL(id string) string { return c.baseURL + "/JobDetail/job/" + id }

func (c *Client) Search(ctx context.Context, req *SearchRequest) (*SearchResponse, error) {
	if req == nil {
		req = &SearchRequest{}
	}
	u, err := url.Parse(c.baseURL + "/SearchJobs")
	if err != nil {
		return nil, fmt.Errorf("parse base url %q: %w", c.baseURL, err)
	}
	q := u.Query()
	if s := strings.TrimSpace(req.Search); s != "" {
		q.Set("search", s)
	}
	if req.Offset > 0 {
		q.Set("jobOffset", strconv.Itoa(req.Offset))
	}
	u.RawQuery = q.Encode()
	doc, status, _, err := c.getHTML(ctx, u.String())
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	switch status {
	case http.StatusNotFound:
		return nil, fmt.Errorf("search jobs: %w", ErrCompanyNotFound)
	case http.StatusAccepted:
		return nil, errors.New("search jobs: HTTP 202 bot challenge; this portal blocks non-browser clients")
	case http.StatusOK:
		return parseSearchHTML(doc), nil
	default:
		return nil, fmt.Errorf("search jobs: HTTP %d", status)
	}
}

// JobDetail expects a [Job.ID] returned by [Client.Search]. The slug
// segment of the live URL is cosmetic; this always uses "job".
func (c *Client) JobDetail(ctx context.Context, id string) (*JobDetailResponse, error) {
	if id = strings.TrimSpace(id); id == "" {
		return nil, errors.New("avature: empty job id")
	}
	if _, err := strconv.Atoi(id); err != nil {
		return nil, fmt.Errorf("avature: job id %q must be numeric", id)
	}
	doc, status, finalURL, err := c.getHTML(ctx, c.JobURL(id))
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", id, err)
	}
	// Unknown ids redirect to <base>/Error, which serves 404.
	if status == http.StatusNotFound ||
		status == http.StatusGone ||
		(finalURL != nil && strings.HasSuffix(finalURL.Path, "/Error")) {
		return nil, fmt.Errorf("job detail %q: %w", id, ErrJobNotFound)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("job detail %q: HTTP %d", id, status)
	}
	detail, ok := parseJobDetailHTML(doc, id)
	if !ok {
		return nil, fmt.Errorf("job detail %q: unrecognized detail page", id)
	}
	detail.URL = c.JobURL(id)
	return detail, nil
}

// getHTML issues one GET, following redirects (locale-less URLs 302 to the
// portal's default locale). It returns the final response's document,
// status, and URL.
func (c *Client) getHTML(ctx context.Context, rawURL string) (*goquery.Document, int, *url.URL, error) {
	var finalURL *url.URL
	hc := *c.httpClient
	prev := hc.CheckRedirect
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		finalURL = req.URL
		if prev != nil {
			return prev(req, via)
		}
		return nil
	}
	body, status, err := httpx.Do(ctx, &hc, http.MethodGet, rawURL, nil, map[string]string{
		"User-Agent":      userAgent,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-US,en;q=0.9",
	})
	if err != nil {
		return nil, status, finalURL, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	return doc, status, finalURL, err
}

func parseSearchHTML(doc *goquery.Document) *SearchResponse {
	res := &SearchResponse{
		Jobs:    []Job{},
		Total:   parseTotal(doc),
		HasNext: doc.Find("a.paginationNextLink").Length() > 0,
	}
	// Item markup varies by portal theme, so anchor on JobDetail links and
	// dedupe by id: the title link precedes any Apply link for the same
	// posting in document order.
	index := map[string]int{}
	for _, a := range doc.Find("a[href]").EachIter() {
		href := a.AttrOr("href", "")
		m := jobDetailPathRE.FindStringSubmatch(href)
		if m == nil {
			continue
		}
		id, title := m[1], normSpace(a.Text())
		if i, ok := index[id]; ok {
			// An icon-only title link can be empty; take the first non-empty text
			// seen for the id.
			res.Jobs[i].Title = cmp.Or(res.Jobs[i].Title, title)
			continue
		}
		index[id] = len(res.Jobs)
		res.Jobs = append(res.Jobs, Job{
			ID:       id,
			Title:    title,
			Location: itemLocation(a),
			URL:      href,
		})
	}
	return res
}

// parseTotal reads the results legend. The legend text is the primary
// source ("1-12 of 436 results"); zero-result pages leave the text empty
// but keep an aria-label ("0 results"). No legend element means the portal
// hides counts entirely.
func parseTotal(doc *goquery.Document) int {
	legend := doc.Find(".list-controls__text__legend").First()
	if legend.Length() == 0 {
		return -1
	}
	text := normSpace(legend.Text())
	for _, p := range []struct {
		re *regexp.Regexp
		s  string
	}{
		{totalOfRE, text},
		{totalResultsRE, text},
		{totalResultsRE, legend.AttrOr("aria-label", "")},
	} {
		if m := p.re.FindStringSubmatch(p.s); m != nil {
			if n, err := strconv.Atoi(strings.ReplaceAll(m[1], ",", "")); err == nil {
				return n
			}
			return -1
		}
	}
	return -1
}

// itemLocation extracts a listing item's location, trying each known portal
// theme in turn.
func itemLocation(a *goquery.Selection) string {
	item := a.Closest("article, li, .list__item").First()
	if item.Length() == 0 {
		return ""
	}
	// Bloomberg-style subtitle span.
	if loc := normSpace(item.Find(".list-item-location").First().Text()); loc != "" {
		return loc
	}
	// Koch-style label/value card fields ("Location:" / "Atlanta, Georgia").
	for _, f := range item.Find(".article__content__field").EachIter() {
		if strings.Contains(strings.ToLower(f.Find(".article__content__field__label").Text()), "location") {
			if loc := normSpace(f.Find(".article__content__field__value").Text()); loc != "" {
				return loc
			}
		}
	}
	// Deloitte-style subtitle list ("<strong>Location:</strong> <span>Zaventem</span>").
	for _, s := range item.Find("strong").EachIter() {
		if strings.Contains(strings.ToLower(s.Text()), "location") {
			if loc := normSpace(s.NextFiltered("span").First().Text()); loc != "" {
				return loc
			}
		}
	}
	// Footer info tagged with an address icon ("<span class='icon icon-address'/> Argentina").
	if icon := item.Find(".icon-address").First(); icon.Length() > 0 {
		return normSpace(icon.Parent().Text())
	}
	return ""
}

func parseJobDetailHTML(doc *goquery.Document, id string) (*JobDetailResponse, bool) {
	// The title prefers og:title (present on every observed portal), then the
	// banner heading, then the raw <title> text.
	d := &JobDetailResponse{ID: id, Title: cmp.Or(
		normSpace(doc.Find(`meta[property="og:title"]`).AttrOr("content", "")),
		normSpace(doc.Find(".banner__text__title").First().Text()),
		normSpace(doc.Find("title").First().Text()),
	)}
	// Metadata fields. Portals duplicate the section for mobile and desktop, so
	// dedupe by label keeping the first occurrence.
	seen := map[string]bool{}
	for _, f := range doc.Find(".article__content__view__field").EachIter() {
		label := normSpace(f.Find(".article__content__view__field__label").First().Text())
		low := strings.ToLower(label)
		if label == "" || seen[low] {
			continue
		}
		seen[low] = true
		d.Fields = append(d.Fields, Field{
			Label: label,
			Value: normSpace(f.Find(".article__content__view__field__value").First().Text()),
		})
	}
	// Description: every details section's content minus the label/value
	// fields captured above. Some themes put the body in a rich-text field,
	// others directly in the section content, so removing labeled fields keeps
	// both.
	var parts []string
	for _, sec := range doc.Find("article.article--details").EachIter() {
		for _, f := range sec.Find(".article__content__view__field").EachIter() {
			if f.Find(".article__content__view__field__label").Length() > 0 {
				f.Remove()
			}
		}
		for _, c := range sec.Find(".article__content").EachIter() {
			if normSpace(c.Text()) != "" {
				if h, err := c.Html(); err == nil {
					parts = append(parts, h)
				}
			}
		}
	}
	d.DescriptionHTML = strings.Join(parts, "\n")
	return d, d.Title != "" && (len(d.Fields) > 0 || d.DescriptionHTML != "")
}

func normSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// NewMockServer returns an httptest.Server that replays captured Avature
// portal HTML under /careers (Bloomberg captures, plus the Koch detail as
// id 161128), /nolegend (Koch listing), and /jobs-theme (Avature's own
// portal). The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/careers/SearchJobs": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			switch {
			case q.Get("search") == "zzzznonexistentkeyword12345":
				mockhttp.WriteHTML(w, http.StatusOK, td("search_no_results_rsp.html"))
			case q.Get("search") == "engineer":
				mockhttp.WriteHTML(w, http.StatusOK, td("search_filtered_rsp.html"))
			case q.Get("jobOffset") == "12":
				mockhttp.WriteHTML(w, http.StatusOK, td("search_offset_rsp.html"))
			default:
				mockhttp.WriteHTML(w, http.StatusOK, td("search_rsp.html"))
			}
		},
		"/nolegend/SearchJobs":   mockhttp.HTML(td("search_no_legend_rsp.html")),
		"/jobs-theme/SearchJobs": mockhttp.HTML(td("search_jobs_theme_rsp.html")),
		"/careers/JobDetail/": func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/20873"):
				mockhttp.WriteHTML(w, http.StatusOK, td("job_detail_rsp.html"))
			case strings.HasSuffix(r.URL.Path, "/161128"):
				mockhttp.WriteHTML(w, http.StatusOK, td("job_detail_fields_rsp.html"))
			default:
				// Live portals 302 unknown ids to <base>/Error.
				http.Redirect(w, r, "/careers/Error", http.StatusFound)
			}
		},
		"/careers/Error": mockhttp.HTMLStatus(http.StatusNotFound, td("job_detail_not_found_rsp.html")),
	})
}
