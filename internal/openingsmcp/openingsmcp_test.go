package openingsmcp

import (
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ptr[T any](v T) *T { return &v }

func findTool(tools []*mcp.Tool, name string) *mcp.Tool {
	for _, tool := range tools {
		if tool.Name == name {
			return tool
		}
	}
	return nil
}

func assertRegisteredTools(t *testing.T, register func(*mcp.Server), names ...string) {
	t.Helper()
	res, err := newTestMCPClient(t, register).ListTools(t.Context(), nil)
	require.NoError(t, err)
	got := make(map[string]bool, len(res.Tools))
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	for _, name := range names {
		assert.Contains(t, got, name)
	}
}

func newTestMCPClient(t *testing.T, register func(*mcp.Server)) *mcp.ClientSession {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "v0"}, nil)
	register(server)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = serverSession.Close() })
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "v0"}, nil).Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = clientSession.Close() })
	return clientSession
}

func callToolResult(t *testing.T, s *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	return res
}

func callTool[T any](t *testing.T, s *mcp.ClientSession, name string, args any) T {
	t.Helper()
	res := callToolResult(t, s, name, args)
	require.False(t, res.IsError, "%s returned an error result", name)
	data, err := json.Marshal(res.StructuredContent)
	require.NoError(t, err)
	var out T
	require.NoError(t, json.Unmarshal(data, &out))
	return out
}

func callToolErr(t *testing.T, s *mcp.ClientSession, name string, args any) string {
	t.Helper()
	res := callToolResult(t, s, name, args)
	require.True(t, res.IsError, "%s was expected to fail", name)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return text.Text
}

func toolSchema(t *testing.T, s *mcp.ClientSession, name string) map[string]any {
	t.Helper()
	list, err := s.ListTools(t.Context(), nil)
	require.NoError(t, err)
	tool := findTool(list.Tools, name)
	require.NotNil(t, tool, "tool %q not found", name)
	schema, ok := tool.InputSchema.(map[string]any)
	require.True(t, ok)
	return schema
}

func assertSchemaJSON(t *testing.T, s *mcp.ClientSession, name, wantJSON string) {
	t.Helper()
	var want map[string]any
	require.NoError(t, json.Unmarshal([]byte(wantJSON), &want))
	assert.Equal(t, want, toolSchema(t, s, name))
}
