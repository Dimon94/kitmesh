package panel_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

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

func waitFor(t *testing.T, view *ui.Tester, ready func() bool) {
	t.Helper()
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
		view.Frame()
		if ready() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("等待面板更新超时")
}

func waitText(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	waitFor(t, view, func() bool { return view.HasText(label) })
}

func waitEditReady(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	waitFor(t, view, func() bool { return panel.EditReady(view, label) })
}

func waitEditorIdle(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	waitFor(t, view, func() bool {
		cancel, ok := view.AccessByRole(ui.RoleButton, "取消")
		return ok && !cancel.Disabled && view.HasText(label)
	})
}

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
	waitText(t, view, "还没有服务器")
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
	waitEditorIdle(t, view, "命令为空")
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
	waitEditReady(t, view, "编辑 echo")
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
	const badCommand = `echo "`
	click("命令")
	view.Key(ui.Cmd, ui.KeyA)
	view.Type(badCommand)
	click("保存")
	const message = "命令为空或引号未闭合。请填写命令并补齐引号。"
	waitEditorIdle(t, view, message)
	field, ok := view.AccessByRole(ui.RoleTextField, "命令")
	if !ok || field.Value != badCommand || !field.Invalid || !slices.Equal(field.ErrorMessage, []string{message}) || !field.Focused {
		t.Fatalf("保存被拒后命令框 value=%q invalid=%t error=%q focused=%t", field.Value, field.Invalid, field.ErrorMessage, field.Focused)
	}
	view.Key(ui.Cmd, ui.KeyA)
	view.SetClipboard(line)
	view.Key(ui.Cmd, ui.KeyV)
	click("名称")
	view.Key(ui.Cmd, ui.KeyA)
	view.Type("green")
	click("移除")
	click("取消移除")
	if read().Entries[0].Server.Name != "echo" {
		t.Fatal("取消移除改变了原登记")
	}
	click("保存")
	waitEditReady(t, view, "编辑 green")
	server := check("green")
	if server.ID != id || server.Name != "green" || server.Link.(definition.Stdio).Env["MODE"] != "${TEST_MODE}" {
		t.Fatal("编辑丢失草稿、身份、参数边界或引用")
	}
	click("编辑 green")
	click("启用 green")
	waitEditorIdle(t, view, "状态 · 已暂停")
	if read().Entries[0].Server.Enabled {
		t.Fatal("暂停未生效")
	}
	click("取消")
	if !view.HasText("已暂停") {
		t.Fatal("暂停后列表副标题未展示已暂停")
	}
	if !view.Checked("分配给 Claude Code · green") {
		t.Fatal("暂停应保留分配")
	}
	click("分配给 Claude Code · green")
	waitFor(t, view, func() bool { return !view.Checked("分配给 Claude Code · green") })
	click("编辑 green")
	click("启用 green")
	waitEditorIdle(t, view, "状态 · 已启用")
	click("取消")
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
	waitText(t, view, "重新确认")
	if state := read(); len(state.Entries) != 1 || state.Entries[0].Hosts[personal.Claude].State != mcp.Managed || state.Pending != nil {
		t.Fatal("旧确认移除了随后分配的个人入口或留下待办")
	}
	if !view.HasText("重新确认") {
		t.Fatal("未提示重新核对并确认")
	}
	click("取消")
	click("重新核对")
	waitFor(t, view, func() bool { b, ok := view.AccessByRole(ui.RoleButton, "添加服务器"); return ok && !b.Disabled })
	click("编辑 green")
	click("移除")
	if !view.HasText("资源库登记和 Claude Code 个人入口") {
		t.Fatal("新确认未披露个人入口")
	}
	click("确认移除")
	waitText(t, view, "还没有服务器")
	if len(read().Entries) != 0 {
		t.Fatal("确认移除后仍有登记")
	}
	click("恢复到上次写入前")
	click("确认恢复")
	waitText(t, view, "编辑 green")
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
			waitText(t, view, "编辑 demo")
			save(mcp.Change{Kind: mcp.Edit, ServerID: old.Server.ID, Before: &old, Draft: mcp.Draft{Input: definition.FormInput{Name: "other", CommandLine: "printf new"}}})
			before := save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "demo", CommandLine: "echo replacement"}}})
			label := "分配给 Claude Code · "
			if kind == mcp.Pause || kind == mcp.Resume {
				if err := view.Click("编辑 demo"); err != nil {
					t.Fatal(err)
				}
				label = "启用 "
			}
			if err := view.Click(label + "demo"); err != nil {
				t.Fatal(err)
			}
			waitText(t, view, "登记或操作已改变")
			if got, err := other.Read(); err != nil || !reflect.DeepEqual(got, before) {
				t.Fatal("旧行操作改变了最新登记、个人入口或待办")
			}
			if !view.HasText("登记或操作已改变") || !view.HasText("重新核对") {
				t.Fatal("缺少登记变化原因或重新核对提示")
			}
			if kind == mcp.Pause || kind == mcp.Resume {
				if err := view.Click("取消"); err != nil {
					t.Fatal(err)
				}
			}
			if err := view.Click("重新核对"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, view, func() bool { b, ok := view.AccessByRole(ui.RoleButton, "添加服务器"); return ok && !b.Disabled })
			if kind == mcp.Pause || kind == mcp.Resume {
				if err := view.Click("编辑 other"); err != nil {
					t.Fatal(err)
				}
			}
			if err := view.Click(label + "other"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, view, func() bool {
				if kind == mcp.Pause {
					return view.HasText("状态 · 已暂停")
				}
				if kind == mcp.Resume {
					return view.HasText("状态 · 已启用")
				}
				return view.Checked(label+"other") == (kind == mcp.Assign)
			})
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
	waitText(t, view, "还没有服务器")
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
	waitEditReady(t, view, "编辑 docs")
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
	waitEditReady(t, view, "编辑 renamed")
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
	waitText(t, view, "重新核对")
	if field, ok := view.AccessByRole(ui.RoleTextField, raw); !ok || field.Value != stale || !view.HasText("重新核对") {
		t.Fatal("撤回后旧稿或修正提示丢失")
	}
	if after, err := api.Reload(); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("旧稿覆盖了新分配或留下待办")
	}
}

