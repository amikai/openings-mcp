// Package adp_myjobs accesses public ADP MyJobs career boards
// (myjobs.adp.com), not the partner/HCM APIs on developers.adp.com and not
// Workforce Now (workforcenow.adp.com; future package adp_wfn).
//
// # Public surface
//
//  1. Career-site config (no login):
//     GET https://myjobs.adp.com/public/staffing/v1/career-site/{slug}
//     Returns clientName, domain, orgoid, myJobsToken (short-lived public
//     board session used by the career SPA).
//
//  2. Job requisitions (OData-style list + free-text search):
//     GET https://my.adp.com/myadp_prefix/mycareer/public/staffing/v1/job-requisitions/apply-custom-filters
//     Headers: myjobstoken, rolecode (manager), orgoid; Origin/Referer
//     https://myjobs.adp.com. Query: $top, $skip, $orderby, $select, tz, and
//     optional $search for server-side keyword filtering. The bare name
//     "search" (without $) is ignored by the API. $top is not capped at 100,
//     but a page large enough to return a whole big board fails with HTTP 502.
//
//  3. Custom filters (the tenant's own dimensions):
//     GET .../job-requisitions/search-custom-filters
//     Returns every dimension the tenant configured with its values, in one
//     request. Each carries an opaque slot code ("FIELD1".."FIELD5") plus a
//     display label; the codes are positional, so FIELD3 is "Full-Time/Part-Time"
//     on one board, "Area of Interest" on another and "Compensation Range" on a
//     third, and a label may repeat within one board. Apply them on the listing
//     endpoint as $filter=FIELD1 eq 'Value':
//
//     - the slot code is the field name; naming the label instead returns the
//     whole unfiltered board with HTTP 200, as does any unconfigured code
//     - the value must equal the published one exactly, case included; a
//     near-miss returns zero jobs rather than an error
//     - clauses AND with "&&"; there is no OR ("a || b" matches nothing and
//     "(a or b)" is ignored in favour of the whole board)
//     - filters compose with $search, $skip and $orderby
//     - spaces inside $filter must be percent-encoded: a "+" is read as part of
//     the value and silently returns the whole board
//
//     Geography is only available where a tenant configured it. Boards that
//     file jobs by store (Guitar Center, Follett) offer no city or state
//     dimension, which is why free-text location search is not supported.
//
//  4. Job detail:
//     GET .../job-requisitions/search-meta/{reqId}
//
//  5. Apply URL (constructed):
//     https://myjobs.adp.com/{slug}/cx/job/{reqId}
//
// # Out of scope
//
// ADP Workforce Now careercenter APIs and official ADP developer staffing APIs
// are out of scope.
package adp_myjobs

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const (
	DefaultCareerSiteBase = "https://myjobs.adp.com"
	DefaultListingBase    = "https://my.adp.com"
	DefaultPageSize       = 100
	DefaultPageSpacing    = 250 * time.Millisecond

	// MockSlug is the Guitar Center tenant captured in testdata.
	MockSlug = "guitarcenterexternal"
	// MockSecondSlug is the Church Mutual tenant config fixture.
	MockSecondSlug = "churchmutual"
	// MockUnknownSlug is a non-existent career-site slug (HTTP 400 upstream).
	MockUnknownSlug = "this-company-does-not-exist-xyz-openings-mcp"

	listingPath          = "/myadp_prefix/mycareer/public/staffing/v1/job-requisitions/apply-custom-filters"
	customFiltersPath    = "/myadp_prefix/mycareer/public/staffing/v1/job-requisitions/search-custom-filters"
	searchMetaPathPrefix = "/myadp_prefix/mycareer/public/staffing/v1/job-requisitions/search-meta/"
	careerSitePathPrefix = "/public/staffing/v1/career-site/"
	defaultSelect        = "reqId,jobTitle,publishedJobTitle,type,jobDescription,jobQualifications,workLevelCode,clientRequisitionID,postingDate,requisitionLocations"
	defaultOrderBy       = "postingDate desc"
	defaultTZ            = "America/New_York"
)

