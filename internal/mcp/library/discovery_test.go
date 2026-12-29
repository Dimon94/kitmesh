package library_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	personalconfig "github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var allHosts = mcp.PersonalScope{Hosts: []mcp.AgentHost{personal.Claude, personal.Codex, personal.Pi, personal.Antigravity}}

// scan 是一套隔离环境：临时 HOME、应用数据、Codex 与 Pi 覆盖目录，以及 PATH 上的假 Codex。
// 假 Codex 只回放预置的 JSON，并把每次调用的参数记入 calls。sentinel 被启动时会留下 started。
type scan struct {
	loc      personal.Locations
	root     string
	sentinel string
	files    map[string][]byte
}

func newScan(t *testing.T) *scan {
	if runtime.GOOS != "darwin" {
		t.Skip("Codex 隔离查询只在 macOS 沙箱中核实")
	}
	goBin, err := exec.LookPath("go")
	must(t, err)
	root := t.TempDir()
	s := &scan{loc: personal.Locations{Home: filepath.Join(root, "home"), ConfigDir: filepath.Join(root, "app")}, root: root, files: map[string][]byte{}}
	s.sentinel = filepath.Join(root, "echo server")
	bin := filepath.Join(root, "bin")
	for _, dir := range []string{s.loc.Home, s.loc.ConfigDir, bin} {
		must(t, os.MkdirAll(dir, 0o700))
	}
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex-home"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(root, "pi-agent"))
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	// 沙箱只放行 Codex 本体，脚本解释器会被拒绝，假 Codex 编译成独立二进制。
	src := filepath.Join(root, "fake", "main.go")
	s.write(t, src, fmt.Sprintf(`package main

import (
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if filepath.Base(os.Args[0]) != "codex" {
		os.WriteFile(filepath.Join(filepath.Dir(os.Args[0]), "started"), nil, 0600)
		return
	}
	call := strings.Join(os.Args[1:], " ")
	log, _ := os.OpenFile(%q, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	log.WriteString(call + "\n")
	log.Close()
	file := map[string]string{"--version": %q, "mcp list --json": %q, "mcp get local-echo --json": %q}[call]
	if file == "" {
		os.Exit(9)
	}
	raw, _ := os.ReadFile(file)
	os.Stdout.Write(raw)
}
`, filepath.Join(root, "calls"), filepath.Join(root, "version"), filepath.Join(root, "list.json"), filepath.Join(root, "get.json")))
	build := exec.Command(goBin, "build", "-o", filepath.Join(bin, "codex"), src)
	build.Env = append(os.Environ(), "GOFLAGS=", "GO111MODULE=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建假 Codex 失败: %v\n%s", err, out)
	}
	must(t, os.Link(filepath.Join(bin, "codex"), s.sentinel))
	s.codex(t, "codex-cli 0.180.0", `["--mode",""]`)
	return s
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (s *scan) write(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(content), 0o600))
	s.files[path] = []byte(content)
}

// codex 设定假 Codex 的版本与 local-echo 的读回参数。
func (s *scan) codex(t *testing.T, version, args string) {
	t.Helper()
	command := fmt.Sprintf("%q", s.sentinel)
	transport := `{"type":"stdio","command":` + command + `,"args":` + args + `,"env":null,"env_vars":["TOKEN"],"cwd":null}`
	must(t, os.WriteFile(filepath.Join(s.root, "version"), []byte(version+"\n"), 0o600))
	must(t, os.WriteFile(filepath.Join(s.root, "list.json"), []byte(`[{"name":"local-echo","enabled":true,"disabled_reason":null,"transport":`+transport+`,"startup_timeout_sec":null,"tool_timeout_sec":null,"auth_status":"unsupported"}]`), 0o600))
	must(t, os.WriteFile(filepath.Join(s.root, "get.json"), []byte(`{"name":"local-echo","enabled":true,"disabled_reason":null,"transport":`+transport+`,"enabled_tools":null,"disabled_tools":null,"startup_timeout_sec":null,"tool_timeout_sec":null}`), 0o600))
}

func (s *scan) codexTable(t *testing.T, args string, extra string) {
	s.write(t, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), fmt.Sprintf(`model = "demo"

[mcp_servers.local-echo]
command = %q
args = %s
env_vars = ["TOKEN"]

[mcp_servers.routed]
command = "npx"
args = ["-y", "mcp-remote", "https://example.invalid/mcp"]

[mcp_servers.remote]
url = "https://example.invalid/mcp"
%s`, s.sentinel, args, extra))
}

