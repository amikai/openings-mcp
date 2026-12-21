package remotive

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/jobs_rsp.json
var mockJobsRsp []byte

//go:embed testdata/categories_rsp.json
var mockCategoriesRsp []byte

// NewMockServer returns an httptest.Server serving canned Remotive API
// fixture responses, so tests never hit the live (and tightly
// rate-limited) API. Both fixtures were captured live on 2026-07-19 (see
// testdata/*.hurl). The jobs handler ignores the query string exactly
// like the real endpoint does (see the no-op quirk in openapi.yaml), so
// there is no filtered variant to serve. The caller owns the server and
// must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/remote-jobs":            mockhttp.JSONUTF8(mockJobsRsp),
		"/remote-jobs/categories": mockhttp.JSONUTF8(mockCategoriesRsp),
	})
}
