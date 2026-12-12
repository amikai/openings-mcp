package hrmos

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*.html
var mockFS embed.FS

func mustMock(name string) []byte {
	b, err := mockFS.ReadFile("testdata/" + name)
	if err != nil {
		panic(err)
	}
	return b
}

// Mock tenant slugs and job IDs, matching the captured fixtures.
const (
	MockSlugPaged    = "moneyforward" // 203 jobs across 3 pages, 5 facet groups
	MockSlugSmall    = "visional"     // 9 jobs, single page, 2 facet groups
	MockSlugNoFacets = "hrmos"        // 86 jobs, single page, no facet nav
	// MockSlugShinsotsu is the tenant serving the 新卒 detail fixture.
	MockSlugShinsotsu = "raksul"
	MockSlugNotFound  = "no-such-tenant"

	MockJobID       = "0000265" // moneyforward, baseSalary null
	MockJobIDSalary = "0000381" // visional, baseSalary populated
	// MockJobIDShinsotsu is a 新卒 posting: same page template, no JSON-LD.
	MockJobIDShinsotsu = "2167257001778999340"
	MockJobIDNotFound  = "9999999"
)

// NewMockServer returns an httptest.Server that mimics hrmos.co with canned
// fixture responses, so tests never hit the real site. The caller owns the
// server and must Close it.
func NewMockServer() *httptest.Server {
	p1 := mockhttp.HTML(mustMock("jobs_p1_rsp.html"))
	return mockhttp.Server(map[string]http.HandlerFunc{
		// moneyforward's paged dump, routed by ?page=.
		"/pages/" + MockSlugPaged + "/jobs": mockhttp.QuerySwitch(
			"page",
			map[string]http.HandlerFunc{
				"":  p1,
				"1": p1,
				"2": mockhttp.HTML(mustMock("jobs_p2_rsp.html")),
				"3": mockhttp.HTML(mustMock("jobs_p3_rsp.html")),
			},
			mockhttp.HTML(mustMock("jobs_p4_rsp.html")),
		),
		"/pages/" + MockSlugSmall + "/jobs":                           mockhttp.HTML(mustMock("jobs_small_rsp.html")),
		"/pages/" + MockSlugNoFacets + "/jobs":                        mockhttp.HTML(mustMock("jobs_nofacets_rsp.html")),
		"/pages/{slug}/jobs":                                          http.NotFound,
		"/pages/" + MockSlugPaged + "/jobs/" + MockJobID:              mockhttp.HTML(mustMock("job_detail_rsp.html")),
		"/pages/" + MockSlugSmall + "/jobs/" + MockJobIDSalary:        mockhttp.HTML(mustMock("job_detail_salary_rsp.html")),
		"/pages/" + MockSlugShinsotsu + "/jobs/" + MockJobIDShinsotsu: mockhttp.HTML(mustMock("job_detail_shinsotsu_rsp.html")),
		"/pages/{slug}/jobs/{id}":                                     http.NotFound,
	})
}
