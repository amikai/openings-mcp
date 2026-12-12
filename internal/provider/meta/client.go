// Package meta reads job listings and posting details from Meta Careers
// (www.metacareers.com).
//
// # Surface
//
// The site is a Facebook Comet app: all data flows through POST /graphql
// using persisted queries. A request is form-encoded and needs only three
// fields — lsd, variables (JSON), and doc_id — plus browser-shaped headers.
// There is no public schema; doc_ids pin server-side query documents:
//
//   - CareersJobSearchResultsDataQuery (search): variables
//     {isLoggedIn, search_input, viewasUserID}
//   - CandidatePortalJobDetailsViewQuery (detail): variables
//     {renderLoggedInView, requisitionID, viewasUserID}
//   - CareersJobSearchFiltersV3Query and
//     CareersJobSearchLocationFilterV3Query (filter value lists): empty
//     variables. The lists are dynamic — teams, technologies, roles, and
//     offices change as Meta reorganizes — so clients enumerate them at
//     call time instead of hardcoding values.
//
// doc_ids drift when Meta redeploys the site. If both operations start
// failing, re-derive them from the site: search-page doc_ids live in JS
// bundle modules named <QueryName>_candidate_portalRelayOperation, and the
// detail doc_id is in the "expectedPreloaders" descriptor embedded in a
// job-details page's HTML.
//
// # Anti-bot gates (all presence-only, no real session needed)
//
//   - The lsd form field and X-FB-LSD header must be present, but any
//     value passes — the token is not validated for logged-out requests.
//   - Origin, Referer, and Sec-Fetch-Dest/-Mode/-Site (empty/cors/same-origin)
//     request headers are required; without them the endpoint answers
//     HTTP 400 with a Facebook error page.
//   - No cookies are needed.
//
// # Quirks
//
//   - Responses are JSON but carry Content-Type: text/html; charset="utf-8"
//     (quoted charset), which some strict parsers reject — testdata hurl
//     fixtures assert on raw bytes for this reason.
//   - Search is server-side filtered but unpaginated: the response carries
//     every matching job, and search_input's page / results_per_page keys
//     are no-ops (the website slices results client-side). Filter keys are
//     documented on [SearchRequest].
//   - Detail lookups for unknown requisition IDs return HTTP 200 with a
//     null xcp_requisition_job_description, surfaced as [ErrJobNotFound].
//   - Rich-text detail fields arrive double-encoded: a JSON string whose
//     content is itself a JSON object {"__html": "<fragment>"}.
//   - A public job URL is https://www.metacareers.com/jobs/<id>/ , which
//     redirects to /profile/job_details/<id>/.
package meta

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

const graphqlPath = "/graphql"

// Persisted-query document IDs; see the package doc for how to re-derive them
// when Meta redeploys the site.
const (
	searchDocID    = "27506805582236862" // CareersJobSearchResultsDataQuery
	detailDocID    = "27371134039243725" // CandidatePortalJobDetailsViewQuery
	filtersDocID   = "25103492705924273" // CareersJobSearchFiltersV3Query
	locationsDocID = "24867916029505828" // CareersJobSearchLocationFilterV3Query
)

// lsdToken satisfies the endpoint's presence-only anti-CSRF check; the value
// itself is never validated for logged-out requests (see the package doc).
const lsdToken = "openings-mcp"

const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

// ErrJobNotFound marks a requisition ID with no active public posting.
var ErrJobNotFound = errors.New("meta: job not found")

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// NewClient builds a Client against baseURL (https://www.metacareers.com in
// production). When httpClient is nil, http.DefaultClient is used.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

