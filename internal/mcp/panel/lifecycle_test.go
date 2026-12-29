package panel

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/mcp/router"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestKeyboardWait(t *testing.T) {
	api := fixture(t)
	api.delay = 500 * time.Millisecond
	api.read = func() (mcp.Snapshot, error) { time.Sleep(api.delay); return api.Panel.Reload() }
	synctest.Test(t, func(t *testing.T) {
		ctrl := NewController()
		view := mounted(api, ctrl, ui.NewSignal(true))
		defer view.Close()
		frame(view)
		tick(view, api.delay)
		view.Advance(time.Second)
		check := func(label, status, announcement string) {
			t.Helper()
			view.Announcements()
			if err := view.Focus(label); err != nil {
				t.Fatal(err)
			}
			view.Key(0, ui.KeySpace)
			frame(view)
			tick(view, uimotion.DelayShow)
			if !view.Focused(label) || !view.HasText(status) {
				t.Errorf("%s 等待时焦点或状态丢失", label)
			}
			tick(view, api.delay-uimotion.DelayShow)
			if !view.Focused(label) || view.HasText(status) {
				t.Errorf("%s 完成后焦点或状态错误", label)
			}
			if got := view.Announcements(); !slices.Contains(got, announcement) {
				t.Errorf("%s 播报 %v", label, got)
			}
		}
		check("重新核对", "正在刷新", "MCP 资源库已刷新。")
		for _, host := range []string{"Claude Code", "Codex", "Pi", "Antigravity"} {
			check("分配给 "+host+" · alpha", "正在更新 "+host+" · alpha", "MCP 更改已保存。")
		}
		if err := view.Focus("编辑 alpha"); err != nil {
			t.Fatal(err)
		}
		view.Key(0, ui.KeySpace)
		view.Advance(time.Second)
		check("启用 alpha", "正在更新启用状态", "MCP 更改已保存。")
		check("单项直连 alpha", "正在更新单项直连", "MCP 更改已保存。")
		api.fail = true
		api.read = nil
		check("保存", "正在保存", "写入失败。请重新核对。")
		api.fail = false
		if err := view.Focus("保存"); err != nil {
			t.Fatal(err)
		}
		view.Key(0, ui.KeySpace)
		frame(view)
		tick(view, api.delay)
		view.Advance(time.Second)
		if !view.Focused("编辑 alpha") {
			t.Error("成功保存后焦点未回到编辑入口")
		}
		api.read = func() (mcp.Snapshot, error) {
			time.Sleep(api.delay)
			return mcp.Snapshot{}, &mcp.Failure{Reason: "读取失败。", Remedy: "请重试。"}
		}
		check("重新核对", "正在刷新", "读取失败。请重试。")
	})
}

func TestShutdown(t *testing.T) {
	for _, unmount := range []bool{false, true} {
		api := fixture(t)
		api.delay = 500 * time.Millisecond
		synctest.Test(t, func(t *testing.T) {
			ctrl := NewController()
			visible := ui.NewSignal(true)
			view := mounted(api, ctrl, visible)
			defer view.Close()
			frame(view)
			view.Announcements()
			click(t, view, "分配给 Claude Code · alpha")
			click(t, view, "分配给 Claude Code · beta")
			frame(view)
			if len(api.order()) != 1 {
				t.Fatal("首项未在执行或第二项未排队")
			}
			if unmount {
				visible.Set(false)
				view.Frame()
			}
			ctrl.Shutdown()
			disk, err := api.Reload()
			if err != nil || len(disk.Entries) != 2 || len(api.order()) != 2 {
				t.Fatal("退出未等完队列")
			}
			for _, entry := range disk.Entries {
				if entry.Hosts[personal.Claude].State != mcp.Managed {
					t.Fatal("退出返回前个人入口未落盘")
				}
			}
			frame(view)
			if len(view.Announcements()) != 0 || view.Checked("分配给 Claude Code · alpha") {
				t.Fatal("退出后仍发布结果")
			}
		})
	}
}

func TestIdleShutdownRejectsWrite(t *testing.T) {
	api := fixture(t)
	synctest.Test(t, func(t *testing.T) {
		ctrl := NewController()
		view := mounted(api, ctrl, ui.NewSignal(true))
		defer view.Close()
		frame(view)
		start := time.Now()
		ctrl.Shutdown()
		if !start.Equal(time.Now()) {
			t.Fatal("空队列退出仍在等待")
		}
		click(t, view, "分配给 Claude Code · alpha")
		frame(view)
		if len(api.order()) != 0 {
			t.Fatal("退出后仍接受提交")
		}
	})
}

