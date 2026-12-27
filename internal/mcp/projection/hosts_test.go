package projection

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestFourHostProjection(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	t.Setenv("HOME", loc.Home)
	t.Setenv("CODEX_HOME", filepath.Join(loc.Home, "codex-override"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(loc.Home, "pi-override"))
	host := New(loc)
	type sample struct {
		id           personal.Host
		path, before string
		arguments    string
		reference    string
		field        string
	}
	samples := []sample{
		{personal.Claude, ".claude.json", `{"projects":{"fixture":{}},"mcpServers":{"other":{"x":1}}}`, `["blue sky",""]`, "${Other}", `"env":{"MODE":"${Other}"}`},
		{personal.Codex, "codex-override/config.toml", "# keep\n[projects.\"/fixture\"]\ntrust_level = 'trusted'\n[mcp_servers.other]\nurl = 'https://example.invalid'\n", `["blue sky",""]`, "${MODE}", `env_vars = ["MODE"]`},
		{personal.Pi, "pi-override/mcp.json", `{"plugins":{"fixture":true},"mcpServers":{"other":{"x":1}}}`, `["blue sky",""]`, "${Other}", `"env":{"MODE":"${Other}"}`},
		{personal.Antigravity, ".gemini/config/mcp_config.json", `{"permissions":{"fixture":true},"mcpServers":{"other":{"disabled":true}}}`, `["blue sky",""]`, "", `"command":"never-start"`},
	}
	before := map[string]string{}
	for _, s := range samples {
		path := filepath.Join(loc.Home, s.path)
		testkit.Write(t, path, s.before)
		before[path] = s.before
	}
	for _, s := range samples {
		t.Run(string(s.id), func(t *testing.T) {
			path := filepath.Join(loc.Home, s.path)
			target := mcp.PersonalTarget{Host: s.id, ServerID: "A", Name: "demo", Operation: mcp.OperationID{ID: "original"}}
			link := definition.Stdio{Command: "never-start", Args: []string{"blue sky", ""}}
			if s.reference != "" {
				link.Env = map[string]string{"MODE": s.reference}
			}
			server := mcp.LocalServer{ID: target.ServerID, Definition: definition.Definition{Name: target.Name, Link: link}}
			fact, err := host.Apply(mcp.PersonalChange{Target: target, Desired: &server})
			if err != nil || fact.Evidence != mcp.Written || fact.Target.Host != s.id || fact.State != mcp.Managed {
				t.Fatalf("个人入口未写入，%+v %v", fact, err)
			}
			written := read(t, path)
			if !strings.Contains(written, s.arguments) || !strings.Contains(written, s.field) || !strings.Contains(written, "other") {
				t.Fatal("宿主格式、参数或邻项不符")
			}
			if s.id == personal.Codex && !strings.Contains(written, s.before) {
				t.Fatal("Codex 项目表、注释或邻项改变")
			}
			for other, data := range before {
				if other != path && read(t, other) != data {
					t.Fatal("写入改变了无关宿主")
				}
			}
			probe := target
			probe.Operation = mcp.OperationID{RestoreOf: target.Operation.ID}
			stage := info(t, path)
			if got, err := New(loc).Inspect(probe); err != nil || got.Evidence != mcp.Written || !os.SameFile(stage, info(t, path)) {
				t.Fatalf("恢复核对未获证或写了宿主，%+v %v", got, err)
			}
			wrong := probe
			for _, other := range samples {
				if other.id != s.id {
					wrong.Host = other.id
					break
				}
			}
			if got, err := New(loc).Inspect(wrong); err == nil || got.Evidence != mcp.WriteUnknown {
				t.Fatal("错宿主取得了恢复证据")
			}
			if _, err := host.RestoreLastWrite(s.id, mcp.OperationID{ID: "undo", RestoreOf: "original"}); err != nil || read(t, path) != s.before {
				t.Fatalf("没有精确恢复原文，%v", err)
			}
			target.Operation.ID = "again"
			created, err := host.Apply(mcp.PersonalChange{Target: target, Desired: &server})
			if err != nil || created.Evidence != mcp.Written {
				t.Fatalf("空位重建失败，%v", err)
			}
			created.Target.Operation.ID = "revoke"
			retracted, err := host.Apply(mcp.PersonalChange{Target: created.Target})
			if err != nil || retracted.Evidence != mcp.Written || retracted.State != mcp.Missing {
				t.Fatalf("个人撤回失败，%v", err)
			}
			before[path] = read(t, path)
		})
	}
	for _, rel := range []string{".codex/config.toml", ".pi/agent/mcp.json"} {
		if _, err := os.Stat(filepath.Join(loc.Home, rel)); !os.IsNotExist(err) {
			t.Fatal("目录覆盖仍写入了默认位置")
		}
	}
}

func TestRejectsUnsafeHostChanges(t *testing.T) {
	type scenario struct {
		name string
		host personal.Host
		raw  string
		refs map[string]string
		code mcp.FailureCode
	}
	for _, scenario := range []scenario{
		{"等价名称", personal.Pi, `{"mcpServers":{"demo_name":{"command":"never-start"}}}`, nil, mcp.NameConflict},
		{"重复 JSON 字段", personal.Pi, `{"mcpServers":{"other":{"command":"one","command":"two"}}}`, nil, mcp.ReadFailed},
		{"重复 TOML 字段", personal.Codex, "[mcp_servers.other]\ncommand = 'one'\ncommand = 'two'\n", nil, mcp.ReadFailed},
		{"损坏 TOML 数组", personal.Codex, "items = ['x'\n[mcp_servers.other]\n", nil, mcp.ReadFailed},
		{"异名引用", personal.Codex, "# 原文\n", map[string]string{"MODE": "${Other}"}, mcp.InvalidField},
		{"Antigravity 引用", personal.Antigravity, `{"mcpServers":{}}`, map[string]string{"MODE": "${MODE}"}, mcp.InvalidField},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			loc := testkit.New(t)
			t.Chdir(t.TempDir())
			t.Setenv("CODEX_HOME", filepath.Join(loc.Home, ".codex"))
			t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(loc.Home, ".pi", "agent"))
			hosts := New(loc).(projections)
			p := hosts[scenario.host]
			testkit.Write(t, p.path, scenario.raw)
			original := info(t, p.path)
			target := mcp.PersonalTarget{Host: scenario.host, ServerID: "A", Name: "demo-name", Operation: mcp.OperationID{ID: "new"}}
			server := mcp.LocalServer{ID: target.ServerID, Definition: definition.Definition{Name: target.Name, Link: definition.Stdio{Command: "never-start", Env: scenario.refs}}}
			fact, err := hosts.Apply(mcp.PersonalChange{Target: target, Desired: &server})
			failure, ok := err.(*mcp.Failure)
			if !ok || failure.Code != scenario.code || failure.Path != p.path || fact.Evidence != mcp.NotWritten {
				t.Fatalf("未明确拒绝该宿主，%+v %v", fact, err)
			}
			if !os.SameFile(original, info(t, p.path)) || read(t, p.path) != scenario.raw {
				t.Fatal("拒绝后宿主文件改变")
			}
		})
	}
}

