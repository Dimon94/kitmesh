package transport

import (
	"context"
	"errors"
)

type Stage string

const (
	StageLookup     Stage = "lookup"
	StageConnect    Stage = "connect"
	StageInitialize Stage = "initialize"
	StageList       Stage = "list"
	StageCall       Stage = "call"
)

type Category string

const (
	MissingVariable Category = "missing_variable"
	// IsolationConflict 表示定义显式设置了本次会话独占的隔离目录键，Variable 为该键。
	IsolationConflict Category = "isolation_conflict"
	ConnectionFailed  Category = "connection"
	LoginRequired     Category = "login_required"
	StoreUnavailable  Category = "store_unavailable"
	Authentication    Category = "authentication"
	Redirect          Category = "redirect"
	MissingEndpoint   Category = "missing_endpoint"
	ProtocolError     Category = "protocol_error"
	ToolError         Category = "tool_error"
	NotListed         Category = "not_listed"
	Timeout           Category = "timeout"
	Canceled          Category = "canceled"
)

func (c Category) Error() string { return string(c) }

// Failure 只含脱敏诊断。缺变量时带变量名。
type Failure struct {
	Stage    Stage
	Category Category
	Variable string
	Remedy   string
}

func (f *Failure) Error() string {
	message := string(f.Stage) + "/" + string(f.Category)
	if f.Variable != "" {
		message += " " + f.Variable
	}
	return message + "。 " + f.Remedy
}

func failure(ctx context.Context, stage Stage, err error) *Failure {
	var category Category
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.Is(err, context.DeadlineExceeded):
		category = Timeout
	case errors.Is(ctx.Err(), context.Canceled), errors.Is(err, context.Canceled):
		category = Canceled
	case errors.As(err, &category):
	default:
		category = ConnectionFailed
	}
	var remedy string
	switch category {
	case LoginRequired:
		remedy = "请在 KitMesh 中重新登录此服务器。"
	case StoreUnavailable:
		remedy = "请检查系统凭据服务并解锁钥匙串。"
	case Authentication:
		remedy = "请核对服务端要求及变量引用，再另开会话。"
	case Redirect:
		remedy = "请直接使用同源的服务端地址。"
	case MissingEndpoint:
		remedy = "请核对旧版 SSE 握手是否提供消息地址。"
	case Timeout:
		remedy = "请核对服务响应与调用超时，再另开会话。"
	case ProtocolError:
		remedy = "请核对服务端协议版本和响应格式。"
	case ToolError:
		remedy = "请核对工具入参和服务端状态，再发起新调用。"
	case NotListed:
		remedy = "请先列举并选择该会话当前提供的工具。"
	case Canceled:
		remedy = "请发起新会话。"
	default:
		remedy = "请核对所选传输、服务地址或本地命令。"
	}
	return &Failure{Stage: stage, Category: category, Remedy: remedy}
}
