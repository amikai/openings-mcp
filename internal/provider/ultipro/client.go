// Package ultipro is a client for public UltiPro (UKG Pro Recruiting)
// career-board endpoints, documented in openapi.yaml. There is no ogen
// codegen here: LoadSearchResults/GetFilters/ViewMore* are clean JSON, but
// job detail is server-rendered HTML with the posting embedded as a JSON
// object literal, the same "JSON smuggled inside HTML" situation that
// keeps internal/provider/icims and internal/provider/successfactors on a
// hand-written client too.
package ultipro

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

var (
	// ErrCompanyNotFound indicates an unknown companyCode or boardId (HTTP 404
	// on any JobBoardView/JobBoardViewMore endpoint).
	ErrCompanyNotFound = errors.New("ultipro: company not found")

	// ErrJobNotFound indicates opportunityId did not resolve to a live
	// posting: OpportunityDetail answers HTTP 200 with the bare app shell and
	// no embedded CandidateOpportunityDetail payload (see openapi.yaml).
	ErrJobNotFound = errors.New("ultipro: job not found")

	// careersURLRE matches UltiPro career-board URLs and captures companyCode
	// and boardId.
	//
	// Examples (hostname + escaped path):
	//   - recruiting.ultipro.com/TEC1006TESER/JobBoard/18180d88-ced0-4361-bd09-d5eef66dab24/
	//   - recruiting2.ultipro.com/SAL1002/JobBoard/bcc2e2d1-d94c-2041-4126-28086417eb0a/OpportunityDetail?opportunityId=...
	careersURLRE = regexp.MustCompile(`(?i)^(recruiting\d*\.ultipro\.com)/([^/]+)/JobBoard/([0-9a-fA-F-]{36})`)
)

// CareersSite addresses one UltiPro board by its public-URL parts, for
// tenants outside the curated roster. It carries the same values Company
// encodes.
type CareersSite struct {
	Host        string
	CompanyCode string
	BoardID     string
}

// ParseCareersURL reports whether u is an UltiPro career-board URL and
// extracts its parts.
func ParseCareersURL(u *url.URL) (CareersSite, bool) {
	host := strings.ToLower(u.Hostname())
	m := careersURLRE.FindStringSubmatch(host + u.EscapedPath())
	if m == nil || m[2] == "" {
		return CareersSite{}, false
	}
	return CareersSite{Host: host, CompanyCode: m[2], BoardID: strings.ToLower(m[3])}, true
}

// CanonicalURL renders the slug form the ats layer circulates for
// non-roster boards.
func (s CareersSite) CanonicalURL() string { return s.BaseURL() + "/" }

// BaseURL returns the board's API base URL, for [NewClient].
func (s CareersSite) BaseURL() string {
	return fmt.Sprintf("https://%s/%s/JobBoard/%s", s.Host, s.CompanyCode, s.BoardID)
}

// Client talks to one tenant board at baseURL (e.g.
// "https://recruiting.ultipro.com/TEC1006TESER/JobBoard/18180d88-ced0-4361-bd09-d5eef66dab24",
// see [Company.BaseURL] / [CareersSite.BaseURL]).
type Client struct {
	httpClient *http.Client
	baseURL    string
}

// NewClient builds a client for one tenant board's baseURL.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

// SearchFilter is one entry of LoadSearchResults' Filters array.
// FieldName 4 = physical location id, 5 = job category id, 37 = job
// location type (0=Hybrid, 1=On-site, 2=Remote). FieldName 6 (schedule)
// is deliberately never sent — see openapi.yaml's Key Behaviors.
type SearchFilter struct {
	FieldName int
	Values    []string
}

// SearchRequest mirrors LoadSearchResults' opportunitySearch object.
type SearchRequest struct {
	Query   string
	Top     int
	Skip    int
	Filters []SearchFilter
}

// Opportunity is one LoadSearchResults result row.
type Opportunity struct {
	ID                string     `json:"Id"`
	Title             string     `json:"Title"`
	RequisitionNumber string     `json:"RequisitionNumber"`
	JobCategoryName   string     `json:"JobCategoryName"`
	Locations         []Location `json:"Locations"`
	PostedDate        string     `json:"PostedDate"`
	BriefDescription  string     `json:"BriefDescription"`
	JobLocationType   *int       `json:"JobLocationType"`
}

// Location is one posting or catalog location entry.
type Location struct {
	ID                   string  `json:"Id"`
	LocalizedName        string  `json:"LocalizedName"`
	LocalizedDescription string  `json:"LocalizedDescription"`
	Address              Address `json:"Address"`
}

type Address struct {
	City    string     `json:"City"`
	State   *NamedCode `json:"State"`
	Country *NamedCode `json:"Country"`
}

type NamedCode struct {
	Code string `json:"Code"`
	Name string `json:"Name"`
}

// Display renders a location the way the public board does: prefer
// LocalizedDescription (verified live — e.g. "Ethiopia/Aleta Wondo" is
// what the search-results card shows for a location whose LocalizedName
// is null), then LocalizedName, then City/State/Country composed from
// Address for locations carrying neither.
func (l Location) Display() string {
	if s := cmp.Or(l.LocalizedDescription, l.LocalizedName); s != "" {
		return s
	}
	var parts []string
	if l.Address.City != "" {
		parts = append(parts, l.Address.City)
	}
	for _, nc := range []*NamedCode{l.Address.State, l.Address.Country} {
		if nc != nil && nc.Name != "" {
			parts = append(parts, nc.Name)
		}
	}
	return strings.Join(parts, ", ")
}

