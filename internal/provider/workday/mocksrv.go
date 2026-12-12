package workday

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/nvidia_jobs_rsp.json
var MockNvidiaJobsRsp []byte

//go:embed testdata/nvidia_job_detail_rsp.json
var MockNvidiaJobDetailRsp []byte

//go:embed testdata/trendmicro_jobs_rsp.json
var MockTrendMicroJobsRsp []byte

//go:embed testdata/trendmicro_job_detail_rsp.json
var MockTrendMicroJobDetailRsp []byte

func NewMockServer(mockJobsRsp, mockJobDetailRsp []byte) *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs":                       mockhttp.JSON(mockJobsRsp),
		"/job/{location}/{titleSlug}": mockhttp.JSON(mockJobDetailRsp),
	})
}
