// Package delta provides a client for Delta Electronics' global recruitment
// portal (https://rws.deltaww.com). See openapi.yaml for the wire surface and
// its parameters.
package delta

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

// NewMockServer returns an httptest.Server serving canned Delta Electronics
// careers fixture responses, so tests never hit the live site.
// All fixtures were captured from the live site (see testdata/*.hurl).
// The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/OAGateWay/RWSV2/api/Index/GetAreaList": mockhttp.JSONUTF8(fixture("areas_rsp.json")),
		"/OAGateWay/RWSV2/api/Index/SearchJobList": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			f := "jobs_rsp.json"
			switch {
			case q.Get("AddJobName") == "NONEXISTENT_KEYWORD_XYZ":
				f = "jobs_empty_rsp.json"
			case q.Get("AddJobName") == "軟體":
				f = "jobs_keyword_filtered_rsp.json"
			case q.Get("AreaID") == "A":
				f = "jobs_area_filtered_rsp.json"
			}
			mockhttp.WriteJSONUTF8(w, http.StatusOK, fixture(f))
		},
		"/OAGateWay/RWSV2/api/JobDetails/GetJobDetails": mockhttp.QuerySwitch(
			"EmpAddID",
			map[string]http.HandlerFunc{"C20260814001": mockhttp.JSONUTF8(fixture("job_detail_rsp.json"))},
			mockhttp.JSONUTF8(fixture("job_detail_notfound_rsp.json")),
		),
	})
}
