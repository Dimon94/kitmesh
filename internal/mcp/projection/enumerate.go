package projection

// Enumerate 只读列出一个宿主的个人 MCP 入口，供 M04 扫描使用。
// 它复用 read 与 decode 的文件规则，不签发 Ownership，不写宿主配置，不展开变量。
// Codex 个人直连 stdio 另经 verifyCodex 在隔离副本上只读查询；其他宿主缺同等证据，一律只读。

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var _ mcp.SourceProjection = projections{}

// NewSource 与 New 共用路径、覆盖目录和文件锁。
func NewSource(loc personal.Locations) mcp.SourceProjection {
	return New(loc).(projections)
}

func (hosts projections) Enumerate(host mcp.AgentHost) (mcp.PersonalEntries, error) {
	p := hosts[host]
	if p == nil {
		f := unsupported()
		return mcp.PersonalEntries{Host: host, State: mcp.HostReadFailed, Problem: f}, f
	}
	return p.enumerate()
}

func (p *projection) enumerate() (mcp.PersonalEntries, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := mcp.PersonalEntries{Host: p.host, Path: p.path}
	doc, err := p.read()
	if err == nil && doc.raw != nil {
		var entries []mcp.PersonalEntry
		entries, err = p.entries(doc.raw)
		out.Entries = entries
	}
	if err != nil {
		f := err.(*mcp.Failure)
		out.State, out.Problem, out.Entries = mcp.HostReadFailed, f, nil
		return out, f
	}
	out.State = mcp.HostListed
	if len(out.Entries) == 0 {
		out.State = mcp.HostNotConfigured
	}
	if p.host != personal.Codex {
		return out, nil
	}
	verifyCodex(out.Entries)
	// 查询期间个人原件变化时，本轮结果不能作为证据。
	if again, err := p.read(); err != nil || !bytes.Equal(again.raw, doc.raw) {
		for i := range out.Entries {
			out.Entries[i].Problem = changed()
		}
	}
	return out, nil
}

func changed() *mcp.Failure {
	return &mcp.Failure{Code: mcp.SourceChanged, Reason: "个人配置在扫描期间发生变化。", Remedy: "请重新扫描。"}
}

func unverifiedSource(field, reason string) *mcp.Failure {
	return &mcp.Failure{Code: mcp.SourceUnverified, Field: field, Reason: reason, Remedy: "可在原处查看。改用受支持的个人直连 stdio 后重新扫描。"}
}

func (p *projection) entries(raw []byte) ([]mcp.PersonalEntry, error) {
	config, err := p.decode(raw)
	if err != nil {
		return nil, err
	}
	var entries []mcp.PersonalEntry
	switch doc := config.(type) {
	case tomlDocument:
		for _, key := range slices.Sorted(maps.Keys(doc.servers)) {
			entries = append(entries, p.tomlEntry(key, doc.servers[key]))
		}
	case jsonConfiguration:
		for _, key := range slices.Sorted(maps.Keys(doc.servers)) {
			entries = append(entries, p.jsonEntry(key, doc.servers[key]))
		}
	}
	return entries, nil
}

func (p *projection) digest(key string, content []byte) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{string(p.host), p.path, key, string(content)}, "\x00")))
	return hex.EncodeToString(sum[:])
}

