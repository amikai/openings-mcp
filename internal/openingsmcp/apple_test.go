package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/apple"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testAppleMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	mock := apple.NewMockServer()
	t.Cleanup(mock.Close)
	c, err := apple.NewJobsClient(mock.URL, mock.Client())
	require.NoError(t, err)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterApple(s, c) })
}

func TestRegisterApple(t *testing.T) {
	c, err := apple.NewJobsClient("https://jobs.apple.com", nil)
	require.NoError(t, err)
	assertRegisteredTools(t, func(s *mcp.Server) { RegisterApple(s, c) }, appleSearchToolName, appleDetailToolName, appleFiltersToolName)
}

func TestAppleE2E(t *testing.T) {
	cs := testAppleMCPClientServer(t)

	filters := callTool[appleFiltersOutput](t, cs, appleFiltersToolName, map[string]any{})
	assert.Len(t, filters.Teams, 84)
	assert.Contains(t, filters.Teams, appleFilterOption{Value: "HRDWR/CAM", Name: "Hardware: Camera Technologies"})
	assert.Len(t, filters.Products, 31)
	assert.Contains(t, filters.Products, appleFilterOption{Value: "IPHN", Name: "iPhone"})

	props := toolSchema(t, cs, appleSearchToolName)["properties"].(map[string]any)
	assert.Equal(t, "^[A-Za-z]{3}$", props["country_code"].(map[string]any)["pattern"])

	out := callTool[appleSearchOutput](t, cs, appleSearchToolName, map[string]any{
		"keyword":      "software engineer",
		"country_code": "TWN",
		"sort":         string(apple.SortRelevance),
		"page":         1,
	})
	assert.Equal(t, []int{11, 1, 11}, []int{out.Total, out.Page, len(out.Data)})
	assert.NotEmpty(t, out.Data[0].Summary)
	assert.Equal(t, appleJobSummary{
		JobID:       apple.MockJobID,
		URL:         "https://jobs.apple.com/en-us/details/200624996/soc-packaging-engineer",
		Title:       "SoC Packaging Engineer",
		Team:        "Hardware",
		Locations:   []string{"Taipei, Taiwan"},
		PostedOn:    "Jun 29, 2026",
		WeeklyHours: 40,
		Summary:     out.Data[0].Summary,
	}, out.Data[0])

	filtered := callTool[appleSearchOutput](t, cs, appleSearchToolName, map[string]any{
		"keyword":      "engineer",
		"country_code": "USA",
		"sort":         string(apple.SortNewest),
		"page":         2,
		"keywords":     []string{"camera"},
		"teams":        []string{"HRDWR/CAM"},
		"products":     []string{"IPHN"},
		"languages":    []string{"en_US"},
	})
	assert.Equal(t, []int{63, 2, 20}, []int{filtered.Total, filtered.Page, len(filtered.Data)})

	locOnly := callTool[appleSearchOutput](t, cs, appleSearchToolName, map[string]any{
		"keyword":   "distributed engineer",
		"locations": []string{"TPEI", "NTC9"},
	})
	assert.Equal(t, 11, locOnly.Total)

	detail := callTool[appleDetailOutput](t, cs, appleDetailToolName, map[string]any{"job_id": apple.MockJobID})
	assert.Equal(t, []any{
		apple.MockJobID,
		"SoC Packaging Engineer",
		[]string{"Taipei, Taiwan"},
		"Standard",
	}, []any{
		detail.JobID,
		detail.Title,
		detail.Locations,
		detail.EmploymentType,
	})
	assert.NotEmpty(t, detail.Responsibilities)
	assert.NotEmpty(t, detail.MinimumQualifications)
	assert.Contains(t, callToolErr(t, cs, appleDetailToolName, map[string]any{"job_id": apple.MockNotFoundJobID}), "job not found")

	assert.Equal(t, "Taipei, Taiwan", appleLocationLabel("Taipei", "Taiwan"))
	assert.Equal(t, "Taiwan", appleLocationLabel("Taiwan", "Taiwan"))
	assert.Equal(t, "Taiwan", appleLocationLabel("", "Taiwan"))
}
