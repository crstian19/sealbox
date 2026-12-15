package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crstian19/sealbox/internal/client"
)

// addTool registers one typed tool. The SDK's generic AddTool rejects bad
// input with plain text before the handler runs; this wrapper validates the
// arguments itself and answers with the contract error object (code usage),
// so a model sees the same JSON shape whichever side rejected the call. The
// schemas still come from the input and output structs.
func addTool[In, Out any](srv *sdkmcp.Server, tool *sdkmcp.Tool, h func(context.Context, In) (Out, error)) {
	tool.InputSchema = schemaOf[In]()
	tool.OutputSchema = schemaOf[Out]()
	srv.AddTool(tool, func(ctx context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		in, err := decodeArgs[In](req.Params.Arguments)
		if err != nil {
			return errorResult(client.Usagef("%v", err)), nil
		}
		out, err := h(ctx, in)
		if err != nil {
			return errorResult(err), nil
		}
		return successResult(out), nil
	})
}

// toolField is one JSON property of an input or output struct.
type toolField struct {
	name     string
	desc     string
	required bool
	kind     reflect.Kind
}

// structFields describes the JSON fields of a struct the way the SDK's
// jsonschema tags do, for the simple field types the tools use.
func structFields(t reflect.Type) []toolField {
	if t.Kind() != reflect.Struct {
		panic(fmt.Sprintf("tool type %v is not a struct", t))
	}
	out := make([]toolField, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		ft := f.Type
		for ft.Kind() == reflect.Pointer {
			ft = ft.Elem()
		}
		required := !hasOption(opts, "omitempty") && !hasOption(opts, "omitzero")
		out = append(out, toolField{
			name:     name,
			desc:     f.Tag.Get("jsonschema"),
			required: required,
			kind:     ft.Kind(),
		})
	}
	return out
}

// hasOption reports whether csv contains want as one comma-separated option.
func hasOption(csv, want string) bool {
	for _, opt := range strings.Split(csv, ",") {
		if opt == want {
			return true
		}
	}
	return false
}

// schemaOf builds the JSON schema of a tool struct: an object with the fields
// of T, no unknown properties and only the non-omitempty ones required.
func schemaOf[T any]() map[string]any {
	fields := structFields(reflect.TypeFor[T]())
	props := make(map[string]any, len(fields))
	var required []string
	for _, f := range fields {
		var typ string
		switch f.kind {
		case reflect.String:
			typ = "string"
		case reflect.Int, reflect.Int64:
			typ = "integer"
		case reflect.Bool:
			typ = "boolean"
		default:
			panic(fmt.Sprintf("unsupported tool field type %v", f.kind))
		}
		prop := map[string]any{"type": typ}
		if f.desc != "" {
			prop["description"] = f.desc
		}
		props[f.name] = prop
		if f.required {
			required = append(required, f.name)
		}
	}
	schema := map[string]any{
		"type":                 "object",
		"properties":           props,
		"additionalProperties": false,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// decodeArgs validates the raw tool arguments against the fields of T and
// unmarshals them. An integer field also accepts a whole number written as a
// string, because some clients quote numbers; anything else is a usage error
// that names the argument and never echoes its value.
func decodeArgs[T any](raw json.RawMessage) (T, error) {
	var zero T
	fields := structFields(reflect.TypeFor[T]())
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	var vals map[string]json.RawMessage
	if err := json.Unmarshal(raw, &vals); err != nil {
		return zero, fmt.Errorf("arguments must be a JSON object")
	}
	if vals == nil {
		vals = map[string]json.RawMessage{}
	}
	known := make(map[string]toolField, len(fields))
	for _, f := range fields {
		known[f.name] = f
	}
	for name := range vals {
		if _, ok := known[name]; !ok {
			return zero, fmt.Errorf("unknown argument %q", name)
		}
	}
	normalized := make(map[string]any, len(fields))
	for _, f := range fields {
		v, ok := vals[f.name]
		if !ok {
			if f.required {
				return zero, fmt.Errorf("missing required argument %q", f.name)
			}
			continue
		}
		val, err := decodeField(f, v)
		if err != nil {
			return zero, err
		}
		normalized[f.name] = val
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return zero, fmt.Errorf("the arguments could not be encoded")
	}
	if err := json.Unmarshal(data, &zero); err != nil {
		return zero, fmt.Errorf("the arguments have an invalid shape")
	}
	return zero, nil
}

// decodeField checks one argument against its field type.
func decodeField(f toolField, raw json.RawMessage) (any, error) {
	trimmed := bytes.TrimSpace(raw)
	null := string(trimmed) == "null"
	switch f.kind {
	case reflect.String:
		var s string
		if null || json.Unmarshal(raw, &s) != nil {
			return nil, fmt.Errorf("argument %q must be a string", f.name)
		}
		return s, nil
	case reflect.Int, reflect.Int64:
		if !null {
			var s string
			if err := json.Unmarshal(raw, &s); err == nil {
				n, err := strconv.ParseInt(s, 10, 64)
				if err != nil {
					return nil, fmt.Errorf("argument %q must be a whole number", f.name)
				}
				return n, nil
			}
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			var v any
			if err := dec.Decode(&v); err == nil {
				if num, ok := v.(json.Number); ok {
					if n, ok := wholeNumber(num); ok {
						return n, nil
					}
				}
			}
		}
		return nil, fmt.Errorf("argument %q must be a whole number", f.name)
	case reflect.Bool:
		var b bool
		if null || json.Unmarshal(raw, &b) != nil {
			return nil, fmt.Errorf("argument %q must be a boolean", f.name)
		}
		return b, nil
	default:
		return nil, fmt.Errorf("argument %q has an unsupported type", f.name)
	}
}

// wholeNumber reads a JSON number that is an exact integer in int64 range.
func wholeNumber(num json.Number) (int64, bool) {
	if n, err := strconv.ParseInt(num.String(), 10, 64); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(num.String(), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) {
		return 0, false
	}
	if f < float64(math.MinInt64) || f >= float64(math.MaxInt64) {
		return 0, false
	}
	return int64(f), true
}

// successResult wraps a tool output in the MCP content and structured content
// fields, the same way the SDK's typed AddTool does.
func successResult(out any) *sdkmcp.CallToolResult {
	b, err := json.Marshal(out)
	if err != nil {
		return errorResult(err)
	}
	return &sdkmcp.CallToolResult{
		Content:           []sdkmcp.Content{&sdkmcp.TextContent{Text: string(b)}},
		StructuredContent: json.RawMessage(b),
	}
}

// errorResult puts the contract JSON error object in the tool error content.
func errorResult(err error) *sdkmcp.CallToolResult {
	err = fail(err)
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: err.Error()}},
		IsError: true,
	}
}
