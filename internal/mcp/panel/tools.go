package panel

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func showTool(key string, t transport.Tool) {
	ui.Column().Style(s.Gap(4), s.Padding(8)).Children(func() {
		ui.Text(t.Name).Key(key).Style(s.FontWeight(s.Semibold), s.BreakAll(true))
		description := t.Description
		if strings.TrimSpace(description) == "" {
			description = "未提供描述"
		}
		ui.Text(description).Key(key + "-description").Style(s.BreakAll(true))
		ui.Text(parameters(t.InputSchema)).Key(key+"-parameters").Style(muted, s.BreakAll(true))
	})
}

type schema struct {
	Type                     string
	Properties               map[string]schema
	Required                 []string
	AdditionalProperties     json.RawMessage
	Ref                      json.RawMessage `json:"$ref"`
	AllOf, AnyOf, OneOf, Not json.RawMessage
}

func (p schema) complex() bool {
	return p.Ref != nil || p.AllOf != nil || p.AnyOf != nil || p.OneOf != nil || p.Not != nil
}

func parameters(raw json.RawMessage) string {
	const missing = "未提供参数摘要"
	var input schema
	if json.Unmarshal(raw, &input) != nil {
		return missing
	}
	if input.complex() {
		return "复杂结构"
	}
	if input.Type != "object" && !(input.Type == "" && input.Properties != nil) {
		return missing
	}
	if len(input.Properties) == 0 {
		if string(input.AdditionalProperties) == "false" {
			if input.Properties != nil {
				return "无参数"
			}
			return missing
		}
		return "未限定字段"
	}
	var lines []string
	for _, name := range slices.Sorted(maps.Keys(input.Properties)) {
		p := input.Properties[name]
		kind := p.Type
		if p.complex() {
			kind = "复杂结构"
		} else {
			switch kind {
			case "object", "array", "string", "number", "integer", "boolean", "null":
			default:
				return missing
			}
		}
		usage := "可选"
		if slices.Contains(input.Required, name) {
			usage = "必填"
		}
		lines = append(lines, name+" · "+kind+" · "+usage)
	}
	return strings.Join(lines, "\n")
}
