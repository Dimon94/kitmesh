package panel

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type editorInput struct {
	read    func() definition.DraftInput
	warning *ui.Signal[*mcp.Failure]
	fields  map[string]ui.Element
	raw     *ui.TextAreaElement
}

func (e *editorInput) target(f *mcp.Failure) string {
	if e.raw != nil {
		return "json"
	}
	field, _, _ := strings.Cut(f.Field, ".")
	if field == "args" {
		return "command"
	}
	return field
}

func (e *editorInput) report(f *mcp.Failure) {
	e.warning.Set(f)
	if e.raw != nil {
		if f.Line > 0 {
			text := string(e.read().(definition.JSONInput))
			offset := 0
			for range f.Line - 1 {
				offset += strings.IndexByte(text[offset:], '\n') + 1
			}
			at := utf8.RuneCountInString(text[:min(len(text), offset+f.Column-1)])
			e.raw.SetTextSelection(at, at)
		}
	}
	if target, ok := e.fields[e.target(f)]; ok {
		target.Focus()
		target.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
}

func (e *editorInput) bind(key, label string, el ui.Element) {
	e.fields[key] = el
	el.Label(label).Key("mcp-" + key).Invalid(func() bool {
		issue := e.warning.Get()
		return issue != nil && e.target(issue) == key
	})
}

func (e *editorInput) draw(input definition.DraftInput) {
	e.fields = map[string]ui.Element{}
	e.raw = nil
	if raw, ok := input.(definition.JSONInput); ok {
		text := ui.NewSignal(string(raw))
		e.read = func() definition.DraftInput { return definition.JSONInput(text.Peek()) }
		ui.Text("单台服务器配置")
		e.raw = ui.TextArea(text)
		e.raw.Style(s.Height(312), s.NoShrink(true)).AutoFocus()
		e.bind("json", "单台服务器配置", e.raw.Element)
		ui.Text("名称写在 name 中。分配、开关和身份由资源库保留。").Style(muted)
		return
	}
	f := input.(definition.FormInput)
	name, timeout, notes := ui.NewSignal(f.Name), ui.NewSignal(f.Timeout), ui.NewSignal(f.Notes)
	command, env := ui.NewSignal(f.CommandLine), ui.NewSignal(f.Environment)
	url, headers := ui.NewSignal(f.URL), ui.NewSignal(f.Headers)
	kinds := []string{"stdio", "http", "sse"}
	kind := ui.NewSignal(slices.Index(kinds, f.Type))
	e.read = func() definition.DraftInput {
		return definition.FormInput{Name: name.Peek(), Timeout: timeout.Peek(), Notes: notes.Peek(), Type: kinds[kind.Peek()],
			CommandLine: command.Peek(), Environment: env.Peek(), URL: url.Peek(), Headers: headers.Peek(), Extra: f.Extra}
	}
	short := func(key, label, hint string, value *ui.Signal[string]) {
		ui.Text(label)
		e.bind(key, label, ui.TextInput(value).Placeholder(hint).Style(s.Height(34), s.NoShrink(true)))
	}
	area := func(key, label, hint string, value *ui.Signal[string]) {
		ui.Text(label)
		e.bind(key, label, ui.TextArea(value).Placeholder(hint).Style(s.Height(56), s.NoShrink(true)))
	}
	ui.Row().Style(s.Gap(12), s.NoShrink(true), s.Wrap(true)).Children(func() {
		ui.Column().Style(s.Gap(4), s.Width(150), s.Grow(1)).Children(func() {
			short("name", "名称", "如 docs", name)
			e.fields["name"].AutoFocus()
		})
		ui.Column().Style(s.Gap(4), s.Width(150), s.Grow(1)).Children(func() { short("timeout", "调用超时（毫秒）", "使用默认值", timeout) })
	})
	ui.Text("传输方式")
	choices := ui.Segmented(kind, "本地命令", "HTTP", "SSE（旧版）").FillEqually()
	choices.Label("传输方式").Invalid(func() bool { f := e.warning.Get(); return f != nil && f.Field == "type" })
	for i, key := range kinds {
		choices.Choice(i).Key("mcp-" + key)
	}
	ui.DynamicOn(kind.Get, func(i int) {
		e.fields["type"] = choices.Choice(i)
		if i == 2 {
			ui.Text("仅在服务要求旧版 SSE 时使用。").Style(muted)
		}
		if i == 0 {
			if url.Peek() != "" || headers.Peek() != "" {
				ui.Text("保存时不保留地址和请求头。").Style(muted)
			}
			short("command", "命令", `demo-mcp "blue sky" ""`, command)
			ui.Text(`用引号保留含空格的参数，用 "" 表示空参数。`).Style(muted)
			area("env", "环境变量引用", "MODE=${TEST_MODE}", env)
			ui.Text("每行填写 NAME=值。敏感值请引用环境变量。").Style(muted)
		} else {
			if command.Peek() != "" || env.Peek() != "" {
				ui.Text("保存时不保留命令和环境变量。").Style(muted)
			}
			short("url", "服务器地址", "https://example.invalid/mcp", url)
			area("headers", "请求头", "Authorization: Bearer ${DOCS_KEY}", headers)
			ui.Text("每行一个请求头，用冒号分隔。认证头请引用环境变量。").Style(muted)
		}
	})
	ui.Watch(kind.Get, func(int, int) { e.warning.Set(nil) })
	area("notes", "备注 · 只保存在资源库", "如用途、负责人", notes)
	if len(f.Extra) > 0 {
		ui.Text(fmt.Sprintf("另有 %d 个扩展字段，仅保存在库中。可在 JSON 中修改。", len(f.Extra))).Style(muted)
	}
}

// 选择器先响应键盘或点击。转换成功后才换掉原控件和输入。
func (e *editorInput) switchMode(mode *ui.Signal[int], input *ui.Signal[definition.DraftInput], editing bool) {
	ui.Watch(mode.Get, func(next, prev int) {
		_, isJSON := input.Peek().(definition.JSONInput)
		if (next == 1) == isJSON {
			return
		}
		current := e.read()
		to := definition.Form
		if next == 1 {
			to = definition.JSON
		}
		var converted definition.DraftInput
		var err error
		if f, ok := current.(definition.FormInput); ok && !editing && f.Name == "" && f.CommandLine == "" &&
			f.Environment == "" && f.URL == "" && f.Headers == "" && f.Timeout == "" && f.Notes == "" && len(f.Extra) == 0 {
			field := "url"
			if f.Type == "stdio" {
				field = "command"
			}
			converted = definition.JSONInput(fmt.Sprintf("{\n  \"name\": \"\",\n  \"type\": %q,\n  %q: \"\"\n}", f.Type, field))
		} else {
			converted, err = definition.Convert(current, to)
		}
		if err != nil {
			mode.Set(prev)
			if issue, ok := err.(*definition.InputError); ok {
				e.report(&mcp.Failure{Field: issue.Field, Reason: issue.Reason, Remedy: issue.Remedy, Line: issue.Line, Column: issue.Column})
			} else {
				e.report(&mcp.Failure{Reason: "无法转换当前输入。请核对扩展字段。"})
			}
			return
		}
		e.warning.Set(nil)
		input.Set(converted)
	})
}
