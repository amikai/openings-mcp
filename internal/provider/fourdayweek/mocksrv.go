// Package fourdayweek provides a client for the 4dayweek.io public jobs API.
//
// The package is named for the site rather than spelled after it, since a Go
// identifier cannot start with a digit.
//
// See openapi.yaml for the API surface, the fields the official spec promises
// but never sends, and the response quirks worth knowing before reading a
// listing (salary in cents, Markdown descriptions, remoteness carried only by
// work_arrangement).
package fourdayweek

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*.json
var mockFS embed.FS

func fixture(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

const (
	// MockJobSlug is the slug served by NewMockServer's detail endpoint, matching
	// testdata/detail_rsp.json. It is a fully remote job, so it exercises the
	// case where a listing carries no locations array at all.
	MockJobSlug = "senior-infrastructure-engineer-at-buffer-38679a55"
	// MockUnknownJobSlug is a slug deliberately absent from 4dayweek.io, matching
	// testdata/detail_not_found_rsp.json.
	MockUnknownJobSlug = "no-such-job-xyz-000"
)

// NewMockServer returns an httptest.Server serving canned 4dayweek.io API
// fixture responses, so tests never hit the live API. All fixtures were
// captured live on 2026-07-31 (see testdata/*.hurl). The caller owns the
// server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/v2/jobs": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			code, f := http.StatusOK, "search_rsp.json"
			if s := q.Get("sort"); s != "" && s != "date" && s != "salary" {
				code, f = http.StatusBadRequest, "search_invalid_sort_rsp.json"
			} else if q.Get("work_arrangement") == "remote" && q.Get("country") == "Germany" {
				f = "search_filtered_rsp.json"
			}
			mockhttp.WriteJSON(w, code, fixture(f))
		},
		"/api/v2/jobs/" + MockJobSlug: mockhttp.JSON(fixture("detail_rsp.json")),
		"/api/v2/jobs/":               mockhttp.JSONStatus(http.StatusNotFound, fixture("detail_not_found_rsp.json")),
	})
}
