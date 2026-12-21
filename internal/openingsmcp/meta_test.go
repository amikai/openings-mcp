package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/meta"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testMetaMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	mock := meta.NewMockServer()
	t.Cleanup(mock.Close)
	return newTestMCPClient(t, func(s *mcp.Server) {
		RegisterMeta(s, meta.NewClient(mock.URL, mock.Client()))
	})
}

func TestRegisterMeta(t *testing.T) {
	assertRegisteredTools(t, func(s *mcp.Server) {
		RegisterMeta(s, meta.NewClient("https://www.metacareers.com", nil))
	}, metaSearchToolName, metaDetailToolName, metaFiltersToolName)
}

func TestMetaGetSearchFiltersE2E(t *testing.T) {
	out := callTool[metaFiltersOutput](t, testMetaMCPClientServer(t), metaFiltersToolName, map[string]any{})
	assert.Contains(t, out.Teams, "Software Engineering")
	assert.Contains(t, out.Technologies, "Meta Quest")
	assert.Contains(t, out.Roles, "Internship")
	require.NotEmpty(t, out.Offices)
	assert.Equal(t, metaLocation{
		ID:          "aiken-dc",
		DisplayName: "Aiken, SC",
		State:       "South Carolina",
		Country:     "United States",
	}, out.Offices[0])
}

func TestMetaSearchJobsE2E(t *testing.T) {
	cs := testMetaMCPClientServer(t)

	out := callTool[metaSearchOutput](t, cs, metaSearchToolName, map[string]any{})
	assert.Equal(t, 648, out.Total)
	require.Len(t, out.Data, metaDefaultLimit)
	assert.Equal(t, metaJobSummary{
		JobID:     meta.MockJobID,
		URL:       "https://www.metacareers.com/jobs/1063741453022215/",
		Title:     "Instagram Product Designer, Brand-in-Product",
		Locations: []string{"Menlo Park, CA", "New York, NY", "San Francisco, CA"},
		Teams:     []string{"Design & User Experience", "Creative"},
		SubTeams:  []string{"Design"},
	}, out.Data[0])

	// Technologies param forwards as divisions to search_input.
	techOut := callTool[metaSearchOutput](t, cs, metaSearchToolName, map[string]any{"technologies": []string{"Singapore"}})
	require.NotEmpty(t, techOut.Data)

	paged := callTool[metaSearchOutput](t, cs, metaSearchToolName, map[string]any{"limit": 5, "offset": 645})
	assert.Equal(t, 648, paged.Total)
	require.Len(t, paged.Data, 3)

	filtered := callTool[metaSearchOutput](t, cs, metaSearchToolName, map[string]any{"keyword": "engineer", "offices": []string{"Singapore"}})
	require.NotEmpty(t, filtered.Data)
	for _, job := range filtered.Data {
		assert.Contains(t, job.Locations, "Singapore")
	}

	assert.True(t, callToolResult(t, cs, metaSearchToolName, map[string]any{"limit": 10000}).IsError, "limit above schema max should be rejected")
}

func TestMetaGetJobDetailE2E(t *testing.T) {
	cs := testMetaMCPClientServer(t)
	out := callTool[metaDetailOutput](t, cs, metaDetailToolName, map[string]any{"job_id": meta.MockJobID})
	assert.Equal(t, meta.MockJobID, out.JobID)
	assert.Equal(t, "Instagram Product Designer, Brand-in-Product", out.Title)
	assert.Equal(t, []string{"Menlo Park, CA", "New York, NY", "San Francisco, CA"}, out.Locations)
	assert.Contains(t, out.Description, "Product Designer")
	assert.NotContains(t, out.Description, "<span>")
	assert.NotEmpty(t, out.Responsibilities)
	assert.NotEmpty(t, out.MinimumQualifications)
	assert.NotEmpty(t, out.PreferredQualifications)
	require.Len(t, out.Compensation, 1)
	assert.Equal(t, metaCompensation{
		CountryCode: "US",
		Minimum:     "$201,000/year",
		Maximum:     "$278,000/year",
		HasBonus:    true,
		HasEquity:   true,
	}, out.Compensation[0])

	assert.Contains(t, callToolErr(t, cs, metaDetailToolName, map[string]any{"job_id": meta.MockNotFoundJobID}), "job not found")
}