// fourHosts 写四端个人样本，旁放 Claude 项目项和 Pi 默认目录项。
func (s *scan) fourHosts(t *testing.T) {
	s.write(t, filepath.Join(s.loc.Home, ".claude.json"), `{"mcpServers":{"notes":{"type":"stdio","command":"notes-mcp","args":["--root","/tmp"],"env":{"KEY":"${KEY}"}}},"projects":{"/work":{"mcpServers":{"project-only":{"command":"p"}}}}}`)
	s.codexTable(t, `["--mode", ""]`, "")
	s.write(t, filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "mcp.json"), `{"mcpServers":{"pi-tool":{"command":"pi-mcp","env":{"PI_TOKEN":"${OTHER}"}},"plugin-tool":{"command":"${CLAUDE_PLUGIN_ROOT}/run"}}}`)
	s.write(t, filepath.Join(s.loc.Home, ".pi", "agent", "mcp.json"), `{"mcpServers":{"default-dir":{"command":"x"}}}`)
	s.write(t, filepath.Join(s.loc.Home, ".gemini", "config", "mcp_config.json"), `{"mcpServers":{"stopped":{"command":"g","disabled":true}}}`)
}

func (s *scan) discovery() (mcp.Discovery, mcp.Library) {
	lib := library.New(s.loc, personalconfig.New(s.loc))
	return library.NewDiscovery(s.loc, personalconfig.NewSource(s.loc), lib), lib
}

