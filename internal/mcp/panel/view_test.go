package panel_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/panel"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestViewManagesPersonalEntry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Run("WindowsDrive", func(t *testing.T) {
			managePersonalEntry(t, `C:\tools\echo.exe D:\data\file ""`, `C:\tools\echo.exe`, []string{`D:\data\file`, ""})
		})
		t.Run("WindowsSpaces", func(t *testing.T) {
			managePersonalEntry(t, `"C:\Program Files\echo.exe" "D:\blue sky\" "say ""hi""" ""`,
				`C:\Program Files\echo.exe`, []string{`D:\blue sky\`, `say "hi"`, ""})
		})
		t.Run("WindowsUNC", func(t *testing.T) {
			managePersonalEntry(t, `\\host\share\echo.exe \\host\data\ ""`, `\\host\share\echo.exe`, []string{`\\host\data\`, ""})
		})
	} else {
		t.Run("Escapes", func(t *testing.T) {
			managePersonalEntry(t, `sample "a\\b\"c" ""`, "sample", []string{`a\b"c`, ""})
		})
	}
	managePersonalEntry(t, `sample "blue sky" ""`, "sample", []string{"blue sky", ""})
}

func managePersonalEntry(t *testing.T, line, command string, args []string) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	t.Setenv("HOME", loc.Home)
	t.Setenv("CFFIXED_USER_HOME", loc.Home)
	t.Setenv("XDG_CONFIG_HOME", loc.ConfigDir)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(loc.Home, ".claude"))
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { panel.View(loc) })
	}, 860, 620)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		if view.Click(label) != nil {
			t.Fatalf("无法点击 %s", label)
		}
	}
	read := func() mcp.Snapshot {
		t.Helper()
		state, err := panel.New(library.New(loc, projection.New(loc))).Reload()
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	click("添加服务器")
	if !view.Checked("Claude Code · 个人") {
		t.Fatal("新建时未勾选个人分配")
	}
	click("名称")
	view.Type("echo")
	click("添加")
	if _, ok := view.Find("命令为空或引号未闭合。请填写命令并补齐引号。"); !ok {
		t.Fatal("缺少命令错误提示")
	}
	click("命令")
	view.SetClipboard(line)
	view.Key(ui.Cmd, ui.KeyV)
	click("环境变量引用")
	view.Type("MODE=${TEST_MODE}")
	if _, err := os.Stat(filepath.Join(loc.Home, ".claude.json")); !os.IsNotExist(err) || len(read().Entries) != 0 {
		t.Fatal("提交前已有写入")
	}
	click("添加")
	check := func(name string) mcp.LocalServer {
		t.Helper()
		state := read()
		if len(state.Entries) != 1 || state.Entries[0].Hosts[personal.Claude].State != mcp.Managed {
			t.Fatal("未读回受管个人入口")
		}
		server := state.Entries[0].Server
		if server.Link.(definition.Stdio).Command != command || !slices.Equal(server.Link.(definition.Stdio).Args, args) {
			t.Errorf("%s 资源库中的命令或参数与输入不符", name)
		}
		data, err := os.ReadFile(filepath.Join(loc.Home, ".claude.json"))
		if err != nil {
			t.Fatal(err)
		}
		var host struct {
			MCPServers map[string]struct {
				Command string
				Args    []string
			}
		}
		if err := json.Unmarshal(data, &host); err != nil {
			t.Fatal(err)
		}
		entry := host.MCPServers[name]
		if entry.Command != command || !slices.Equal(entry.Args, args) {
			t.Errorf("%s 个人入口中的命令或参数与输入不符", name)
		}
		return server
	}
	id := check("echo").ID
	click("编辑 echo")
	if field, ok := view.AccessByRole(ui.RoleTextField, "命令"); !ok || field.Value != line {
		t.Error("编辑回填改变了命令或参数的写法")
	}
	click("名称")
	view.Key(ui.Cmd, ui.KeyA)
	view.Type("green")
	click("移除")
	click("取消移除")
	if read().Entries[0].Server.Name != "echo" {
		t.Fatal("取消移除改变了原登记")
	}
	click("保存")
	server := check("green")
	if server.ID != id || server.Name != "green" || server.Link.(definition.Stdio).Env["MODE"] != "${TEST_MODE}" {
		t.Fatal("编辑丢失草稿、身份、参数边界或引用")
	}
	click("启用 green")
	if !view.Checked("分配给 Claude Code · green") || read().Entries[0].Server.Enabled {
		t.Fatal("暂停应保留分配")
	}
	click("分配给 Claude Code · green")
	click("启用 green")
	if read().Entries[0].Hosts[personal.Claude].State != mcp.Missing || view.Checked("分配给 Claude Code · green") {
		t.Fatal("恢复错误地重建了已撤回的入口")
	}
	click("编辑 green")
	click("移除")
	if !view.HasText("只移除资源库中的 green") {
		t.Fatal("未说明只移除登记")
	}
	other := library.New(loc, projection.New(loc))
	if _, err := other.Save(mcp.Change{Kind: mcp.Assign, Host: personal.Claude, ServerID: id, Before: &read().Entries[0]}); err != nil {
		t.Fatal(err)
	}
	click("确认移除")
	if state := read(); len(state.Entries) != 1 || state.Entries[0].Hosts[personal.Claude].State != mcp.Managed || state.Pending != nil {
		t.Fatal("旧确认移除了随后分配的个人入口或留下待办")
	}
	if !view.HasText("重新确认") {
		t.Fatal("未提示重新核对并确认")
	}
	click("取消")
	click("重新核对")
	click("编辑 green")
	click("移除")
	if !view.HasText("资源库登记和 Claude Code 个人入口") {
		t.Fatal("新确认未披露个人入口")
	}
	click("确认移除")
	if len(read().Entries) != 0 {
		t.Fatal("确认移除后仍有登记")
	}
	click("恢复到上次写入前")
	click("确认恢复")
	if state := read(); len(state.Entries) != 1 || state.Entries[0].Server.ID != id || state.Entries[0].Hosts[personal.Claude].State != mcp.Managed {
		t.Fatal("未恢复关联的登记和个人入口")
	}
}

