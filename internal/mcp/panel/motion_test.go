package panel

import (
	"context"
	"image"
	"image/color"
	"math"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func tick(view *ui.Tester, d time.Duration) {
	time.Sleep(d)
	frame(view)
}

func TestRefreshWait(t *testing.T) {
	for _, delay := range []time.Duration{0, 100 * time.Millisecond, 200 * time.Millisecond, 500 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			api := fixture(t)
			api.read = func() (mcp.Snapshot, error) { time.Sleep(delay); return api.Panel.Reload() }
			synctest.Test(t, func(t *testing.T) {
				ctrl := NewController()
				view := mounted(api, ctrl, ui.NewSignal(true))
				defer view.Close()
				frame(view)
				const ms = time.Millisecond
				for _, initial := range []bool{true, false} {
					if !initial {
						ctrl.Reload()
						frame(view)
					}
					tick(view, 149*ms)
					if ctrl.Reloading.Peek() || view.HasText("正在加载列表") || view.HasText("正在刷新") {
						t.Fatal("等待提前显示")
					}
					tick(view, ms)
					slow := delay >= uimotion.DelayShow
					if _, ok := view.AccessByRole(ui.RoleStatus, "正在刷新"); ctrl.Reloading.Peek() != slow || view.HasText("正在刷新") != slow || ok != slow {
						t.Fatal("刷新图标和控制器不同步", view.Texts())
					}
					skeleton, ok := view.AccessByRole(ui.RoleStatus, "正在加载列表")
					if ok != (slow && initial) || ok && skeleton.Bounds.H != 352 {
						t.Fatal("首屏骨架行数或刷新时机错误", skeleton.Bounds)
					}
					if !initial && !view.HasText("编辑 alpha") {
						t.Fatal("刷新移除了旧列表")
					}
					tick(view, 299*ms)
					if ctrl.Reloading.Peek() != slow {
						t.Fatal("等待未停留 300ms")
					}
					tick(view, ms)
					if ctrl.Reloading.Peek() != (delay > 450*ms) {
						t.Fatal("等待结束时机错误")
					}
					tick(view, 50*ms)
					if ctrl.Reloading.Peek() || !view.HasText("编辑 alpha") || view.HasText("正在加载列表") {
						t.Fatal("读回后未恢复内容")
					}
				}
			})
		})
	}
}

func TestLocalWait(t *testing.T) {
	api := fixture(t)
	api.delay = 200 * time.Millisecond
	synctest.Test(t, func(t *testing.T) {
		ctrl := NewController()
		view := mounted(api, ctrl, ui.NewSignal(true))
		defer view.Close()
		frame(view)
		view.Advance(time.Second)
		check := func(button, label string) {
			t.Helper()
			before, ok := view.Find(button)
			if !ok {
				t.Fatal(button)
			}
			click(t, view, button)
			frame(view)
			tick(view, uimotion.DelayShow)
			if _, ok := view.AccessByRole(ui.RoleStatus, label); !ok || !view.HasText(label) || view.HasText("正在更新 Codex · alpha") || view.HasText("正在更新 Claude Code · beta") {
				t.Fatalf("等待位置错误 %s %v", label, view.Texts())
			}
			if now, ok := view.Find(button); !ok || now.W != before.W || now.H != before.H {
				t.Fatalf("等待时按钮大小改变 %v %v", before, now)
			}
			tick(view, uimotion.MinDwell-time.Millisecond)
			if !view.HasText(label) {
				t.Fatal("等待未保持", label)
			}
			tick(view, time.Millisecond)
			if view.HasText(label) {
				t.Fatal("等待未结束", label)
			}
		}
		check("分配给 Claude Code · alpha", "正在更新 Claude Code · alpha")
		click(t, view, "编辑 alpha")
		view.Advance(time.Second)
		check("启用 alpha", "正在更新启用状态")
		check("保存", "正在保存")
		if view.HasText("编辑方式") || view.HasText("MCP 更改已保存。") {
			t.Fatal("原位保存完成后未关闭或重复提示")
		}
	})
}

