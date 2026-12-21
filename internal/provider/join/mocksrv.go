package join

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*
var testdataFS embed.FS

func td(name string) []byte {
	b, _ := testdataFS.ReadFile("testdata/" + name)
	return b
}

// MockCompanyID is the companyId the mock server serves jobs_rsp.json for
// (routinelabs' real id — the fixture is captured live traffic, not
// hand-written).
const MockCompanyID = 172617

// MockEmptyCompanyID is a companyId the mock server serves an empty dump
// for, mirroring a real company with zero open jobs.
const MockEmptyCompanyID = 154838

// MockJobIdParam / MockJobSlug identify the job & company slug
// job_detail_rsp.html was captured for.
const (
	MockJobIdParam = "16397229-senior-software-engineer-backend-llm-infrastructure"
	MockJobSlug    = "routinelabs"
)

// MockRemoteJobIdParam / MockRemoteJobSlug identify a REMOTE/ANYWHERE job
// (job_detail_remote_rsp.html): workplaceType REMOTE, remoteType ANYWHERE, but
// city/country still carry the employer's base location — see API.md's
// note on remoteType and internal/ats/join.go's joinLocation.
const (
	MockRemoteJobIdParam = "16433808-freelancer-m-w-d-gesucht-inbound-home-office-in-der-eu"
	MockRemoteJobSlug    = "hey-contact-heroes"
)

// NewMockServer returns an httptest.Server that mimics join.com's GraphQL
// search endpoint and SSR job detail pages with canned fixture responses,
// so tests never hit the real site. The caller owns the server and must
// Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		graphqlPath: func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Variables json.RawMessage }
			defer r.Body.Close()
			_ = json.NewDecoder(r.Body).Decode(&body)
			if strings.Contains(string(body.Variables), strconv.Itoa(MockCompanyID)) {
				mockhttp.WriteJSON(w, http.StatusOK, td("jobs_rsp.json"))
				return
			}
			// Any other companyId (including MockEmptyCompanyID and any
			// real roster id besides MockCompanyID) gets the empty dump —
			// mirroring live behavior where an id the mock has no
			// specific fixture for is indistinguishable from a real
			// company with zero open jobs (see API.md).
			mockhttp.WriteJSON(w, http.StatusOK, td("jobs_empty_rsp.json"))
		},
		"/companies/" + MockJobSlug + "/" + MockJobIdParam:             mockhttp.HTML(td("job_detail_rsp.html")),
		"/companies/" + MockRemoteJobSlug + "/" + MockRemoteJobIdParam: mockhttp.HTML(td("job_detail_remote_rsp.html")),
		"/companies/" + MockJobSlug:                                    mockhttp.HTML(td("company_rsp.html")),
		"/companies/":                                                  mockhttp.StaticStatus(http.StatusNotFound, "", td("job_detail_notfound_rsp.html")),
	})
}