func TestStaleRow(t *testing.T) {
	for _, kind := range []mcp.ChangeKind{mcp.Assign, mcp.Resume, mcp.Revoke, mcp.Pause} {
		t.Run(string(kind), func(t *testing.T) {
			loc := testkit.New(t)
			t.Chdir(t.TempDir())
			other := library.New(loc, projection.New(loc))
			save := func(c mcp.Change) mcp.Snapshot {
				t.Helper()
				snapshot, err := other.Save(c)
				if err != nil {
					t.Fatal(err)
				}
				return snapshot
			}
			assigned := map[mcp.AgentHost]struct{}{}
			if kind != mcp.Assign {
				assigned[personal.Claude] = struct{}{}
			}
			old := save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "demo", CommandLine: "echo old"}, Assigned: assigned}}).Entries[0]
			if kind == mcp.Resume {
				old = save(mcp.Change{Kind: mcp.Pause, ServerID: old.Server.ID, Before: &old}).Entries[0]
			}
			view := ui.NewTester(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { panel.View(loc) })
			}, 860, 620)
			defer view.Close()
			save(mcp.Change{Kind: mcp.Edit, ServerID: old.Server.ID, Before: &old, Draft: mcp.Draft{Input: definition.FormInput{Name: "other", CommandLine: "printf new"}}})
			before := save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "demo", CommandLine: "echo replacement"}}})
			label := "分配给 Claude Code · "
			if kind == mcp.Pause || kind == mcp.Resume {
				label = "启用 "
			}
			if err := view.Click(label + "demo"); err != nil {
				t.Fatal(err)
			}
			if got, err := other.Read(); err != nil || !reflect.DeepEqual(got, before) {
				t.Fatal("旧行操作改变了最新登记、个人入口或待办")
			}
			if !view.HasText("登记或操作已改变") || !view.HasText("请点「重新核对」") {
				t.Fatal("缺少登记变化原因或重新核对提示")
			}
			if err := view.Click("重新核对"); err != nil {
				t.Fatal(err)
			}
			if err := view.Click(label + "other"); err != nil {
				t.Fatal(err)
			}
			got, err := other.Read()
			if err != nil || got.Pending != nil || len(got.Entries) != 2 || !reflect.DeepEqual(got.Entries[1], before.Entries[1]) {
				t.Fatal("重新核对后操作失败或改变了同名新条目")
			}
			row := got.Entries[0]
			if row.Server.ID != old.Server.ID || row.Server.Enabled != (kind != mcp.Pause) ||
				(len(row.Server.Assignments) == 1) != (kind != mcp.Revoke) ||
				(row.Hosts[personal.Claude].State == mcp.Managed) != (kind == mcp.Assign || kind == mcp.Resume) {
				t.Fatal("重新核对后的操作未正确更新原条目和个人入口")
			}
		})
	}
}