type (
	// Config configures a Client. Zero values pick production defaults.
	Config struct {
		HTTPClient     *http.Client
		CareerSiteBase string // default DefaultCareerSiteBase
		ListingBase    string // default DefaultListingBase
		PageSize       int
		PageSpacing    time.Duration // 0 = default; <0 = no delay (tests)
	}

	// ListParams is one page of public job requisitions.
	ListParams struct {
		// Search is sent as OData $search (server-side free-text over the posting).
		// Empty means no $search.
		Search string
		// CustomFilters narrows the board by the tenant's own filter dimensions,
		// ANDed together. Empty means no $filter.
		CustomFilters []CustomFilter
		Skip          int
		Top           int
	}

	// CustomFilter is one clause over a tenant-defined filter dimension, the only
	// $filter form the public listing endpoint honors.
	//
	// Field is the dimension's opaque slot code ([FilterCategory.Category], e.g.
	// "FIELD1"), never its label: a $filter naming the label, or any other field,
	// is answered with HTTP 200 and the complete unfiltered board rather than an
	// error. Value must equal the published [FilterValue.Value] exactly, including
	// case, since a near-miss yields zero results that read as "this company has no
	// such jobs". Both therefore have to come from [Client.GetCustomFilters] for
	// the same slug; the slot codes are positional and mean different things on
	// different tenants.
	CustomFilter struct {
		Field string
		Value string
	}

	Client struct {
		hc             *http.Client
		careerSiteBase string
		listingBase    string
		pageSize       int
		pageSpacing    time.Duration

		mu     sync.Mutex
		tokens map[string]session // slug -> public session
	}

	session struct {
		token  string
		orgOID string
	}

	// CareerSite is the public career-site configuration for one MyJobs slug.
	// MyJobsToken is a short-lived public board session from the career SPA
	// (not a partner/HCM credential).
	CareerSite struct {
		ClientName  string `json:"clientName"`
		Domain      string `json:"domain"`
		OrgOID      string `json:"orgoid"`
		MyJobsToken string `json:"myJobsToken"`
		Active      *bool  `json:"active"`
		Name        string `json:"name"`
	}

	JobRequisition struct {
		ReqID                any                   `json:"reqId"`
		JobTitle             string                `json:"jobTitle"`
		PublishedJobTitle    string                `json:"publishedJobTitle"`
		Type                 string                `json:"type"`
		JobDescription       string                `json:"jobDescription"`
		JobQualifications    string                `json:"jobQualifications"`
		WorkLevelCode        string                `json:"workLevelCode"`
		ClientRequisitionID  string                `json:"clientRequisitionID"`
		PostingDate          string                `json:"postingDate"`
		RequisitionLocations []RequisitionLocation `json:"requisitionLocations"`
	}

	RequisitionLocation struct {
		ItemID           string           `json:"itemID"`
		PrimaryIndicator bool             `json:"primaryIndicator"`
		Address          *LocationAddress `json:"address"`
		NameCode         *NameCode        `json:"nameCode"`
	}

	LocationAddress struct {
		CityName                 string         `json:"cityName"`
		CountrySubdivisionLevel1 *CodeVal       `json:"countrySubdivisionLevel1"`
		Country                  *CodeVal       `json:"country"`
		PostalCode               string         `json:"postalCode"`
		LineOne                  string         `json:"lineOne"`
		GeoCoordinate            *GeoCoordinate `json:"geoCoordinate"`
	}

	// GeoCoordinate is a posting location's WGS84 point. Boards that never
	// geocoded a location report 0/0 rather than omitting it.
	GeoCoordinate struct {
		Latitude  float64 `json:"latitude"`
		Longitude float64 `json:"longitude"`
	}

	// CustomFilterCatalog is the tenant's own filter dimensions, as returned by
	// [Client.GetCustomFilters].
	CustomFilterCatalog struct {
		FilterList []FilterCategory `json:"filterList"`
	}

	// FilterCategory is one filter dimension a tenant has configured.
	//
	// Category is an opaque slot code ("FIELD1".."FIELD5") that is positional, not
	// semantic: FIELD3 is "Full-Time/Part-Time" on one board, "Area of Interest" on
	// another and "Compensation Range" on a third, so it can only be interpreted
	// through the catalog of the same slug. CategoryLabel is the tenant's display
	// name and is not unique: a board may configure two dimensions that are both
	// labelled "Location".
	FilterCategory struct {
		Category      string        `json:"category"`
		CategoryLabel string        `json:"categoryLabel"`
		FilterList    []FilterValue `json:"filterList"`
	}

	// FilterValue is one selectable value. Value is what a $filter must compare
	// against, exactly and case-sensitively.
	FilterValue struct {
		Value string `json:"value"`
		Label string `json:"label"`
	}

	CodeVal struct {
		CodeValue string `json:"codeValue"`
		ShortName string `json:"shortName"`
		LongName  string `json:"longName"`
	}

	NameCode = CodeVal

	ListResult struct {
		Count           int              `json:"count"`
		JobRequisitions []JobRequisition `json:"jobRequisitions"`
	}

	// Company is a confirmed organization with a public ADP MyJobs career site.
	// Slug is the myjobs.adp.com path segment and the provider's tenant key.
	Company struct {
		Name string `yaml:"company" json:"company"`
		Slug string `yaml:"slug" json:"slug"`
	}

	// searchMetaJob is the search-meta detail payload (field names differ from list).
	searchMetaJob struct {
		ItemID                 any                   `json:"itemID"`
		RequisitionTitle       string                `json:"requisitionTitle"`
		RequisitionDescription string                `json:"requisitionDescription"`
		ClientRequisitionID    string                `json:"clientRequisitionID"`
		Type                   string                `json:"type"`
		RequisitionLocations   []RequisitionLocation `json:"requisitionLocations"`
		PostingInstructions    []struct {
			TimestampLastPosted string `json:"timestampLastPosted"`
			PostDate            string `json:"postDate"`
		} `json:"postingInstructions"`
		ScreeningRequirements []struct {
			RequirementDescription string `json:"requirementDescription"`
		} `json:"screeningRequirements"`
	}
)