// EditReady 等模态层释放背景按钮。保存读回后，背景文字可以早于最短停留结束出现。
func EditReady(view *ui.Tester, label string) bool {
	button, ok := view.AccessByRole(ui.RoleButton, label)
	return ok && !button.Disabled && view.HasText(label)
}

func TestRenameWaitsForModalDismissal(t *testing.T) {
	api := fixture(t)
	api.delay = 200 * time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		view := mounted(api, NewController(), ui.NewSignal(true))
		defer view.Close()
		frame(view)
		view.Advance(time.Second)
		if err := view.Focus("编辑 alpha"); err != nil {
			t.Fatal(err)
		}
		view.Key(0, ui.KeySpace)
		view.Advance(time.Second)
		click(t, view, "名称")
		view.Key(ui.Cmd, ui.KeyA)
		view.Type("green")
		click(t, view, "保存")
		frame(view)
		tick(view, uimotion.DelayShow)
		tick(view, api.delay-uimotion.DelayShow)
		const label = "编辑 green"
		if !view.HasText(label) || !view.HasText("正在保存") {
			t.Fatal("未进入背景行已读回且弹窗仍等待的窗口")
		}
		if EditReady(view, label) {
			t.Error("提交后 200ms，背景行仍被模态弹窗遮挡却提前放行")
		}
		tick(view, uimotion.DelayShow+uimotion.MinDwell-api.delay-time.Millisecond)
		if EditReady(view, label) || !view.HasText("正在保存") {
			t.Error("最短停留结束前误放行")
		}
		tick(view, time.Millisecond)
		if !EditReady(view, label) || !view.Focused(label) {
			t.Fatal("关窗后未恢复原编辑入口焦点")
		}
		click(t, view, label)
		if !view.HasText("编辑方式") {
			t.Fatal("关窗后未能立即重新编辑")
		}
	})
}

func TestRouteApplyWait(t *testing.T) {
	api := fixture(t)
	api.delay = 500 * time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		ctrl := NewController()
		// 只改关闭状态的名称，不能启动监听。
		ctrl.router = router.New(nil, nil)
		view := mounted(api, ctrl, ui.NewSignal(true))
		defer view.Close()
		frame(view)
		click(t, view, "管理路由")
		view.Advance(time.Second)
		click(t, view, "路由名称")
		view.Key(ui.Cmd, ui.KeyA)
		view.Type("hub")
		const label = "应用路由设置"
		if err := view.Focus(label); err != nil {
			t.Fatal(err)
		}
		view.Key(0, ui.KeySpace)
		view.Key(0, ui.KeySpace)
		frame(view)
		if len(api.order()) != 1 || view.HasText("正在保存") {
			t.Fatal("改名重复提交或提前显示等待")
		}
		tick(view, uimotion.DelayShow)
		if !view.Focused(label) || !view.HasText("正在保存") {
			t.Fatal("保存等待时丢失焦点或提示")
		}
		tick(view, api.delay-uimotion.DelayShow)
		snap, err := api.Reload()
		if err != nil || snap.Route.Name != "hub" || !view.Focused(label) || view.HasText("正在保存") || len(api.order()) != 1 || len(view.OwnedWrites()) != 0 {
			t.Fatal("改名没有正确结束", err, snap.Route, view.OwnedWrites())
		}
	})
}