func (s *scan) calls(t *testing.T) []string {
	raw, err := os.ReadFile(filepath.Join(s.root, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// untouched 核对个人原件、登记和启动哨点均未变化。
func (s *scan) untouched(t *testing.T, registry []byte) {
	t.Helper()
	for path, want := range s.files {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("原件被改动: %s", filepath.Base(path))
		}
	}
	got, err := os.ReadFile(filepath.Join(s.loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json"))
	if registry == nil && !os.IsNotExist(err) || registry != nil && !bytes.Equal(got, registry) {
		t.Fatal("扫描改动了登记")
	}
	if _, err := os.Stat(filepath.Join(s.root, "started")); !os.IsNotExist(err) {
		t.Fatal("服务器被启动")
	}
}

func rows(report mcp.Report) map[string]mcp.SourceRow {
	out := map[string]mcp.SourceRow{}
	for _, row := range report.Rows {
		out[row.Name] = row
	}
	return out
}

func TestDiscoveryPersonalScopeAndCodexDirect(t *testing.T) {
	s := newScan(t)
	s.fourHosts(t)
	discovery, _ := s.discovery()
	report := discovery.Sources(allHosts)

	// S1：只列个人项，Codex 与 Pi 覆盖目录生效，四端都已列出。
	for _, read := range report.Hosts {
		if read.State != mcp.HostListed || read.Problem != nil {
			t.Fatalf("%s 未列出: %+v", read.Host, read)
		}
	}
	got := rows(report)
	names := slices.Sorted(func(yield func(string) bool) {
		for name := range got {
			if !yield(name) {
				return
			}
		}
	})
	if want := []string{"local-echo", "notes", "pi-tool", "plugin-tool", "remote", "routed", "stopped"}; !slices.Equal(names, want) {
		t.Fatalf("列出 %v，应为 %v", names, want)
	}

	// S2：仅已核实的 Codex 个人直连 stdio 可选。
	echo := got["local-echo"]
	if echo.Capability != mcp.Importable || echo.Selection == "" || echo.Transport != "stdio" || echo.Arguments != 2 || echo.References != 1 {
		t.Fatalf("local-echo 未成为可导入行: %+v", echo)
	}
	for name, row := range got {
		if name != "local-echo" && (row.Capability != mcp.ReadOnlySource || row.Selection != "" || row.Reason == nil) {
			t.Fatalf("%s 应只读并给出原因: %+v", name, row)
		}
	}
	if got["routed"].Sources[0].Origin != mcp.RoutedSource || got["plugin-tool"].Sources[0].Origin != mcp.PluginSource || got["stopped"].Sources[0].Enabled {
		t.Fatalf("来源或启停判定错误: %+v %+v %+v", got["routed"], got["plugin-tool"], got["stopped"])
	}
	group, err := discovery.Confirm(echo.Selection)
	link, _ := group.Definition.Link.(definition.Stdio)
	if err != nil || group.Before != nil || len(group.Sources) != 1 || group.Sources[0].Host != personal.Codex || group.Sources[0].Digest == "" ||
		link.Command != s.sentinel || !slices.Equal(link.Args, []string{"--mode", ""}) || len(link.Env) != 1 || link.Env["TOKEN"] != "${TOKEN}" {
		t.Fatalf("复核组未保全定义: %+v %v", group, err)
	}
	if calls := s.calls(t); !slices.Equal(calls, []string{"--version", "mcp list --json", "mcp get local-echo --json"}) {
		t.Fatalf("Codex 查询超出允许范围: %q", calls)
	}
	text := fmt.Sprintf("%+v", report)
	for _, leak := range []string{s.sentinel, "--mode", "${TOKEN}", "${KEY}", "/tmp", group.Sources[0].Digest} {
		if strings.Contains(text, leak) {
			t.Fatalf("视图泄露 %q", leak)
		}
	}
	s.untouched(t, nil)

	// 重扫后旧选择失效。
	again := discovery.Sources(allHosts)
	if _, err := discovery.Confirm(echo.Selection); failure(t, err, mcp.SourceChanged) == nil || rows(again)["local-echo"].Selection == echo.Selection {
		t.Fatal("重扫后旧选择仍可用")
	}
	s.untouched(t, nil)
}

func TestDiscoveryRefusesUnprovenCodex(t *testing.T) {
	for _, c := range []struct {
		name, args, extra, version, readback string
	}{
		{"删末尾空参数", `["--mode"]`, "", "codex-cli 0.180.0", `["--mode",""]`},
		{"读回不一致", `["--mode", ""]`, "", "codex-cli 0.180.0", `["--mode"]`},
		{"版本未核实", `["--mode", ""]`, "", "codex-cli 0.181.0", `["--mode",""]`},
		{"额外行为字段", `["--mode", ""]`, "", "codex-cli 0.180.0", `["--mode",""]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScan(t)
			s.codexTable(t, c.args, c.extra)
			if c.name == "额外行为字段" {
				s.write(t, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), fmt.Sprintf("[mcp_servers.local-echo]\ncommand = %q\nargs = [\"--mode\", \"\"]\nenv_vars = [\"TOKEN\"]\ncwd = \"/srv\"\n", s.sentinel))
			}
			s.codex(t, c.version, c.readback)
			discovery, _ := s.discovery()
			row := rows(discovery.Sources(allHosts))["local-echo"]
			if row.Capability != mcp.ReadOnlySource || row.Selection != "" || row.Reason == nil || row.Reason.Code != mcp.SourceUnverified {
				t.Fatalf("缺证样本可选: %+v", row)
			}
			s.untouched(t, nil)
		})
	}

	t.Run("重复键只阻断 Codex", func(t *testing.T) {
		s := newScan(t)
		s.fourHosts(t)
		s.write(t, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), "[mcp_servers.a]\ncommand = \"x\"\n[mcp_servers.a]\ncommand = \"y\"\n")
		must(t, os.Remove(filepath.Join(s.loc.Home, ".gemini", "config", "mcp_config.json")))
		delete(s.files, filepath.Join(s.loc.Home, ".gemini", "config", "mcp_config.json"))
		discovery, _ := s.discovery()
		report := discovery.Sources(allHosts)
		states := map[mcp.AgentHost]mcp.HostReadState{}
		for _, read := range report.Hosts {
			states[read.Host] = read.State
		}
		if states[personal.Codex] != mcp.HostReadFailed || states[personal.Antigravity] != mcp.HostNotConfigured || states[personal.Claude] != mcp.HostListed || rows(report)["notes"].Name == "" {
			t.Fatalf("单端失败影响其他端: %v", states)
		}
		if len(s.calls(t)) != 0 {
			t.Fatal("坏文件仍触发查询")
		}
		s.untouched(t, nil)
	})
}

func TestDiscoveryKeepsLibraryJudgement(t *testing.T) {
	s := newScan(t)
	discovery, lib := s.discovery()
	save(t, lib, mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{
		Input:    definition.JSONInput(fmt.Sprintf(`{"name":"local-echo","command":%q,"args":["--mode",""],"env":{"TOKEN":"${TOKEN}"}}`, s.sentinel)),
		Assigned: map[mcp.AgentHost]struct{}{personal.Codex: {}},
	}})
	path := filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")
	raw, err := os.ReadFile(path)
	must(t, err)
	s.files[path] = raw
	registry, err := os.ReadFile(filepath.Join(s.loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json"))
	must(t, err)

	// S4/S8：受管入口标 KitMesh 受管，已有登记只读，不重新认领。
	row := rows(discovery.Sources(mcp.PersonalScope{Hosts: []mcp.AgentHost{personal.Codex}}))["local-echo"]
	if len(row.Sources) != 1 || row.Sources[0].Origin != mcp.KitMeshManaged || row.Capability == mcp.Importable || row.Selection != "" {
		t.Fatalf("受管入口被当作新来源: %+v", row)
	}
	s.untouched(t, registry)
}

// reason 取行原因，行可导入时返回空值，便于逐行比较。
func reason(row mcp.SourceRow) mcp.Failure {
	if row.Reason == nil {
		return mcp.Failure{}
	}
	return *row.Reason
}

func TestDiscoveryGroupsConflictsAcrossHosts(t *testing.T) {
	s := newScan(t)
	s.codexTable(t, `["--mode", ""]`, "")
	s.write(t, filepath.Join(s.loc.Home, ".claude.json"), fmt.Sprintf(`{"mcpServers":{"local-echo":{"command":%q,"args":["--other"],"env":{"TOKEN":"${TOKEN}"}},"alias":{"command":%q,"args":["--mode",""]},"a_b":{"command":"ab"}}}`, s.sentinel, s.sentinel))
	s.write(t, filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "mcp.json"), `{"mcpServers":{"a-b":{"command":"ab"}}}`)
	discovery, _ := s.discovery()
	report := discovery.Sources(allHosts)
	got := rows(report)

	// S5：同名异参合为一行，列出两端来源和字段名，整组只读。
	echo := got["local-echo"]
	hosts := []mcp.AgentHost{}
	for _, source := range echo.Sources {
		hosts = append(hosts, source.Host)
	}
	if echo.Capability != mcp.ReadOnlySource || echo.Selection != "" || reason(echo).Code != mcp.NameConflict || reason(echo).Field != "args" ||
		!slices.Equal(hosts, []mcp.AgentHost{personal.Claude, personal.Codex}) {
		t.Fatalf("同名异参未整组只读: %+v", echo)
	}
	// Pi 连字符与下划线等价的两个名字各自只读，异名同连接不归并。
	for _, name := range []string{"a_b", "a-b"} {
		if r := reason(got[name]); r.Code != mcp.NameConflict || got[name].Selection != "" {
			t.Fatalf("%s 未按 Pi 等价名只读: %+v", name, got[name])
		}
	}
	if r := reason(got["alias"]); len(got["alias"].Sources) != 1 || r.Code == mcp.NameConflict {
		t.Fatalf("异名同连接被归并: %+v", got["alias"])
	}
	text := fmt.Sprintf("%+v", report)
	for _, leak := range []string{"--other", "--mode", s.sentinel} {
		if strings.Contains(text, leak) {
			t.Fatalf("冲突说明泄露 %q", leak)
		}
	}
	s.untouched(t, nil)
}

func TestDiscoveryKeepsReferencesAndRefusesPlaintext(t *testing.T) {
	s := newScan(t)
	s.codexTable(t, `["--mode", ""]`, "")
	s.write(t, filepath.Join(s.loc.Home, ".claude.json"), `{"mcpServers":{
		"plain-env":{"command":"a","env":{"COLOR":"blue-secret-value"}},
		"arg-token":{"command":"a","args":["--api-key","sk-live-value"]},
		"arg-template":{"command":"a","args":["{{X}}"]},
		"query":{"type":"http","url":"https://example.invalid/mcp?key=query-value"},
		"header":{"type":"http","url":"https://example.invalid/mcp","headers":{"X-Trace":"header-value"}}
	}}`)
	discovery, _ := s.discovery()
	report := discovery.Sources(allHosts)
	got := rows(report)

	// S7：Codex 的 env_vars 引用原样保留并可导入。
	if echo := got["local-echo"]; echo.Capability != mcp.Importable || echo.References != 1 {
		t.Fatalf("引用未保留: %+v", echo)
	}
	// 明文凭据和未知模板各自只读，并给出改用引用的原因。
	for name, want := range map[string]string{
		"plain-env":    "环境变量含明文值，无法证明不含凭据。",
		"arg-token":    "命令参数可能含凭据。",
		"arg-template": "命令参数含宿主不展开的模板，无法保全。",
		"query":        "地址含用户信息或查询参数，无法证明不含凭据。",
		"header":       "请求头含明文值，无法证明不含凭据。",
	} {
		row := got[name]
		if row.Capability != mcp.ReadOnlySource || row.Selection != "" || reason(row).Code != mcp.SourceUnverified || reason(row).Reason != want || reason(row).Remedy == "" {
			t.Fatalf("%s 未按明文只读: %+v", name, row)
		}
	}
	text := fmt.Sprintf("%+v", report)
	for _, leak := range []string{"blue-secret-value", "sk-live-value", "{{X}}", "query-value", "header-value"} {
		if strings.Contains(text, leak) {
			t.Fatalf("视图泄露 %q", leak)
		}
	}
	s.untouched(t, nil)
}

func TestDiscoveryIsolatesBrokenFiles(t *testing.T) {
	s := newScan(t)
	s.codexTable(t, `["--mode", ""]`, "")
	claude := filepath.Join(s.loc.Home, ".claude.json")
	s.write(t, claude, `{"mcpServers":`)
	s.write(t, filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "mcp.json"), `{"mcpServers":{"bad":"text","ok":{"command":"pi-mcp"}}}`)
	discovery, _ := s.discovery()
	report := discovery.Sources(allHosts)
	states := map[mcp.AgentHost]mcp.HostReadState{}
	for _, read := range report.Hosts {
		states[read.Host] = read.State
	}

	// S6：坏文件只阻断本端，缺文件为未配置，坏入口只阻断本行。
	got := rows(report)
	if states[personal.Claude] != mcp.HostReadFailed || states[personal.Antigravity] != mcp.HostNotConfigured || states[personal.Pi] != mcp.HostListed ||
		got["local-echo"].Capability != mcp.Importable || got["bad"].Capability != mcp.ReadOnlySource || got["ok"].Name == "" {
		t.Fatalf("坏文件影响范围错误: %v %+v", states, got)
	}
	s.untouched(t, nil)

	// 修好后重扫得到新状态，旧选择失效。
	old := got["local-echo"].Selection
	s.write(t, claude, `{"mcpServers":{"fixed":{"command":"c"}}}`)
	again := discovery.Sources(allHosts)
	if rows(again)["fixed"].Name == "" || again.Hosts[0].State != mcp.HostListed {
		t.Fatalf("重扫未读到修复: %+v", again.Hosts)
	}
	if _, err := discovery.Confirm(old); failure(t, err, mcp.SourceChanged) == nil {
		t.Fatal("重扫后旧选择仍可用")
	}
}

func TestDiscoveryMarksDriftedEntry(t *testing.T) {
	s := newScan(t)
	discovery, lib := s.discovery()
	save(t, lib, mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{
		Input:    definition.JSONInput(fmt.Sprintf(`{"name":"local-echo","command":%q,"args":["--mode",""],"env":{"TOKEN":"${TOKEN}"}}`, s.sentinel)),
		Assigned: map[mcp.AgentHost]struct{}{personal.Codex: {}},
	}})
	path := filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")
	raw, err := os.ReadFile(path)
	must(t, err)
	s.write(t, path, strings.Replace(string(raw), `"--mode"`, `"--drift"`, 1))
	registry, err := os.ReadFile(filepath.Join(s.loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json"))
	must(t, err)

	// S4：外改的受管入口标为漂移，不当作新来源。
	row := rows(discovery.Sources(mcp.PersonalScope{Hosts: []mcp.AgentHost{personal.Codex}}))["local-echo"]
	if len(row.Sources) != 1 || row.Sources[0].Origin != mcp.KitMeshDrifted || row.Capability == mcp.Importable || row.Selection != "" {
		t.Fatalf("漂移入口判定错误: %+v", row)
	}
	s.untouched(t, registry)
}
