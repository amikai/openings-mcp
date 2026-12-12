package indeed

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata
var mockFS embed.FS

func fx(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// MockNotFoundJobKey is the job key the mock server treats as not-found,
// mirroring the real jobData empty-results shape captured in
// testdata/job_detail_notfound_rsp.json.
const MockNotFoundJobKey = "0000000000000000"

// NewMockServer returns an httptest.Server that mimics Indeed's GraphQL
// endpoint with canned fixture responses, so tests never hit the real API.
// Dispatch looks at the operation document and variables the same way the
// real single-endpoint API keys off the request body. The caller owns the
// server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/graphql": func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Query     string          `json:"query"`
				Variables json.RawMessage `json:"variables"`
			}
			defer r.Body.Close()
			_ = json.NewDecoder(r.Body).Decode(&body)
			// jobKeys live in variables under genqlient; fall back to the
			// document string for hand-written clients / hurl captures.
			all := body.Query + string(body.Variables)
			name := "jobs_rsp.json"
			switch {
			case strings.Contains(body.Query, "jobData") && strings.Contains(all, MockNotFoundJobKey):
				name = "job_detail_notfound_rsp.json"
			case strings.Contains(body.Query, "jobData"):
				name = "job_detail_rsp.json"
			case strings.Contains(all, "dateOnIndeed"):
				name = "jobs_filtered_rsp.json"
			}
			mockhttp.WriteJSON(w, http.StatusOK, fx(name))
		},
	})
}
