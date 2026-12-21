package realtek

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/jobs_rsp.json
var mockJobsRsp []byte

//go:embed testdata/jobs_filtered_rsp.json
var mockJobsFilteredRsp []byte

//go:embed testdata/types_rsp.json
var mockTypesRsp []byte

//go:embed testdata/locations_rsp.json
var mockLocationsRsp []byte

//go:embed testdata/job_detail_rsp.json
var mockJobDetailRsp []byte

//go:embed testdata/job_detail_notfound_rsp.json
var mockJobDetailNotFoundRsp []byte

// NewMockServer returns an httptest.Server serving canned Realtek
// recruitment site fixture responses, so tests never hit the live site.
// All fixtures were captured from the live site (see testdata/*.hurl).
// The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/Job/GetAllJobList": mockhttp.JSON(mockJobsRsp),
		"/Job/GetFilterList": func(w http.ResponseWriter, r *http.Request) {
			if r.ParseForm() != nil {
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			rsp := mockJobsRsp
			if r.PostFormValue("keyword") == "verification" {
				rsp = mockJobsFilteredRsp
			}
			mockhttp.WriteJSON(w, http.StatusOK, rsp)
		},
		"/Job/GetAllTypeList":     mockhttp.JSON(mockTypesRsp),
		"/Job/GetAllLocationList": mockhttp.JSON(mockLocationsRsp),
		"/Job/GetVacancyDetail": mockhttp.QuerySwitch("JobOppId", map[string]http.HandlerFunc{
			"18": mockhttp.JSON(mockJobDetailRsp),
		}, mockhttp.JSON(mockJobDetailNotFoundRsp)),
	})
}
