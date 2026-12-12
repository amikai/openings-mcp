package workingnomads

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/jobs_rsp.json
var mockJobsRsp []byte

// NewMockServer returns an httptest.Server that mimics Working Nomads's
// exposed_jobs endpoint with a canned fixture response, so tests never
// hit the real site. Query parameters are accepted but ignored, mirroring
// the real endpoint's no-op behavior. Any other path is HTTP 404. The
// caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/exposed_jobs/": mockhttp.JSON(mockJobsRsp),
	})
}
