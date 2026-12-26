package definition

import "encoding/json"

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
