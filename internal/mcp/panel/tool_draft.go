package panel

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/library/policy"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type toolDraft struct {
	loaded  bool
	client  *ui.Signal[string]
	choices []string
	rows    []*toolRow
	page    *ui.Signal[int]
}
type toolRow struct {
	name              string
	raw               json.RawMessage
	schema            policy.Schema
	enabled, expanded *ui.Signal[bool]
	client            *ui.Signal[string]
	choices           []string
	fields            map[string]*defaultField
}
type defaultField struct {
	kind        string
	text        *ui.Signal[string]
	present, on *ui.Signal[bool]
}

func newField(raw, value json.RawMessage) *defaultField {
	var spec struct{ Type string }
	json.Unmarshal(raw, &spec)
	text := string(value)
	if spec.Type == "string" && value != nil && (len(value) == 0 || value[0] != '"' || json.Unmarshal(value, &text) != nil) {
		spec.Type = ""
	}
	if spec.Type == "boolean" && value != nil && text != "true" && text != "false" {
		spec.Type = ""
	}
	return &defaultField{spec.Type, ui.NewSignal(text), ui.NewSignal(value != nil), ui.NewSignal(text == "true")}
}

func (f *defaultField) value() json.RawMessage {
	if !f.present.Get() {
		return nil
	}
	switch f.kind {
	case "boolean":
		return json.RawMessage(strconv.FormatBool(f.on.Get()))
	case "string":
		raw, _ := json.Marshal(f.text.Get())
		return raw
	default:
		return json.RawMessage(f.text.Get())
	}
}

func clientField(schema policy.Schema, key string) bool {
	for _, host := range hosts {
		raw, _ := json.Marshal(host.id)
		if !schema.Accepts(key, raw) {
			return false
		}
	}
	return true
}

// 刷新只替换清单和约束。按原工具名、参数名保留未提交的输入，已移除的字段仍可清除。
func newToolDraft(p mcp.ToolPolicy, tools []transport.Tool, previous *toolDraft) *toolDraft {
	d := &toolDraft{loaded: tools != nil, client: ui.NewSignal(p.ClientNameParam), page: ui.NewSignal(0)}
	old := map[string]*toolRow{}
	if previous != nil {
		d.client = previous.client
		for _, row := range previous.rows {
			old[row.name] = row
		}
	}
	if !d.loaded {
		return d
	}
	names := map[string]bool{}
	choices := map[string]bool{}
	add := func(tool transport.Tool) {
		name := tool.Name
		names[name] = true
		rule := p.Tools[name]
		schema := policy.Parse(tool.InputSchema)
		r := old[name]
		if r == nil {
			r = &toolRow{name: name, enabled: ui.NewSignal(!rule.Disabled), expanded: ui.NewSignal(false), client: ui.NewSignal(rule.ClientNameParam), fields: map[string]*defaultField{}}
			for key, value := range rule.Defaults {
				r.fields[key] = newField(schema.Properties[key], value)
			}
		}
		r.raw = tool.InputSchema
		r.schema = schema
		r.choices = nil
		for _, key := range slices.Sorted(maps.Keys(r.schema.Properties)) {
			if f := r.fields[key]; f == nil {
				r.fields[key] = newField(schema.Properties[key], nil)
			} else if old[name] != nil {
				r.fields[key] = newField(schema.Properties[key], f.value())
			}
			if clientField(r.schema, key) {
				r.choices = append(r.choices, key)
				choices[key] = true
			}
		}
		d.rows = append(d.rows, r)
	}
	for _, tool := range tools {
		add(tool)
	}
	for name := range p.Tools {
		if !names[name] {
			add(transport.Tool{Name: name})
		}
	}
	for name, row := range old {
		if !names[name] && (!row.enabled.Peek() || row.client.Peek() != "" || slices.ContainsFunc(slices.Collect(maps.Values(row.fields)), func(f *defaultField) bool { return f.present.Peek() })) {
			add(transport.Tool{Name: name})
		}
	}
	d.choices = slices.Sorted(maps.Keys(choices))
	return d
}

func (d *toolDraft) count() string {
	if !d.loaded {
		return "工具策略"
	}
	total, enabled := 0, 0
	for _, r := range d.rows {
		if r.raw != nil {
			total++
			if r.enabled.Get() {
				enabled++
			}
		}
	}
	return fmt.Sprintf("工具策略 (%d/%d)", enabled, total)
}