func NewClient(cfg Config) *Client {
	spacing, pageSize := cmp.Or(cfg.PageSpacing, DefaultPageSpacing), cfg.PageSize
	if cfg.PageSpacing < 0 {
		spacing = 0
	}
	if pageSize <= 0 {
		pageSize = DefaultPageSize
	}
	return &Client{
		hc:             cmp.Or(cfg.HTTPClient, http.DefaultClient),
		careerSiteBase: cmp.Or(strings.TrimRight(cfg.CareerSiteBase, "/"), DefaultCareerSiteBase),
		listingBase:    cmp.Or(strings.TrimRight(cfg.ListingBase, "/"), DefaultListingBase),
		pageSize:       pageSize,
		pageSpacing:    spacing,
		tokens:         map[string]session{},
	}
}

func normSlug(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// filterExpr renders the clauses as one $filter value.
//
// Clauses are joined with "&&", which ANDs across dimensions. There is no OR:
// "a || b" returns nothing and "(a or b)" is ignored in favour of the whole
// board, so callers wanting several values for one dimension must issue
// separate requests.
func filterExpr(filters []CustomFilter) string {
	clauses := make([]string, len(filters))
	for i, f := range filters {
		clauses[i] = f.Field + " eq '" + f.Value + "'"
	}
	return strings.Join(clauses, " && ")
}

func (c *Client) GetCareerSite(ctx context.Context, slug string) (*CareerSite, error) {
	if slug = normSlug(slug); slug == "" {
		return nil, errors.New("adp_myjobs: empty slug")
	}
	cs, err := httpx.GetJSON[CareerSite](
		ctx, c.hc,
		c.careerSiteBase+careerSitePathPrefix+url.PathEscape(slug),
		map[string]string{"Accept": "application/json"},
	)
	if err != nil {
		return nil, fmt.Errorf("adp_myjobs: career-site %q: %w", slug, err)
	}
	if cs.MyJobsToken == "" {
		return nil, fmt.Errorf("adp_myjobs: career-site %q: missing myJobsToken", slug)
	}
	c.mu.Lock()
	c.tokens[slug] = session{cs.MyJobsToken, cs.OrgOID}
	c.mu.Unlock()
	return &cs, nil
}

func getListing[T any](ctx context.Context, c *Client, slug, path, lang, op string) (*T, error) {
	c.mu.Lock()
	sess, ok := c.tokens[slug]
	c.mu.Unlock()
	if !ok || sess.token == "" {
		cs, err := c.GetCareerSite(ctx, slug)
		if err != nil {
			return nil, err
		}
		sess = session{cs.MyJobsToken, cs.OrgOID}
	}
	h := map[string]string{
		"Accept":      "application/json",
		"Origin":      "https://myjobs.adp.com",
		"Referer":     "https://myjobs.adp.com/",
		"myjobstoken": sess.token,
		"rolecode":    "manager",
	}
	if sess.orgOID != "" {
		h["orgoid"] = sess.orgOID
	}
	if lang != "" {
		h["Accept-Language"] = lang
	}
	out, err := httpx.GetJSON[T](ctx, c.hc, c.listingBase+path, h)
	if err != nil {
		return nil, fmt.Errorf("adp_myjobs: %s: %w", op, err)
	}
	return &out, nil
}

// GetCustomFilters fetches the tenant's filter dimensions and their values in
// one request. It is the only way to learn which slot code carries which
// dimension for a slug, so it must be consulted before any [CustomFilter] is
// built.
func (c *Client) GetCustomFilters(ctx context.Context, slug string) (*CustomFilterCatalog, error) {
	slug = normSlug(slug)
	return getListing[CustomFilterCatalog](
		ctx, c, slug,
		customFiltersPath+"?tz="+url.QueryEscape(defaultTZ), "",
		fmt.Sprintf("custom filters %q", slug),
	)
}

func (c *Client) ListJobRequisitions(ctx context.Context, slug string, p ListParams) (*ListResult, error) {
	slug = normSlug(slug)
	if p.Top <= 0 {
		p.Top = c.pageSize
	}
	q := url.Values{
		"$orderby": {defaultOrderBy},
		"$select":  {defaultSelect},
		"$top":     {strconv.Itoa(p.Top)},
		"$skip":    {strconv.Itoa(max(p.Skip, 0))},
		"tz":       {defaultTZ},
	}
	if s := strings.TrimSpace(p.Search); s != "" {
		q.Set("$search", s)
	}
	if len(p.CustomFilters) > 0 {
		q.Set("$filter", filterExpr(p.CustomFilters))
	}
	// Encode spaces as %20 rather than "+". The two are interchangeable to this
	// endpoint everywhere except inside a geo $filter, where a "+" makes it
	// answer HTTP 500, so url.Values.Encode alone breaks every location search.
	// Replacing "+" afterwards is safe because Encode has already escaped any
	// literal plus as %2B.
	query := strings.ReplaceAll(q.Encode(), "+", "%20")
	return getListing[ListResult](ctx, c, slug, listingPath+"?"+query, "", fmt.Sprintf("list %q", slug))
}

func (c *Client) ListAllJobRequisitions(ctx context.Context, slug string) ([]JobRequisition, error) {
	slug = normSlug(slug)
	var all []JobRequisition
	for skip, total := 0, -1; ; {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("adp_myjobs: list all %q: %w", slug, err)
		}
		page, err := c.ListJobRequisitions(ctx, slug, ListParams{Skip: skip})
		if err != nil {
			return nil, err
		}
		if total < 0 {
			total = page.Count
		}
		if all = append(all, page.JobRequisitions...); len(page.JobRequisitions) == 0 || len(all) >= total {
			return all, nil
		}
		skip += len(page.JobRequisitions)
		if c.pageSpacing > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(c.pageSpacing):
			}
		}
	}
}