// tomlEntry 只接受 command、args、env_vars 与 enabled。其他字段影响行为或无法往返，整行只读。
func (p *projection) tomlEntry(key string, server *tomlServer) mcp.PersonalEntry {
	content := server.fields.canonical()
	entry := mcp.PersonalEntry{Key: key, Enabled: true, Origin: mcp.DirectPersonal, Digest: p.digest(key, content)}
	if !server.table {
		entry.Problem = unverifiedSource(p.location(key), "入口不是独立的服务器表。")
		return entry
	}
	fields := map[string]json.RawMessage{}
	for field, value := range server.fields {
		if !slices.Contains([]string{"command", "args", "env_vars", "enabled"}, field) {
			entry.Problem = unverifiedSource(p.location(key), "入口含本版无法保全的字段。")
			continue
		}
		if !json.Valid([]byte(value)) {
			entry.Problem = unverifiedSource(p.location(key), "入口的值无法无损读取。")
			continue
		}
		fields[field] = json.RawMessage(value)
	}
	if raw, ok := fields["enabled"]; ok && json.Unmarshal(raw, &entry.Enabled) != nil {
		entry.Problem = unverifiedSource(p.location(key), "入口的启用状态无法读取。")
	}
	var names []string
	if raw, ok := fields["env_vars"]; ok && json.Unmarshal(raw, &names) != nil {
		entry.Problem = unverifiedSource(p.location(key), "入口的环境变量引用无法无损保留。")
	}
	env := map[string]string{}
	for _, name := range names {
		if _, dup := env[name]; dup {
			entry.Problem = unverifiedSource(p.location(key), "入口的环境变量引用重复。")
		}
		env[name] = "${" + name + "}"
	}
	draft := map[string]any{"name": key, "type": "stdio"}
	if raw, ok := fields["command"]; ok {
		draft["command"] = raw
	}
	if raw, ok := fields["args"]; ok {
		draft["args"] = raw
	}
	if len(env) != 0 {
		draft["env"] = env
	}
	p.restore(&entry, draft)
	return entry
}

// jsonEntry 把原对象交给 definition.Parse 还原。启停字段不属于定义，单独读取。
func (p *projection) jsonEntry(key string, raw json.RawMessage) mcp.PersonalEntry {
	entry := mcp.PersonalEntry{Key: key, Enabled: true, Origin: mcp.DirectPersonal, Digest: p.digest(key, raw)}
	fields, ok := parseObject(raw)
	if !ok {
		entry.Problem = unverifiedSource(p.location(key), "入口不是 JSON 对象。")
		return entry
	}
	draft := map[string]any{"name": key}
	for field, value := range fields {
		switch field {
		case "disabled", "enabled":
			var flag bool
			if json.Unmarshal(value, &flag) != nil {
				entry.Problem = unverifiedSource(p.location(key), "入口的启用状态无法读取。")
			}
			entry.Enabled = flag == (field == "enabled")
		default:
			draft[field] = value
		}
	}
	p.restore(&entry, draft)
	if entry.Problem == nil {
		entry.Problem = unverifiedSource(p.location(key), "该宿主的个人直连尚无同等核验，只能查看。")
	}
	return entry
}

func (p *projection) restore(entry *mcp.PersonalEntry, draft map[string]any) {
	input, _ := json.Marshal(draft)
	def, err := definition.Parse(definition.JSONInput(input))
	if err != nil {
		if entry.Problem == nil {
			// Parse 的原因是固定文案，不含原值，可直接提示改用受支持引用。
			reason := "入口无法无损还原为定义。"
			if input, ok := err.(*definition.InputError); ok {
				reason = input.Reason + input.Remedy
			}
			entry.Problem = unverifiedSource(p.location(entry.Key), reason)
		}
		return
	}
	if len(def.Extra) != 0 && entry.Problem == nil {
		entry.Problem = unverifiedSource(p.location(entry.Key), "入口含本版无法保全的字段。")
	}
	entry.Definition = &def
	entry.Origin = origin(def)
	if entry.Origin == mcp.PluginSource && entry.Problem == nil {
		entry.Problem = unverifiedSource(p.location(entry.Key), "入口依赖插件运行时，声明由插件维护。")
	}
	if entry.Origin != mcp.DirectPersonal && entry.Problem == nil {
		entry.Problem = unverifiedSource(p.location(entry.Key), "入口经代理或外部管理器加载，来源待核对。")
	}
	if reason := unsafeText(def); reason != "" && entry.Problem == nil {
		entry.Problem = &mcp.Failure{Code: mcp.SourceUnverified, Field: p.location(entry.Key), Reason: reason, Remedy: "请在宿主中改用受支持的 ${VAR} 引用后重新扫描。"}
	}
	if !entry.Enabled && entry.Problem == nil {
		entry.Problem = &mcp.Failure{Code: mcp.SourceUnverified, Field: p.location(entry.Key), Reason: "已停用，保留在原处。", Remedy: "在宿主中启用后重新扫描。"}
	}
}