func TestEditorSwitchAndSave(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { panel.View(loc) })
	}, 420, 510)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	paste := func(label, value string) {
		t.Helper()
		click(label)
		view.Key(ui.Cmd, ui.KeyA)
		view.SetClipboard(value)
		view.Key(ui.Cmd, ui.KeyV)
	}
	api := panel.New(library.New(loc, projection.New(loc)))
	click("添加服务器")
	click("JSON")
	const raw = "单台服务器配置"
	paste(raw, `{"name":"docs","type":"http","url":"http://","timeout":1000}`)
	click("表单")
	if field, ok := view.AccessByRole(ui.RoleTextField, raw); !ok || !field.Focused || !field.Invalid || len(field.ErrorMessage) != 1 || !view.Checked("JSON") {
		t.Fatal("无效地址未留在 JSON")
	}
	paste(raw, `{"name":"docs","type":"http","url":"http://127.0.0.1/mcp","headers":{"Authorization":"Bearer ${KEY}"},"notes":"a\nb","timeout":1000,"x":{"n":9007199254740993}}`)
	click("表单")
	if !view.Checked("HTTP") {
		t.Fatal("HTTP 未回填")
	}
	click("本地命令")
	view.Key(0, ui.KeyRight)
	if !view.Checked("HTTP") {
		t.Fatal("方向键未切换传输")
	}
	click("本地命令")
	paste("命令", "demo")
	click("SSE（旧版）")
	paste("服务器地址", "http://127.0.0.1/events")
	click("JSON")
	click("添加")
	state, err := api.Reload()
	if err != nil || len(state.Entries) != 1 {
		t.Fatalf("未保存单条定义 %v", err)
	}
	got := state.Entries[0].Server
	link, ok := got.Link.(definition.SSE)
	if !ok || link.URL != "http://127.0.0.1/events" || link.Headers["Authorization"] != "Bearer ${KEY}" ||
		got.Notes != "a\nb" || got.TimeoutMS == nil || *got.TimeoutMS != 1000 || !strings.Contains(string(got.Extra["x"]), "9007199254740993") || state.Entries[0].Hosts[personal.Claude].State != mcp.Managed {
		t.Fatal("切换连接时丢失定义或分配")
	}
	click("编辑 docs")
	click("JSON")
	paste(raw, `{"name":"renamed","command":"demo","env":{"K":"a\nb"}}`)
	click("表单")
	if !view.Focused(raw) {
		t.Fatal("多行值未留在 JSON")
	}
	click("保存")
	click("编辑 renamed")
	if !view.Checked("JSON") {
		t.Fatal("不可无损转表单的登记需要用 JSON 重开")
	}
	updated, err := api.Reload()
	if err != nil || updated.Entries[0].Server.ID != got.ID || updated.Entries[0].Server.Link.(definition.Stdio).Env["K"] != "a\nb" {
		t.Fatal("编辑后丢失身份或环境值")
	}
	const stale = `{"name":"stale","command":"demo"}`
	paste(raw, stale)
	entry := updated.Entries[0]
	other := library.New(loc, projection.New(loc))
	before, err := other.Save(mcp.Change{Kind: mcp.Revoke, ServerID: got.ID, Host: personal.Claude, Before: &entry})
	if err != nil {
		t.Fatal(err)
	}
	click("保存")
	if field, ok := view.AccessByRole(ui.RoleTextField, raw); !ok || field.Value != stale || !view.HasText("重新核对") {
		t.Fatal("撤回后旧稿或修正提示丢失")
	}
	if after, err := api.Reload(); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("旧稿覆盖了新分配或留下待办")
	}
}
