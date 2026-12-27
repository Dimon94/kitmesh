package projection

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
)

type document struct {
	raw      []byte
	identity string
}

type profile struct {
	host mcp.AgentHost
	path string
}

var _ mcp.HostProfile = profile{}

type configuration interface {
	entry(name, except string) ([]byte, bool)
	replace(name string, desired *stdioEntry) []byte
}

type stdioEntry struct {
	name string
	definition.Stdio
}

func (p *projection) read() (document, error) {
	f, err := os.Open(p.path)
	if os.IsNotExist(err) {
		return document{}, nil
	}
	failure := &mcp.Failure{Code: mcp.ReadFailed, Path: p.path, Reason: "无法读取个人配置。", Remedy: "检查文件权限后重新载入。"}
	if err != nil {
		return document{}, failure
	}
	defer f.Close()
	id, err := fileID(f)
	if err != nil {
		return document{}, failure
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return document{}, failure
	}
	return document{raw: raw, identity: id}, nil
}

func (p profile) decode(raw []byte) (configuration, error) {
	if utf8.Valid(raw) {
		if p.host == personal.Codex {
			if doc, ok := parseTOML(raw); ok {
				return doc, nil
			}
		} else if root, ok := parseObject(raw); ok {
			if servers, ok := parseObject(root["mcpServers"]); ok && validJSON(raw) {
				return jsonConfiguration{root, servers, p.host}, nil
			}
		}
	}
	return nil, &mcp.Failure{Code: mcp.ReadFailed, Path: p.path, Reason: "个人配置有重复键、语法错误或无法保全的入口格式。", Remedy: "核对个人配置，修复后重新载入。"}
}

func (p profile) location(name string) string {
	if p.host == personal.Codex {
		return "mcp_servers." + name
	}
	return "mcpServers." + name
}

func (p profile) conflict(name string) *mcp.Failure {
	return &mcp.Failure{Code: mcp.NameConflict, Path: p.path, Field: p.location(name), Reason: "个人配置已有同名入口。", Remedy: "换用空闲名称，或先在宿主中处理冲突。"}
}

func (p profile) check(doc configuration, t mcp.PersonalTarget) (mcp.HostFact, error) {
	fact := mcp.HostFact{Target: t, State: mcp.Missing}
	entry, occupied := doc.entry(t.Name, "")
	if occupied && t.Ownership == "" {
		fact.State = mcp.Occupied
		return fact, p.conflict(t.Name)
	}
	if entry != nil && p.ownership(t, entry) == t.Ownership {
		fact.State = mcp.Managed
		return fact, nil
	}
	if !occupied && t.Ownership == "" {
		return fact, nil
	}
	if occupied {
		fact.State = mcp.Drifted
	}
	return fact, &mcp.Failure{Code: mcp.TargetChanged, Path: p.path, Field: p.location(t.Name), Reason: "受管入口已更改或缺失。", Remedy: "核对个人配置，恢复原入口后重试。"}
}

// 哈希沿用 Claude Code 的旧输入。其他宿主使用同样的个人位置、身份和内容绑定。
func (p profile) ownership(t mcp.PersonalTarget, content []byte) mcp.Ownership {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return ""
	}
	canonical, _ := json.Marshal([]any{p.path, t.Host, t.ServerID, t.Name, value})
	return mcp.Ownership(fmt.Sprintf("%x", sha256.Sum256(canonical)))
}

func (p profile) Inspect(raw []byte, t mcp.PersonalTarget) (mcp.HostFact, error) {
	doc, err := p.decode(raw)
	if err != nil {
		return mcp.HostFact{Target: t}, err
	}
	return p.check(doc, t)
}

func (p profile) Merge(raw []byte, change mcp.PersonalChange) ([]byte, error) {
	_, _, next, err := p.edit(raw, change)
	return next, err
}

func (p profile) edit(raw []byte, change mcp.PersonalChange) (mcp.HostFact, mcp.PersonalTarget, []byte, error) {
	t := change.Target
	doc, err := p.decode(raw)
	if err != nil {
		return mcp.HostFact{Target: t}, t, nil, err
	}
	fact, err := p.check(doc, t)
	if err != nil {
		return fact, t, nil, err
	}
	result := t
	result.Ownership = ""
	var replacement *stdioEntry
	if server := change.Desired; server != nil {
		if _, occupied := doc.entry(server.Name, t.Name); occupied {
			return fact, t, nil, p.conflict(server.Name)
		}
		if issue := mcp.HostDefinitionFailure(p.host, server.Definition); issue != nil {
			issue.Path = p.path
			return fact, t, nil, issue
		}
		result.Name = server.Name
		if p.host == personal.Claude {
			entry := claudeJSON(server.Definition)
			if entry == nil {
				return fact, t, nil, &mcp.Failure{Code: mcp.InvalidField, Path: p.path, Field: "type",
					Reason: "Claude Code 的连接类型无效。", Remedy: "请选择 stdio、HTTP 或 SSE。"}
			}
			result.Ownership = p.ownership(result, entry)
			if result != t {
				raw = doc.(jsonConfiguration).replaceEntry(t.Name, result.Name, entry)
			}
			return fact, result, raw, nil
		}
		link, local := server.Link.(definition.Stdio)
		if !local {
			return fact, t, nil, &mcp.Failure{Code: mcp.InvalidField, Path: p.path, Field: "type",
				Reason: "当前个人入口尚不能写入 HTTP 或 SSE。", Remedy: "请保留旧入口，待此宿主支持该连接类型后重试。"}
		}
		if server.TimeoutMS != nil {
			return fact, t, nil, &mcp.Failure{Code: mcp.InvalidField, Path: p.path, Field: "timeout",
				Reason: "当前个人入口尚不能写入显式超时。", Remedy: "请保留旧入口，待此宿主支持该字段后重试。"}
		}
		replacement = &stdioEntry{name: server.Name, Stdio: link}
		if p.host == personal.Codex {
			result.Ownership = p.ownership(result, tomlStdio(link).canonical())
		} else {
			result.Ownership = p.ownership(result, jsonStdio(p.host, link))
		}
	}
	if result == t {
		return fact, result, raw, nil
	}
	return fact, result, doc.replace(t.Name, replacement), nil
}