// 已知代理启动器转发到别处，插件目录变量依赖插件运行时。两者都不能当作个人直连。
var router = regexp.MustCompile(`(^|[^[:alnum:]_-])(mcp-remote|supergateway|mcp-proxy)($|[^[:alnum:]_-])`)
var shells = []string{"sh", "bash", "dash", "zsh", "ksh", "fish", "cmd", "cmd.exe", "powershell", "powershell.exe", "pwsh"}
var pluginVariables = []string{"${CLAUDE_PLUGIN_ROOT}", "${extensionPath}"}

func origin(def definition.Definition) mcp.SourceOrigin {
	link, ok := def.Link.(definition.Stdio)
	if !ok {
		return mcp.DirectPersonal
	}
	words := append([]string{link.Command}, link.Args...)
	for _, word := range words {
		for _, variable := range pluginVariables {
			if strings.Contains(word, variable) {
				return mcp.PluginSource
			}
		}
		if router.MatchString(word) {
			return mcp.RoutedSource
		}
	}
	// 包装器可在运行时拼接命令，列举结果无法证明最终入口。
	if slices.Contains(shells, strings.ToLower(filepath.Base(link.Command))) {
		return mcp.UnknownSource
	}
	return mcp.DirectPersonal
}

// 凭据形状的参数词与已知令牌前缀。命中即无法证明安全，只读。
var secretWords = []string{"token", "secret", "password", "passwd", "apikey", "api-key", "api_key", "bearer", "credential"}
var secretPrefixes = []string{"sk-", "ghp_", "gho_", "github_pat_", "xoxb-", "xoxp-"}

// unsafeText 判定定义中无法证明不含凭据的文本，返回只读原因，不返回原值。
// 环境变量与请求头只接受完整 ${VAR} 引用（请求头另允许认证方案前缀）。
// 参数不经宿主展开，任何模板写法或凭据形状都只读。地址带用户信息或查询串只读。
func unsafeText(def definition.Definition) string {
	switch link := def.Link.(type) {
	case definition.Stdio:
		for _, value := range link.Env {
			if !referenceOnly(value, false) {
				return "环境变量含明文值，无法证明不含凭据。"
			}
		}
		for _, arg := range append([]string{link.Command}, link.Args...) {
			if strings.Contains(arg, "://") && strings.ContainsAny(arg, "@?#") {
				return "启动内容中的地址可能含凭据。"
			}
			lower := strings.ToLower(arg)
			if strings.Contains(arg, "$") || strings.Contains(arg, "{{") || strings.Count(arg, "%") >= 2 {
				return "命令参数含宿主不展开的模板，无法保全。"
			}
			if slices.ContainsFunc(secretWords, func(w string) bool { return strings.Contains(lower, w) }) ||
				slices.ContainsFunc(secretPrefixes, func(p string) bool { return strings.HasPrefix(lower, p) }) {
				return "命令参数可能含凭据。"
			}
		}
	case definition.HTTP:
		return remoteUnsafe(link.URL, link.Headers)
	case definition.SSE:
		return remoteUnsafe(link.URL, link.Headers)
	}
	return ""
}

func remoteUnsafe(address string, headers map[string]string) string {
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "地址含用户信息或查询参数，无法证明不含凭据。"
	}
	for _, value := range headers {
		if !referenceOnly(value, true) {
			return "请求头含明文值，无法证明不含凭据。"
		}
	}
	return ""
}

// referenceOnly 去掉完整的 ${VAR} 引用后应无剩余文本。scheme 为真时允许一个认证方案前缀。
func referenceOnly(value string, scheme bool) bool {
	if !strings.Contains(value, "${") {
		return false
	}
	rest := strings.TrimSpace(reference.ReplaceAllString(value, ""))
	return rest == "" || scheme && slices.Contains([]string{"Bearer", "Basic", "Token"}, rest)
}

var reference = regexp.MustCompile(`\$\{[A-Za-z_][A-Za-z0-9_]*\}`)