func TestLeaveNotice(t *testing.T) {
	for _, fail := range []bool{false, true} {
		api := fixture(t)
		api.delay = 500 * time.Millisecond
		api.fail = fail
		synctest.Test(t, func(t *testing.T) {
			ctrl := NewController()
			visible := ui.NewSignal(true)
			view := mounted(api, ctrl, visible)
			defer view.Close()
			frame(view)
			click(t, view, "分配给 Claude Code · alpha")
			ctrl.Leave()
			visible.Set(false)
			view.Frame()
			tick(view, api.delay+uimotion.ToastDuration)
			visible.Set(true)
			view.Frame()
			frame(view)
			const message = "MCP 更改已保存。"
			if view.HasText(message) == fail || view.HasText("写入失败") != fail {
				t.Fatal("返回未显示操作结果", view.Texts())
			}
			tick(view, uimotion.ToastDuration-time.Millisecond)
			if view.HasText(message) == fail {
				t.Fatal("成功提示提前消失")
			}
			tick(view, time.Millisecond)
			if view.HasText(message) || view.HasText("写入失败") != fail {
				t.Fatal("成功提示或错误时限不符")
			}
		})
	}
}

func TestWaiterCleanup(t *testing.T) {
	api := fixture(t)
	api.read = func() (mcp.Snapshot, error) { time.Sleep(time.Second); return api.Panel.Reload() }
	synctest.Test(t, func(t *testing.T) {
		var active atomic.Int32
		api.after = func(d time.Duration, fn func()) func() {
			active.Add(1)
			timer := time.AfterFunc(d, func() { active.Add(-1); fn() })
			return func() {
				if timer.Stop() {
					active.Add(-1)
				}
			}
		}
		ctrl := NewController()
		visible := ui.NewSignal(true)
		view := mounted(api, ctrl, visible)
		defer view.Close()
		tick(view, uimotion.DelayShow)
		if !ctrl.Reloading.Peek() || active.Load() != 1 {
			t.Fatal("没有进入最短显示时间")
		}
		visible.Set(false)
		view.Frame()
		frame(view)
		if active.Load() != 0 || ctrl.Reloading.Peek() {
			t.Fatal("卸载遗留等待计时或刷新标记")
		}
		tick(view, time.Second)
		if ctrl.Count.Peek() != 0 || ctrl.Reloading.Peek() {
			t.Fatal("迟到结果更新已卸载页面")
		}
	})
}

func TestRowMotion(t *testing.T) {
	api := fixture(t)
	snapshot, err := api.Reload()
	if err != nil {
		t.Fatal(err)
	}
	var one, first atomic.Bool
	api.read = func() (mcp.Snapshot, error) {
		if !first.Swap(true) {
			time.Sleep(500 * time.Millisecond)
		}
		if one.Load() {
			return mcp.Snapshot{Entries: snapshot.Entries[1:]}, nil
		}
		return snapshot, nil
	}
	synctest.Test(t, func(t *testing.T) {
		ctrl := NewController()
		view := mounted(api, ctrl, ui.NewSignal(true))
		defer view.Close()
		frame(view)
		tick(view, uimotion.DelayShow)
		tick(view, 500*time.Millisecond-uimotion.DelayShow)
		if !view.Animating() {
			t.Error("首次读完未淡入")
		}
		view.Advance(time.Second)
		for _, q := range []string{"beta", ""} {
			ctrl.Query.Set(q)
			view.Frame()
			if view.Animating() {
				t.Errorf("筛选 %q 触发动画", q)
			}
			view.Advance(time.Second)
		}
		ctrl.Reload()
		frame(view)
		if view.Animating() {
			t.Error("未变化行触发动画")
		}
		for _, remove := range []bool{true, false} {
			one.Store(remove)
			ctrl.Reload()
			frame(view)
			if !view.Animating() || view.HasText("编辑 alpha") == remove {
				t.Errorf("行增删过渡错误 remove=%t", remove)
			}
			view.Advance(time.Second)
		}
		view.SetReduceMotion(true)
		view.Advance(time.Second)
		one.Store(true)
		ctrl.Reload()
		frame(view)
		if view.Animating() || view.HasText("编辑 alpha") {
			t.Error("减少动态效果时未直接移除")
		}
		click(t, view, "编辑 beta")
		if !view.Animating() {
			t.Error("编辑器未淡入")
		}
		view.Advance(120 * time.Millisecond)
		if view.Animating() {
			t.Error("减少动态效果时编辑器未短淡入")
		}
		click(t, view, "取消")
		if view.Animating() {
			t.Error("减少动态效果时弹窗未直接移除")
		}
	})
}

