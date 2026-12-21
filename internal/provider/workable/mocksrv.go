package workable

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/jobs_rsp.json
var mockJobsRsp []byte

//go:embed testdata/jobs_page2_rsp.json
var mockJobsPage2Rsp []byte

//go:embed testdata/jobs_filtered_rsp.json
var mockJobsFilteredRsp []byte

//go:embed testdata/jobs_filters_rsp.json
var mockJobsFiltersRsp []byte

//go:embed testdata/job_detail_rsp.json
var mockJobDetailRsp []byte

//go:embed testdata/job_not_found_rsp.txt
var mockJobNotFoundRsp []byte

//go:embed testdata/jobs_unknown_company_rsp.txt
var mockJobsUnknownCompanyRsp []byte

const (
	// MockUnknownCompany is an account deliberately absent from any roster,
	// matching the quirk captured in testdata/jobs_unknown_company_rsp.txt: an
	// unknown account 404s with a text/plain body, not JSON.
	MockUnknownCompany = "openings-mcp-no-such-account"
	// MockPage2Token is the nextPage cursor inside testdata/jobs_rsp.json; a
	// search body carrying it is answered with testdata/jobs_page2_rsp.json.
	MockPage2Token = "WzE3ODEwNDk2MDAwMDAsNTg0NDk1Nl0="
)

// NewMockServer returns an httptest.Server serving canned Workable job board
// API fixture responses, so tests never hit the live API. All fixtures were
// captured from Blueground's live board (see testdata/*.hurl). The caller
// owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/v3/accounts/blueground/jobs": func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Query string `json:"query"`
				Token string `json:"token"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad body", http.StatusBadRequest)
				return
			}
			switch {
			case body.Token == MockPage2Token:
				mockhttp.WriteJSONUTF8(w, http.StatusOK, mockJobsPage2Rsp)
			case body.Query == "engineer":
				mockhttp.WriteJSONUTF8(w, http.StatusOK, mockJobsFilteredRsp)
			default:
				mockhttp.WriteJSONUTF8(w, http.StatusOK, mockJobsRsp)
			}
		},
		"/api/v3/accounts/blueground/jobs/filters":         mockhttp.JSONUTF8(mockJobsFiltersRsp),
		"/api/v3/accounts/" + MockUnknownCompany + "/jobs": mockhttp.TextStatus(http.StatusNotFound, mockJobsUnknownCompanyRsp),
		"/api/v2/accounts/blueground/jobs/B02DA69C8F":      mockhttp.JSONUTF8(mockJobDetailRsp),
		"/api/v2/accounts/blueground/jobs/0000000000":      mockhttp.TextStatus(http.StatusNotFound, mockJobNotFoundRsp),
	})
}
