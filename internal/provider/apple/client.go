// Package apple provides a session-aware client for the public Apple Jobs API.
package apple

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
)

var ErrJobNotFound = errors.New("apple: job not found")

type Sort = SearchJobsRequestSort

const (
	SortRelevance    Sort = SearchJobsRequestSortRelevance
	SortNewest       Sort = SearchJobsRequestSortNewest
	SortTeamAsc      Sort = SearchJobsRequestSortTeamAsc
	SortTeamDesc     Sort = SearchJobsRequestSortTeamDesc
	SortLocationAsc  Sort = SearchJobsRequestSortLocationAsc
	SortLocationDesc Sort = SearchJobsRequestSortLocationDesc
)

type Product struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Products is the products-and-services filter taxonomy. Unlike teams it
// cannot be listed anonymously (the refData products endpoint requires a
// signed-in user), so this is a snapshot of the list embedded in the
// server-rendered search page, captured 2026-07-19.
var Products = []Product{
	{"IAD", "Apple Ads"},
	{"AIRPD", "AirPods"},
	{"APPAS", "Apple accessories"},
	{"APPAC", "AppleCare"},
	{"APPMU", "Apple Music"},
	{"APPAY", "Apple Pay"},
	{"APRTS", "Apple Retail Store"},
	{"APPTV", "Apple TV"},
	{"AWB", "Apple Online Store"},
	{"AVPRO", "Apple Vision Pro"},
	{"APPWT", "Apple Watch"},
	{"APPST", "App Store"},
	{"BTSAA", "Beats Audio Accessories"},
	{"CONPRO", "Consumer and Pro Apps"},
	{"FM", "Claris"},
	{"HMPD", "HomePod"},
	{"ICLD", "iCloud"},
	{"IOS", "iOS"},
	{"IPAD", "iPad"},
	{"IPHN", "iPhone"},
	{"IPOD", "iPod"},
	{"ITUNS", "iTunes"},
	{"MAC", "Mac"},
	{"MACOS", "macOS"},
	{"MAPS", "Maps"},
	{"NEWS", "News"},
	{"SIRI", "Siri"},
	{"TVOS", "tvOS"},
	{"VISOS", "visionOS"},
	{"WTOS", "watchOS"},
	{"OTH", "Other"},
}

// TeamFilter selects one Apple team and sub-team pair by bare code, such as
// {SFTWR, AF} for "Software and Services: Apps and Frameworks". Codes are
// listed by [JobsClient.ListTeams].
type TeamFilter struct {
	TeamCode    string
	SubTeamCode string
}

func ParseTeamFilter(value string) (TeamFilter, error) {
	if team, sub, ok := strings.Cut(value, "/"); ok {
		return TeamFilter{TeamCode: team, SubTeamCode: sub}, nil
	}
	return TeamFilter{}, fmt.Errorf("team filter must be TEAM/SUBTEAM codes such as HRDWR/CAM, got %q", value)
}

// SearchRequest contains the stable, caller-facing Apple search parameters.
// Keyword is required, and at least one of CountryCode or Locations must be
// set; every other filter narrows the result set. CountryCode is an ISO
// 3166-1 alpha-3 code such as TWN or USA. Locations are bare, case-sensitive
// Apple location codes at any granularity (state, metro, or city, such as
// TPEI or state953), listed by jobs.apple.com's location typeahead; passing
// the wrong case (e.g. STATE953) resolves to a different, usually empty,
// filter. CountryCode and Locations combine into one OR'd location filter
// when both are set.
type SearchRequest struct {
	Keyword     string
	CountryCode string
	Locations   []string
	// Keywords are extra keyword filter chips, applied separately from the
	// ranked Keyword query.
	Keywords []string
	// Teams selects team and sub-team pairs; results match any listed pair.
	Teams []TeamFilter
	// Products are bare product codes such as IPHN, MAC, or ICLD.
	Products []string
	// Languages are case-sensitive language codes such as en_US or zh_HK,
	// listed by the public /api/v1/refData/languagesByInput endpoint.
	Languages []string
	Sort      Sort
	Page      int
	// HomeOffice keeps only remote-eligible postings when true.
	HomeOffice bool
}