func relativeLuminance(c color.RGBA) float64 {
	channel := func(v uint8) float64 {
		f := float64(v) / 255
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
}

func contrastRatio(a, b color.RGBA) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func maxContrastInRect(img *image.RGBA, x0, y0, x1, y1 int, bg color.RGBA) float64 {
	best := 1.0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			if r := contrastRatio(img.RGBAAt(x, y), bg); r > best {
				best = r
			}
		}
	}
	return best
}

func TestSaveWaitContrast(t *testing.T) {
	api := fixture(t)
	ctrl := NewController()
	view := ui.NewTester(func() {
		light, dark := *ui.LightTheme(), *ui.DarkTheme()
		light.Background, light.Surface, light.SurfaceHover = s.Hex("#ffffff"), s.Hex("#fafafa"), s.RGBA(0, 0, 0, 20.0/255)
		dark.Background, dark.Surface, dark.SurfaceHover = s.Hex("#1b1b1d"), s.Hex("#222225"), s.RGBA(255, 255, 255, 30.0/255)
		light.Text, light.TextMuted, light.Border = s.Hex("#272727"), s.Hex("#777777"), s.RGBA(0, 0, 0, 31.0/255)
		dark.Text, dark.TextMuted, dark.Border = s.Hex("#dddddd"), s.Hex("#9a9a9b"), s.RGBA(255, 255, 255, 33.0/255)
		light.Accent, dark.Accent = s.Hex("#161616"), dark.Text
		light.AccentText, dark.AccentText = light.Background, s.Hex("#161616")
		ui.Current().SetThemes(&light, &dark)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			v := &screen{api: api, ctrl: ctrl, uiCtx: ui.Current()}
			v.mount(true)
		})
	}, 860, 900)
	defer view.Close()
	waitUntil := func(ready func() bool) {
		t.Helper()
		for end := time.Now().Add(4 * time.Second); time.Now().Before(end); {
			view.Frame()
			if ready() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("等待状态超时 texts=%v", view.Texts())
	}
	waitUntil(func() bool { return view.HasText("编辑 alpha") })
	view.Advance(time.Second)

	click(t, view, "编辑 alpha")
	view.Advance(time.Second)

	if err := view.Focus("保存"); err != nil {
		t.Fatal(err)
	}
	// 阻住写入队列，四帧采完后再放行保存。
	gate, release := context.WithCancel(t.Context())
	defer release()
	ctrl.enqueue(func() { <-gate.Done() })
	view.Key(0, ui.KeySpace)
	waitUntil(func() bool { return view.HasText("正在保存") })
	if !view.Focused("保存") {
		t.Fatal("保存等待时键盘焦点丢失")
	}

	btn, ok := view.Find("保存")
	if !ok {
		t.Fatal("未找到保存按钮")
	}
	// 按钮宽 112px，左右各留 6px 避开圆角与描边；左半含转圈，右半含“正在保存”。
	bx0, by0 := int(btn.X)+6, int(btn.Y)+4
	bx1, by1 := int(btn.X+btn.W)-6, int(btn.Y+btn.H)-4
	midX := int(btn.X) + 38

	cases := []struct {
		name   string
		dark   bool
		active bool
	}{
		{"light-active", false, true},
		{"light-inactive", false, false},
		{"dark-active", true, true},
		{"dark-inactive", true, false},
	}
	for _, tc := range cases {
		view.SetDark(tc.dark)
		view.SetWindowActive(tc.active)
		view.Frame()
		img := view.Image()
		if !view.HasText("正在保存") {
			t.Errorf("%s: 截图时已退出保存等待态", tc.name)
		}
		bg := img.RGBAAt(int(btn.X)+4, int(btn.Y)+4)
		spinnerContrast := maxContrastInRect(img, bx0, by0, midX, by1, bg)
		textContrast := maxContrastInRect(img, midX, by0, bx1, by1, bg)
		if spinnerContrast < 4.5 || textContrast < 4.5 {
			t.Errorf("%s: 保存等待态对比度不足 bg=%v spinner=%.2f text=%.2f (want >= 4.5)", tc.name, bg, spinnerContrast, textContrast)
		}
		if !view.Focused("保存") {
			t.Errorf("%s: 切换主题/活跃态后焦点丢失", tc.name)
		}
	}
	release()
	waitUntil(func() bool { return !view.HasText("编辑方式") })
	view.Advance(time.Second)
	if !view.Focused("编辑 alpha") {
		t.Error("保存关闭后焦点未回到原编辑入口")
	}
	if writes := view.OwnedWrites(); len(writes) > 0 {
		t.Errorf("构建期发生 signal 写入: %v", writes)
	}
}
