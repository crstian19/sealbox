package mcp

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client"
)

// addTool registers one typed tool whose failures are the JSON error object of
// the contract.
func addTool[In, Out any](srv *sdkmcp.Server, tool *sdkmcp.Tool, h func(context.Context, In) (Out, error)) {
	sdkmcp.AddTool(srv, tool, func(ctx context.Context, _ *sdkmcp.CallToolRequest, in In) (*sdkmcp.CallToolResult, Out, error) {
		out, err := h(ctx, in)
		if err != nil {
			err = fail(err)
		}
		return nil, out, err
	})
}

// lenientCalls sits in front of the SDK, which checks the arguments of a call
// against the schema before the tool runs. It accepts a quoted view count,
// because some models quote numbers, and turns the plain text of a schema error
// into the error object every other failure has.
func lenientCalls(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
	return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
		call, ok := req.(*sdkmcp.CallToolRequest)
		if !ok {
			return next(ctx, method, req)
		}
		call.Params.Arguments = unquoteViews(call.Params.Arguments)
		res, err := next(ctx, method, req)
		if out, ok := res.(*sdkmcp.CallToolResult); ok && err == nil && out.IsError && len(out.Content) == 1 {
			if text, ok := out.Content[0].(*sdkmcp.TextContent); ok && !json.Valid([]byte(text.Text)) {
				text.Text = fail(schemaError(text.Text)).Error()
			}
		}
		return res, err
	}
}

// unquoteViews turns "views": "3" into "views": 3 and leaves anything else for
// the schema to judge.
func unquoteViews(raw json.RawMessage) json.RawMessage {
	var args map[string]json.RawMessage
	var quoted string
	if json.Unmarshal(raw, &args) != nil || json.Unmarshal(args["views"], &quoted) != nil {
		return raw
	}
	n, err := strconv.Atoi(quoted)
	if err != nil {
		return raw
	}
	args["views"] = json.RawMessage(strconv.Itoa(n))
	out, err := json.Marshal(args)
	if err != nil {
		return raw
	}
	return out
}

// The parts of the SDK's schema errors that name arguments.
var (
	badArgument  = regexp.MustCompile(`/properties/(\w+)`)
	badArguments = regexp.MustCompile(`(unexpected additional|missing) properties.*$`)
)

// schemaError rewrites a schema error of the SDK. The original quotes the value
// it refused, which can be the secret, so only the names are kept.
func schemaError(text string) error {
	if m := badArgument.FindStringSubmatch(text); m != nil {
		return client.Usagef("the argument %q has the wrong type", m[1])
	}
	if m := badArguments.FindString(text); m != "" {
		return client.Usagef("wrong arguments: %s", m)
	}
	return client.Usagef("the arguments do not match the schema of the tool")
}
