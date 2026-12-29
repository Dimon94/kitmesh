package panel

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/uimotion"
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