func (d *toolDraft) change(id string) mcp.Change {
	p := mcp.ToolPolicy{ClientNameParam: d.client.Peek()}
	schemas := map[string]json.RawMessage{}
	for _, r := range d.rows {
		schemas[r.name] = r.raw
		rule := mcp.ToolRule{Disabled: !r.enabled.Peek(), ClientNameParam: r.client.Peek()}
		for _, key := range slices.Sorted(maps.Keys(r.fields)) {
			f := r.fields[key]
			if !f.present.Peek() {
				continue
			}
			if rule.Defaults == nil {
				rule.Defaults = map[string]json.RawMessage{}
			}
			// 连接测试按原始字节核对登记。合法 JSON 与落盘编码一致，非法输入交给资源库拒绝。
			value := f.value()
			if encoded, err := json.Marshal(value); err == nil {
				value = encoded
			}
			rule.Defaults[key] = value
		}
		if rule.Disabled || rule.ClientNameParam != "" || len(rule.Defaults) > 0 {
			if p.Tools == nil {
				p.Tools = map[string]mcp.ToolRule{}
			}
			p.Tools[r.name] = rule
		}
	}
	return mcp.Change{Kind: mcp.SetToolPolicy, ServerID: id, ToolPolicy: p, InputSchemas: schemas}
}

// 资源库拒绝整笔写入后定位参数。错误只带字段名，不回显输入。
func policyProblem(change mcp.Change, failure mcp.Failure) string {
	if failure.Field == "defaults" {
		for name, rule := range change.ToolPolicy.Tools {
			schema := policy.Parse(change.InputSchemas[name])
			for key, value := range rule.Defaults {
				if policy.Credential(key, value) {
					return "默认值不能保存密钥或凭据。请移除后重新保存。"
				}
				if !schema.Accepts(key, value) {
					return name + " 的 " + key + " 与工具参数类型或范围不符。请核对或清除后重新保存。"
				}
			}
		}
	}
	return failure.Reason + failure.Remedy
}

func clientSelect(value *ui.Signal[string], choices []string, label, empty string) {
	if len(choices) == 0 && value.Peek() == "" {
		ui.Text("不可注入（工具未声明兼容字段）").Style(muted)
		return
	}
	ui.SelectNamed(value, append([]string{""}, choices...), func(k string) string {
		if k == "" {
			return empty
		}
		if !slices.Contains(choices, k) {
			return "字段已变化，请重新选择"
		}
		return k
	}).Label(label).Style(s.Width(178), s.Height(28))
}

func (d *toolDraft) draw() {
	if !d.loaded {
		ui.Text("点击「刷新工具」读取已保存配置的工具清单，不会调用工具。").Style(muted)
		return
	}
	ui.Row().Style(card, line, s.Padding(8, 10)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(3)).Children(func() {
			ui.Text("客户端名参数（服务器级）").Style(s.FontSize(12), s.FontWeight(s.Semibold))
			ui.Text("本地路由按宿主身份自动填入（claude / codex / pi / antigravity）。显式参数优先，客户端名优先于默认值。").Style(muted, s.BreakAll(true))
		})
		clientSelect(d.client, d.choices, "服务器客户端名参数", "不注入")
	})
	if len(d.rows) == 0 {
		ui.Text("未返回工具。").Style(muted)
		return
	}
	const size = 8
	last := (len(d.rows) - 1) / size
	if last > 0 {
		ui.Row().Style(line, s.NoShrink(true)).Children(func() {
			ui.Button("上一页").Disabled(func() bool { return d.page.Get() == 0 }).OnClick(func() { d.page.Set(d.page.Peek() - 1) })
			ui.Text(func() string { return fmt.Sprintf("%d / %d", d.page.Get()+1, last+1) }).Style(muted)
			ui.Button("下一页").Disabled(func() bool { return d.page.Get() == last }).OnClick(func() { d.page.Set(d.page.Peek() + 1) })
		})
	}
	ui.DynamicOn(d.page.Get, func(page int) {
		for _, r := range d.rows[page*size : min((page+1)*size, len(d.rows))] {
			r.draw()
		}
	})
}

