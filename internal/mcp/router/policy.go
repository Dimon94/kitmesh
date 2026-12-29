package router

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/library/policy"
)

func clonePolicy(p mcp.ToolPolicy) mcp.ToolPolicy {
	p.Tools = maps.Clone(p.Tools)
	for name, rule := range p.Tools {
		rule.Defaults = maps.Clone(rule.Defaults)
		for key, value := range rule.Defaults {
			rule.Defaults[key] = slices.Clone(value)
		}
		p.Tools[name] = rule
	}
	return p
}

type injection struct {
	values   map[string]json.RawMessage
	skipped  []string
	required []string
}

// 入口在初始化时绑定会话。调用方的 clientInfo 不参与参数合成。
func resolve(p mcp.ToolPolicy, name string, host mcp.AgentHost, raw json.RawMessage) injection {
	rule := p.Tools[name]
	client := rule.ClientNameParam
	if client == "" {
		client = p.ClientNameParam
	}
	if client == "" && len(rule.Defaults) == 0 {
		return injection{}
	}
	schema := policy.Parse(raw)
	plan := injection{values: map[string]json.RawMessage{}, required: schema.Required}
	for key, value := range rule.Defaults {
		if schema.Accepts(key, value) {
			plan.values[key] = value
		} else {
			plan.skipped = append(plan.skipped, key)
		}
	}
	slices.Sort(plan.skipped)
	if client != "" {
		value, _ := json.Marshal(host)
		if schema.Accepts(client, value) {
			plan.values[client] = value
		}
	}
	return plan
}

func (p injection) describe(raw json.RawMessage) json.RawMessage {
	if len(p.values) == 0 {
		return raw
	}
	var root map[string]json.RawMessage
	json.Unmarshal(raw, &root)
	schema := policy.Parse(raw)
	for key, value := range p.values {
		var field map[string]json.RawMessage
		json.Unmarshal(schema.Properties[key], &field)
		field["default"] = value
		schema.Properties[key], _ = json.Marshal(field)
	}
	root["properties"], _ = json.Marshal(schema.Properties)
	if len(schema.Required) > 0 {
		required := slices.DeleteFunc(schema.Required, func(k string) bool { return p.values[k] != nil })
		root["required"], _ = json.Marshal(required)
	}
	result, _ := json.Marshal(root)
	return result
}

func (p injection) arguments(raw json.RawMessage) (json.RawMessage, bool, error) {
	if len(p.values) == 0 && len(p.skipped) == 0 {
		return raw, false, nil
	}
	args := map[string]json.RawMessage{}
	if len(raw) > 0 && (json.Unmarshal(raw, &args) != nil || args == nil) {
		return nil, false, errors.New("工具参数必须是对象，请核对后重试。")
	}
	for _, key := range p.skipped {
		if _, present := args[key]; !present && p.values[key] == nil && slices.Contains(p.required, key) {
			return nil, false, errors.New("工具定义已变化，缺省值不兼容。请补齐必填参数或更新策略。")
		}
	}
	injected := false
	for key, value := range p.values {
		if _, present := args[key]; !present {
			args[key] = value
			injected = true
		}
	}
	data, err := json.Marshal(args)
	return data, injected, err
}
