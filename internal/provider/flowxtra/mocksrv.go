// Package flowxtra provides a client for Flowxtra's public cross-tenant
// jobs API: one board-wide feed covering every company hosted on the
// Flowxtra ATS (see openapi.yaml for the surface notes and quirks).
package flowxtra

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

// NewMockServer returns an httptest.Server serving canned Flowxtra API
// fixture responses, all captured live on 2026-07-26 (see
// testdata/*.hurl). The jobs handler serves the filtered fixture when a
// search-key is present (mirroring the API's real server-side
// narrowing) and the full first page otherwise; the detail handler
// serves the pinned job and the API's JSON 404 for any other has_id.
// The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/central/jobs": mockhttp.QuerySwitch(
			"search-key",
			map[string]http.HandlerFunc{"": mockhttp.JSON(fixture("jobs_rsp.json"))},
			mockhttp.JSON(fixture("jobs_filtered_rsp.json")),
		),
		"/candidate/jobs/M88PB": mockhttp.JSON(fixture("job_detail_rsp.json")),
		"/candidate/jobs/":      mockhttp.JSONStatus(http.StatusNotFound, fixture("job_detail_not_found_rsp.json")),
	})
}
