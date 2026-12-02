package openingsmcp

import (
	"encoding/json"
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/cerulean"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCeruleanTools(t *testing.T) {
	ctx := t.Context()
	upstream := cerulean.NewMockServer()
	t.Cleanup(upstream.Close)
	api, err := cerulean.NewClient(upstream.URL, cerulean.WithClient(upstream.Client()))
	require.NoError(t, err)
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	RegisterCerulean(server, api)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(ctx, st, nil)
	require.NoError(t, err)
	t.Cleanup(func() { ss.Close() })
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { cs.Close() })
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		require.NoError(t, err)
		return res
	}
	decode := func(res *mcp.CallToolResult, out any) {
		t.Helper()
		require.False(t, res.IsError, "%v", res.Content)
		raw, err := json.Marshal(res.StructuredContent)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, out))
	}
	const search = "cerulean_search_jobs"
	const detail = "cerulean_get_job_detail"
	var page ceruleanSearchOutput
	decode(call(search, map[string]any{"brand": "audemars-piguet", "country": "USA", "limit": 1}), &page)
	assert.Equal(t, "Cerulean", page.Source)
	assert.EqualValues(t, 9, page.Total)
	assert.True(t, page.HasMore)
	require.Len(t, page.Results, 1)
	job := page.Results[0]
	assert.Equal(t, "Audemars Piguet", job.Brand.Name)
	assert.Equal(t, "https://ceruleanjobs.com/jobs/"+job.Slug+"/", job.URL)
	var opened ceruleanDetailOutput
	decode(call(detail, map[string]any{"slug": job.Slug}), &opened)
	assert.Equal(t, job.URL, opened.Job.URL)
	assert.Equal(t, "Cerulean", opened.Source)
	assert.Equal(t, "open", opened.Status)
	assert.True(t, opened.CanApply)
	assert.NotEmpty(t, opened.Description)
	require.NotNil(t, opened.Compensation)
	assert.NotEmpty(t, opened.Qualifications)
	assert.NotEmpty(t, opened.Job.Brand.LogoURL)
	var closed ceruleanDetailOutput
	decode(call(detail, map[string]any{"slug": "puig-global-head-of-media-data-barcelona-2026-09-17"}), &closed)
	assert.Equal(t, "closed", closed.Status)
	assert.False(t, closed.CanApply)
	assert.NotEmpty(t, closed.ClosedAt)
	var empty ceruleanSearchOutput
	decode(call(search, map[string]any{"brand": "unknown-openings-mcp-brand"}), &empty)
	require.NotNil(t, empty.Results)
	assert.Empty(t, empty.Results)
	require.Len(t, empty.Warnings, 1)
	assert.Equal(t, "unknown_value", empty.Warnings[0].Code)
	for _, tc := range []struct {
		name    string
		args    map[string]any
		message string
	}{
		{detail, map[string]any{"slug": "unknown-openings-mcp-job"}, "not_found"},
		{detail, map[string]any{"slug": " "}, "slug is required"},
		{search, map[string]any{"limit": 0}, "limit"},
		{search, map[string]any{"offset": 10001}, "offset"},
	} {
		result := call(tc.name, tc.args)
		require.True(t, result.IsError)
		require.NotEmpty(t, result.Content)
		assert.Contains(t, result.Content[0].(*mcp.TextContent).Text, tc.message)
	}
}
