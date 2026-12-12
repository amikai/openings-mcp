package oracle

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

// ErrJobNotFound indicates that Oracle returned an empty detail collection.
var ErrJobNotFound = errors.New("oracle: job not found")

// Site identifies one public Oracle Recruiting Cloud Candidate Experience
// site. Site is the public URL alias, while SiteNumber is the internal finder
// value read from the career page.
type Site struct {
	CareersURL string `json:"careersUrl"`
	APIBaseURL string `json:"apiBaseUrl"`
	Site       string `json:"site"`
	SiteNumber string `json:"siteNumber"`
	Language   string `json:"language"`
}

// JobURL returns the human-facing URL for a public requisition.
func (s Site) JobURL(id string) string {
	return strings.TrimSuffix(s.CareersURL, "/jobs") + "/job/" + url.PathEscape(id)
}

func validateHTTPURL(raw, label string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", label, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%s must use http or https", label)
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("%s must include a host", label)
	}
	return u, nil
}

// DiscoverSite fetches a Candidate Experience page and reads its API origin,
// public site alias, internal site number, and language from the base element.
// Older Oracle themes omit data-apibaseurl and data-sitenumber; those fall back
// to the page origin and public site alias.
func DiscoverSite(ctx context.Context, rawURL string, httpClient *http.Client) (Site, error) {
	pageURL, err := validateHTTPURL(rawURL, "careers url")
	if err != nil {
		return Site{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL.String(), nil)
	if err != nil {
		return Site{}, fmt.Errorf("create careers request: %w", err)
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("User-Agent", httpx.BrowserUA)

	resp, err := cmp.Or(httpClient, http.DefaultClient).Do(req)
	if err != nil {
		return Site{}, fmt.Errorf("fetch careers page: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Site{}, fmt.Errorf("fetch careers page: http %d", resp.StatusCode)
	}
	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return Site{}, fmt.Errorf("parse careers page: %w", err)
	}
	return parseSiteDocument(doc, resp.Request.URL)
}

func parseSiteDocument(doc *goquery.Document, pageURL *url.URL) (Site, error) {
	base := doc.Find("base").First()
	if base.Length() == 0 {
		return Site{}, errors.New("oracle: careers page has no base element")
	}
	baseURL := pageURL
	if href := strings.TrimSpace(base.AttrOr("href", "")); href != "" {
		ref, err := url.Parse(href)
		if err != nil {
			return Site{}, fmt.Errorf("oracle: parse base href: %w", err)
		}
		baseURL = pageURL.ResolveReference(ref)
	}

	language, siteAlias, ok := candidateExperiencePath(baseURL.Path)
	if !ok {
		language, siteAlias, ok = candidateExperiencePath(pageURL.Path)
	}
	if !ok {
		return Site{}, fmt.Errorf("oracle: unrecognized candidate experience path %q", pageURL.Path)
	}

	siteNumber := cmp.Or(strings.TrimSpace(base.AttrOr("data-sitenumber", "")), siteAlias)
	if err := validateFinderAtom("site number", siteNumber); err != nil {
		return Site{}, err
	}

	apiBaseURL := (&url.URL{Scheme: pageURL.Scheme, Host: pageURL.Host}).String()
	if rawAPIBase := strings.TrimSpace(base.AttrOr("data-apibaseurl", "")); rawAPIBase != "" {
		apiURL, err := validateHTTPURL(rawAPIBase, "oracle: api base url")
		if err != nil {
			return Site{}, err
		}
		apiBaseURL = strings.TrimRight(apiURL.String(), "/")
	}

	careersBase := *baseURL
	careersBase.RawQuery, careersBase.Fragment, careersBase.RawPath = "", "", ""
	careersBase.Path = strings.TrimRight(careersBase.Path, "/") + "/jobs"

	return Site{
		CareersURL: careersBase.String(),
		APIBaseURL: apiBaseURL,
		Site:       siteAlias,
		SiteNumber: siteNumber,
		Language:   language,
	}, nil
}

func candidateExperiencePath(rawPath string) (language, site string, ok bool) {
	segs := strings.Split(strings.Trim(rawPath, "/"), "/")
	for i := 0; i+4 < len(segs); i++ {
		if !strings.EqualFold(segs[i], "hcmUI") ||
			!strings.EqualFold(segs[i+1], "CandidateExperience") ||
			!strings.EqualFold(segs[i+3], "sites") {
			continue
		}
		if segs[i+2] == "" || segs[i+4] == "" {
			return "", "", false
		}
		return segs[i+2], segs[i+4], true
	}
	return "", "", false
}

// Facet names one standard Oracle Candidate Experience facet.
type Facet string

const (
	FacetTitle         Facet = "title"
	FacetLocation      Facet = "location"
	FacetCategory      Facet = "category"
	FacetPostingDate   Facet = "posting-date"
	FacetWorkLocation  Facet = "work-location"
	FacetOrganization  Facet = "organization"
	FacetWorkplaceType Facet = "workplace-type"
)

type facetDef struct {
	listToken string
	selected  string
}

var facetDefs = map[Facet]facetDef{
	FacetTitle:         {listToken: "TITLES", selected: "selectedTitlesFacet"},
	FacetLocation:      {listToken: "LOCATIONS", selected: "selectedLocationsFacet"},
	FacetCategory:      {listToken: "CATEGORIES", selected: "selectedCategoriesFacet"},
	FacetPostingDate:   {listToken: "POSTING_DATES", selected: "selectedPostingDatesFacet"},
	FacetWorkLocation:  {listToken: "WORK_LOCATIONS", selected: "selectedWorkLocationsFacet"},
	FacetOrganization:  {listToken: "ORGANIZATIONS", selected: "selectedOrganizationsFacet"},
	FacetWorkplaceType: {listToken: "WORKPLACE_TYPES", selected: "selectedWorkplaceTypesFacet"},
}

var allFacets = []Facet{
	FacetTitle,
	FacetLocation,
	FacetCategory,
	FacetWorkplaceType,
	FacetPostingDate,
	FacetWorkLocation,
	FacetOrganization,
}

// AllFacets returns the standard facets in stable Oracle request order.
func AllFacets() []Facet { return append([]Facet(nil), allFacets...) }

// ParseFacet parses a CLI/API facet name.
func ParseFacet(value string) (Facet, error) {
	f := Facet(strings.ToLower(strings.TrimSpace(value)))
	if _, ok := facetDefs[f]; !ok {
		return "", fmt.Errorf("unknown facet %q", value)
	}
	return f, nil
}

// SearchRequest describes one server-side requisition search.
type SearchRequest struct {
	Keyword string
	Limit   int
	Offset  int
	Facets  []Facet
	Filters map[Facet][]string
}

// SearchResult is one page of public requisitions and optional facets.
type SearchResult struct {
	Total  int                     `json:"total"`
	Limit  int                     `json:"limit"`
	Offset int                     `json:"offset"`
	Jobs   []JobSummary            `json:"jobs"`
	Facets map[Facet][]FacetOption `json:"facets,omitempty"`
}

// JobSummary contains the compact fields returned by Oracle search.
type JobSummary struct {
	ID                 string    `json:"id"`
	Title              string    `json:"title"`
	PostedAt           time.Time `json:"postedAt,omitzero"`
	PrimaryLocation    string    `json:"primaryLocation,omitempty"`
	SecondaryLocations []string  `json:"secondaryLocations,omitempty"`
	WorkplaceType      string    `json:"workplaceType,omitempty"`
	WorkplaceTypeCode  string    `json:"workplaceTypeCode,omitempty"`
	URL                string    `json:"url"`
}

// FacetOption is one filter value and its live result count.
type FacetOption struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Job is one public requisition detail record.
type Job struct {
	ID                       string    `json:"id"`
	Title                    string    `json:"title"`
	PostedAt                 time.Time `json:"postedAt,omitzero"`
	PrimaryLocation          string    `json:"primaryLocation,omitempty"`
	SecondaryLocations       []string  `json:"secondaryLocations,omitempty"`
	WorkplaceType            string    `json:"workplaceType,omitempty"`
	DescriptionHTML          string    `json:"descriptionHtml,omitempty"`
	CorporateDescriptionHTML string    `json:"corporateDescriptionHtml,omitempty"`
	ResponsibilitiesHTML     string    `json:"responsibilitiesHtml,omitempty"`
	QualificationsHTML       string    `json:"qualificationsHtml,omitempty"`
	URL                      string    `json:"url"`
}

// SiteClient binds the generated Oracle client to one discovered career site.
type SiteClient struct {
	site Site
	api  *Client
}

type acceptJSONTransport struct{ base http.RoundTripper }

func (t acceptJSONTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c := req.Clone(req.Context())
	c.Header.Set("Accept", "application/json")
	return t.base.RoundTrip(c)
}

// NewSiteClient constructs a client for a previously discovered site.
func NewSiteClient(site Site, httpClient *http.Client) (*SiteClient, error) {
	if site.APIBaseURL == "" {
		return nil, errors.New("oracle: api base url is required")
	}
	if err := validateFinderAtom("site number", site.SiteNumber); err != nil {
		return nil, err
	}
	hc := *cmp.Or(httpClient, http.DefaultClient)
	hc.Transport = acceptJSONTransport{base: cmp.Or(hc.Transport, http.DefaultTransport)}
	api, err := NewClient(site.APIBaseURL, WithClient(&hc))
	if err != nil {
		return nil, fmt.Errorf("oracle: create api client: %w", err)
	}
	return &SiteClient{site: site, api: api}, nil
}

func DiscoverClient(ctx context.Context, rawURL string, httpClient *http.Client) (*SiteClient, error) {
	site, err := DiscoverSite(ctx, rawURL, httpClient)
	if err != nil {
		return nil, err
	}
	return NewSiteClient(site, httpClient)
}

func (c *SiteClient) Site() Site { return c.site }

const (
	siteSearchFields = "TotalJobsCount,Limit,Offset;" +
		"requisitionList:Id,Title,PostedDate,PrimaryLocation,WorkplaceType,WorkplaceTypeCode;" +
		"requisitionList.secondaryLocations:Name;" +
		"titlesFacet:Id,Name,TotalCount;locationsFacet:Id,Name,TotalCount;" +
		"categoriesFacet:Id,Name,TotalCount;postingDatesFacet:Id,Name,TotalCount;" +
		"workLocationsFacet:Id,Name,TotalCount;organizationsFacet:Id,Name,TotalCount;" +
		"workplaceTypesFacet:Id,Name,TotalCount"
	siteDetailFields = "Id,Title,ExternalPostedStartDate,PrimaryLocation,WorkplaceType," +
		"ExternalDescriptionStr,CorporateDescriptionStr,ExternalResponsibilitiesStr," +
		"ExternalQualificationsStr;secondaryLocations:Name"
)

func (c *SiteClient) Search(ctx context.Context, req SearchRequest) (*SearchResult, error) {
	if req.Limit < 1 || req.Limit > 100 {
		return nil, fmt.Errorf("oracle: limit must be between 1 and 100, got %d", req.Limit)
	}
	if req.Offset < 0 {
		return nil, fmt.Errorf("oracle: offset must be >= 0, got %d", req.Offset)
	}
	finder, err := c.searchFinder(req)
	if err != nil {
		return nil, err
	}
	lang := NewOptString(cmp.Or(c.site.Language, "en"))
	resp, err := c.api.SearchJobs(ctx, SearchJobsParams{
		OnlyData:       SearchJobsOnlyDataTrue,
		Fields:         NewOptString(siteSearchFields),
		Finder:         finder,
		AcceptLanguage: lang,
		OraIrcLanguage: lang,
	})
	if err != nil {
		return nil, fmt.Errorf("oracle: search jobs: %w", err)
	}
	if len(resp.Items) != 1 {
		return nil, fmt.Errorf("oracle: search returned %d state items", len(resp.Items))
	}
	p := resp.Items[0]
	res := &SearchResult{
		Total:  p.TotalJobsCount,
		Limit:  p.Limit,
		Offset: p.Offset,
		Jobs:   make([]JobSummary, 0, len(p.RequisitionList)),
		Facets: make(map[Facet][]FacetOption),
	}
	for _, item := range p.RequisitionList {
		id := item.ID.Or("")
		res.Jobs = append(res.Jobs, JobSummary{
			ID:                 id,
			Title:              item.Title.Or(""),
			PostedAt:           item.PostedDate.Or(time.Time{}),
			PrimaryLocation:    item.PrimaryLocation.Or(""),
			SecondaryLocations: secondaryLocationNames(item.SecondaryLocations),
			WorkplaceType:      item.WorkplaceType.Or(""),
			WorkplaceTypeCode:  item.WorkplaceTypeCode.Or(""),
			URL:                c.site.JobURL(id),
		})
	}
	addStringFacets(res.Facets, FacetTitle, p.TitlesFacet)
	addIntegerFacets(res.Facets, FacetLocation, p.LocationsFacet)
	addIntegerFacets(res.Facets, FacetCategory, p.CategoriesFacet)
	addIntegerFacets(res.Facets, FacetPostingDate, p.PostingDatesFacet)
	addIntegerFacets(res.Facets, FacetWorkLocation, p.WorkLocationsFacet)
	addIntegerFacets(res.Facets, FacetOrganization, p.OrganizationsFacet)
	addStringFacets(res.Facets, FacetWorkplaceType, p.WorkplaceTypesFacet)
	if len(res.Facets) == 0 {
		res.Facets = nil
	}
	return res, nil
}

func (c *SiteClient) Detail(ctx context.Context, id string) (*Job, error) {
	if id = strings.TrimSpace(id); id == "" {
		return nil, errors.New("oracle: job id is required")
	}
	lang := NewOptString(cmp.Or(c.site.Language, "en"))
	resp, err := c.api.GetJobDetail(ctx, GetJobDetailParams{
		OnlyData:       GetJobDetailOnlyDataTrue,
		Fields:         NewOptString(siteDetailFields),
		Finder:         fmt.Sprintf(`ById;Id="%s",siteNumber=%s`, escapeFinderString(id), c.site.SiteNumber),
		AcceptLanguage: lang,
		OraIrcLanguage: lang,
	})
	if err != nil {
		return nil, fmt.Errorf("oracle: get job detail: %w", err)
	}
	if len(resp.Items) == 0 {
		return nil, fmt.Errorf("oracle: job %q: %w", id, ErrJobNotFound)
	}
	if len(resp.Items) != 1 {
		return nil, fmt.Errorf("oracle: job %q returned %d detail items", id, len(resp.Items))
	}
	it := resp.Items[0]
	return &Job{
		ID:                       it.ID.Or(""),
		Title:                    it.Title.Or(""),
		PostedAt:                 it.ExternalPostedStartDate.Or(time.Time{}),
		PrimaryLocation:          it.PrimaryLocation.Or(""),
		SecondaryLocations:       secondaryLocationNames(it.SecondaryLocations),
		WorkplaceType:            it.WorkplaceType.Or(""),
		DescriptionHTML:          it.ExternalDescriptionStr.Or(""),
		CorporateDescriptionHTML: it.CorporateDescriptionStr.Or(""),
		ResponsibilitiesHTML:     it.ExternalResponsibilitiesStr.Or(""),
		QualificationsHTML:       it.ExternalQualificationsStr.Or(""),
		URL:                      c.site.JobURL(id),
	}, nil
}

func (c *SiteClient) searchFinder(req SearchRequest) (string, error) {
	tokens := make([]string, 0, len(req.Facets))
	seen := make(map[Facet]bool, len(req.Facets))
	for _, f := range req.Facets {
		def, ok := facetDefs[f]
		if !ok {
			return "", fmt.Errorf("oracle: unknown facet %q", f)
		}
		if !seen[f] {
			seen[f] = true
			tokens = append(tokens, def.listToken)
		}
	}
	if len(tokens) == 0 {
		tokens = []string{"NONE"}
	}
	parts := []string{
		"siteNumber=" + c.site.SiteNumber,
		"facetsList=" + strings.Join(tokens, ";"),
		"limit=" + strconv.Itoa(req.Limit),
		"offset=" + strconv.Itoa(req.Offset),
		"sortBy=POSTING_DATES_DESC",
	}
	if req.Keyword != "" {
		parts = append(parts, `keyword="`+escapeFinderString(req.Keyword)+`"`)
	}
	for _, f := range allFacets {
		vals := req.Filters[f]
		if len(vals) == 0 {
			continue
		}
		clean := make([]string, 0, len(vals))
		for _, v := range vals {
			v = strings.TrimSpace(v)
			if v == "" {
				return "", fmt.Errorf("oracle: facet %q has an empty value", f)
			}
			if strings.ContainsAny(v, ",;\"") {
				return "", fmt.Errorf("oracle: facet %q value %q contains finder syntax", f, v)
			}
			clean = append(clean, v)
		}
		parts = append(parts, facetDefs[f].selected+"="+strings.Join(clean, ";"))
	}
	for f := range req.Filters {
		if _, ok := facetDefs[f]; !ok {
			return "", fmt.Errorf("oracle: unknown facet filter %q", f)
		}
	}
	return "findReqs;" + strings.Join(parts, ","), nil
}

func validateFinderAtom(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("oracle: %s is required", name)
	}
	if strings.ContainsAny(value, ",;\"") {
		return fmt.Errorf("oracle: %s %q contains finder syntax", name, value)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("oracle: %s contains a control character", name)
		}
	}
	return nil
}

func escapeFinderString(v string) string {
	return strings.ReplaceAll(strings.ReplaceAll(v, `\`, `\\`), `"`, `\"`)
}

func secondaryLocationNames(locs []SecondaryLocation) []string {
	names := make([]string, 0, len(locs))
	for _, l := range locs {
		if name := strings.TrimSpace(l.Name.Or("")); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func addStringFacets(target map[Facet][]FacetOption, facet Facet, vals []StringFacet) {
	if len(vals) == 0 {
		return
	}
	opts := make([]FacetOption, len(vals))
	for i, v := range vals {
		opts[i] = FacetOption{ID: v.ID.Or(""), Name: v.Name.Or(""), Count: v.TotalCount.Or(0)}
	}
	target[facet] = opts
}

func addIntegerFacets(target map[Facet][]FacetOption, facet Facet, vals []IntegerFacet) {
	if len(vals) == 0 {
		return
	}
	opts := make([]FacetOption, len(vals))
	for i, v := range vals {
		id := ""
		if n, ok := v.ID.Get(); ok {
			id = strconv.FormatInt(n, 10)
		}
		opts[i] = FacetOption{ID: id, Name: v.Name.Or(""), Count: v.TotalCount.Or(0)}
	}
	target[facet] = opts
}
