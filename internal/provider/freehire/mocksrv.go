package freehire

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata
var mockFS embed.FS

func fx(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

const (
	// MockJobSlug is the public_slug served by NewMockServer's detail
	// endpoint, matching testdata/job_detail_rsp.json.
	MockJobSlug = "program-manager-intake-portfolio-management-stripe-plftlklg"
	// MockUnknownJobSlug is a slug deliberately absent from the catalogue,
	// matching testdata/job_detail_not_found_rsp.json.
	MockUnknownJobSlug = "does-not-exist-zzzz"
	// MockCompanyQuery is the company-name query NewMockServer resolves,
	// matching testdata/companies_rsp.json. Two catalogue companies share
	// the name, so it also covers the ambiguous case.
	MockCompanyQuery = "adria"
	// MockNoMatchCompanyQuery is a query with no near neighbour, which
	// company search answers with an empty page rather than a fuzzy guess.
	MockNoMatchCompanyQuery = "zzzzzzzzzz"
	// MockUnknownCompanySlug is a company_slug that matches nothing,
	// matching testdata/jobs_unknown_company_rsp.json.
	MockUnknownCompanySlug = "definitely-not-a-real-company-zzzz"
	// MockCompanySlug is the company NewMockServer serves a full profile
	// for, matching testdata/company_detail_rsp.json.
	MockCompanySlug = "stripe"
	// MockCityQuery and MockCityCountry are the city typeahead NewMockServer
	// resolves, matching testdata/geo_cities_rsp.json.
	MockCityQuery   = "lond"
	MockCityCountry = "gb"
	// MockIgnoredParamsQuery makes the search endpoint answer with the
	// dropped-parameter response in testdata/jobs_ignored_params_rsp.json:
	// the whole catalogue, a 200, and a meta.ignored_params report naming
	// "country".
	//
	// The live trigger is a misspelled parameter NAME, which the generated
	// client cannot emit: every name it sends comes from openapi.yaml. So
	// the mock keys off a query value instead; the drift being covered is in
	// how the response is handled, not in how the request is built.
	MockIgnoredParamsQuery = "trigger-ignored-params"
)

// NewMockServer returns an httptest.Server serving canned freehire API
// fixture responses, so tests never hit the live API. All fixtures were
// captured live on 2026-08-18 (see testdata/*.hurl). The caller owns the
// server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs/facets": mockhttp.JSON(fx("jobs_facets_rsp.json")),
		"/jobs/search": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			name := "jobs_search_rsp.json"
			switch {
			case q.Get("q") == MockIgnoredParamsQuery:
				name = "jobs_ignored_params_rsp.json"
			case q.Get("company_slug") == MockCompanySlug:
				name = "jobs_filtered_rsp.json"
			case q.Get("company_slug") == MockUnknownCompanySlug:
				name = "jobs_unknown_company_rsp.json"
			}
			mockhttp.WriteJSON(w, http.StatusOK, fx(name))
		},
		"/geo/cities": mockhttp.JSON(fx("geo_cities_rsp.json")),
		"/companies": mockhttp.QuerySwitch(
			"q",
			map[string]http.HandlerFunc{MockNoMatchCompanyQuery: mockhttp.JSON(fx("companies_no_match_rsp.json"))},
			mockhttp.JSON(fx("companies_rsp.json")),
		),
		"/companies/" + MockCompanySlug: mockhttp.JSON(fx("company_detail_rsp.json")),
		"/companies/":                   mockhttp.JSONStatus(http.StatusNotFound, fx("job_detail_not_found_rsp.json")),
		"/jobs/" + MockJobSlug:          mockhttp.JSON(fx("job_detail_rsp.json")),
		// "/jobs/facets" and "/jobs/search" have their own exact patterns above,
		// which ServeMux prefers over this subtree.
		"/jobs/": mockhttp.JSONStatus(http.StatusNotFound, fx("job_detail_not_found_rsp.json")),
	})
}
