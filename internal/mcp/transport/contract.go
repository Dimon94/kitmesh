package transport

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

var ErrUnimplemented = errors.New("短会话尚未实现，由 #282 接入")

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

// Open 接收已校验定义。变量查询仅用于本次执行，失败信息仅包含阶段、类别和修正方向。
func Open(ctx context.Context, d definition.Definition, lookup func(string) (string, bool)) (Session, error) {
	return nil, ErrUnimplemented
}
