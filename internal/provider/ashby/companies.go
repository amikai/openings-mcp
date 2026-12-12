// Package ashby provides an Ashby Job Board API client and curated board roster.
package ashby

import (
	"embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const (
	// MockBoardName is the board slug the mock server serves fixtures for, the
	// real board the testdata was captured from (see testdata/board_req.hurl).
	MockBoardName = "browserbase"
	// MockNullsBoardName serves a fixture whose jobs carry null isRemote and
	// workplaceType, fields the official docs claim are always present but many
	// real boards null out (see testdata/board_req.hurl).
	MockNullsBoardName = "weaviate"
	// MockNonRosterBoard is a board name deliberately absent from
	// companies.yaml, so ats-layer tests can exercise non-roster behavior. It
	// serves the same fixture as MockBoardName.
	MockNonRosterBoard = "somestartup"
)

//go:embed companies.yaml
var companiesYAML []byte

//go:embed testdata/*.json
var mockFS embed.FS

func fixture(name string) []byte {
	b, _ := mockFS.ReadFile("testdata/" + name)
	return b
}

// Company is a confirmed organization hosting a public Ashby job board,
// drawn from a curated list (internal/provider/ashby/companies.yaml). Every
// entry was verified against the live posting API (HTTP 200 with a
// non-empty jobs array) and its board page title checked against the
// expected company name; cmd/verify-companies re-verifies the roster.
// It's keyed by board slug (e.g. "openai"), the same identifier the
// API takes as its jobBoardName path parameter.
type Company struct {
	Name  string `yaml:"company" json:"company"`
	Board string `yaml:"board" json:"board"`
}

// CareersURL returns the company's human-facing job board page, e.g.
// https://jobs.ashbyhq.com/openai. API calls instead pass Board directly as
// the jobBoardName parameter.
func (c Company) CareersURL() string { return "https://jobs.ashbyhq.com/" + c.Board }

var (
	// Companies holds every confirmed Ashby board, sorted by company name.
	Companies = roster.MustLoad("ashby", companiesYAML, func(c Company) string { return c.Name })
	// CompaniesByBoard looks up a confirmed company by board slug. Keys are
	// lowercased, so callers must lowercase their input before indexing.
	CompaniesByBoard = roster.Index(Companies, func(c Company) string { return c.Board })
)

// NewMockServer returns an httptest.Server serving canned Ashby job-board
// fixture responses captured from a real board (see testdata/board_req.hurl),
// so tests never hit the live API. The compensation fixture is served when
// the request sets includeCompensation=true; unknown boards get the same
// plain-text 404 the real API returns. The caller owns the server and must
// Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/posting-api/job-board/" + MockBoardName: mockhttp.QuerySwitch(
			"includeCompensation",
			map[string]http.HandlerFunc{"true": mockhttp.JSON(fixture("board_comp_rsp.json"))},
			mockhttp.JSON(fixture("board_rsp.json")),
		),
		"/posting-api/job-board/" + MockNullsBoardName: mockhttp.JSON(fixture("board_nulls_rsp.json")),
		"/posting-api/job-board/" + MockNonRosterBoard: mockhttp.JSON(fixture("board_rsp.json")),
		"/posting-api/job-board/":                      mockhttp.TextStatus(http.StatusNotFound, []byte("Not Found")),
	})
}