type object map[string]json.RawMessage

type jsonConfiguration struct {
	root, servers object
	host          mcp.AgentHost
}

func parseObject(raw []byte) (object, bool) {
	fields := object{}
	if raw == nil {
		return fields, true
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, false
	}
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		var value json.RawMessage
		if err != nil || !ok || fields[name] != nil || d.Decode(&value) != nil {
			return nil, false
		}
		fields[name] = value
	}
	if _, err := d.Token(); err != nil {
		return nil, false
	}
	_, err := d.Token()
	return fields, err == io.EOF
}

func validJSON(raw []byte) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return true
	}
	switch raw[0] {
	case '{':
		fields, ok := parseObject(raw)
		if !ok {
			return false
		}
		for _, value := range fields {
			if !validJSON(value) {
				return false
			}
		}
	case '[':
		var values []json.RawMessage
		if json.Unmarshal(raw, &values) != nil {
			return false
		}
		for _, value := range values {
			if !validJSON(value) {
				return false
			}
		}
	}
	return true
}

func (d jsonConfiguration) entry(name, except string) ([]byte, bool) {
	if d.host != personal.Pi {
		raw := d.servers[name]
		return raw, raw != nil && name != except
	}
	normalize := func(key string) string { return strings.ReplaceAll(key, "-", "_") }
	var entry []byte
	for key, raw := range d.servers {
		if key == except || normalize(name) != normalize(key) {
			continue
		}
		if key != name {
			return nil, true
		}
		entry = raw
	}
	return entry, entry != nil
}

func (d jsonConfiguration) replace(name string, desired *stdioEntry) []byte {
	if desired != nil {
		return d.replaceEntry(name, desired.name, jsonStdio(d.host, desired.Stdio))
	}
	return d.replaceEntry(name, "", nil)
}

func (d jsonConfiguration) replaceEntry(name, replacementName string, entry []byte) []byte {
	delete(d.servers, name)
	if entry != nil {
		d.servers[replacementName] = entry
	}
	d.root["mcpServers"], _ = json.Marshal(d.servers)
	data, _ := json.Marshal(d.root)
	return data
}

func jsonStdio(host mcp.AgentHost, link definition.Stdio) []byte {
	data, _ := json.Marshal(stdioJSONFields(host, link))
	return data
}

func stdioJSONFields(host mcp.AgentHost, link definition.Stdio) map[string]any {
	args := append([]string{}, link.Args...)
	fields := map[string]any{"command": link.Command, "args": args}
	if host == personal.Claude {
		fields["type"] = "stdio"
	}
	if host != personal.Antigravity {
		env := link.Env
		if env == nil {
			env = map[string]string{}
		}
		fields["env"] = env
	}
	return fields
}

// Claude Code 的写入与归属使用同一份受管 JSON。库内字段留在登记中。
func claudeJSON(d definition.Definition) []byte {
	var fields map[string]any
	switch link := d.Link.(type) {
	case definition.Stdio:
		fields = stdioJSONFields(personal.Claude, link)
	case definition.HTTP:
		fields = remoteJSONFields("http", link.URL, link.Headers)
	case definition.SSE:
		fields = remoteJSONFields("sse", link.URL, link.Headers)
	default:
		return nil
	}
	if d.TimeoutMS != nil {
		fields["timeout"] = *d.TimeoutMS
	}
	data, _ := json.Marshal(fields)
	return data
}

func remoteJSONFields(kind, url string, headers map[string]string) map[string]any {
	if headers == nil {
		headers = map[string]string{}
	}
	return map[string]any{"type": kind, "url": url, "headers": headers}
}

func tomlStdio(link definition.Stdio) tomlFields {
	command, _ := json.Marshal(link.Command)
	args, _ := json.Marshal(append([]string{}, link.Args...))
	fields := tomlFields{"command": string(command), "args": string(args)}
	if len(link.Env) != 0 {
		env := make([]string, 0, len(link.Env))
		for name := range link.Env {
			env = append(env, name)
		}
		slices.Sort(env)
		raw, _ := json.Marshal(env)
		fields["env_vars"] = string(raw)
	}
	return fields
}
