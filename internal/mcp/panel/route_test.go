package panel_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

type routeUI struct {
	t    *testing.T
	loc  personal.Locations
	lib  mcp.Library
	ctrl *panel.Controller
	view *ui.Tester
	addr string
}

func newRouteUI(t *testing.T, occupied bool) *routeUI {
	loc := testkit.New(t)
	t.Setenv("HOME", loc.Home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	lib := library.New(loc, projection.New(loc))
	before, err := lib.Read()
	if err != nil {
		t.Fatal(err)
	}
	next := before.Route
	next.Port = ln.Addr().(*net.TCPAddr).Port
	if _, err = lib.Save(mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &before.Route, Route: next}); err != nil {
		t.Fatal(err)
	}
	if !occupied {
		ln.Close()
	}
	u := &routeUI{t: t, loc: loc, lib: lib, addr: ln.Addr().String()}
	u.open()
	if occupied {
		u.click("共享路由开关")
		waitText(t, u.view, u.addr+" 已被占用")
		if u.read().Route.On || u.view.Checked("共享路由开关") {
			t.Fatal("端口占用时开启了路由")
		}
		ln.Close()
	}
	return u
}

func (u *routeUI) open() {
	ctrl := panel.NewController()
	view := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { panel.ViewWith(u.loc, ctrl) })
	}, 860, 640)
	u.ctrl, u.view = ctrl, view
	u.t.Cleanup(func() {
		if writes := view.OwnedWrites(); len(writes) > 0 {
			u.t.Errorf("构建时写入 %v", writes)
		}
		ctrl.Shutdown()
		view.Close()
	})
	waitText(u.t, view, "管理路由")
	view.Advance(time.Second)
}
func (u *routeUI) click(label string) {
	u.t.Helper()
	if err := u.view.Click(label); err != nil {
		u.t.Fatalf("%s %v %v", label, err, u.view.Texts())
	}
	u.view.Advance(time.Second)
}
func (u *routeUI) read() mcp.Snapshot {
	u.t.Helper()
	snap, err := u.lib.Read()
	if err != nil {
		u.t.Fatal(err)
	}
	return snap
}
func (u *routeUI) toggle(label string, on bool) {
	u.t.Helper()
	u.click(label)
	waitFor(u.t, u.view, func() bool { return u.view.Checked(label) == on })
}

func TestRoutePanelLifecycle(t *testing.T) {
	u := newRouteUI(t, true)
	u.click("管理路由")
	u.click("重试")
	waitText(t, u.view, "运行中 · "+u.addr)
	waitText(t, u.view, "停用路由后可修改端口")
	u.click("复制配置")
	for _, part := range []string{`[mcp_servers."kitmesh"]`, `"mcpServers"`, `"serverUrl"`, u.addr + mcp.RoutePrefix + "pi"} {
		if !strings.Contains(u.view.Clipboard(), part) {
			t.Fatal("复制配置缺少宿主片段", part, u.view.Clipboard())
		}
	}
	all := map[personal.Host]string{personal.Claude: "Claude Code", personal.Codex: "Codex", personal.Pi: "Pi", personal.Antigravity: "Antigravity"}
	for _, connected := range []bool{true, false} {
		for h, label := range all {
			u.toggle("接入 "+label, connected)
			got := u.read()
			_, ok := got.Route.Connected[h]
			if ok != connected || (got.RouteHosts[h].State == mcp.RouteVerified) != connected {
				t.Fatalf("%s 连接读回不符 %+v", label, got.RouteHosts)
			}
			if connected {
				u.click("复制 " + label + " 地址")
				if u.view.Clipboard() != "http://"+u.addr+mcp.RoutePrefix+string(h) {
					t.Fatal("复制的地址与监听不符", u.view.Clipboard())
				}
			}
		}
	}
	u.toggle("管理共享路由开关", false)
	u.click("完成")
	checkFree := func() {
		ln, err := net.Listen("tcp4", u.addr)
		if err != nil {
			t.Fatal(err)
		}
		ln.Close()
	}
	checkFree()
	u.click("共享路由开关")
	u.ctrl.Leave()
	u.ctrl.Shutdown()
	if !u.read().Route.On {
		t.Fatal("退出未等到切页写入")
	}
	checkFree()
	u.open()
	waitText(t, u.view, "kitmesh · "+u.addr)
	conn, err := net.DialTimeout("tcp4", u.addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}

func TestRoutePanelConflictRecovery(t *testing.T) {
	u := newRouteUI(t, false)
	path := filepath.Join(u.loc.Home, ".claude.json")
	const original = `{"mcpServers":{"taken":{"command":"local"}}}`
	testkit.Write(t, path, original)
	u.click("管理路由")
	changeName := func(name string) {
		u.click("路由名称")
		u.view.Key(ui.Cmd, ui.KeyA)
		u.view.Type(name)
	}
	changeName("taken")
	u.click("接入 Claude Code")
	waitText(t, u.view, "已被其他工具占用")
	if raw, err := os.ReadFile(path); err != nil || string(raw) != original || u.read().Route.On {
		t.Fatal("冲突覆盖原文件或登记")
	}
	u.click("路由名称")
	u.view.Key(ui.Cmd, ui.KeyA)
	u.view.Key(ui.Cmd, ui.KeyC)
	if u.view.Clipboard() != "taken" {
		t.Fatal("失败丢失输入", u.view.Clipboard())
	}
	changeName("hub")
	u.toggle("接入 Claude Code", true)
	u.toggle("接入 Pi", true)
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "hub") {
		t.Fatal("改名重试没有写入")
	}
	changed := string(raw) + " "
	testkit.Write(t, path, changed)
	u.toggle("接入 Codex", true)
	waitText(t, u.view, "路由接入部分完成")
	waitText(t, u.view, "Codex、Pi 已生效；Claude Code 上次写入结果尚未确认")
	if got := u.read(); got.RouteHosts[personal.Codex].State != mcp.RouteVerified || got.RouteHosts[personal.Claude].State != mcp.RouteUncertain {
		t.Fatal("分组部分交付未保留成功宿主")
	}
	u.ctrl.Reload()
	waitFor(t, u.view, func() bool { a, ok := u.view.AccessNamed("重新检查"); return ok && !a.Disabled })
	u.click("重新检查")
	waitFor(t, u.view, func() bool { a, ok := u.view.AccessNamed("保留现场"); return ok && !a.Disabled })
	u.click("保留现场")
	waitFor(t, u.view, func() bool { return !u.view.HasText("管理共享路由") })
	if b, err := os.ReadFile(path); err != nil || string(b) != changed || u.read().RouteHosts[personal.Claude].State != mcp.RouteUncertain {
		t.Fatal("核对或保留改写了现场")
	}
}