// JobsClient composes the generated OAS [Client] with Apple's anonymous search
// session protocol. Search calls are serialized because each CSRF token is
// bound to the session cookie set by the immediately preceding token request.
//
// The wrapper is named JobsClient (not Client) so it can share this package
// with ogen-generated types, matching peers such as workday.TenantClient.
type JobsClient struct {
	api      *Client
	searchMu sync.Mutex
}

// NewJobsClient creates a session-aware Apple Jobs client. The supplied HTTP
// client is cloned before a private cookie jar is attached, so other providers
// can safely share its transport and timeout without sharing Apple session state.
func NewJobsClient(baseURL string, httpClient *http.Client) (*JobsClient, error) {
	var sc http.Client
	if httpClient != nil {
		sc = *httpClient
	}
	sc.Jar, _ = cookiejar.New(nil)
	generated, err := NewClient(baseURL, WithClient(&sc))
	if err != nil {
		return nil, fmt.Errorf("create apple api client: %w", err)
	}
	return &JobsClient{api: generated}, nil
}

// SearchJobs initializes an anonymous session and returns one 20-item page of
// Apple job summaries. Zero Page and Sort values default to page 1 and
// relevance; Keyword and CountryCode are required.
func (c *JobsClient) SearchJobs(ctx context.Context, request SearchRequest) (*SearchResponse, error) {
	apiRequest, err := searchAPIRequest(request)
	if err != nil {
		return nil, err
	}
	c.searchMu.Lock()
	defer c.searchMu.Unlock()

	session, err := c.api.InitSession(ctx)
	if err != nil {
		return nil, fmt.Errorf("initialize apple search session: %w", err)
	}
	token, ok := session.XAppleCsrfToken.Get()
	if !ok || token == "" {
		return nil, errors.New("initialize apple search session: missing csrf token")
	}
	rsp, err := c.api.PostSearchJobs(ctx, apiRequest, PostSearchJobsParams{XAppleCsrfToken: token})
	if err != nil {
		return nil, fmt.Errorf("search apple jobs: %w", err)
	}
	switch r := rsp.(type) {
	case *SearchResponse:
		return r, nil
	case *ErrorResponse:
		return nil, fmt.Errorf("search apple jobs: upstream rejected session: %s", r.Error)
	default:
		return nil, fmt.Errorf("search apple jobs: unexpected response type %T", rsp)
	}
}

// ListTeams returns Apple's team and sub-team filter taxonomy. The endpoint
// is anonymous reference data and needs no search session.
func (c *JobsClient) ListTeams(ctx context.Context) (*TeamsResponse, error) {
	rsp, err := c.api.ListTeams(ctx)
	if err != nil {
		return nil, fmt.Errorf("list apple teams: %w", err)
	}
	return rsp, nil
}

func (c *JobsClient) JobDetail(ctx context.Context, jobID string) (*JobDetailResponse, error) {
	if jobID == "" || strings.ContainsFunc(jobID, func(r rune) bool { return r < '0' || r > '9' }) {
		return nil, fmt.Errorf("job id must contain only digits, got %q", jobID)
	}
	rsp, err := c.api.GetJobDetail(ctx, GetJobDetailParams{JobId: jobID, Locale: GetJobDetailLocaleEnUs})
	if err != nil {
		return nil, fmt.Errorf("get apple job detail: %w", err)
	}
	switch r := rsp.(type) {
	case *JobDetailResponse:
		return r, nil
	case *ErrorResponse:
		return nil, fmt.Errorf("%w: %s", ErrJobNotFound, jobID)
	default:
		return nil, fmt.Errorf("get apple job detail: unexpected response type %T", rsp)
	}
}

func JobURL(positionID, titleSlug string) string {
	return fmt.Sprintf("https://jobs.apple.com/en-us/details/%s/%s", url.PathEscape(positionID), url.PathEscape(titleSlug))
}

