package main

import (
	m "github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// After 和等待信号都在窗口线程运行。组件卸载时停止尚未触发的计时器。
func waiting(pending func() bool) *ui.Signal[bool] {
	visible := ui.NewSignal(false)
	w := m.NewWaiterWithClock(func(fn func()) { fn() }, visible.Set, ui.Current().After)
	ui.OnCleanup(w.Close)
	var finish func()
	ui.Watch(pending, func(on, _ bool) {
		if on {
			finish = w.Begin()
		} else if finish != nil {
			finish()
			finish = nil
		}
	})
	return visible
}

func transition(effect m.Effect) s.Attr {
	return s.Dynamic(func() s.Attr {
		spec := effect.Spec()
		tr := &ui.Transition{Animation: ui.Animation{Duration: spec.Enter, Ease: spec.EnterEase}, ExitDuration: spec.Exit, ExitEase: spec.ExitEase, Opacity: true}
		pose := s.Of(s.Opacity(0), s.X(spec.TranslateX), s.Scale(spec.Scale))
		if spec.Exit == 0 {
			if effect == m.Segment {
				// 旧内容当帧移除，进入的内容从半透明开始，避免骨架撤下后露出空底。
				return s.Of(ui.Animate(tr), s.Enter(s.Opacity(0.5)))
			}
			return s.Of(ui.Animate(tr), s.Enter(s.Opacity(0)))
		}
		tr.Pose = spec.TranslateX != 0 || spec.Scale != 1
		if effect == m.Expand {
			pose = s.Collapse(true)
		}
		return s.Of(ui.Animate(tr), s.Enter(pose), s.Exit(pose))
	})
}

func feedback(edit editExposure, key string) s.Attr {
	type control struct{ query, key string }
	var match any
	if edit != nil {
		match = control{ui.Untrack(edit.a.Model).Query, key}
	}
	return s.Dynamic(func() s.Attr {
		spec := m.Segment.Spec()
		return s.Of(s.Pressed(s.Opacity(0.65)), ui.Animate(&ui.Transition{Match: match, Colors: true, Animation: ui.Animation{Duration: spec.Enter, Ease: spec.EnterEase}}))
	})
}

func announceStart(visible func() bool, label string) {
	ctx := ui.Current()
	ui.Watch(visible, func(on, _ bool) {
		if on {
			ctx.Announce(label)
		}
	})
}
