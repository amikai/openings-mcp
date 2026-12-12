package successfactors

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/search_rsp.html
var mockSearchRsp []byte

//go:embed testdata/search_filtered_rsp.html
var mockSearchFilteredRsp []byte

//go:embed testdata/search_no_results_rsp.html
var mockSearchNoResultsRsp []byte

//go:embed testdata/job_detail_rsp.html
var mockJobDetailRsp []byte

//go:embed testdata/job_detail_not_found_rsp.html
var mockJobDetailNotFoundRsp []byte

//go:embed testdata/facet_values_rsp.json
var mockFacetValuesRsp []byte

// NewMockServer returns an httptest.Server that mimics a SuccessFactors
// Career Site Builder tenant with canned fixture responses, keyed off the
// request's job ID / query so tests never hit a live site. The caller owns
// the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/job/999999999/999999999/":           mockhttp.Redirect("/errorpage/?errortype=Exception", http.StatusFound),
		"/errorpage/":                         mockhttp.HTML(mockJobDetailNotFoundRsp),
		"/job/1414343333/1414343333/":         mockhttp.HTML(mockJobDetailRsp),
		"/services/jobs/options/facetValues/": mockhttp.JSONUTF8(mockFacetValuesRsp),
		"/search/": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			switch {
			case q.Get("q") == "zzzznonexistentkeyword12345":
				mockhttp.WriteHTML(w, http.StatusOK, mockSearchNoResultsRsp)
			case q.Get("optionsFacetsDD_department") != "" || q.Get("optionsFacetsDD_country") != "":
				mockhttp.WriteHTML(w, http.StatusOK, mockSearchFilteredRsp)
			default:
				mockhttp.WriteHTML(w, http.StatusOK, mockSearchRsp)
			}
		},
	})
}