// SearchRequest mirrors the site's search_input filters. All filters are
// server-side; results always arrive in full (no pagination — see the package doc).
//
// Filter value lists are dynamic — [Client.SearchFilters] returns the
// current ones. In terms of that response:
//   - Teams takes SearchFilters.Teams values ("Software Engineering",
//     "AR/VR", ...).
//   - Divisions takes SearchFilters.Technologies values ("Facebook",
//     "Meta Quest", ...) — the UI labels this filter "Technology" but
//     submits it under the divisions key.
//   - Offices takes a [Location] DisplayName or ID; both match.
//   - Roles takes SearchFilters.Roles values ("Full time employment", ...).
//   - SubTeams values are not enumerated by any public filter query; they
//     appear on search results as Job.SubTeams.
//   - LeadershipLevels exists in search_input but the public filter UI
//     exposes no value list for it.
type SearchRequest struct {
	Q                string
	Teams            []string
	SubTeams         []string
	Offices          []string
	Divisions        []string
	Roles            []string
	LeadershipLevels []string
	IsLeadership     bool
	IsRemoteOnly     bool
	SortByNew        bool
}

// Job is one search result. ID is the requisition ID accepted by
// [Client.JobDetail].
type Job struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Locations []string `json:"locations"`
	Teams     []string `json:"teams"`
	SubTeams  []string `json:"sub_teams"`
}

// SearchResponse carries every job matching the request's filters in
// AllJobs. FeaturedJobs is the site's small "Featured Jobs" rail — content
// promoted site-wide, unrelated to the request (verified: a filtered query
// with 17 matches and a zero-match query both surfaced the same featured
// job, absent from either result set). Do not assume it overlaps AllJobs.
type SearchResponse struct {
	AllJobs      []Job
	FeaturedJobs []Job
}

// Compensation is one country's public pay range for a posting.
type Compensation struct {
	ErrorApologyNote string `json:"error_apology_note"`
	HasBonus         bool   `json:"has_bonus"`
	HasEquity        bool   `json:"has_equity"`
	Minimum          string `json:"compensation_amount_minimum"` // e.g. "$201,000/year"
	Maximum          string `json:"compensation_amount_maximum"`
	CountryCode      string `json:"country_code"`
}

// JobDetail is a full posting. Fields with the HTML suffix hold raw HTML
// fragments.
type JobDetail struct {
	ID                              string
	Title                           string
	Locations                       []string
	Departments                     []string // e.g. "Design & User Experience"; matches Job.Teams values
	InternalDepartments             []string // matches Job.SubTeams values
	DescriptionHTML                 string
	MinimumQualifications           []string
	PreferredQualifications         []string
	Responsibilities                []string
	PublicCompensation              []Compensation
	ShowPartialPublicCompDisclaimer bool
	BoilerplateIntroHTML            string
	CaliforniaDisclaimerHTML        string
	IntlDisclaimerHTML              string
	EqualOpportunityMessageHTML     string
	AccommodationsMessageHTML       string
	// OwnershipInformation has only ever been observed as null; kept raw so
	// a future non-null shape is not silently dropped.
	OwnershipInformation json.RawMessage
}

// Location is one entry of the site's office filter; either ID or
// DisplayName is accepted as a [SearchRequest] office value.
type Location struct {
	ID          string `json:"id"`
	DisplayName string `json:"location_display_name"`
	IsRemote    bool   `json:"is_remote"`
	State       string `json:"state"`
	Country     string `json:"country"`
}

// SearchFilters carries the site's current filter value lists; see
// [SearchRequest] for which field each list feeds.
type SearchFilters struct {
	Teams        []string
	Technologies []string
	Roles        []string
	Locations    []Location
}

// JobURL returns the public posting URL for a requisition ID.
func JobURL(id string) string {
	return "https://www.metacareers.com/jobs/" + id + "/"
}

// SearchJobs returns all jobs matching r; see [SearchRequest] for filter
// semantics.
func (c *Client) SearchJobs(ctx context.Context, r SearchRequest) (*SearchResponse, error) {
	var data struct {
		JobSearch *struct {
			AllJobs      []Job `json:"all_jobs"`
			FeaturedJobs []Job `json:"featured_jobs"`
		} `json:"job_search_with_featured_jobs"`
	}
	if err := c.graphql(ctx, searchDocID, searchVariables(r), &data); err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	if data.JobSearch == nil {
		return nil, errors.New("search jobs: response has no job_search_with_featured_jobs")
	}
	return &SearchResponse{AllJobs: data.JobSearch.AllJobs, FeaturedJobs: data.JobSearch.FeaturedJobs}, nil
}

