// Package openingsmcp adapts the internal job-board clients into MCP tools.
package openingsmcp

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// errorResult reports a failure to the model without aborting the tool call.
// The IsError flag also marks the result for the server's error-logging middleware.
func errorResult(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
}

func addReadTool[In, Out any](s *mcp.Server, name, title, desc string, schema *jsonschema.Schema, fn func(context.Context, *In) (*Out, error)) {
	tool := &mcp.Tool{
		Name:        name,
		Description: desc,
		Annotations: &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true},
	}
	if schema != nil {
		tool.InputSchema = schema
	}
	mcp.AddTool(s, tool,
		func(ctx context.Context, _ *mcp.CallToolRequest, in *In) (*mcp.CallToolResult, *Out, error) {
			out, err := fn(ctx, in)
			if err != nil {
				return errorResult(err), nil, nil
			}
			return nil, out, nil
		})
}

func addMappedReadTool[In, Req, Res, Out any](s *mcp.Server, name, title, desc string, schema *jsonschema.Schema,
	toReq func(*In) (Req, error), fetch func(context.Context, Req) (Res, error), toOut func(Res) *Out) {
	addReadTool(s, name, title, desc, schema, func(ctx context.Context, in *In) (*Out, error) {
		req, err := toReq(in)
		if err != nil {
			return nil, err
		}
		res, err := fetch(ctx, req)
		if err != nil {
			return nil, err
		}
		return toOut(res), nil
	})
}