func (r *toolRow) draw() {
	ui.Column().Style(card, transition(uimotion.Row)).Children(func() {
		ui.Row().Style(line, s.Padding(4, 9)).Children(func() {
			ui.Button("").Label("配置 "+r.name).Style(s.Grow(1), s.Basis(0), s.Height(28), s.Background(s.Transparent), s.Justify(s.Start)).OnClick(func() { r.expanded.Set(!r.expanded.Peek()) }).Children(func() {
				ui.Text(func() string {
					if r.expanded.Get() {
						return "⌄"
					}
					return "›"
				})
				ui.Text(r.name).Style(s.FontWeight(s.Semibold), s.MaxLines(1))
			})
			ui.Text(func() string {
				if r.raw == nil {
					return "清单中已找不到此工具"
				}
				if !r.enabled.Get() {
					return "已禁用 · 不向宿主暴露"
				}
				n := 0
				for _, f := range r.fields {
					if f.present.Get() {
						n++
					}
				}
				if n == 0 {
					return ""
				}
				return fmt.Sprintf("%d 项默认值", n)
			}).Style(muted)
			ui.Show(func() bool {
				for key, f := range r.fields {
					if f.present.Get() && !r.schema.Accepts(key, f.value()) {
						return true
					}
				}
				return false
			}, func() { ui.Text("工具参数有变化").Style(routePill(amber(), warningBG())) })
			ui.Switch(r.enabled, "").Label("启用工具 " + r.name)
		})
		ui.Show(r.expanded.Get, func() {
			ui.Column().Style(transition(uimotion.Expand), s.Padding(4, 10, 10), s.Gap(6)).Children(func() {
				ui.Text("默认值保存在本地配置中，不得存放密钥或凭据。模型显式传入的值（含空串、0、false）不会被覆盖。").Style(muted, s.Background(insetColor()), s.Padding(6), s.Radius(6), s.BreakAll(true))
				for _, key := range slices.Sorted(maps.Keys(r.fields)) {
					r.field(key)
				}
				ui.Row().Style(line).Children(func() {
					ui.Text("客户端名参数（此工具）").Style(muted, s.Grow(1))
					clientSelect(r.client, r.choices, r.name+" 客户端名参数", "继承服务器设置")
				})
			})
		})
	})
}

func (r *toolRow) field(key string) {
	f := r.fields[key]
	label := r.name + " 的 " + key + " 默认值"
	required := slices.Contains(r.schema.Required, key)
	var bounds struct{ Minimum, Maximum json.Number }
	json.Unmarshal(r.schema.Properties[key], &bounds)
	valid := func() bool { return f.present.Get() && r.schema.Accepts(key, f.value()) }
	ui.Row().Style(line, s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Width(160)).Children(func() {
			ui.Text(key).Style(s.FontSize(12), s.BreakAll(true))
			ui.Text(func() string {
				if required && valid() {
					return "模型无需重复填写"
				}
				typ := map[string]string{"integer": "整数", "number": "数字", "string": "文本", "boolean": "开关", "object": "对象（JSON）", "array": "数组（JSON）"}[f.kind]
				if typ == "" {
					typ = "JSON"
				}
				if bounds.Minimum != "" {
					typ += " ≥ " + bounds.Minimum.String()
				}
				if bounds.Maximum != "" {
					typ += " ≤ " + bounds.Maximum.String()
				}
				if required {
					typ += " · 必填"
				}
				return typ
			}).Style(muted)
		})
		if f.kind == "boolean" {
			ui.Switch(f.on, "").Label(label).OnChange(func() { f.present.Set(true) })
			ui.Text(func() string {
				if !f.present.Get() {
					return "未设置"
				}
				return strconv.FormatBool(f.on.Get())
			}).Style(muted, s.Grow(1))
		} else {
			ui.TextInput(f.text).Label(label).Placeholder("未设置").OnChange(func() { f.present.Set(true) }).Style(s.Grow(1), s.Basis(0), s.Height(28))
		}
		ui.Button("×").Label("清除 " + label).Disabled(func() bool { return !f.present.Get() }).OnClick(func() { f.text.Set(""); f.on.Set(false); f.present.Set(false) })
	})
	ui.Show(func() bool { return f.present.Get() && !valid() }, func() {
		msg := "工具参数有变化或输入不符。路由会跳过不兼容的默认值。"
		if required {
			msg += "缺少必填参数时会拦截调用。"
		}
		ui.Text(msg).Style(muted, s.TextColor(amber()), s.BreakAll(true))
	})
}
