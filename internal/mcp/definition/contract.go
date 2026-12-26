package definition

import (
	"encoding/json"
	"errors"
)

var ErrUnimplemented = errors.New("配置转换尚未实现，由 #281 接入")

type DraftInput interface{ draftInput() }

type FormInput struct {
	Name, Type, CommandLine, Environment, URL, Headers, Notes, Timeout string
	Extra                                                              map[string]json.RawMessage
}

type JSONInput string

func (FormInput) draftInput() {}
func (JSONInput) draftInput() {}

type Format string

const (
	Form Format = "form"
	JSON Format = "json"
)

type Connection interface{ connection() }

type Stdio struct {
	Command string
	Args    []string
	Env     map[string]string
}

type HTTP struct {
	URL     string
	Headers map[string]string
}

type SSE struct {
	URL     string
	Headers map[string]string
}

func (Stdio) connection() {}
func (HTTP) connection()  {}
func (SSE) connection()   {}

// Definition 保留未展开的变量引用和原始扩展值。省略超时用 nil 表示。
type Definition struct {
	Name, Notes string
	TimeoutMS   *int64
	Link        Connection
	Extra       map[string]json.RawMessage
}

// Parse 是转换与保存共用的校验边界。它只解释单台服务器的输入。
func Parse(DraftInput) (Definition, error) {
	return Definition{}, ErrUnimplemented
}

// Convert 只转换草稿，不查变量、写入配置或执行连接。
func Convert(DraftInput, Format) (DraftInput, error) {
	return nil, ErrUnimplemented
}
