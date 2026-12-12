package quanta

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/jobs_rsp.json
var mockJobsRsp []byte

// NewMockServer returns an httptest.Server serving the canned jobs dump
// fixture, so tests never hit the live board. The fixture was captured
// live on 2026-07-21 (see testdata/jobs_req.hurl). The handler ignores
// the query string exactly like the real endpoint does (see the no-op
// quirk in openapi.yaml), so there is no filtered variant to serve. The
// caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/QuantaRecruit/Home/QueryJob": mockhttp.JSONUTF8(mockJobsRsp),
	})
}
