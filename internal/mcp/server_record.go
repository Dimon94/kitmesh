package mcp

import (
	"encoding/json"
	"errors"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

// 登记沿用 stdio 的原字段。每笔只编码当前连接分支，分配与定义字段分开解读。
type serverRecord struct {
	OAuth             OAuthSettings `json:",omitzero"`
	ToolPolicy        ToolPolicy    `json:",omitzero"`
	ID, Name          string
	Enabled           bool
	Direct, KeepAlive bool `json:",omitempty"`
	Assignments       map[AgentHost]struct{}
	Notes             string                     `json:",omitempty"`
	TimeoutMS         *int64                     `json:",omitempty"`
	Extra             map[string]json.RawMessage `json:",omitempty"`
	Type              string                     `json:",omitempty"`
	Command           *string                    `json:",omitempty"`
	Arguments         *[]string                  `json:",omitempty"`
	Environment       *map[string]string         `json:",omitempty"`
	URL               *string                    `json:",omitempty"`
	Headers           *map[string]string         `json:",omitempty"`
}

func (s LocalServer) MarshalJSON() ([]byte, error) {
	wire := serverRecord{
		OAuth: s.OAuth, ToolPolicy: s.ToolPolicy, Direct: s.Direct, KeepAlive: s.KeepAlive, ID: s.ID, Name: s.Name, Enabled: s.Enabled, Assignments: s.Assignments,
		Notes: s.Notes, TimeoutMS: s.TimeoutMS, Extra: s.Extra,
	}
	switch link := s.Link.(type) {
	case definition.Stdio:
		wire.Command, wire.Arguments, wire.Environment = &link.Command, &link.Args, &link.Env
	case definition.HTTP:
		wire.Type, wire.URL, wire.Headers = "http", &link.URL, &link.Headers
	case definition.SSE:
		wire.Type, wire.URL, wire.Headers = "sse", &link.URL, &link.Headers
	default:
		return nil, errors.New("登记缺少可编码的连接")
	}
	return json.Marshal(wire)
}

func (s *LocalServer) UnmarshalJSON(data []byte) error {
	var wire serverRecord
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	d := definition.Definition{Name: wire.Name, Notes: wire.Notes, TimeoutMS: wire.TimeoutMS, Extra: wire.Extra}
	switch wire.Type {
	case "", "stdio":
		if wire.Command == nil || wire.URL != nil || wire.Headers != nil {
			return errors.New("本地连接字段不符")
		}
		link := definition.Stdio{Command: *wire.Command}
		if wire.Arguments != nil {
			link.Args = *wire.Arguments
		}
		if wire.Environment != nil {
			link.Env = *wire.Environment
		}
		d.Link = link
	case "http", "sse":
		if wire.URL == nil || wire.Command != nil || wire.Arguments != nil || wire.Environment != nil {
			return errors.New("远程连接字段不符")
		}
		var headers map[string]string
		if wire.Headers != nil {
			headers = *wire.Headers
		}
		if wire.Type == "http" {
			d.Link = definition.HTTP{URL: *wire.URL, Headers: headers}
		} else {
			d.Link = definition.SSE{URL: *wire.URL, Headers: headers}
		}
	default:
		return errors.New("登记的连接类型无效")
	}
	input, err := definition.Render(d, definition.JSON)
	if err != nil {
		return err
	}
	parsed, err := definition.Parse(input)
	if err != nil {
		return err
	}
	if len(parsed.Extra) != len(wire.Extra) {
		return errors.New("登记扩展与定义字段冲突")
	}
	parsed.Extra = wire.Extra
	*s = LocalServer{OAuth: wire.OAuth, ToolPolicy: wire.ToolPolicy, Direct: wire.Direct, KeepAlive: wire.KeepAlive, ID: wire.ID, Definition: parsed, Enabled: wire.Enabled, Assignments: wire.Assignments}
	return nil
}
