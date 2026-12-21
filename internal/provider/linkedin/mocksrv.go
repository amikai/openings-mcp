package linkedin

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/jobs_rsp.html
var mockJobsRsp []byte

//go:embed testdata/job_detail_rsp.html
var mockJobDetailRsp []byte

// NewMockServer returns an httptest.Server that mimics LinkedIn's guest jobs
// endpoints with canned fixture responses, so tests never hit the real site.
// The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs/view/": mockhttp.HTML(mockJobDetailRsp),
		"/jobs-guest/jobs/api/seeMoreJobPostings/search": mockhttp.HTML(mockJobsRsp),
	})
}