func (c *Client) GetJobRequisition(ctx context.Context, slug, reqID string) (*JobRequisition, error) {
	if slug, reqID = normSlug(slug), strings.TrimSpace(reqID); slug == "" || reqID == "" {
		return nil, errors.New("adp_myjobs: slug and reqId are required")
	}
	raw, err := getListing[struct {
		JobRequisitions []searchMetaJob `json:"jobRequisitions"`
	}](
		ctx, c, slug,
		searchMetaPathPrefix+url.PathEscape(reqID), "en-US",
		fmt.Sprintf("detail %q for %q", reqID, slug),
	)
	if err != nil {
		return nil, err
	}
	if len(raw.JobRequisitions) == 0 {
		return nil, fmt.Errorf("adp_myjobs: job %q not found for %q", reqID, slug)
	}
	j := raw.JobRequisitions[0]
	id := j.ItemID
	if id == nil || id == "" {
		id = reqID
	}
	var quals []string
	for _, s := range j.ScreeningRequirements {
		if s.RequirementDescription != "" {
			quals = append(quals, s.RequirementDescription)
		}
	}
	posted := ""
	for _, pi := range j.PostingInstructions {
		if posted = cmp.Or(pi.TimestampLastPosted, pi.PostDate); posted != "" {
			break
		}
	}
	return &JobRequisition{
		ReqID:                id,
		JobTitle:             j.RequisitionTitle,
		PublishedJobTitle:    j.RequisitionTitle,
		Type:                 j.Type,
		JobDescription:       j.RequisitionDescription,
		JobQualifications:    strings.Join(quals, "\n"),
		ClientRequisitionID:  j.ClientRequisitionID,
		PostingDate:          posted,
		RequisitionLocations: j.RequisitionLocations,
	}, nil
}

