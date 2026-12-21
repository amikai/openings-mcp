package nodesk

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*
var mockFS embed.FS

func readMock(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// filteredFacetFilters is the exact facetFilters value the filtered
// fixture was captured with; the mock only serves that fixture for a
// byte-identical encoding, so a client encoding regression fails tests.
const filteredFacetFilters = `["searchFilter:remote-jobs/engineering","applicantLocationRegions:Remote - Europe"]`

// NewMockServer returns an httptest.Server that mimics both NoDesk hosts
// with canned fixture captures — the Algolia query endpoint (dispatched
// on the request's params, enforcing the real API's Referer lock) and the
// site's job detail pages. Point a client's algoliaBaseURL and
// siteBaseURL at it. The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	const ct = "application/json; charset=UTF-8"
	return mockhttp.Server(map[string]http.HandlerFunc{
		"POST /1/indexes/jobPosts/query": func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Referer") == "" {
				mockhttp.Write(w, http.StatusForbidden, ct, readMock("search_missing_referer_rsp.json"))
				return
			}
			var q struct {
				Params string `json:"params"`
			}
			if json.NewDecoder(r.Body).Decode(&q) != nil {
				http.Error(w, "malformed query body", http.StatusBadRequest)
				return
			}
			params, err := url.ParseQuery(q.Params)
			if err != nil {
				http.Error(w, "malformed params", http.StatusBadRequest)
				return
			}
			var file string
			switch {
			case params.Has("facets"):
				file = "facets_rsp.json"
			case params.Has("facetFilters"):
				if params.Get("facetFilters") != filteredFacetFilters {
					http.Error(w, "unexpected facetFilters encoding: "+params.Get("facetFilters"), http.StatusBadRequest)
					return
				}
				file = "search_filtered_rsp.json"
			case params.Get("query") == "golang":
				file = "search_rsp.json"
			case params.Get("query") == "":
				file = "search_all_rsp.json"
			default:
				file = "search_no_results_rsp.json"
			}
			mockhttp.Write(w, http.StatusOK, ct, readMock(file))
		},
		"GET /remote-jobs/sticker-mule-software-engineer/": mockhttp.HTML(readMock("job_detail_rsp.html")),
		"/": mockhttp.HTMLStatus(http.StatusNotFound, readMock("job_detail_notfound_rsp.html")),
	})
}