// SearchFilters returns the site's current filter value lists, merging the
// two filter queries (teams/technologies/roles and locations) it serves
// them from.
func (c *Client) SearchFilters(ctx context.Context) (*SearchFilters, error) {
	var filters struct {
		Filters *struct {
			Teams []struct {
				DisplayName string `json:"team_display_name"`
			} `json:"teams"`
			Technologies []string `json:"technologies"`
			Roles        []string `json:"roles"`
		} `json:"job_search_filters"`
	}
	if err := c.graphql(ctx, filtersDocID, map[string]any{}, &filters); err != nil {
		return nil, fmt.Errorf("search filters: %w", err)
	}
	if filters.Filters == nil {
		return nil, errors.New("search filters: response has no job_search_filters")
	}
	var locs struct {
		Filters *struct {
			Locations []Location `json:"locations"`
		} `json:"job_search_filters"`
	}
	if err := c.graphql(ctx, locationsDocID, map[string]any{}, &locs); err != nil {
		return nil, fmt.Errorf("search filters: %w", err)
	}
	if locs.Filters == nil {
		return nil, errors.New("search filters: locations response has no job_search_filters")
	}
	teams := make([]string, len(filters.Filters.Teams))
	for i, t := range filters.Filters.Teams {
		teams[i] = t.DisplayName
	}
	return &SearchFilters{
		Teams:        teams,
		Technologies: filters.Filters.Technologies,
		Roles:        filters.Filters.Roles,
		Locations:    locs.Filters.Locations,
	}, nil
}

// JobDetail expects a [Job.ID] returned by [Client.SearchJobs]. It returns
// [ErrJobNotFound] for an unknown or expired requisition ID.
func (c *Client) JobDetail(ctx context.Context, jobID string) (*JobDetail, error) {
	if strings.TrimSpace(jobID) == "" {
		return nil, errors.New("empty job id")
	}
	var data struct {
		Description *wireJobDetail `json:"xcp_requisition_job_description"`
	}
	variables := map[string]any{
		"renderLoggedInView": false,
		"requisitionID":      jobID,
		"viewasUserID":       nil,
	}
	if err := c.graphql(ctx, detailDocID, variables, &data); err != nil {
		return nil, fmt.Errorf("job detail %q: %w", jobID, err)
	}
	if data.Description == nil {
		return nil, fmt.Errorf("job detail %q: %w", jobID, ErrJobNotFound)
	}
	w := data.Description
	return &JobDetail{
		ID:                              w.ID,
		Title:                           w.Title,
		Locations:                       w.Locations,
		Departments:                     w.Departments,
		InternalDepartments:             w.InternalDepartments,
		DescriptionHTML:                 w.Description.str(),
		MinimumQualifications:           itemStrings(w.MinimumQualifications),
		PreferredQualifications:         itemStrings(w.PreferredQualifications),
		Responsibilities:                itemStrings(w.Responsibilities),
		PublicCompensation:              w.PublicCompensation,
		ShowPartialPublicCompDisclaimer: w.ShowPartialPublicCompDisclaimer,
		BoilerplateIntroHTML:            w.BoilerplateIntro.str(),
		CaliforniaDisclaimerHTML:        w.CaliforniaDisclaimer.str(),
		IntlDisclaimerHTML:              w.IntlDisclaimer.str(),
		EqualOpportunityMessageHTML:     w.EqualOpportunityMessage.str(),
		AccommodationsMessageHTML:       w.AccommodationsMessage.str(),
		OwnershipInformation:            w.OwnershipInformation,
	}, nil
}

func searchVariables(r SearchRequest) map[string]any {
	// An empty query maps to JSON null, matching the website's default
	// search_input.
	var q any
	if r.Q != "" {
		q = r.Q
	}
	// Absent list filters stay [] rather than null, matching the website's
	// default search_input.
	orEmpty := func(v []string) []string {
		if v == nil {
			return []string{}
		}
		return v
	}
	return map[string]any{
		"isLoggedIn":   false,
		"viewasUserID": nil,
		"search_input": map[string]any{
			"q":                 q,
			"divisions":         orEmpty(r.Divisions),
			"offices":           orEmpty(r.Offices),
			"roles":             orEmpty(r.Roles),
			"leadership_levels": orEmpty(r.LeadershipLevels),
			"saved_jobs":        []string{},
			"saved_searches":    []string{},
			"sub_teams":         orEmpty(r.SubTeams),
			"teams":             orEmpty(r.Teams),
			"is_leadership":     r.IsLeadership,
			"is_remote_only":    r.IsRemoteOnly,
			"sort_by_new":       r.SortByNew,
			"page":              1,
			"results_per_page":  nil,
		},
	}
}

