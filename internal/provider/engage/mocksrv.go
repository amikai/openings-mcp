package engage

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

const (
	// MockSlug is the multi-category board captured in testdata/board_rsp.html:
	// 中途採用 at [CategoryCap] plus a smaller アルバイト・パート採用 category.
	MockSlug = "nova_career"
	// MockCapSlug is the single-category board captured in
	// testdata/board_cap_rsp.html, at exactly [CategoryCap].
	MockCapSlug = "cookbiz_jobs"
	// MockMinimalSlug is the board captured in testdata/board_minimal_rsp.html,
	// the smallest board engage actually serves: exactly one job.
	MockMinimalSlug = "2918"
	// MockUnknownSlug is a slug the mock server 404s.
	MockUnknownSlug = "definitely-not-a-real-slug-xyz"
	// MockWorkID is the job captured in testdata/job_detail_rsp.html, on
	// [MockSlug].
	MockWorkID = "17046487"
	// MockUnknownWorkID is a work id the mock server 404s on [MockSlug].
	MockUnknownWorkID = "999999999"
	// MockNoJSONLDSlug and MockNoJSONLDWorkID address the posting captured in
	// testdata/job_detail_no_jsonld_rsp.html: a normally rendered detail page
	// that ships no JSON-LD block, so only the HTML fallback can read it.
	MockNoJSONLDSlug   = "aspark-tokyo"
	MockNoJSONLDWorkID = "17068421"
	// MockCompaniesTotal is the totalCount embedded in testdata/companies_rsp.json,
	// the p_t value a page-2 request must carry (see API.md's p_t/f_t stitch).
	MockCompaniesTotal = "1031581"
)

//go:embed testdata
var mockFS embed.FS

func fx(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// NewMockServer returns an httptest.Server replaying captured en-gage.net
// responses, so tests never hit the live host. The caller owns the server
// and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/" + MockSlug + "/":                                         mockhttp.HTML(fx("board_rsp.html")),
		"/" + MockCapSlug + "/":                                      mockhttp.HTML(fx("board_cap_rsp.html")),
		"/" + MockMinimalSlug + "/":                                  mockhttp.HTML(fx("board_minimal_rsp.html")),
		"/" + MockUnknownSlug + "/":                                  mockhttp.HTMLStatus(http.StatusNotFound, fx("board_not_found_rsp.html")),
		"/" + MockSlug + "/work_" + MockWorkID + "/":                 mockhttp.HTML(fx("job_detail_rsp.html")),
		"/" + MockSlug + "/work_" + MockUnknownWorkID + "/":          mockhttp.HTMLStatus(http.StatusNotFound, fx("job_not_found_rsp.html")),
		"/" + MockNoJSONLDSlug + "/work_" + MockNoJSONLDWorkID + "/": mockhttp.HTML(fx("job_detail_no_jsonld_rsp.html")),
		"/user/api/search/result_work_list/": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			switch {
			case q.Get("page") == "2" && q.Get("p_t") == MockCompaniesTotal:
				mockhttp.WriteJSONUTF8(w, http.StatusOK, fx("companies_page2_rsp.json"))
			case q.Get("page") == "2":
				// Live behavior for a page-2 request missing the correct p_t: a
				// stateless error, not a 4xx.
				mockhttp.WriteJSONUTF8(w, http.StatusOK, []byte(`{"result":"error","error_message":"","searchResult":[]}`))
			default:
				mockhttp.WriteJSONUTF8(w, http.StatusOK, fx("companies_rsp.json"))
			}
		},
		"/": mockhttp.Status(http.StatusNotFound),
	})
}
