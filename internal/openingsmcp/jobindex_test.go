package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/jobindex"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testJobindexMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := jobindex.NewMockServer()
	t.Cleanup(srv.Close)
	return newTestMCPClient(t, func(s *mcp.Server) {
		RegisterJobindex(s, jobindex.NewClient(srv.URL, srv.Client()))
	})
}

func TestRegisterJobindex(t *testing.T) {
	assertRegisteredTools(t, func(s *mcp.Server) {
		RegisterJobindex(s, jobindex.NewClient("https://www.jobindex.dk", nil))
	}, "jobindex_search_jobs", "jobindex_get_job_detail")
}

func TestJobindexSearchTool(t *testing.T) {
	out := callTool[jobindexSearchOutput](t, testJobindexMCPClientServer(t), "jobindex_search_jobs", map[string]any{"keyword": "backend", "page": 1})
	require.NotEmpty(t, out.Results)
	assert.Greater(t, out.Hitcount, 0)
	assert.Equal(t, "h1683131", out.Results[0]["tid"])
	assert.Equal(t, "Senior Backend Engineer", out.Results[0]["headline"])
	_, hasHTML := out.Results[0]["html"]
	assert.False(t, hasHTML)
}

func TestJobindexDetailTool(t *testing.T) {
	out := callTool[jobindexDetailOutput](t, testJobindexMCPClientServer(t), "jobindex_get_job_detail", map[string]any{"tid": "h1683131"})
	assert.Equal(t, "h1683131", out.Tid)
	assert.Equal(t, "Senior Backend Engineer", out.Headline)
	assert.Contains(t, out.Description, "Whiteaway")
}

func TestJobindexMCPToHTTPRequest(t *testing.T) {
	req, err := jobindexMCPToHTTPRequest(&jobindexSearchInput{
		Keyword:    "go",
		Area:       "storkoebenhavn",
		JobAgeDays: 14,
		Sort:       "date",
		Page:       2,
	})
	require.NoError(t, err)
	assert.Equal(t, &jobindex.JobsRequest{
		Keyword:    "go",
		Area:       "storkoebenhavn",
		JobAgeDays: 14,
		Sort:       "date",
		Page:       2,
	}, req)
}