func TestControllerAndViewWith(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	ctrl := panel.NewController()
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			panel.ViewWith(loc, ctrl)
		})
	}, 860, 620)
	defer view.Close()
	waitText(t, view, "还没有服务器")

	if view.HasText("资源库中") || view.HasText("点宿主名称分配或撤回") {
		t.Fatal("ViewWith 挂入主窗时不应渲染旧标题与常驻说明")
	}
	if _, ok := view.Find("添加服务器"); ok {
		t.Fatal("ViewWith 不应渲染重复顶栏按钮")
	}
	if ctrl.Count.Peek() != 0 {
		t.Fatalf("空库 Count 应为 0，得到 %d", ctrl.Count.Peek())
	}

	ctrl.OpenCreate()
	view.Frame()
	if err := view.Click("名称"); err != nil {
		t.Fatal(err)
	}
	view.Type("filesystem")
	if err := view.Click("命令"); err != nil {
		t.Fatal(err)
	}
	view.Type("fs-mcp --root /data")
	if err := view.Click("添加"); err != nil {
		t.Fatal(err)
	}
	waitEditReady(t, view, "编辑 filesystem")

	ctrl.OpenCreate()
	view.Frame()
	if err := view.Click("名称"); err != nil {
		t.Fatal(err)
	}
	view.Type("github")
	if err := view.Click("HTTP"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("服务器地址"); err != nil {
		t.Fatal(err)
	}
	view.Type("https://api.github.invalid/mcp")
	if err := view.Click("添加"); err != nil {
		t.Fatal(err)
	}
	waitEditReady(t, view, "编辑 github")

	if ctrl.Count.Peek() != 2 {
		t.Fatalf("添加两台后 Count 应为 2，得到 %d", ctrl.Count.Peek())
	}
	if !view.HasText("本机命令") || !view.HasText("远程地址 · HTTP") {
		t.Fatal("紧凑行缺少本机命令或远程地址副标题")
	}

	// 按名称、命令、地址过滤
	hasRow := func(name string) bool {
		_, ok := view.Find("编辑 " + name)
		return ok
	}
	ctrl.Query.Set("fs-mcp")
	view.Frame()
	if !hasRow("filesystem") || hasRow("github") {
		t.Fatal("按命令过滤结果不符")
	}
	ctrl.Query.Set("github.invalid")
	view.Frame()
	if !hasRow("github") || hasRow("filesystem") {
		t.Fatal("按远程地址过滤结果不符")
	}
	ctrl.Query.Set("no-such-server")
	view.Frame()
	if !view.HasText("没有匹配的服务器。") {
		t.Fatal("无匹配时未显示空搜索提示")
	}
	ctrl.Query.Set("")
	view.Frame()
	if !hasRow("filesystem") || !hasRow("github") {
		t.Fatal("清空搜索后未恢复全部行")
	}

	// 详情内暂停开关同步列表副标题
	if err := view.Click("编辑 github"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("启用 github"); err != nil {
		t.Fatal(err)
	}
	waitEditorIdle(t, view, "状态 · 已暂停")
	if err := view.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if !view.HasText("已暂停") {
		t.Fatal("详情内暂停后列表副标题未同步已暂停")
	}

	// 外部新增后 Reload 同步列表与 Count
	other := library.New(loc, projection.New(loc))
	if _, err := other.Save(mcp.Change{
		Kind:  mcp.Add,
		Draft: mcp.Draft{Input: definition.FormInput{Name: "postgres", CommandLine: "pg-mcp"}},
	}); err != nil {
		t.Fatal(err)
	}
	ctrl.Reload()
	waitText(t, view, "postgres")
	view.Frame()
	if ctrl.Count.Peek() != 3 || !view.HasText("postgres") {
		t.Fatalf("Reload 未同步外部新增，Count=%d", ctrl.Count.Peek())
	}
}

func TestImportFromExistingConfig(t *testing.T) {
	loc := testkit.New(t)
	bin := t.TempDir()
	source := filepath.Join(bin, "main.go")
	// 沙箱只允许执行 Codex 本体，替身编译为独立二进制。
	testkit.Write(t, source, `package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	const row = "{\"name\":\"imported\",\"enabled\":true,\"transport\":{\"type\":\"stdio\",\"command\":\"demo-cmd\",\"args\":[\"--flag\"]}}"
	switch strings.Join(os.Args[1:], " ") {
	case "--version":
		fmt.Println("codex-cli 0.180.0")
	case "mcp list --json":
		fmt.Println("[" + row + "]")
	case "mcp get imported --json":
		fmt.Println(row)
	default:
		os.Exit(1)
	}
}
`)
	build := exec.CommandContext(t.Context(), filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", filepath.Join(bin, "codex"), source)
	build.Env = append(os.Environ(), "GOFLAGS=", "GO111MODULE=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建假 Codex 失败: %v\n%s", err, out)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", loc.Home)
	t.Chdir(t.TempDir())
	codexPath := filepath.Join(loc.Home, ".codex", "config.toml")
	t.Setenv("CODEX_HOME", filepath.Dir(codexPath))
	if err := os.MkdirAll(filepath.Dir(codexPath), 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte("[mcp_servers.imported]\ncommand = \"demo-cmd\"\nargs = [\"--flag\"]\n")
	if err := os.WriteFile(codexPath, raw, 0600); err != nil {
		t.Fatal(err)
	}

	ctrl := panel.NewController()
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			panel.ViewWith(loc, ctrl)
		})
	}, 860, 620)
	defer view.Close()
	waitText(t, view, "还没有服务器")

	ctrl.OpenCreate()
	view.Frame()
	if err := view.Click("从已有配置导入"); err != nil {
		t.Fatal(err)
	}
	waitText(t, view, "imported")
	if !view.HasText("imported") {
		t.Fatal("导入列表未展示已有个人配置")
	}
	if err := view.Click("导入"); err != nil {
		t.Fatal(err)
	}
	waitText(t, view, "已导入 imported")
	if err := view.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	if ctrl.Count.Peek() != 1 || !view.HasText("imported") {
		t.Fatalf("导入后列表或 Count 未更新，Count=%d", ctrl.Count.Peek())
	}
	after, err := os.ReadFile(codexPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(raw) {
		t.Fatal("导入不应改写宿主配置文件")
	}
}