func searchAPIRequest(req SearchRequest) (*SearchJobsRequest, error) {
	kw := strings.TrimSpace(req.Keyword)
	if kw == "" {
		return nil, errors.New("keyword is required")
	}
	var f SearchFilters
	if cc := strings.ToUpper(strings.TrimSpace(req.CountryCode)); cc != "" {
		if len(cc) != 3 || strings.ContainsFunc(cc, func(r rune) bool { return r < 'A' || r > 'Z' }) {
			return nil, fmt.Errorf("country code must be three ascii letters, got %q", cc)
		}
		f.Locations = append(f.Locations, "postLocation-"+cc)
	}
	for _, loc := range req.Locations {
		code, err := validateCode("location", loc, false, "ascii letters and digits", isAlnum)
		if err != nil {
			return nil, err
		}
		f.Locations = append(f.Locations, "postLocation-"+code)
	}
	if len(f.Locations) == 0 {
		return nil, errors.New("at least one of country code or locations is required")
	}
	page := cmp.Or(req.Page, 1)
	if page < 1 {
		return nil, fmt.Errorf("page must be >= 1, got %d", page)
	}
	sort := cmp.Or(req.Sort, SortRelevance)
	if err := sort.Validate(); err != nil {
		return nil, fmt.Errorf("invalid sort %q: %w", sort, err)
	}
	if req.HomeOffice {
		f.HomeOffice = NewOptBool(true)
	}
	for _, chip := range req.Keywords {
		if chip = strings.TrimSpace(chip); chip == "" {
			return nil, errors.New("keyword filters must not be blank")
		}
		f.Keywords = append(f.Keywords, chip)
	}
	for _, t := range req.Teams {
		tc, err := validateCode("team", t.TeamCode, true, "ascii letters and digits", isAlnum)
		if err != nil {
			return nil, err
		}
		sc, err := validateCode("sub-team", t.SubTeamCode, true, "ascii letters and digits", isAlnum)
		if err != nil {
			return nil, err
		}
		f.Teams = append(f.Teams, SearchTeamFilter{Team: "teamsAndSubTeams-" + tc, SubTeam: "subTeam-" + sc})
	}
	for _, p := range req.Products {
		pc, err := validateCode("product", p, true, "ascii letters and digits", isAlnum)
		if err != nil {
			return nil, err
		}
		f.Products = append(f.Products, "productsAndServices-"+pc)
	}
	for _, l := range req.Languages {
		lc, err := validateCode("language", l, false, "ascii letters and underscores", func(r rune) bool {
			return isLetter(r) || r == '_'
		})
		if err != nil {
			return nil, err
		}
		f.Languages = append(f.Languages, "language-"+lc)
	}
	return &SearchJobsRequest{
		Query:   kw,
		Filters: f,
		Page:    page,
		Locale:  SearchJobsRequestLocaleEnUs,
		Sort:    sort,
		Format:  DateFormat{LongDate: DateFormatLongDateMMMMDYYYY, MediumDate: DateFormatMediumDateMMMDYYYY},
	}, nil
}

// validateCode validates a bare Apple filter code and returns it trimmed. When
// upper is set it also returns the canonical uppercase form: team, sub-team,
// and product codes are uppercase-only, so coercing case is safe and forgiving
// of caller input.
//
// Location and language codes are case-sensitive and must keep their case.
// postLocation-state953 and postLocation-STATE953 are different filters, and
// only the correctly cased one returns matches.
func validateCode(kind, raw string, upper bool, desc string, okRune func(rune) bool) (string, error) {
	code := strings.TrimSpace(raw)
	if upper {
		code = strings.ToUpper(code)
	}
	if code == "" {
		return "", fmt.Errorf("%s code must not be blank", kind)
	}
	if strings.ContainsFunc(code, func(r rune) bool { return !okRune(r) }) {
		return "", fmt.Errorf("%s code must contain only %s, got %q", kind, desc, code)
	}
	return code, nil
}

func isLetter(r rune) bool { return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') }

func isAlnum(r rune) bool { return isLetter(r) || (r >= '0' && r <= '9') }
