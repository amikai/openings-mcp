// Package cake provides a client for Cake's public job-listing API.
package cake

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

// NewMockServer returns an httptest.Server that mimics the Cake.me API with
// canned fixture responses, so tests never hit the real site. The caller
// owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api/client/v1/jobs/search": mockhttp.JSON(fixture("jobs_rsp.json")),
		"/api/client/v1/jobs/":       mockhttp.JSON(fixture("job_detail_rsp.json")),
	})
}
