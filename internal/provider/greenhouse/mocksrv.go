package greenhouse

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*.json
var mockFS embed.FS

func mustMock(name string) []byte {
	b, err := mockFS.ReadFile("testdata/" + name)
	if err != nil {
		panic(err)
	}
	return b
}

// MockNonRosterBoard is a board token deliberately absent from
// companies.yaml, so ats-layer tests can exercise non-roster behavior.
const MockNonRosterBoard = "somestartup"

// NewMockServer returns an httptest.Server serving canned Greenhouse Job
// Board API fixture responses, so tests never hit a live board. Most
// fixtures were captured from real boards (see testdata/*.sh);
// jobs_content_rsp.json is hand-crafted in the same shape so the ats
// adapter tests have stable content=true data. The caller owns the server
// and must Close it.
func NewMockServer() *httptest.Server {
	detail := mockhttp.JSON(mustMock("job_detail_rsp.json"))
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/boards/safariai/jobs": mockhttp.QuerySwitch(
			"content",
			map[string]http.HandlerFunc{"true": mockhttp.JSON(mustMock("jobs_content_rsp.json"))},
			mockhttp.JSON(mustMock("jobs_rsp.json")),
		),
		"/boards/anthropic/jobs/4461450008": mockhttp.QuerySwitch(
			"questions",
			map[string]http.HandlerFunc{"true": mockhttp.JSON(mustMock("job_detail_full_rsp.json"))},
			detail,
		),
		"/boards/" + MockNonRosterBoard + "/jobs/4461450008": detail,
		"/boards/doesnotexist/jobs":                          mockhttp.Status(http.StatusNotFound),
		"/boards/anthropic/jobs/999999999999":                mockhttp.Status(http.StatusNotFound),
	})
}
