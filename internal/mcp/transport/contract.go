package transport

import (
	"context"
	"encoding/json"
)

type Tool struct {
	Name, Description string
	InputSchema       json.RawMessage
}

// ToolResult 只承载本次调用的成功内容。工具错误由 CallTool 返回。
type ToolResult struct {
	Content           []json.RawMessage
	StructuredContent json.RawMessage
}

// Session 绑定一次协商后的连接。调用方在 Open 成功后负责 Close。
type Session interface {
	ListTools(context.Context) ([]Tool, error)
	CallTool(context.Context, string, json.RawMessage) (ToolResult, error)
	Close() error
}
