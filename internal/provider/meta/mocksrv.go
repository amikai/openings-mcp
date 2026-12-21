package meta

import (
	"embed"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

const (
	// MockJobID is the requisition ID captured in testdata/job_detail_rsp.json.
	MockJobID = "1063741453022215"
	// MockNotFoundJobID is a requisition ID with no posting.
	MockNotFoundJobID = "999999999999999"
	// mockFilteredOffice selects the filtered search fixture.
	mockFilteredOffice = "Singapore"
)

//go:embed testdata/*.json
var mockFS embed.FS

// NewMockServer returns an httptest.Server that replays captured Meta
// Careers GraphQL responses, dispatching on doc_id and variables and
// enforcing the endpoint's presence-only lsd + header contract. The caller
// owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"POST /graphql": func(w http.ResponseWriter, r *http.Request) {
			// The live endpoint 400s without these; keep the mock as strict.
			if r.ParseForm() != nil || r.PostFormValue("lsd") == "" || r.Header.Get("X-FB-LSD") == "" ||
				r.Header.Get("Origin") == "" || r.Header.Get("Referer") == "" || r.Header.Get("Sec-Fetch-Mode") != "cors" {
				http.Error(w, "missing lsd or browser headers", http.StatusBadRequest)
				return
			}
			vars := r.PostFormValue("variables")
			var file string
			switch r.PostFormValue("doc_id") {
			case searchDocID:
				file = "jobs_rsp.json"
				if strings.Contains(vars, mockFilteredOffice) {
					file = "jobs_filtered_rsp.json"
				}
			case detailDocID:
				file = "job_detail_notfound_rsp.json"
				if strings.Contains(vars, MockJobID) {
					file = "job_detail_rsp.json"
				}
			case filtersDocID:
				file = "filters_rsp.json"
			case locationsDocID:
				file = "locations_rsp.json"
			default:
				http.Error(w, "unknown doc_id", http.StatusBadRequest)
				return
			}
			body, _ := mockFS.ReadFile("testdata/" + file)
			// The live endpoint labels JSON bodies as HTML with a quoted charset;
			// replay that too so clients never grow a dependency on a sane value.
			mockhttp.Write(w, http.StatusOK, `text/html; charset="utf-8"`, body)
		},
	})
}
