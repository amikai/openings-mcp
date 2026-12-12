// Package himalayas provides a client for the Himalayas remote-jobs board
// API. See openapi.yaml for the API surface and its deviations from the
// official published spec.
package himalayas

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

// MockUnknownCompany is a company slug deliberately absent from Himalayas,
// matching the quirk captured in testdata/search_unknown_company_rsp.json:
// an unrecognized slug is rejected as a 400 "Invalid company", not answered
// with an empty 200 result.
const MockUnknownCompany = "this-company-does-not-exist-xyz"

// NewMockServer returns an httptest.Server serving canned Himalayas Remote
// Jobs API fixture responses, so tests never hit the live API. All fixtures
// were captured live on 2026-07-18 (see testdata/*.hurl). The caller owns
// the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs/api": mockhttp.JSON(fixture("browse_rsp.json")),
		"/jobs/api/search": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			code, f := http.StatusOK, "search_rsp.json"
			switch {
			case q.Get("country") == "Narnia":
				code, f = http.StatusBadRequest, "search_invalid_country_rsp.json"
			case q.Get("company") == MockUnknownCompany:
				code, f = http.StatusBadRequest, "search_unknown_company_rsp.json"
			case q.Get("company") == "leland":
				f = "search_company_rsp.json"
			case q.Get("country") == "US":
				f = "search_filtered_rsp.json"
			}
			mockhttp.WriteJSON(w, code, fixture(f))
		},
	})
}