func TestControllerLeaveCancelsInFlightTest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix sleep command")
	}
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	other := library.New(loc, projection.New(loc))
	if _, err := other.Save(mcp.Change{
		Kind:  mcp.Add,
		Draft: mcp.Draft{Input: definition.FormInput{Name: "slow", CommandLine: "/bin/sh -c \"sleep 30\""}},
	}); err != nil {
		t.Fatal(err)
	}

	ctrl := panel.NewController()
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			panel.ViewWith(loc, ctrl)
		})
	}, 860, 620)
	defer view.Close()
	waitText(t, view, "编辑 slow")

	if err := view.Click("编辑 slow"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("测试连接"); err != nil {
		t.Fatal(err)
	}
	// 延迟 110ms 让后台轮询协程多轮执行，验证 -race 零竞态。
	time.Sleep(110 * time.Millisecond)
	view.Frame()
	ctrl.Leave()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		view.Frame()
		if view.HasText("测试已取消") {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("Leave 取消后未自动同步终态「测试已取消」")
}

func TestZeroValueControllerSafe(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	ctrl := &panel.Controller{}
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			panel.ViewWith(loc, ctrl)
		})
	}, 860, 620)
	defer view.Close()
	waitText(t, view, "还没有服务器")

	if ctrl.Query == nil || ctrl.Count == nil || ctrl.Reloading == nil {
		t.Fatal("零值 Controller 未自动初始化 Query/Count 信号")
	}
	if ctrl.Count.Peek() != 0 {
		t.Fatalf("空库 Count 应为 0，得到 %d", ctrl.Count.Peek())
	}
	ctrl.OpenCreate()
	view.Frame()
	if !view.HasText("新的 MCP 服务器") {
		t.Fatal("零值 Controller 无法打开新建表单")
	}
}