func TestPiReceiptPreflightIsReadOnly(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(loc.Home, ".pi", "agent"))
	hosts := New(loc).(projections)
	p := hosts[personal.Pi]
	target := mcp.PersonalTarget{Host: personal.Pi, ServerID: "A", Name: "one", Operation: mcp.OperationID{ID: "create"}}
	server := mcp.LocalServer{ID: "A", Definition: definition.Definition{Name: "one", Link: definition.Stdio{Command: "never-start"}}}
	got := apply(t, hosts, mcp.PersonalChange{Target: target, Desired: &server})
	probe := target
	probe.Operation = mcp.OperationID{RestoreOf: target.Operation.ID}
	stage := filepath.Join(p.dir, "stage.json")
	originalStage := read(t, stage)
	originalFile := read(t, p.path)
	stageInfo := info(t, stage)
	if f, err := hosts.Inspect(probe); err != nil || f.Evidence != mcp.Written {
		t.Fatalf("无法核对原写入，%v", err)
	}
	replace(t, p.path, originalFile)
	if f, err := hosts.Inspect(probe); err == nil || f.Evidence != mcp.WriteUnknown {
		t.Fatal("同值新文件取得了恢复资格")
	}
	if read(t, stage) != originalStage || !os.SameFile(stageInfo, info(t, stage)) {
		t.Fatal("只读核对改变了阶段")
	}
	t.Run("拒写", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Getuid() == 0 {
			t.Skip("目录模式需要非 root Unix 进程")
		}
		got.Operation = mcp.OperationID{ID: "pause"}
		if err := os.Chmod(filepath.Dir(p.path), 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Dir(p.path), 0700) })
		f, err := hosts.Apply(mcp.PersonalChange{Target: got})
		if failure, ok := err.(*mcp.Failure); !ok || failure.Path != p.path || f.Evidence != mcp.NotWritten || read(t, p.path) != originalFile {
			t.Fatal("Pi 拒写没有保留入口或具体位置")
		}
	})
}

func TestCodexWithdrawLastEntryKeepsFile(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	t.Setenv("CODEX_HOME", filepath.Join(loc.Home, ".codex"))
	hosts := New(loc).(projections)
	target := mcp.PersonalTarget{Host: personal.Codex, ServerID: "A", Name: "demo", Operation: mcp.OperationID{ID: "add"}}
	server := mcp.LocalServer{ID: "A", Definition: definition.Definition{Name: "demo", Link: definition.Stdio{Command: "never-start"}}}
	created := apply(t, hosts, mcp.PersonalChange{Target: target, Desired: &server})
	created.Operation.ID = "remove"
	fact, err := hosts.Apply(mcp.PersonalChange{Target: created})
	if err != nil || fact.Evidence != mcp.Written || fact.State != mcp.Missing {
		t.Fatalf("撤回最后一项未读回缺失，%v", err)
	}
	if raw := read(t, hosts[personal.Codex].path); raw != "" {
		t.Fatal("已撤回最后一项的配置仍有内容")
	}
}
