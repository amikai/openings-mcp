package remoteok

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/jobs_rsp.json
var mockJobsRsp []byte

//go:embed testdata/jobs_tags_rsp.json
var mockJobsTagsRsp []byte

//go:embed testdata/jobs_tags_empty_rsp.json
var mockJobsTagsEmptyRsp []byte

// MockUnknownTag makes the mock server answer with the legal element
// alone, the way the real feed responds to a tag no job carries.
const MockUnknownTag = "doesnotexisttag12345"

// NewMockServer returns an httptest.Server that mimics the Remote OK
// feed with canned fixture responses, so tests never hit the real site.
// Any request with a tags filter gets the golang-filtered fixture,
// except MockUnknownTag which gets the legal-only fixture. The caller
// owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/api": mockhttp.QuerySwitch("tags", map[string]http.HandlerFunc{
			"":             mockhttp.JSON(mockJobsRsp),
			MockUnknownTag: mockhttp.JSON(mockJobsTagsEmptyRsp),
		}, mockhttp.JSON(mockJobsTagsRsp)),
	})
}