func (j JobRequisition) ReqIDString() string {
	switch v := j.ReqID.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func (j JobRequisition) Title() string { return cmp.Or(j.PublishedJobTitle, j.JobTitle) }

func (j JobRequisition) PrimaryLocation() string {
	if len(j.RequisitionLocations) == 0 {
		return ""
	}
	idx := max(slices.IndexFunc(j.RequisitionLocations, func(l RequisitionLocation) bool {
		return l.PrimaryIndicator
	}), 0)
	loc := &j.RequisitionLocations[idx]
	codeStr := func(c *CodeVal) string {
		if c == nil {
			return ""
		}
		return cmp.Or(c.CodeValue, c.ShortName)
	}
	if a := loc.Address; a != nil {
		parts := slices.DeleteFunc(
			[]string{a.CityName, codeStr(a.CountrySubdivisionLevel1), codeStr(a.Country)},
			func(s string) bool { return s == "" },
		)
		if len(parts) > 0 {
			return strings.Join(parts, ", ")
		}
	}
	if loc.NameCode != nil {
		return cmp.Or(loc.NameCode.ShortName, loc.NameCode.CodeValue)
	}
	return ""
}

func (j JobRequisition) PostedTime() (time.Time, bool) {
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000-0700",
		"2006-01-02T15:04:05-07:00",
		"2006-01-02",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, j.PostingDate); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func ApplyURL(slug, reqID string) string {
	return "https://myjobs.adp.com/" + slug + "/cx/job/" + reqID
}

func (c Company) CareersURL() string {
	return "https://myjobs.adp.com/" + c.Slug + "/cx"
}

// NewTinyBoardMockServer is an alias of NewMockServer for older tests.
func NewTinyBoardMockServer() *httptest.Server { return NewMockServer() }

//go:embed companies.yaml
var companiesYAML []byte

//go:embed testdata
var mockFS embed.FS

var (
	Companies = roster.MustLoadWith("adp_myjobs", companiesYAML, roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Slug },
		KeyLabel:   "slug",
		UniqueName: true,
		Validate: func(c *Company) error {
			c.Slug, c.Name = normSlug(c.Slug), strings.TrimSpace(c.Name)
			switch {
			case c.Name == "":
				return errors.New("company name is required")
			case c.Slug == "":
				return errors.New("slug is required")
			case strings.ContainsAny(c.Slug, "/ \t"):
				return fmt.Errorf("slug %q must be a single path segment", c.Slug)
			}
			return nil
		},
	})
	CompaniesBySlug = roster.Index(Companies, func(c Company) string { return c.Slug })

	// mockCustomFilterRE matches one "FIELDn eq 'value'" clause, the only $filter
	// shape upstream honors. Clauses are ANDed with "&&"; see [CustomFilter].
	mockCustomFilterRE = regexp.MustCompile(`^(FIELD[0-9]+) eq '(.*)'$`)

	// mockFacets is the catalog the mock board files its jobs under. FIELD1 is
	// deliberately not "location": the slot codes are positional, so nothing may
	// assume a fixed meaning for them.
	mockFacets = CustomFilterCatalog{FilterList: []FilterCategory{
		{Category: "FIELD1", CategoryLabel: "State", FilterList: []FilterValue{
			{"Pennsylvania", "Pennsylvania"},
			{"Utah", "Utah"},
		}},
		{Category: "FIELD2", CategoryLabel: "Position Type", FilterList: []FilterValue{
			{"Full-time", "Full-time"},
			{"Part-time", "Part-time"},
		}},
		// A second dimension sharing a label, as Guitar Center configures.
		{Category: "FIELD3", CategoryLabel: "State", FilterList: []FilterValue{
			{"Nebraska", "Nebraska"},
		}},
	}}

	// mockJobFacets maps each mock job to its facet values, keyed by slot code.
	mockJobFacets = map[string]map[string]string{
		"1001": {"FIELD1": "Pennsylvania", "FIELD2": "Full-time"},
		"1002": {"FIELD1": "Utah", "FIELD2": "Part-time"},
		"1003": {"FIELD3": "Nebraska", "FIELD2": "Full-time"},
	}

	mockJobs = []JobRequisition{
		mockJob("1001", "Engineer A", "<p>A</p>", "Full Time", "2026-01-01",
			"loc-1", "Langhorne", "PA", "1", "GC - Langhorne-1", 40.177719, -74.890955),
		mockJob("1002", "Music Teacher Store 1", "<p>Teach music</p>", "Part Time", "2026-01-02",
			"loc-2", "Orem", "UT", "2", "GC - Orem-2", 40.2968979, -111.6946475),
		mockJob("1003", "Support Specialist", "<p>Support</p>", "Full Time", "2026-01-03",
			"loc-3", "Merrill", "NE", "3", "GC - Merrill-3", 45.180, -89.683),
	}
)

