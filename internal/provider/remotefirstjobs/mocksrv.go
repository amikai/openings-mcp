package remotefirstjobs

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/search_rsp.json
var mockSearchRsp []byte

//go:embed testdata/search_query_page_rsp.json
var mockSearchQueryPageRsp []byte

//go:embed testdata/search_no_results_rsp.json
var mockSearchNoResultsRsp []byte

//go:embed testdata/search_invalid_category_rsp.json
var mockSearchInvalidCategoryRsp []byte

//go:embed testdata/search_page_out_of_range_rsp.json
var mockSearchPageOutOfRangeRsp []byte

// NewMockServer returns an httptest.Server replaying canned
// RemoteFirstJobs API fixture responses, so tests never hit the live
// API. All fixtures were captured live on 2026-07-19 (see
// testdata/*.hurl). Routing mirrors the live behavior for exactly the
// captured parameter combinations; any other combination falls back to
// the default page-0 fixture. The caller owns the server and must Close
// it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/search-jobs": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			switch {
			case q.Get("category") == "doesnotexist":
				mockhttp.WriteJSONUTF8(w, http.StatusBadRequest, mockSearchInvalidCategoryRsp)
			case q.Get("page") == "5":
				mockhttp.WriteJSONUTF8(w, http.StatusBadRequest, mockSearchPageOutOfRangeRsp)
			case q.Get("query") == "zzzzqqqqxxxx":
				mockhttp.WriteJSONUTF8(w, http.StatusOK, mockSearchNoResultsRsp)
			case q.Get("query") == "golang" && q.Get("page") == "1":
				mockhttp.WriteJSONUTF8(w, http.StatusOK, mockSearchQueryPageRsp)
			default:
				mockhttp.WriteJSONUTF8(w, http.StatusOK, mockSearchRsp)
			}
		},
	})
}