func TestRoutePanelDirect(t *testing.T) {
	u := newRouteUI(t, false)
	_, err := u.lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "sample", CommandLine: "demo-mcp"}, Assigned: map[personal.Host]struct{}{personal.Claude: {}}}})
	if err != nil {
		t.Fatal(err)
	}
	u.ctrl.Reload()
	waitEditReady(t, u.view, "编辑 sample")
	u.click("管理路由")
	u.toggle("接入 Claude Code", true)
	u.toggle("单项直连 · sample", true)
	u.click("完成")
	check := func(direct bool) {
		raw, err := os.ReadFile(filepath.Join(u.loc.Home, ".claude.json"))
		if err != nil || strings.Contains(string(raw), "demo-mcp") != direct || !strings.Contains(string(raw), u.addr) || u.read().Entries[0].Server.Direct != direct {
			t.Fatal("直连与路由入口不符", string(raw))
		}
	}
	check(true)
	waitText(t, u.view, "直连时工具开关和默认值不生效")
	u.click("编辑 sample")
	u.toggle("单项直连 sample", false)
	check(false)
	u.click("取消")
	waitText(t, u.view, "经共享路由")
}

func TestRouteConfirmedDisconnect(t *testing.T) {
	for _, tamper := range []bool{false, true} {
		t.Run(map[bool]string{false: "unrelated", true: "changedEndpoint"}[tamper], func(t *testing.T) {
			u := newRouteUI(t, false)
			path := filepath.Join(u.loc.Home, ".claude.json")
			testkit.Write(t, path, `{"numStartups":1}`)
			u.click("管理路由")
			u.toggle("接入 Claude Code", true)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			changed := strings.Replace(string(raw), `"numStartups":1`, `"numStartups":2`, 1)
			if tamper {
				changed = strings.Replace(changed, u.addr, "127.0.0.1:1", 1)
			}
			testkit.Write(t, path, changed)
			u.ctrl.Reload()
			waitText(t, u.view, "Claude Code 待核实")
			u.click("按当前文件断开 Claude Code")
			if b, _ := os.ReadFile(path); string(b) != changed {
				t.Fatal("确认前改写了文件")
			}
			u.click("确认断开 Claude Code")
			if tamper {
				waitText(t, u.view, "受管入口已更改或缺失")
				if b, _ := os.ReadFile(path); string(b) != changed || len(u.read().Route.Connected) != 1 {
					t.Fatal("绕过了入口归属核对")
				}
				return
			}
			waitFor(t, u.view, func() bool { return !u.view.HasText("Claude Code 待核实") })
			b, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(b), `"numStartups":2`) || strings.Contains(string(b), u.addr) || len(u.read().Route.Connected) != 0 {
				t.Fatal("断开后文件或登记不符", string(b))
			}
			u.toggle("管理共享路由开关", false)
			if u.read().Route.On {
				t.Fatal("总路由没有关闭")
			}
		})
	}
}

func TestRouteShutdownCancelsPreload(t *testing.T) {
	entered := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-time.After(4 * time.Second):
		}
	}))
	defer upstream.Close()
	u := newRouteUI(t, false)
	_, err := u.lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "blocked", Type: "http", URL: upstream.URL}, Assigned: map[personal.Host]struct{}{personal.Claude: {}}}})
	if err != nil {
		t.Fatal(err)
	}
	u.ctrl.Reload()
	waitEditReady(t, u.view, "编辑 blocked")
	u.toggle("共享路由开关", true)
	ep := "http://" + u.addr + mcp.RoutePrefix + "claude"
	res, err := http.Post(ep, "application/json", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	req, _ := http.NewRequest("GET", ep, nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Mcp-Session-Id", res.Header.Get("Mcp-Session-Id"))
	stream, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != 200 {
		t.Fatal(stream.Status)
	}
	u.click("管理路由")
	u.click("接入 Claude Code")
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("未触发上游预加载")
	}
	u.ctrl.Reload()
	start := time.Now()
	u.ctrl.Shutdown()
	elapsed := time.Since(start)
	t.Log("退出耗时", elapsed)
	if elapsed >= 2*time.Second || u.read().RouteHosts[personal.Claude].State != mcp.RouteVerified {
		t.Fatal("退出等待上游或丢失接入写入")
	}
	ln, err := net.Listen("tcp4", u.addr)
	if err != nil {
		t.Fatal(err)
	}
	ln.Close()
}
