package definition

import (
	"encoding/json"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type InputError struct {
	Field        string
	Line, Column int
	Reason       string
	Remedy       string
}

func (e *InputError) Error() string { return e.Reason + e.Remedy }

func invalid(field, reason, remedy string) *InputError {
	return &InputError{Field: field, Reason: reason, Remedy: remedy}
}

var (
	namePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	identifier  = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
	httpField   = regexp.MustCompile("^[!#$%&'*+.^_\x60|~0-9A-Za-z-]+$")
)

type draftFields struct {
	definition         Definition
	kind, command, url string
	args               []string
	env, headers       map[string]string
}

func Parse(input DraftInput) (Definition, error) {
	var fields draftFields
	var err error
	switch d := input.(type) {
	case FormInput:
		fields, err = readForm(d)
	case *FormInput:
		if d == nil {
			return Parse(nil)
		}
		fields, err = readForm(*d)
	case JSONInput:
		fields, err = readJSON(d)
	case *JSONInput:
		if d == nil {
			return Parse(nil)
		}
		fields, err = readJSON(*d)
	default:
		err = invalid("input", "缺少服务器草稿。", "请填写表单或粘贴单台服务器 JSON。")
	}
	if err != nil {
		return Definition{}, err
	}
	d := fields.definition
	if !namePattern.MatchString(d.Name) {
		return Definition{}, invalid("name", "服务器名称无效。", "请使用英文字母、数字、下划线或连字符。")
	}
	if d.TimeoutMS != nil && *d.TimeoutMS < 1000 {
		return Definition{}, invalid("timeout", "调用超时少于 1000 毫秒。", "请填写至少 1000 的整数毫秒或省略。")
	}
	switch fields.kind {
	case "stdio":
		if strings.TrimSpace(fields.command) == "" || strings.ContainsRune(fields.command, 0) {
			return Definition{}, invalid("command", "命令无效。", "请填写可执行项。")
		}
		for _, key := range slices.Sorted(maps.Keys(fields.env)) {
			if !identifier.MatchString(key) || strings.ContainsRune(fields.env[key], 0) || !validReferences(fields.env[key]) {
				return Definition{}, invalid("env", "环境变量名称或引用无效。", "请用标识符命名，并填写完整的 ${VAR} 引用。")
			}
		}
		for _, arg := range fields.args {
			if strings.ContainsRune(arg, 0) {
				return Definition{}, invalid("args", "参数含空字符。", "请移除空字符。")
			}
		}
		d.Link = Stdio{fields.command, fields.args, fields.env}
	case "http", "sse":
		u, err := url.Parse(fields.url)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.Contains(fields.url, "#") {
			return Definition{}, invalid("url", "远程地址无效。", "请填写带主机且没有用户名、密码或片段的 HTTP(S) 地址。")
		}
		if err := validateHeaders(fields.headers); err != nil {
			return Definition{}, err
		}
		if fields.kind == "http" {
			d.Link = HTTP{fields.url, fields.headers}
		} else {
			d.Link = SSE{fields.url, fields.headers}
		}
	}
	return d, nil
}

func Convert(input DraftInput, to Format) (DraftInput, error) {
	d, err := Parse(input)
	if err != nil {
		return nil, err
	}
	return Render(d, to)
}

// Render 供已校验的定义转换表示。无法用表单逐行保留的值可继续留在 JSON。
func Render(d Definition, to Format) (DraftInput, error) {
	switch to {
	case JSON:
		raw, err := renderJSON(d)
		if err != nil {
			return nil, err
		}
		return raw, nil
	case Form:
		form, err := renderForm(d)
		if err != nil {
			return nil, err
		}
		return form, nil
	default:
		return nil, invalid("format", "编辑方式无效。", "请选择表单或 JSON。")
	}
}

func connectionKind(kind string) (string, error) {
	switch kind {
	case "", "stdio":
		return "stdio", nil
	case "http", "streamable-http":
		return "http", nil
	case "sse":
		return "sse", nil
	default:
		return "", invalid("type", "连接类型无效。", "请选择 stdio、http 或 sse。")
	}
}

func validReferences(value string) bool {
	for {
		_, rest, found := strings.Cut(value, "${")
		if !found {
			return true
		}
		name, tail, closed := strings.Cut(rest, "}")
		if !closed || !identifier.MatchString(name) {
			return false
		}
		value = tail
	}
}

func validateHeaders(headers map[string]string) error {
	seen := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(headers)) {
		key := strings.ToLower(name)
		value := headers[name]
		if !httpField.MatchString(name) || seen[key] || strings.ContainsAny(value, "\r\n") || !validReferences(value) {
			return invalid("headers", "请求头名称、值或引用无效。", "请使用唯一的 HTTP 字段名、单行值和完整引用。")
		}
		switch key {
		case "host", "connection", "keep-alive", "proxy-connection", "te", "trailer", "transfer-encoding",
			"upgrade", "content-length", "content-type", "accept", "mcp-session-id", "mcp-protocol-version",
			"last-event-id":
			return invalid("headers", "请求头由连接协议管理。", "请移除此请求头。")
		case "authorization", "proxy-authorization", "cookie", "x-api-key", "api-key":
			if !strings.Contains(value, "${") {
				return invalid("headers", "认证头含明文值。", "请用 ${VAR} 引用凭据。")
			}
		}
		seen[key] = true
	}
	return nil
}

