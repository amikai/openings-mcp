package icims

import (
	"embed"
	"net/http"
	"net/http/httptest"
	"strings"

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

// NewMockServer returns an httptest.Server that replays captured iCIMS HTML
// fixtures. The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs/search": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			// searchLocation repeats with OR semantics, mirroring the live portal.
			locs := strings.ToLower(strings.Join(q["searchLocation"], " "))
			hasAustin, hasLorton := strings.Contains(locs, "austin"), strings.Contains(locs, "lorton")
			kw := strings.ToLower(q.Get("searchKeyword"))
			// The union of both locations is the whole three-job board.
			name := "search_rsp.html"
			switch {
			case q.Get("searchKeyword") == "zzzznonexistentkeyword12345":
				name = "search_no_results_rsp.html"
			case strings.Contains(kw, "posted"):
				// Peraton Lorton capture — one card with a posted-date span.
				name = "search_posted_rsp.html"
			case hasAustin && !hasLorton:
				// Encoded value (12781-12827-Austin) — Austin-only jobs 1977, 1922.
				name = "search_location_rsp.html"
			case hasLorton && !hasAustin:
				// Encoded value (12781-12830-Lorton) — Lorton-only job 1925.
				name = "search_location_lorton_rsp.html"
			case !hasAustin && !hasLorton && strings.Contains(kw, "product"):
				name = "search_filtered_rsp.html"
			}
			mockhttp.WriteHTML(w, http.StatusOK, mustMock(name))
		},
		// Unknown-tenant fixture is served from a separate host in live tests;
		// expose it under /unknown/jobs/search for unit coverage of 404 handling.
		"/unknown/jobs/search": mockhttp.HTMLStatus(http.StatusNotFound, mustMock("search_unknown_company_rsp.html")),
		"/jobs/999999999/":     mockhttp.HTMLStatus(http.StatusGone, mustMock("job_detail_not_found_rsp.html")),
		"/jobs/1977/":          mockhttp.HTML(mustMock("job_detail_rsp.html")),
	})
}
