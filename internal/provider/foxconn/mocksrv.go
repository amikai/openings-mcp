// Package foxconn provides a client for Hon Hai / Foxconn's Taiwan careers
// API. See openapi.yaml for the wire surface and its quirks; the valid
// workplaceCode/talentZoneCode filter values come from ListWorkplaceCodes and
// ListTalentZoneCodes rather than a table compiled into this package.
package foxconn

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
	// MockDetailID is the opaque detail id captured in job_detail_rsp.json.
	MockDetailID = "08de75d7bd7611a790b20d5b47c2f1bb"
	// MockNotFoundID is an all-zero id matching the 404 fixture in
	// job_not_found_rsp.json: the detail endpoint answers HTTP 404 with an RFC
	// 7807 problem+json body for an unknown id.
	MockNotFoundID = "00000000000000000000000000000000"
)

// NewMockServer returns an httptest.Server serving canned Foxconn Taiwan
// careers API fixtures, so tests never hit the live API. All fixtures were
// captured from the live board (see testdata/*.hurl). The caller owns the
// server and must Close it.
func NewMockServer() *httptest.Server {
	j := func(f string) http.HandlerFunc { return mockhttp.JSONUTF8(fixture(f)) }
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/hh_recruit_tw_api/portal_api/JobVacancies": func(w http.ResponseWriter, r *http.Request) {
			// List: dispatch on the same query params the live API filters on. An
			// unknown workplaceCode (or any query the fixtures don't cover) falls
			// through to the empty array, mirroring the API's no-404 behavior.
			q := r.URL.Query()
			f := "jobs_empty_rsp.json"
			if q.Get("workplaceCode") == "CH" {
				f = "jobs_workplace_rsp.json"
			} else if q.Get("keywords") == "ADAS" {
				f = "jobs_keyword_rsp.json"
			}
			mockhttp.WriteJSONUTF8(w, http.StatusOK, fixture(f))
		},
		"/hh_recruit_tw_api/portal_api/JobVacancies/" + MockDetailID: j("job_detail_rsp.json"),
		"/hh_recruit_tw_api/portal_api/JobVacancies/" + MockNotFoundID: mockhttp.StaticStatus(
			http.StatusNotFound,
			"application/problem+json",
			fixture("job_not_found_rsp.json"),
		),
		"/hh_recruit_tw_api/portal_api/Labels/Workplace/Codes":  j("workplace_codes_rsp.json"),
		"/hh_recruit_tw_api/portal_api/Labels/TalentZone/Codes": j("talent_zone_codes_rsp.json"),
	})
}
