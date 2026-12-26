package transport_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

var (
	_ func(context.Context, definition.Definition, func(string) (string, bool)) (transport.Session, error) = transport.Open
	_ func(transport.Session, context.Context) ([]transport.Tool, error)                                   = transport.Session.ListTools
	_ func(transport.Session, context.Context, string, json.RawMessage) (transport.ToolResult, error)      = transport.Session.CallTool
	_ func(transport.Session) error                                                                        = transport.Session.Close
)

func TestOpenContract(t *testing.T) {
	headers := map[string]string{"Authorization": "Bearer ${TEST_KEY}"}
	for _, sample := range []struct {
		name string
		link definition.Connection
	}{
		{"stdio", definition.Stdio{Command: "./synthetic-echo", Args: []string{"blue sky", ""}, Env: map[string]string{"MODE": "${TEST_MODE}"}}},
		{"http", definition.HTTP{URL: "http://127.0.0.1:0/mcp", Headers: headers}},
		{"sse", definition.SSE{URL: "http://127.0.0.1:0/events", Headers: headers}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			lookup := func(string) (string, bool) {
				t.Error("Open 桩不得查询变量")
				return "", false
			}
			session, err := transport.Open(t.Context(), definition.Definition{Name: "echo", Link: sample.link}, lookup)
			if session != nil || !errors.Is(err, transport.ErrUnimplemented) {
				t.Fatal("Open 桩应返回明确错误且不建立会话")
			}
		})
	}
}
