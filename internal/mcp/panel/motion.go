package panel

import (
	"time"

	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 等待位置跟随控件生命周期。计时只改变显示，不参与写队列。
type waitSlot struct {
	visible *ui.Signal[bool]
	waiter  *uimotion.Waiter
}

func (v *screen) waitSlot(visible *ui.Signal[bool]) *waitSlot {
	var w *uimotion.Waiter
	if v.after == nil {
		w = uimotion.NewWaiter(v.uiCtx.Post, visible.Set)
	} else {
		w = uimotion.NewWaiterWithClock(v.uiCtx.Post, visible.Set, v.after)
	}
	ui.OnCleanup(w.Close)
	return &waitSlot{visible, w}
}

func transition(effect uimotion.Effect) s.Attr {
	return s.Dynamic(func() s.Attr {
		spec := effect.Spec()
		tr := &ui.Transition{Animation: ui.Animation{Duration: spec.Enter, Ease: spec.EnterEase}, Opacity: true, Pose: true, Position: effect == uimotion.Row && !uimotion.Reduced()}
		from := s.Of(s.Opacity(0), s.Scale(spec.Scale), s.X(spec.TranslateX))
		if spec.Exit == 0 {
			tr.ExitDuration = -1
			return s.Of(ui.Animate(tr), s.Enter(from))
		}
		tr.ExitDuration, tr.ExitEase = spec.Exit, spec.ExitEase
		return s.Of(ui.Animate(tr), s.Enter(from), s.Exit(from))
	})
}

func (v *screen) notices() {
	v.toast = ui.NewSignal(false)
	ui.OnCleanup(func() {
		if v.stopToast != nil {
			v.stopToast.Stop()
		}
	})
	ui.Show(v.toast.Get, func() { ui.Text("MCP 更改已保存。").Role(ui.RoleStatus).Style(muted, s.NoShrink(true)) })
}

func (v *screen) showToast() {
	v.ctrl.mu.Lock()
	// 切页时没有接收提示的界面，从返回后首次展示开始计时。
	if v.ctrl.toastPending {
		v.ctrl.toastPending = false
		v.ctrl.toastUntil = time.Now().Add(uimotion.ToastDuration)
	}
	until := v.ctrl.toastUntil
	v.ctrl.mu.Unlock()
	if remaining := time.Until(until); remaining > 0 && !v.toastDeadline.Equal(until) {
		if v.stopToast != nil {
			v.stopToast.Stop()
		}
		v.toast.Set(true)
		v.toastDeadline = until
		v.stopToast = time.AfterFunc(remaining, func() {
			v.publish(func() {
				if v.toastDeadline.Equal(until) {
					v.toast.Set(false)
				}
			})
		})
	}
}

// MyGo 自动给弹窗遮罩添加退出淡化。减少动态效果时在弹窗移除前一并关闭。
func instantDismiss[T comparable](open *ui.Signal[T]) {
	ctx := ui.Current()
	ui.Watch(open.Get, func(value, _ T) {
		var zero T
		if value == zero && ctx.Preferences().ReduceMotion {
			ctx.DisableAnimations()
		}
	})
}

// MyGo 将按钮子节点合并进按钮的读屏名称。等待状态放在同位的兄弟节点，保留独立状态和原点击目标。
func (w *waitSlot) overlay(control func(), indicator func()) {
	ui.Box().Style(s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
		control()
		ui.Show(w.visible.Get, func() {
			ui.Box().IgnoreInput(true).Style(s.Position(s.Absolute), s.Insets(0), s.Align(s.Center), s.Justify(s.Center)).Children(indicator)
		})
	})
}