func readForm(input FormInput) (draftFields, error) {
	kind, err := connectionKind(input.Type)
	if err != nil {
		return draftFields{}, err
	}
	d := Definition{Name: input.Name, Notes: input.Notes, Extra: maps.Clone(input.Extra)}
	for _, key := range slices.Sorted(maps.Keys(input.Extra)) {
		if reservedField(key) || commonField(key) || localField(key) || remoteField(key) {
			return draftFields{}, invalid(key, "扩展字段与保留字段冲突。", "请在 JSON 中移除此扩展字段。")
		}
		if err := checkRaw(input.Extra[key], key); err != nil {
			return draftFields{}, err
		}
	}
	if value := strings.TrimSpace(input.Timeout); value != "" {
		ms, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return draftFields{}, invalid("timeout", "调用超时格式无效。", "请填写整数毫秒或留空。")
		}
		d.TimeoutMS = &ms
	}
	fields := draftFields{definition: d, kind: kind}
	if kind == "stdio" {
		words, ok := splitCommand(input.CommandLine)
		if !ok || len(words) == 0 {
			return draftFields{}, invalid("command", "命令为空或引号未闭合。", "请填写命令并补齐引号。")
		}
		fields.command, fields.args = words[0], words[1:]
		fields.env, err = readLines(input.Environment, "env", "=")
	} else {
		fields.url = input.URL
		fields.headers, err = readLines(input.Headers, "headers", ":")
	}
	return fields, err
}

func readLines(text, field, delimiter string) (map[string]string, error) {
	if text == "" {
		return nil, nil
	}
	values := map[string]string{}
	row := 0
	for line := range strings.Lines(text) {
		row++
		line, ended := strings.CutSuffix(line, "\n")
		if ended {
			line = strings.TrimSuffix(line, "\r")
		}
		key, value, found := strings.Cut(line, delimiter)
		if _, repeated := values[key]; !found || repeated {
			err := invalid(field, "行格式无效或名称重复。", "请每行填写一个唯一名称和值。")
			err.Line, err.Column = row, 1
			return nil, err
		}
		if field == "headers" {
			value = strings.TrimPrefix(value, " ")
		}
		values[key] = value
	}
	return values, nil
}

func renderForm(d Definition) (FormInput, error) {
	form := FormInput{Name: d.Name, Notes: d.Notes, Extra: maps.Clone(d.Extra)}
	if d.TimeoutMS != nil {
		form.Timeout = strconv.FormatInt(*d.TimeoutMS, 10)
	}
	switch link := d.Link.(type) {
	case Stdio:
		form.Type = "stdio"
		form.CommandLine = joinCommand(link.Command, link.Args)
		for _, key := range slices.Sorted(maps.Keys(link.Env)) {
			if strings.ContainsAny(link.Env[key], "\r\n") {
				return FormInput{}, invalid("env."+key, "表单无法保留多行环境变量。", "请继续编辑 JSON。")
			}
		}
		form.Environment = joinLines(link.Env, "=")
	case HTTP:
		form.Type, form.URL, form.Headers = "http", link.URL, joinLines(link.Headers, ": ")
	case SSE:
		form.Type, form.URL, form.Headers = "sse", link.URL, joinLines(link.Headers, ": ")
	}
	return form, nil
}

func joinLines(values map[string]string, separator string) string {
	lines := make([]string, 0, len(values))
	for _, key := range slices.Sorted(maps.Keys(values)) {
		lines = append(lines, key+separator+values[key])
	}
	return strings.Join(lines, "\n")
}

func renderJSON(d Definition) (JSONInput, error) {
	fields := make(map[string]any, len(d.Extra)+7)
	for key, value := range d.Extra {
		fields[key] = value
	}
	fields["name"] = d.Name
	if d.Notes != "" {
		fields["notes"] = d.Notes
	}
	if d.TimeoutMS != nil {
		fields["timeout"] = *d.TimeoutMS
	}
	switch link := d.Link.(type) {
	case Stdio:
		fields["type"], fields["command"] = "stdio", link.Command
		if len(link.Args) != 0 {
			fields["args"] = link.Args
		}
		if len(link.Env) != 0 {
			fields["env"] = link.Env
		}
	case HTTP:
		fields["type"], fields["url"] = "http", link.URL
		if len(link.Headers) != 0 {
			fields["headers"] = link.Headers
		}
	case SSE:
		fields["type"], fields["url"] = "sse", link.URL
		if len(link.Headers) != 0 {
			fields["headers"] = link.Headers
		}
	}
	raw, err := json.MarshalIndent(fields, "", "  ")
	return JSONInput(raw), err
}