// graphql posts one persisted query and decodes the response's data field
// into out. See the package doc for which form fields and headers the endpoint
// requires.
func (c *Client) graphql(ctx context.Context, docID string, variables, out any) error {
	varsJSON, err := json.Marshal(variables)
	if err != nil {
		return fmt.Errorf("marshal variables: %w", err)
	}
	form := url.Values{
		"lsd":       {lsdToken},
		"variables": {string(varsJSON)},
		"doc_id":    {docID},
	}
	data, code, err := httpx.Do(ctx, c.httpClient, http.MethodPost, c.baseURL+graphqlPath, strings.NewReader(form.Encode()), map[string]string{
		"User-Agent":     userAgent,
		"Content-Type":   "application/x-www-form-urlencoded",
		"X-FB-LSD":       lsdToken,
		"Origin":         c.baseURL,
		"Referer":        c.baseURL + "/jobsearch/",
		"Sec-Fetch-Dest": "empty",
		"Sec-Fetch-Mode": "cors",
		"Sec-Fetch-Site": "same-origin",
	})
	if err != nil {
		return err
	}
	if code != http.StatusOK {
		return fmt.Errorf("HTTP %d", code)
	}
	var env struct {
		Data   json.RawMessage            `json:"data"`
		Errors []struct{ Message string } `json:"errors"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return fmt.Errorf("parse response: %w", err)
	}
	if len(env.Errors) > 0 {
		return fmt.Errorf("graphql: %s", env.Errors[0].Message)
	}
	if len(env.Data) == 0 {
		return errors.New("graphql: response has no data")
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("parse data: %w", err)
	}
	return nil
}

// htmlBlock unwraps the double-encoded rich-text wrapper: the field value is
// a JSON string whose content is itself a JSON object {"__html": "..."}.
type htmlBlock struct {
	HTML string
}

func (b *htmlBlock) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	var inner struct {
		HTML string `json:"__html"`
	}
	if err := json.Unmarshal([]byte(s), &inner); err != nil {
		return err
	}
	b.HTML = inner.HTML
	return nil
}

func (b *htmlBlock) str() string {
	if b == nil {
		return ""
	}
	return b.HTML
}

// listItem unwraps the {"item": "..."} wrapper used by qualification and
// responsibility lists.
type listItem struct {
	Item string `json:"item"`
}

func itemStrings(items []listItem) []string {
	if items == nil {
		return nil
	}
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Item
	}
	return out
}

type wireJobDetail struct {
	ID                              string          `json:"id"`
	Title                           string          `json:"title"`
	Locations                       []string        `json:"locations"`
	Departments                     []string        `json:"departments"`
	InternalDepartments             []string        `json:"internal_departments"`
	Description                     *htmlBlock      `json:"description"`
	MinimumQualifications           []listItem      `json:"minimum_qualifications"`
	PreferredQualifications         []listItem      `json:"preferred_qualifications"`
	Responsibilities                []listItem      `json:"responsibilities"`
	PublicCompensation              []Compensation  `json:"public_compensation"`
	ShowPartialPublicCompDisclaimer bool            `json:"show_partial_public_comp_disclaimer"`
	BoilerplateIntro                *htmlBlock      `json:"boiler_plate_intro"`
	CaliforniaDisclaimer            *htmlBlock      `json:"california_disclaimer"`
	IntlDisclaimer                  *htmlBlock      `json:"intl_disclaimer"`
	EqualOpportunityMessage         *htmlBlock      `json:"equal_opportunity_message"`
	AccommodationsMessage           *htmlBlock      `json:"accommodations_message"`
	OwnershipInformation            json.RawMessage `json:"ownership_information"`
}
