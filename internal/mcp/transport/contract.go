package transport

import (
	"context"
	"encoding/json"
)

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// 路由用 ErrorResult 透传完整的 isError 结果。隔离检查仍返回 ToolError。
type ToolResult struct {
	ErrorResult       json.RawMessage   `json:"-"`
	Content           []json.RawMessage `json:"content"`
	StructuredContent json.RawMessage   `json:"structuredContent,omitempty"`
}

// Session 绑定一次协商后的连接。调用方在 Open 成功后负责 Close。
type Session interface {
	ListTools(context.Context) ([]Tool, error)
	CallTool(context.Context, string, json.RawMessage) (ToolResult, error)
	Close() error
}
