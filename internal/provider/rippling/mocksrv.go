package rippling

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/jobs_rsp.json
var mockJobsRsp []byte

//go:embed testdata/job_detail_rsp.json
var mockJobDetailRsp []byte

//go:embed testdata/job_not_found_rsp.json
var mockJobNotFoundRsp []byte

//go:embed testdata/jobs_unknown_board_rsp.json
var mockJobsUnknownBoardRsp []byte

// MockNonRosterBoard is a board slug deliberately absent from
// companies.yaml, so ats-layer tests can exercise non-roster behavior.
const MockNonRosterBoard = "somestartup"

// NewMockServer returns an httptest.Server serving canned Rippling Job
// Board API fixture responses, so tests never hit a live board. All
// fixtures were captured from Pythian's live board (see testdata/*.hurl);
// MockNonRosterBoard replays the same fixtures under a non-roster slug.
// The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	routes := map[string]http.HandlerFunc{
		"/board/this-board-does-not-exist-xyz/jobs": mockhttp.JSONStatus(http.StatusNotFound, mockJobsUnknownBoardRsp),
	}
	for _, board := range []string{"pythian", MockNonRosterBoard} {
		routes["/board/"+board+"/jobs"] = mockhttp.JSON(mockJobsRsp)
		routes["/board/"+board+"/jobs/144f31c4-38a4-4666-97b4-2c88a3f123da"] = mockhttp.JSON(mockJobDetailRsp)
		routes["/board/"+board+"/jobs/1b2c3d4e-5f60-4789-8abc-def012345678"] = mockhttp.JSONStatus(http.StatusNotFound, mockJobNotFoundRsp)
	}
	return mockhttp.Server(routes)
}
