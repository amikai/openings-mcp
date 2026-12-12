// Package dayforce provides a session-aware client for the public Dayforce
// Recruiting candidate portal API.
package dayforce

import (
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"unicode"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

const (
	// defaultCultureCode is used when a roster row omits culture_code, matching
	// [BoardClient]'s culture pinning: an unsupported culture returns 200 with
	// an empty board rather than an error, so it must be pinned explicitly.
	defaultCultureCode = "en-US"
	// candidatePortalBoardCode is the default job board code most tenants serve;
	// it does not appear in a Slug, since it needs no board disambiguation.
	candidatePortalBoardCode = "CANDIDATEPORTAL"

	mockCSRFToken = "33e493ffd99180b626498ce539f01c92fdb6f0bf6c4f083209b6fb7621440194"
	mockCSRFValue = "33e493ffd99180b626498ce539f01c92fdb6f0bf6c4f083209b6fb7621440194%7Cc140f3a1832ef33a64a626452e79531f01c5b96f18340401e4ecd73a95996e7a"
	problemJSON   = "application/problem+json; charset=utf-8"

	// MockJobID and MockNotFoundJobID are dayforce/testdata/detail_*.json's
	// posting ids, for tests exercising [BoardClient.Job].
	MockJobID         = 62374
	MockNotFoundJobID = 99999999
	// MockNullLocationJobID is search_null_location_rsp.json's posting id, a
	// continent-level location ("Europe") with isoCountryCode, stateCode, and
	// cityName all null at once, for tests exercising [BoardClient.Search]
	// against that shape.
	MockNullLocationJobID = 2640
	// MockNullPostingLocationsJobID is search_null_postinglocations_rsp.json's
	// posting id, whose postingLocations array itself (not just the fields
	// within it) is null on the search row, for tests exercising
	// [BoardClient.Search] against that shape.
	MockNullPostingLocationsJobID = 2418
	// MockNullCurrencyJobID is detail_null_currency_rsp.json's posting id
	// (jdemea 35762), whose detail response has isoCurrencyRegion: null and
	// hasVirtualLocation: false with zero postingLocations, for tests
	// exercising [BoardClient.Job] against that shape.
	MockNullCurrencyJobID = 35762
	// MockBoolAttributeJobID is detail_bool_attribute_rsp.json's posting id
	// (mymilacron 2684), whose TravelRequired attribute is a JSON bool with
	// type "bool".
	MockBoolAttributeJobID = 2684
	// MockNullDescriptionHeaderJobID is detail_null_description_header_rsp.json's
	// posting id (ara 8), whose jobDescriptionHeader is null while
	// jobDescription is present, for tests exercising [BoardClient.Job] against
	// that shape.
	MockNullDescriptionHeaderJobID = 8
)

var (
	// ErrCSRFRequired marks a search rejected because the CSRF cookie and
	// X-CSRF-TOKEN header did not both reach the server: a missing token, a
	// missing cookie, or a token that no longer matches the cookie.
	ErrCSRFRequired = errors.New("dayforce: csrf cookie and header required")
	// ErrBoardNotFound marks an unknown clientNamespace, or a jobBoardCode that
	// does not exist for an otherwise-known tenant.
	ErrBoardNotFound = errors.New("dayforce: tenant or job board not found")
	// ErrJobNotFound marks a posting id that does not exist, or that belongs to
	// a different tenant than the one queried.
	ErrJobNotFound = errors.New("dayforce: job posting not found")
)

type (
	// BoardClient composes the generated OAS [Client] with Dayforce's next-auth
	// CSRF pre-flight.
	BoardClient struct {
		api *Client
		// http is shared with api; used directly by SiteInfo's SSR fetch, which
		// ogen doesn't cover.
		http    *http.Client
		baseURL string
		tokenMu sync.Mutex
		token   string
	}

	// SiteInfo is a board's identity, resolved from the SSR candidate portal
	// page's embedded Next.js state rather than a JSON endpoint; there isn't
	// one. It carries JobBoardId, which detail and posting-attribute calls need
	// but which never appears in the page's own URL.
	SiteInfo struct {
		ClientNamespace string `json:"clientNamespace"`
		JobBoardCode    string `json:"jobBoardCode"`
		CultureCode     string `json:"cultureCode"`
		JobBoardId      int    `json:"jobBoardId"`
	}
	// Company is a confirmed Dayforce tenant board. A tenant can carry several
	// boards under distinct job_board_code/job_board_id pairs (see the
	// mydayforce/alljobs board in client_test.go), so both are stored
	// explicitly alongside the tenant Namespace rather than assumed to be the
	// default.
	Company struct {
		Name         string `yaml:"company" json:"company"`
		Namespace    string `yaml:"namespace" json:"namespace"`
		JobBoardCode string `yaml:"job_board_code" json:"job_board_code"`
		JobBoardID   int    `yaml:"job_board_id" json:"job_board_id"`
		CultureCode  string `yaml:"culture_code" json:"culture_code,omitempty"`
	}

	rtFunc func(*http.Request) (*http.Response, error)
)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// NewBoardClient creates a Dayforce candidate portal client. The supplied
// HTTP client is cloned before a private cookie jar and the User-Agent
// transport are attached, so other providers can safely share its base
// transport and timeout without sharing Dayforce session state.
func NewBoardClient(baseURL string, httpClient *http.Client) (*BoardClient, error) {
	// Shallow-copy the client so replacing Transport and Jar below does not
	// mutate the caller's client; the underlying transport remains shared.
	sc := *cmp.Or(httpClient, &http.Client{})
	base := cmp.Or(sc.Transport, http.DefaultTransport)
	// Set the User-Agent on every outgoing request, including the SSR fetch in
	// SiteInfo that ogen doesn't cover, so live traffic matches the browser
	// session the fixtures were captured from.
	sc.Transport = rtFunc(func(req *http.Request) (*http.Response, error) {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", userAgent)
		return base.RoundTrip(req)
	})
	sc.Jar = httpx.NewCookieClient().Jar
	generated, err := NewClient(baseURL, WithClient(&sc))
	if err != nil {
		return nil, fmt.Errorf("create dayforce api client: %w", err)
	}
	return &BoardClient{api: generated, http: &sc, baseURL: baseURL}, nil
}

// csrfToken returns the cached CSRF token, fetching and caching one on
// first use. force bypasses the cache to fetch a fresh token, e.g. after
// the cached one is rejected.
func (c *BoardClient) csrfToken(ctx context.Context, force bool) (string, error) {
	c.tokenMu.Lock()
	defer c.tokenMu.Unlock()
	if c.token != "" && !force {
		return c.token, nil
	}
	rsp, err := c.api.GetCsrf(ctx)
	if err != nil {
		return "", fmt.Errorf("fetch dayforce csrf token: %w", err)
	}
	c.token = rsp.CsrfToken
	return c.token, nil
}

// Search returns one 25-row page of job postings for request.ClientNamespace,
// starting at request.PaginationStart (an item offset, not a page number).
// The tenant slug is taken from request.ClientNamespace and repeated as the
// URL path parameter, matching what the live API expects in both places.
func (c *BoardClient) Search(ctx context.Context, request SearchRequest) (*SearchResponse, error) {
	for attempt := range 2 {
		token, err := c.csrfToken(ctx, attempt > 0)
		if err != nil {
			if attempt > 0 {
				return nil, fmt.Errorf("%w: refresh token failed: %w", ErrCSRFRequired, err)
			}
			return nil, err
		}
		rsp, err := c.api.SearchJobPostings(ctx, &request, SearchJobPostingsParams{
			ClientNamespace: request.ClientNamespace,
			XCSRFTOKEN:      token,
		})
		if err != nil {
			return nil, fmt.Errorf("search dayforce jobs: %w", err)
		}
		switch r := rsp.(type) {
		case *SearchResponse:
			return r, nil
		case *SearchJobPostingsForbidden:
			// Refresh once and retry; a second 403 remains a CSRF error.
			continue
		case *ProblemDetails:
			return nil, fmt.Errorf("%w: %s", ErrBoardNotFound, request.ClientNamespace)
		default:
			return nil, fmt.Errorf("search dayforce jobs: unexpected response type %T", rsp)
		}
	}
	return nil, ErrCSRFRequired
}

// Job returns the full posting for postingID. ns is the tenant slug
// (repeated for both path positions the live API requires), and jobBoardID
// comes from a search row's JobBoardId or from [BoardClient.SiteInfo].
func (c *BoardClient) Job(ctx context.Context, ns, culture string, jobBoardID, postingID int) (*JobPostingDetail, error) {
	rsp, err := c.api.GetJobPosting(ctx, GetJobPostingParams{
		ClientNamespace:  ns,
		PostingNamespace: ns,
		CultureCode:      culture,
		JobBoardId:       jobBoardID,
		PostingId:        postingID,
	})
	if err != nil {
		return nil, fmt.Errorf("get dayforce job posting: %w", err)
	}
	switch r := rsp.(type) {
	case *JobPostingDetail:
		return r, nil
	case *ProblemDetails:
		return nil, fmt.Errorf("%w: %s/%d", ErrJobNotFound, ns, postingID)
	default:
		return nil, fmt.Errorf("get dayforce job posting: unexpected response type %T", rsp)
	}
}

// Departments returns a board's department filter dimension, keyed by
// attributeId. ns is repeated for both path positions, as in [BoardClient.Job].
func (c *BoardClient) Departments(ctx context.Context, ns string, jobBoardID int, culture string) (*PostingAttributeList, error) {
	return c.api.ListDepartments(ctx, ListDepartmentsParams{
		ClientNamespace:    ns,
		AttributeNamespace: ns,
		JobBoardId:         jobBoardID,
		CultureCode:        culture,
	})
}

// PayClasses returns a board's pay-class filter dimension (e.g.
// "Full-time"), keyed by attributeId.
func (c *BoardClient) PayClasses(ctx context.Context, ns string, jobBoardID int, culture string) (*PostingAttributeList, error) {
	return c.api.ListPayClasses(ctx, ListPayClassesParams{
		ClientNamespace:    ns,
		AttributeNamespace: ns,
		JobBoardId:         jobBoardID,
		CultureCode:        culture,
	})
}

// PayTypes returns a board's pay-type filter dimension (e.g. "Hourly",
// "Salary"), keyed by attributeId.
func (c *BoardClient) PayTypes(ctx context.Context, ns string, jobBoardID int, culture string) (*PostingAttributeList, error) {
	return c.api.ListPayTypes(ctx, ListPayTypesParams{
		ClientNamespace:    ns,
		AttributeNamespace: ns,
		JobBoardId:         jobBoardID,
		CultureCode:        culture,
	})
}

// SiteInfo fetches the SSR candidate portal page for ns/xref and resolves
// its board identity, chiefly JobBoardId for non-roster boards whose
// jobBoardId isn't already known from a search row. culture must be a
// culture the board actually serves (an unsupported one 404s the page
// itself, rather than the silent-empty-search trap).
func (c *BoardClient) SiteInfo(ctx context.Context, ns, xref, culture string) (*SiteInfo, error) {
	doc, err := httpx.GetHTML(
		ctx, c.http,
		fmt.Sprintf("%s/%s/%s/%s", c.baseURL, culture, ns, xref),
		map[string]string{"Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
	)
	if err != nil {
		return nil, fmt.Errorf("fetch dayforce site-info page: %w", err)
	}
	return parseSiteInfoDoc(doc)
}

func parseSiteInfoDoc(doc *goquery.Document) (*SiteInfo, error) {
	sel := doc.Find("script#__NEXT_DATA__")
	if sel.Length() == 0 {
		return nil, errors.New("dayforce site-info: __NEXT_DATA__ script not found")
	}
	// The shape of the page's __NEXT_DATA__ script tag: Next.js/react-query's own
	// dehydrated state, not a purpose-built API response. Only the fields this
	// package reads are declared. Queries are a list, not a map, so the
	// site-info entry is found by scanning queryKey.
	var data struct {
		Props struct {
			PageProps struct {
				DehydratedState struct {
					Queries []struct {
						QueryKey []json.RawMessage `json:"queryKey"`
						State    struct {
							Data json.RawMessage `json:"data"`
						} `json:"state"`
					} `json:"queries"`
				} `json:"dehydratedState"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal([]byte(sel.Text()), &data); err != nil {
		return nil, fmt.Errorf("parse dayforce __NEXT_DATA__: %w", err)
	}
	for _, q := range data.Props.PageProps.DehydratedState.Queries {
		var key string
		if len(q.QueryKey) == 0 || json.Unmarshal(q.QueryKey[0], &key) != nil || key != "site-info" {
			continue
		}
		var info SiteInfo
		if err := json.Unmarshal(q.State.Data, &info); err != nil {
			return nil, fmt.Errorf("parse dayforce site-info query data: %w", err)
		}
		if info.JobBoardId <= 0 {
			return nil, errors.New("dayforce site-info: missing jobBoardId")
		}
		return &info, nil
	}
	return nil, errors.New("dayforce site-info: no site-info query in __NEXT_DATA__")
}

func (c Company) Culture() string { return cmp.Or(c.CultureCode, defaultCultureCode) }

// Slug is the roster-side Search key. A default CANDIDATEPORTAL board is
// the namespace alone; any other board is namespace-board so two boards on
// one tenant do not collide. Unlisted boards never go through this method:
// a careers URL outside the roster is minted as "ns/board[/culture]" so
// those three fields can travel without a YAML row.
func (c Company) Slug() string {
	if strings.EqualFold(c.JobBoardCode, candidatePortalBoardCode) {
		return c.Namespace
	}
	return c.Namespace + "-" + strings.ToLower(c.JobBoardCode)
}

//go:embed companies.yaml
var companiesYAML []byte

//go:embed testdata
var mockFS embed.FS

var (
	Companies       = roster.MustLoadWith("dayforce", companiesYAML, companySpec)
	CompaniesBySlug = roster.Index(Companies, func(c Company) string { return c.Slug() })
	companySpec     = roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Slug() },
		KeyLabel:   "slug",
		UniqueName: true,
		// Fold case and strip everything but letters and digits, so "Foo Inc." and
		// "foo inc" collide as duplicates. This mirrors internal/ats.normalize:
		// that registry is what decides whether the MCP server can start, so a
		// punctuation-variant duplicate that slips past this check would only
		// surface later as a server-startup failure instead of a `go test`
		// failure here. It is duplicated rather than imported to avoid a
		// dependency from this provider package onto internal/ats.
		NameKey: func(s string) string {
			return strings.Map(func(r rune) rune {
				if unicode.IsLetter(r) || unicode.IsDigit(r) {
					return unicode.ToLower(r)
				}
				return -1
			}, s)
		},
		Validate: func(c *Company) error {
			switch {
			case strings.TrimSpace(c.Name) == "":
				return errors.New("company name is required")
			case c.Namespace == "":
				return fmt.Errorf("company %q: namespace is required", c.Name)
			case c.JobBoardCode == "":
				return fmt.Errorf("company %q: job_board_code is required", c.Name)
			case c.JobBoardID <= 0:
				return fmt.Errorf("company %q: job_board_id must be > 0", c.Name)
			}
			return nil
		},
	}
)

// NewMockServer returns an httptest.Server that replays captured Dayforce
// candidate portal responses, including the next-auth CSRF cookie/header
// contract. It must be a TLS server: the gate cookie,
// __Host-next-auth.csrf-token, is Secure, and Go's cookiejar stores but
// never sends a Secure cookie back to a plain http:// origin, so a plain
// httptest.NewServer mock would loop on 403 forever. The caller owns the
// server and must Close it.
func NewMockServer() *httptest.Server {
	fx := func(name string) []byte {
		b, _ := mockFS.ReadFile("testdata/" + name)
		return b
	}
	detailRoutes := map[string]string{
		"pca/62374":       "detail_rsp.json",
		"jdemea/35762":    "detail_null_currency_rsp.json",
		"mymilacron/2684": "detail_bool_attribute_rsp.json",
		"ara/8":           "detail_null_description_header_rsp.json",
	}
	return mockhttp.TLSServer(map[string]http.HandlerFunc{
		"GET /api/auth/csrf": func(w http.ResponseWriter, _ *http.Request) {
			http.SetCookie(w, &http.Cookie{
				Name:     "__Host-next-auth.csrf-token",
				Value:    mockCSRFValue,
				Path:     "/",
				Secure:   true,
				HttpOnly: true,
				SameSite: http.SameSiteNoneMode,
			})
			mockhttp.WriteJSONUTF8(w, http.StatusOK, []byte(`{"csrfToken":"`+mockCSRFToken+`"}`))
		},
		"POST /api/geo/{ns}/jobposting/search": func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie("__Host-next-auth.csrf-token")
			if err != nil || c.Value != mockCSRFValue || r.Header.Get("X-Csrf-Token") != mockCSRFToken {
				// The live 403 body is a bare 9-byte "Forbidden" string with no
				// Content-Type; the spec models this response with no content, so its
				// exact bytes here are unchecked by the generated client.
				mockhttp.Write(w, http.StatusForbidden, "", []byte("Forbidden"))
				return
			}
			var req SearchRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch r.PathValue("ns") {
			case "mydayforce":
				mockhttp.WriteJSONUTF8(w, http.StatusOK, fx("search_alljobs_rsp.json"))
			case "pca":
				body := fx("search_rsp.json")
				switch {
				case req.SearchText.Or("") == "electrical engineer":
					body = fx("search_filtered_rsp.json")
				case req.LocationString.Or("") == "Chicago, Illinois, United States":
					// Pins the captured geo payload. A request that has locationString
					// but not distance 50 / distanceUnit 0 falls through to the
					// unfiltered fixture so adapter tests fail closed.
					if req.Distance.Or(0) == 50 && req.DistanceUnit.Or(-1) == 0 {
						body = fx("search_filtered_rsp.json")
					}
				case req.PaginationStart.Or(0) == 25:
					body = fx("search_page2_rsp.json")
				case req.PaginationStart.Or(0) > 25:
					body = []byte(`{"jobPostings":[],"maxCount":352,"offset":0,"count":0}`)
				}
				mockhttp.WriteJSONUTF8(w, http.StatusOK, body)
			case "mymilacron":
				name := "search_null_location_rsp.json"
				if req.PaginationStart.Or(0) == 25 {
					name = "search_null_postinglocations_rsp.json"
				}
				mockhttp.WriteJSONUTF8(w, http.StatusOK, fx(name))
			case "emptyboard", "badculture":
				mockhttp.WriteJSONUTF8(w, http.StatusOK, []byte(`{"jobPostings":[],"maxCount":0,"offset":0,"count":0}`))
			case "nossr":
				mockhttp.WriteJSONUTF8(w, http.StatusOK, fx("search_rsp.json"))
			default:
				mockhttp.Write(w, http.StatusNotFound, problemJSON, fx("search_unknown_tenant_rsp.json"))
			}
		},
		"GET /api/geo/{ns}/jobposting/{ns2}/{culture}/{jobBoardId}/{postingId}": func(w http.ResponseWriter, r *http.Request) {
			ns := r.PathValue("ns")
			if ns == r.PathValue("ns2") && r.PathValue("culture") == "en-US" && r.PathValue("jobBoardId") == "1" {
				if name, ok := detailRoutes[ns+"/"+r.PathValue("postingId")]; ok {
					mockhttp.WriteJSONUTF8(w, http.StatusOK, fx(name))
					return
				}
			}
			// Any other ns/culture/jobBoardId/postingId combination, including a
			// valid posting id requested under a different tenant, replays the
			// captured cross-tenant 404 fixture.
			mockhttp.Write(w, http.StatusNotFound, problemJSON, fx("detail_not_found_rsp.json"))
		},
		"GET /api/geo/{ns}/postingattributes/departments/{ns2}/{jobBoardId}/{culture}": mockhttp.JSONUTF8(fx("attributes_departments_rsp.json")),
		"GET /api/geo/{ns}/postingattributes/payclasses/{ns2}/{jobBoardId}/{culture}":  mockhttp.JSONUTF8(fx("attributes_payclasses_rsp.json")),
		"GET /api/geo/{ns}/postingattributes/paytypes/{ns2}/{jobBoardId}/{culture}":    mockhttp.JSONUTF8(fx("attributes_paytypes_rsp.json")),
		"GET /{culture}/{ns}/{xref}": func(w http.ResponseWriter, r *http.Request) {
			if ns := r.PathValue("ns"); ns == "badculture" || ns == "nossr" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			mockhttp.WriteHTML(w, http.StatusOK, fx("siteinfo_rsp.html"))
		},
	})
}
