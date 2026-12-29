package panel_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/panel"
	"github.com/Dimon94/kitmesh/internal/testkit"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSources(t *testing.T) {
	loc := testkit.New(t)
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "codex"), "testdata/codex.go").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", loc.Home)
	t.Setenv("CODEX_HOME", bin)
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var table string
	var rows []string
	for _, name := range []string{"local-echo", "second-echo"} {
		table += fmt.Sprintf("[mcp_servers.%s]\ncommand = \"sample\"\nargs = [\"--mode\", \"\"]\nenv_vars = [\"SAMPLE_REF\"]\n", name)
		rows = append(rows, fmt.Sprintf(`{"name":%q,"enabled":true,"disabled_reason":null,"transport":{"type":"stdio","command":"sample","args":["--mode",""],"env_vars":["SAMPLE_REF"]}}`, name))
	}
	config := filepath.Join(bin, "config.toml")
	list := filepath.Join(bin, "list.json")
	write(config, table)
	write(list, "["+strings.Join(rows, ",")+"]")
	write(filepath.Join(loc.Home, ".claude.json"), `{"mcpServers":{"blocked":{"command":"demo","env":{"COLOR":"hidden-value"}}}}`)
	api := panel.NewSources(loc)
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { panel.View(loc) })
	}, 860, 740)
	defer view.Close()
	click := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if err := view.Click(label); err != nil {
				t.Fatalf("无法点击 %s: %v", label, err)
			}
		}
	}
	has := func(label string) {
		t.Helper()
		if !view.HasText(label) {
			t.Fatalf("未显示 %s", label)
		}
	}
	has("添加服务器")
	click("Agent 中已有")
	has("blocked · 只读")
	if _, ok := view.Find("选择 blocked"); ok {
		t.Fatal("受限行可选")
	}
	click("选择 local-echo", "重新扫描")
	if view.Checked("选择 local-echo") {
		t.Fatal("重扫保留旧选择")
	}
	if b, ok := view.AccessByRole(ui.RoleButton, "核对所选"); !ok || !b.Disabled {
		t.Fatal("零选择仍可核对")
	}
	click("选择 second-echo", "选择 local-echo", "核对所选")
	registry := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
	if err := os.MkdirAll(filepath.Dir(registry), 0700); err != nil {
		t.Fatal(err)
	}
	write(registry, "{")
	click("仅复制定义")
	has("local-echo · 未复制 · 无法读取 MCP 资源库。")
	has("second-echo · 未执行")
	if err := os.Remove(registry); err != nil {
		t.Fatal(err)
	}
	click("重新扫描", "选择 local-echo", "核对所选")
	has("local-echo · Codex · 个人直连 · stdio · 参数 2 · 引用 1")
	for _, value := range []string{"hidden-value", "SAMPLE_REF", "--mode"} {
		if view.HasText(value) {
			t.Fatal("界面泄漏定义值")
		}
	}
	click("取消")
	click("核对所选")
	view.Key(0, ui.KeyEscape)
	if snap, err := api.Reload(); err != nil || len(snap.Entries) != 0 {
		t.Fatal("取消或关闭后出现登记")
	}
	click("选择 second-echo", "核对所选")
	write(list, "["+rows[0]+"]")
	click("仅复制定义")
	snap, err := api.Reload()
	if err != nil || len(snap.Entries) != 1 || snap.LastWrite != nil || snap.Pending != nil {
		t.Fatal("未保留首组或产生额外写入")
	}
	server := snap.Entries[0].Server
	if server.Name != "local-echo" || server.ID == "" || len(server.Assignments) != 0 || !slices.Equal(server.Link.(definition.Stdio).Args, []string{"--mode", ""}) {
		t.Fatal("登记信息不符")
	}
	has("local-echo · 已新增 · " + server.ID + "\nsecond-echo · 未复制")
	click("资源库中")
	has("仅在资源库")
	click("Agent 中已有")
	has("local-echo · 已在库中")
	has("second-echo · 只读")
	if raw, err := os.ReadFile(config); err != nil || string(raw) != table {
		t.Fatal("宿主原件变化")
	}
	write(list, "["+strings.Join(rows, ",")+"]")
	click("重新扫描", "选择 second-echo", "核对所选")
	report := api.Sources()
	result, err := api.Import(mcp.ConfirmedGroup{Selection: report.Rows[2].Selection})
	if err != nil || result.Status != mcp.Created {
		t.Fatal("第二窗口登记失败")
	}
	click("仅复制定义")
	has("second-echo · 已在库中 · " + result.ServerID)
	click("资源库中", "分配给 Codex · local-echo")
	has("Codex · local-echo · 尚未写入")
	if edit, ok := view.AccessByRole(ui.RoleButton, "编辑 local-echo"); !ok || !edit.Disabled {
		t.Fatal("占位待办期间仍可编辑")
	}
	click("取消操作")
	cleared, err := api.Reload()
	if err != nil || cleared.Pending != nil || len(cleared.Entries) != 2 || len(cleared.Entries[0].Server.Assignments) != 0 {
		t.Fatal("取消后仍有待办或分配")
	}
	click("编辑 local-echo", "移除", "确认移除")
	remaining, err := api.Reload()
	if err != nil || len(remaining.Entries) != 1 || remaining.Entries[0].Server.ID != result.ServerID {
		t.Fatal("未单独移除本组登记")
	}
	if raw, err := os.ReadFile(config); err != nil || string(raw) != table {
		t.Fatal("分配、取消或移除改写了宿主原件")
	}
}
