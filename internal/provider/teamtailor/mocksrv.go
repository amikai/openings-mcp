package teamtailor

import (
	_ "embed"
	"net/http"
	"net/http/httptest"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

const (
	// MockHost is the live career-site host whose response is captured in
	// testdata/jobs_rsp.json.
	MockHost = "knaufsemea.teamtailor.com"
	// MockNonRosterHost is deliberately absent from companies.yaml so ATS tests
	// can exercise a URL-resolved Teamtailor tenant outside the curated roster.
	MockNonRosterHost = "somestartup.teamtailor.com"
	feedJSON          = "application/feed+json; charset=utf-8"
)

//go:embed testdata/jobs_rsp.json
var mockJobsRsp []byte

//go:embed testdata/jobs_nulls_rsp.json
var mockJobsNullsRsp []byte

//go:embed testdata/jobs_missing_location_rsp.json
var mockJobsMissingLocationRsp []byte

// NewMockServer returns a fixture-replaying Teamtailor career site. The
// caller owns the server and must close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs.json": mockhttp.Static(feedJSON, mockJobsRsp),
		"/":          mockhttp.Status(http.StatusNotFound),
	})
}

// NewNullMockServer returns a fixture-replaying career site whose address
// contains an explicit null region.
func NewNullMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs.json": mockhttp.Static(feedJSON, mockJobsNullsRsp),
	})
}

// NewMissingLocationMockServer returns a fixture-replaying career site whose
// first posting omits the jobLocation field entirely.
func NewMissingLocationMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/jobs.json": mockhttp.Static(feedJSON, mockJobsMissingLocationRsp),
	})
}
