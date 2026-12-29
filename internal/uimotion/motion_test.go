package uimotion_test

import (
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const ms = time.Millisecond

func immediate(fn func()) { fn() }

func TestWaitTimes(t *testing.T) {
	for _, duration := range []time.Duration{0, 100 * ms, 149 * ms, 150 * ms, 160 * ms, 500 * ms, 3000 * ms} {
		t.Run(duration.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				var changes []time.Duration
				w := uimotion.NewWaiter(immediate, func(on bool) {
					if on != (len(changes) == 0) {
						t.Error("等待状态顺序错误")
					}
					changes = append(changes, time.Since(start))
				})
				defer w.Close()
				done := w.Begin()
				<-time.After(duration)
				synctest.Wait()
				done()
				<-time.After(time.Second)
				synctest.Wait()
				var want []time.Duration
				if duration >= 150*ms {
					want = []time.Duration{150 * ms, max(duration, 450*ms)}
				}
				if !slices.Equal(changes, want) {
					t.Fatalf("状态变化 %v，期望 %v", changes, want)
				}
			})
		})
	}
}

func TestQueuedWait(t *testing.T) {
	var posted []func()
	var fire func()
	var delay time.Duration
	var changes []bool
	w := uimotion.NewWaiterWithClock(func(fn func()) { posted = append(posted, fn) }, func(on bool) { changes = append(changes, on) }, func(d time.Duration, fn func()) func() {
		delay, fire = d, fn
		return func() { fire = nil }
	})
	cancel := w.Begin()
	cancel()
	if fire != nil {
		t.Fatal("取消后仍有定时器")
	}
	old := w.Begin()
	fire()
	current := w.Begin()
	old()
	posted[0]()
	if len(changes) != 0 || delay != 150*ms {
		t.Fatal("旧通知提前显示")
	}
	fire()
	posted[1]()
	if delay != 300*ms || !slices.Equal(changes, []bool{true}) {
		t.Fatal("未从界面显示起计时")
	}
	current()
	finish := w.Begin()
	fire()
	posted[2]()
	if len(changes) != 1 {
		t.Fatal("重入导致闪烁")
	}
	finish()
	w.Close()
	posted[3]()
	if len(changes) != 1 {
		t.Fatal("销毁后仍写信号")
	}
}

func TestConcurrentClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queued := make(chan func(), 32)
		w := uimotion.NewWaiter(func(fn func()) { queued <- fn }, func(bool) { t.Error("销毁后写信号") })
		finish := w.Begin()
		<-time.After(150 * ms)
		synctest.Wait()
		var group sync.WaitGroup
		for range 16 {
			group.Go(func() { w.Begin()(); finish() })
		}
		group.Go(w.Close)
		group.Wait()
		(<-queued)()
		w.Begin()()
		<-time.After(time.Second)
		synctest.Wait()
		if len(queued) != 0 {
			t.Fatal("销毁后仍有新通知")
		}
	})
}

func TestWidgets(t *testing.T) {
	var detail, dropdown, dialog uimotion.Spec
	view := ui.NewTester(func() {
		ui.Effect(func() {
			detail = uimotion.Detail.Spec()
			dropdown = uimotion.Dropdown.Spec()
			dialog = uimotion.Dialog.Spec()
		})
		ui.Column().Style(s.Width(540), s.Align(s.Start)).Children(func() {
			uimotion.SkeletonRows(0).Style(s.Width(540))
			uimotion.SkeletonBody().Style(s.Width(540))
			uimotion.Spinner(18, "正在保存")
			uimotion.SpinnerIcon(14, "正在刷新")
		})
	}, 600, 600)
	defer view.Close()
	status := func(label string) ui.Rect {
		t.Helper()
		node, ok := view.AccessByRole(ui.RoleStatus, label)
		if !ok {
			t.Fatalf("缺少 %s，控件 %v", label, view.Texts())
		}
		return node.Bounds
	}
	if got := status("正在加载列表"); got.H != 352 {
		t.Fatalf("六行及间距 %v", got)
	}
	if got := status("正在加载正文"); got.H != 92 {
		t.Fatalf("正文 %v", got)
	}
	icon := status("正在刷新")
	if icon.W != 14 || icon.H != 14 {
		t.Fatalf("图标尺寸 %v", icon)
	}
	spinner := status("正在保存")
	if spinner.H != 18 || slices.Contains(view.Texts(), "⋯") || !view.Animating() {
		t.Fatalf("常规模式 %v %v %v", spinner, view.Texts(), view.Animating())
	}
	if detail.TranslateX != 8 || dropdown.Scale != 0.97 || dialog.Scale != 0.97 {
		t.Fatal("缺少位移或缩放")
	}
	view.SetReduceMotion(true)
	view.Advance(time.Second)
	if status("正在刷新") != icon || status("正在保存") != spinner || !slices.Contains(view.Texts(), "⋯") || view.Animating() {
		t.Fatalf("减少动态效果 %v %v %v", status("正在保存"), view.Texts(), view.Animating())
	}
	for _, spec := range []uimotion.Spec{detail, dropdown, dialog} {
		if spec.Scale != 1 || spec.TranslateX != 0 || spec.Enter != 100*ms || spec.Exit != 0 {
			t.Fatalf("未切换为短淡入 %+v", spec)
		}
	}
	view.SetReduceMotion(false)
	view.Advance(ms)
	if !view.Animating() || slices.Contains(view.Texts(), "⋯") {
		t.Fatal("未恢复动态效果")
	}
}