func TestStartRoute(t *testing.T) {
	for _, scenario := range []string{"off", "tray", "shutdown", "mount", "occupied", "unreadable"} {
		t.Run(scenario, func(t *testing.T) {
			loc := testkit.New(t)
			t.Setenv("HOME", loc.Home)
			t.Setenv("CODEX_HOME", "")
			t.Setenv("PI_CODING_AGENT_DIR", "")
			lib := library.New(loc, projection.New(loc))
			before, err := lib.Read()
			if err != nil {
				t.Fatal(err)
			}
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			addr := ln.Addr().String()
			route := before.Route
			route.Port = ln.Addr().(*net.TCPAddr).Port
			route.On = scenario != "off"
			if _, err = lib.Save(mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &before.Route, Route: route}); err != nil {
				t.Fatal(err)
			}
			if scenario != "occupied" {
				ln.Close()
			}
			path := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
			original, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if scenario == "unreadable" {
				testkit.Write(t, path, "{")
			}
			c := NewController()
			defer c.Shutdown()
			// 阻住队首，让首次挂载确定发生在后台启动完成前。
			gate := make(chan struct{})
			if scenario == "mount" {
				c.enqueue(func() { <-gate })
			}
			c.StartRoute(loc)
			first := c.router
			checkFree := func() {
				l, err := net.Listen("tcp4", addr)
				if err != nil {
					t.Fatal(err)
				}
				l.Close()
			}
			if scenario == "shutdown" {
				c.Shutdown()
				tail := c.tail
				c.StartRoute(loc)
				if c.tail != tail || c.router != first || first.Endpoint(personal.Claude) != "" {
					t.Fatal("退出后重新启动了监听")
				}
				checkFree()
				return
			}
			if scenario != "mount" {
				<-c.tail
			}
			switch scenario {
			case "off":
				checkFree()
				return
			case "tray":
				c.Leave()
				conn, err := net.DialTimeout("tcp4", addr, time.Second)
				if err != nil {
					t.Fatal(err)
				}
				conn.Close()
				c.Shutdown()
				checkFree()
				return
			case "occupied":
				ln.Close()
			case "unreadable":
				testkit.Write(t, path, string(original))
			}
			// 与后台启动同一队列，挂载不能覆盖启动错误，也不能重复启动。
			view := ui.NewTester(func() { ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { ViewWith(loc, c) }) }, 860, 640)
			defer view.Close()
			close(gate)
			<-c.tail
			view.Frame()
			view.Advance(time.Second)
			if c.router != first {
				t.Fatal("挂载时替换了路由")
			}
			switch scenario {
			case "mount":
				if !view.Checked("共享路由开关") || !view.HasText(addr) {
					t.Fatal(view.Texts())
				}
				click(t, view, "共享路由开关")
				c.StartRoute(loc)
				<-c.tail
				view.Frame()
				saved, err := lib.Read()
				if err != nil || saved.Route.On || view.Checked("共享路由开关") {
					t.Fatal("后台启动覆盖了用户关闭", err)
				}
			case "occupied":
				if !view.HasText(addr + " 已被占用") {
					t.Fatal(view.Texts())
				}
			case "unreadable":
				if !view.HasText("无法读取 MCP 资源库") || view.HasText("释放端口") {
					t.Fatal(view.Texts())
				}
			}
			checkFree()
		})
	}
}

func TestRouteHostWaitLayout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, connected := range []bool{false, true} {
			r := &result{endpoints: map[mcp.AgentHost]string{personal.Pi: "http://127.0.0.1:12345/mcp/pi"}}
			r.Route.On = true
			title, detail := "正在接入", "正在写入路由配置并确认结果…"
			if connected {
				r.Route.Connected = map[mcp.AgentHost]struct{}{personal.Pi: {}}
				r.RouteHosts = map[mcp.AgentHost]mcp.RouteGroup{personal.Pi: {State: mcp.RouteVerified}}
				title, detail = "正在断开", "正在移除路由配置并确认结果…"
			}
			var done func()
			view := ui.NewTester(func() {
				v := &screen{uiCtx: ui.Current(), current: ui.NewSignal(r), reloading: ui.NewSignal(false), busyKeys: ui.NewSignalFunc(map[string]bool{}, nil)}
				v.routeHosts(func(w *waitSlot, mutate func(*mcp.RouteSettings)) {
					next := r.Route
					mutate(&next)
					done = w.waiter.Begin()
				}, nil)
			}, 540, 320)
			frame(view)
			const label = "接入 Pi"
			if err := view.Focus(label); err != nil {
				t.Fatal(err)
			}
			before, _ := view.AccessNamed(label)
			copyBefore, _ := view.AccessNamed("复制 Pi 地址")
			view.Key(0, ui.KeySpace)
			frame(view)
			tick(view, uimotion.DelayShow)
			after, _ := view.AccessNamed(label)
			copyAfter, _ := view.AccessNamed("复制 Pi 地址")
			if !view.HasText(title) || !view.HasText(detail) || before.Bounds != after.Bounds || copyBefore.Bounds != copyAfter.Bounds || !view.Focused(label) || len(view.OwnedWrites()) != 0 {
				t.Fatal(title, view.Texts(), before.Bounds, after.Bounds, copyBefore.Bounds, copyAfter.Bounds)
			}
			done()
			view.Close()
		}
	})
}