func mockJob(id, title, desc, wl, date, locID, city, state, code, name string, lat, lon float64) JobRequisition {
	return JobRequisition{
		ReqID:             id,
		JobTitle:          title,
		PublishedJobTitle: title,
		JobDescription:    desc,
		WorkLevelCode:     wl,
		PostingDate:       date,
		RequisitionLocations: []RequisitionLocation{{
			ItemID:           locID,
			PrimaryIndicator: true,
			NameCode:         &NameCode{CodeValue: code, LongName: name},
			Address: &LocationAddress{
				CityName:                 city,
				CountrySubdivisionLevel1: &CodeVal{CodeValue: state},
				Country:                  &CodeVal{CodeValue: "USA"},
				GeoCoordinate:            &GeoCoordinate{lat, lon},
			},
		}},
	}
}

// NewMockServer serves career-site, the custom-filter catalog, list ($search +
// custom-filter $filter), and search-meta.
//
// The list handler reproduces the upstream behaviour that makes a wrong filter
// hard to notice: a $filter naming a slot code the board has not configured is
// answered with HTTP 200 and the whole board, not an error. A value whose case
// is wrong simply matches nothing, exactly as upstream answers it.
func NewMockServer() *httptest.Server {
	fx := func(name string) []byte {
		b, _ := mockFS.ReadFile("testdata/" + name)
		return b
	}
	writeJSON := func(w http.ResponseWriter, v any) {
		b, _ := json.Marshal(v)
		mockhttp.WriteJSON(w, http.StatusOK, b)
	}
	return mockhttp.Server(map[string]http.HandlerFunc{
		careerSitePathPrefix: func(w http.ResponseWriter, r *http.Request) {
			switch strings.ToLower(strings.Trim(strings.TrimPrefix(r.URL.Path, careerSitePathPrefix), "/")) {
			case MockSlug:
				mockhttp.WriteJSON(w, http.StatusOK, fx("career_site_guitarcenterexternal.json"))
			case MockSecondSlug:
				mockhttp.WriteJSON(w, http.StatusOK, fx("career_site_churchmutual.json"))
			default:
				mockhttp.WriteJSON(w, http.StatusBadRequest, fx("career_site_unknown_rsp.json"))
			}
		},
		listingPath: func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("myjobstoken") == "" || r.Header.Get("rolecode") == "" {
				http.Error(w, "bad headers", http.StatusBadRequest)
				return
			}
			q, jobs := r.URL.Query(), slices.Clone(mockJobs)
			if s := normSlug(q.Get("$search")); s != "" {
				jobs = slices.DeleteFunc(jobs, func(j JobRequisition) bool {
					return !strings.Contains(strings.ToLower(j.Title()), s)
				})
			}
			for _, clause := range strings.Split(q.Get("$filter"), " && ") {
				m := mockCustomFilterRE.FindStringSubmatch(strings.TrimSpace(clause))
				if m == nil {
					continue
				}
				// A clause naming an unconfigured slot code is ignored, which is what
				// upstream does.
				configured := slices.ContainsFunc(mockFacets.FilterList, func(c FilterCategory) bool {
					return c.Category == m[1]
				})
				if !configured {
					continue
				}
				jobs = slices.DeleteFunc(jobs, func(j JobRequisition) bool {
					return mockJobFacets[j.ReqIDString()][m[1]] != m[2]
				})
			}
			total := len(jobs)
			skip, _ := strconv.Atoi(q.Get("$skip"))
			if skip = max(skip, 0); skip >= len(jobs) {
				jobs = nil
			} else {
				jobs = jobs[skip:]
				if top, err := strconv.Atoi(q.Get("$top")); err == nil && top > 0 && top < len(jobs) {
					jobs = jobs[:top]
				}
			}
			writeJSON(w, ListResult{Count: total, JobRequisitions: jobs})
		},
		customFiltersPath: func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("myjobstoken") == "" || r.Header.Get("rolecode") == "" {
				http.Error(w, "bad headers", http.StatusBadRequest)
				return
			}
			writeJSON(w, mockFacets)
		},
		searchMetaPathPrefix: func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("myjobstoken") == "" {
				http.Error(w, "missing token", http.StatusUnauthorized)
				return
			}
			mockhttp.WriteJSON(w, http.StatusOK, []byte(`{"jobRequisitions":[{"itemID":"1002","requisitionTitle":"Music Teacher Store 1","requisitionDescription":"<p>Teach music full description</p>","clientRequisitionID":"c1","requisitionLocations":[],"postingInstructions":[{"timestampLastPosted":"2026-01-02T00:00:00Z"}]}]}`))
		},
	})
}