// SearchResponse is LoadSearchResults' response body.
type SearchResponse struct {
	Opportunities []Opportunity `json:"opportunities"`
	TotalCount    int           `json:"totalCount"`
}

// FilterCatalog is a ViewMore catalog entry: an id usable in a
// SearchFilter and its display label.
type FilterCatalog struct {
	ID    string
	Label string
}

// OpportunityDetail is the object embedded in OpportunityDetail's HTML.
type OpportunityDetail struct {
	ID                string     `json:"Id"`
	Title             string     `json:"Title"`
	RequisitionNumber string     `json:"RequisitionNumber"`
	JobCategoryName   string     `json:"JobCategoryName"`
	Locations         []Location `json:"Locations"`
	PostedDate        string     `json:"PostedDate"`
	Description       string     `json:"Description"`
}

// Search runs one LoadSearchResults call. Sorting is always PostedDate
// descending for predictable pagination (see openapi.yaml).
func (c *Client) Search(ctx context.Context, req SearchRequest) (*SearchResponse, error) {
	filters := make([]map[string]any, len(req.Filters))
	for i, f := range req.Filters {
		vals := f.Values
		if vals == nil {
			vals = []string{}
		}
		filters[i] = map[string]any{
			"t":         "TermsSearchFilterDto",
			"fieldName": f.FieldName,
			"values":    vals,
		}
	}
	// The request shape (nested opportunitySearch/matchCriteria, PascalCase
	// scalar keys) is unrelated to the response types.
	body := map[string]any{
		"opportunitySearch": map[string]any{
			"Top":         req.Top,
			"Skip":        req.Skip,
			"QueryString": req.Query,
			"Filters":     filters,
			"OrderBy":     []map[string]any{{"Value": "postedDateDesc", "PropertyName": "PostedDate", "Ascending": false}},
		},
		"matchCriteria": map[string]any{
			"PreferredJobs":            []any{},
			"Educations":               []any{},
			"LicenseAndCertifications": []any{},
			"Skills":                   []any{},
			"hasNoLicenses":            false,
			"SkippedSkills":            []any{},
		},
	}
	out, err := postJSON[SearchResponse](ctx, c, "/JobBoardView/LoadSearchResults", body)
	if err != nil {
		return nil, fmt.Errorf("search: %w", err)
	}
	return &out, nil
}

// Locations fetches the board's full physical-location catalog (fieldName
// 4 filter values). Top:500 comfortably covers any observed tenant (the
// largest confirmed catalog has 44 entries) in one call — see openapi.yaml.
func (c *Client) Locations(ctx context.Context) ([]FilterCatalog, error) {
	// Top/Skip are top-level in the ViewMore request bodies, unlike
	// LoadSearchResults — see openapi.yaml.
	out, err := postJSON[struct {
		Locations []Location `json:"locations"`
	}](ctx, c, "/JobBoardViewMore/ViewMorePhysicalLocations", map[string]int{"Top": 500, "Skip": 0})
	if err != nil {
		return nil, fmt.Errorf("locations: %w", err)
	}
	cat := make([]FilterCatalog, 0, len(out.Locations))
	for _, l := range out.Locations {
		if l.ID != "" {
			cat = append(cat, FilterCatalog{ID: l.ID, Label: l.Display()})
		}
	}
	return cat, nil
}

// Categories fetches the board's full job-category catalog (fieldName 5
// filter values).
func (c *Client) Categories(ctx context.Context) ([]FilterCatalog, error) {
	out, err := postJSON[struct {
		Categories []struct {
			ID          string `json:"Id"`
			DisplayName string `json:"DisplayName"`
		} `json:"categories"`
	}](ctx, c, "/JobBoardViewMore/ViewMoreJobCategories", map[string]int{"Top": 500, "Skip": 0})
	if err != nil {
		return nil, fmt.Errorf("categories: %w", err)
	}
	cat := make([]FilterCatalog, 0, len(out.Categories))
	for _, x := range out.Categories {
		if x.ID != "" && x.DisplayName != "" {
			cat = append(cat, FilterCatalog{ID: x.ID, Label: x.DisplayName})
		}
	}
	return cat, nil
}

// Detail fetches and parses one job's OpportunityDetail page.
func (c *Client) Detail(ctx context.Context, opportunityID string) (*OpportunityDetail, error) {
	headers := map[string]string{
		"User-Agent": httpx.BrowserUA,
		"Accept":     "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
	}
	body, err := httpx.GetBytes(ctx, c.httpClient, c.baseURL+"/OpportunityDetail?opportunityId="+opportunityID, headers)
	if err != nil {
		return nil, fmt.Errorf("detail: %w", mapNotFound(err))
	}
	detail, err := extractOpportunityDetail(body)
	if err != nil {
		return nil, fmt.Errorf("detail: %w", err)
	}
	return detail, nil
}

func postJSON[T any](ctx context.Context, c *Client, path string, body any) (T, error) {
	headers := map[string]string{
		"User-Agent":       httpx.BrowserUA,
		"Content-Type":     "application/json; charset=UTF-8",
		"X-Requested-With": "XMLHttpRequest",
	}
	res, err := httpx.PostJSON[T](ctx, c.httpClient, c.baseURL+path, body, headers)
	return res, mapNotFound(err)
}

func mapNotFound(err error) error {
	var se *httpx.StatusError
	if errors.As(err, &se) && se.Code == http.StatusNotFound {
		return ErrCompanyNotFound
	}
	return err
}
