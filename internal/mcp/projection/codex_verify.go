package projection

// verifyCodex 为 Codex 个人直连 stdio 取得正向读回。
// 只在 macOS 沙箱内运行已核实的 Codex 0.180.0：隔离 HOME 与 CODEX_HOME、空工作目录、禁网、
// 只允许执行 Codex 自身。临时副本只含一条已过筛选的候选声明，不复制整份配置、不传凭据。
// 只调用 --version、mcp list --json 与 mcp get <键> --json，原始结果只在内存比较。
// 任一条件不满足时保留来源并标记 SourceUnverified，该行只读。

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

const codexVersion = "codex-cli 0.180.0"

func verifyCodex(entries []mcp.PersonalEntry) {
	for i := range entries {
		e := &entries[i]
		if e.Problem != nil || e.Definition == nil {
			continue
		}
		link := e.Definition.Link.(definition.Stdio)
		if reason := queryCodex(e.Key, link); reason != "" {
			e.Problem = unverifiedSource("mcp_servers."+e.Key, reason)
		}
	}
}

func queryCodex(key string, link definition.Stdio) string {
	if runtime.GOOS != "darwin" {
		return "本平台尚无可核实的隔离查询，只能查看。"
	}
	found, err := exec.LookPath("codex")
	if err != nil {
		return "未找到 Codex，无法核实当前个人直连。"
	}
	bin, err := filepath.EvalSymlinks(found)
	if err != nil {
		return "未找到 Codex，无法核实当前个人直连。"
	}
	root, err := os.MkdirTemp("", "kitmesh-codex-")
	if err != nil {
		return "无法建立隔离查询目录。"
	}
	defer os.RemoveAll(root)
	home, config, work := filepath.Join(root, "h"), filepath.Join(root, "c"), filepath.Join(root, "w")
	for _, dir := range []string{home, config, work} {
		if os.Mkdir(dir, 0o700) != nil {
			return "无法建立隔离查询目录。"
		}
	}
	declaration := tomlDocument{servers: map[string]*tomlServer{}}.replace(key, &stdioEntry{key, link})
	if os.WriteFile(filepath.Join(config, "config.toml"), declaration, 0o400) != nil {
		return "无法建立隔离查询目录。"
	}
	run := func(args ...string) ([]byte, bool) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		quoted, _ := json.Marshal(bin)
		profile := "(version 1)(allow default)(deny network*)(deny process-exec)(allow process-exec (literal " + string(quoted) + "))"
		cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append([]string{"-p", profile, bin}, args...)...)
		cmd.Dir = work
		cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + config, "PATH=/usr/bin:/bin"}
		out, err := cmd.Output()
		return out, err == nil
	}
	if out, ok := run("--version"); !ok || strings.TrimSpace(string(out)) != codexVersion {
		return "Codex 版本未核实，只能查看。"
	}
	listed, ok := run("mcp", "list", "--json")
	var rows []map[string]json.RawMessage
	if !ok || !validJSON(listed) || json.Unmarshal(listed, &rows) != nil {
		return "Codex 列举失败，无法核实当前个人直连。"
	}
	var same []map[string]json.RawMessage
	for _, row := range rows {
		var name string
		if json.Unmarshal(row["name"], &name) == nil && name == key {
			same = append(same, row)
		}
	}
	if len(same) != 1 || !matches(same[0], key, link) {
		return "Codex 列举结果与个人配置不一致。"
	}
	got, ok := run("mcp", "get", key, "--json")
	var single map[string]json.RawMessage
	if !ok || !validJSON(got) || json.Unmarshal(got, &single) != nil || !matches(single, key, link) {
		return "Codex 单项查询与个人配置不一致。"
	}
	return ""
}

// 两次读回共用字段合同。可选字段省略或为 null 时按未设置核对。
type codexStatus struct {
	Name           string  `json:"name"`
	Enabled        bool    `json:"enabled"`
	DisabledReason *string `json:"disabled_reason" optional:"true"`
}

type codexTransport struct {
	Type    string            `json:"type" optional:"true"`
	Command string            `json:"command"`
	Args    []string          `json:"args" optional:"true"`
	Env     map[string]string `json:"env" optional:"true"`
	EnvVars []string          `json:"env_vars" optional:"true"`
}

func matches(row map[string]json.RawMessage, key string, link definition.Stdio) bool {
	var transport map[string]json.RawMessage
	if json.Unmarshal(row["transport"], &transport) != nil {
		return false
	}
	names := make([]string, 0, len(link.Env))
	for name := range link.Env {
		names = append(names, name)
	}
	slices.Sort(names)
	if raw := transport["env_vars"]; raw != nil && !isNull(raw) {
		var vars []string
		if json.Unmarshal(raw, &vars) != nil {
			return false
		}
		slices.Sort(vars)
		transport["env_vars"], _ = json.Marshal(vars)
	}
	if raw := row["auth_status"]; raw != nil && !isNull(raw) && !equalJSON(json.RawMessage(raw), "unsupported") {
		return false
	}
	delete(row, "transport")
	delete(row, "auth_status")
	return matchesFields(row, codexStatus{Name: key, Enabled: true}) &&
		matchesFields(transport, codexTransport{Type: "stdio", Command: link.Command, Args: append([]string{}, link.Args...), EnvVars: names})
}

// 按类型逐字段核对。未支持的行为字段只允许空值。
func matchesFields(fields map[string]json.RawMessage, want any) bool {
	expected := reflect.ValueOf(want)
	for i := 0; i < expected.NumField(); i++ {
		field := expected.Type().Field(i)
		name := field.Tag.Get("json")
		raw, ok := fields[name]
		if field.Tag.Get("optional") == "true" && (!ok || isNull(raw)) {
			if expected.Field(i).Kind() == reflect.Slice && expected.Field(i).Len() != 0 {
				return false
			}
			continue
		}
		var value any
		if !ok || json.Unmarshal(raw, &value) != nil || !equalJSON(value, expected.Field(i).Interface()) {
			return false
		}
		delete(fields, name)
	}
	for _, value := range fields {
		if !isNull(value) {
			return false
		}
	}
	return true
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

func equalJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}
