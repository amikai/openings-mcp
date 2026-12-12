package jobicy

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

// NewMockServer returns an httptest.Server serving canned Jobicy API
// fixture responses, so tests never hit the live feed. It mirrors the real
// endpoint's query-based dispatch for the exact queries captured in
// testdata/*.hurl. The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/v2/remote-jobs": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			code, f := http.StatusOK, "jobs_rsp.json"
			switch {
			case q.Get("get") == "locations":
				f = "locations_rsp.json"
			case q.Get("get") == "industries":
				f = "industries_rsp.json"
			case q.Get("industry") == "not-a-real-industry":
				code, f = http.StatusBadRequest, "jobs_invalid_industry_rsp.json"
			case q.Get("tag") == "zzzznomatchzzz":
				code, f = http.StatusNotFound, "jobs_empty_rsp.json"
			case q.Get("geo") == "usa" && q.Get("industry") == "dev" && q.Get("tag") == "golang":
				f = "jobs_filtered_rsp.json"
			}
			mockhttp.WriteJSON(w, code, fixture(f))
		},
	})
}