func TestStandaloneToolbarKeepsCreateDisabledDuringPending(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	// 外部同名占用触发添加待办。
	if err := os.WriteFile(filepath.Join(loc.Home, ".claude.json"),
		[]byte(`{"mcpServers":{"taken":{"command":"other"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	other := library.New(loc, projection.New(loc))
	_, _ = other.Save(mcp.Change{
		Kind: mcp.Add,
		Draft: mcp.Draft{
			Input:    definition.FormInput{Name: "taken", CommandLine: "echo hi"},
			Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}},
		},
	})

	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			panel.View(loc)
		})
	}, 860, 620)
	defer view.Close()
	waitText(t, view, "添加未完成")

	if _, ok := view.Find("添加服务器"); !ok {
		t.Fatal("待办态独立顶栏不应隐藏 mcp-create 按钮")
	}
	if acc, ok := view.AccessByRole(ui.RoleButton, "添加服务器"); !ok || !acc.Disabled {
		t.Fatal("待办态 mcp-create 按钮应处于禁用状态")
	}
}

func TestViewWithNoSignalWriteDuringBuild(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	other := library.New(loc, projection.New(loc))
	if _, err := other.Save(mcp.Change{
		Kind:  mcp.Add,
		Draft: mcp.Draft{Input: definition.FormInput{Name: "preloaded", CommandLine: "echo ok"}},
	}); err != nil {
		t.Fatal(err)
	}

	ctrl := panel.NewController()
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			panel.ViewWith(loc, ctrl)
		})
	}, 860, 620)
	defer view.Close()
	waitText(t, view, "编辑 preloaded")

	if writes := view.OwnedWrites(); len(writes) > 0 {
		t.Fatalf("构建期不应写入外部信号: %v", writes)
	}
	view.Frame()
	if ctrl.Count.Peek() != 1 {
		t.Fatalf("构建后 Count 应同步为 1，得到 %d", ctrl.Count.Peek())
	}
}

func TestHostNameConflictExposesPendingActions(t *testing.T) {
	loc := testkit.New(t)
	t.Setenv("HOME", loc.Home)
	path := filepath.Join(loc.Home, ".claude.json")
	testkit.Write(t, path, `{"mcpServers":{"taken":{"command":"echo","args":["hi"]}}}`)
	lib := library.New(loc, projection.New(loc))
	_, err := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{
		Input:    definition.FormInput{Name: "demo", CommandLine: "echo hi"},
		Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { panel.View(loc) })
	}, 860, 620)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	waitEditReady(t, view, "编辑 demo")
	click("添加服务器")
	click("命令")
	view.Type("echo hi")
	click("名称")
	view.Type("demo")
	click("添加")
	waitEditorIdle(t, view, "资源库中已有同名服务器。请换一个名称。")
	if field, ok := view.AccessByRole(ui.RoleTextField, "名称"); !ok || field.Value != "demo" {
		t.Fatal("库内重名未保留草稿")
	}
	for _, submit := range []string{"添加", "保存"} {
		if submit == "保存" {
			click("编辑 demo")
		}
		click("名称")
		view.Key(ui.Cmd, ui.KeyA)
		view.Type("taken")
		click(submit)
		waitFor(t, view, func() bool {
			_, editing := view.AccessByRole(ui.RoleTextField, "名称")
			return !editing && panel.EditReady(view, "取消操作") && panel.EditReady(view, "重试 · Claude Code")
		})
		waitText(t, view, "个人配置已有同名入口。换用空闲名称，或先在宿主中处理冲突。")
		if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
			t.Fatal("宿主同名冲突覆盖了个人配置")
		}
		click("取消操作")
		waitEditReady(t, view, "编辑 demo")
	}
}
