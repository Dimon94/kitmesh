package uimotion

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	DelayShow     = 150 * time.Millisecond
	MinDwell      = 300 * time.Millisecond
	ToastDuration = 4 * time.Second
	pulsePeriod   = 1800 * time.Millisecond
)

type Effect uint8

const (
	Segment Effect = iota
	Dropdown
	Detail
	Dialog
	Expand
	Row
)

// Spec 的 Exit 为零时直接移除。MyGo 把零时长动画解释为弹簧。
type Spec struct {
	Enter, Exit         time.Duration
	EnterEase, ExitEase ui.Easing
	Scale, TranslateX   float32
}

func Reduced() bool { return ui.Current().Preferences().ReduceMotion }

func (e Effect) Spec() Spec {
	s := Spec{Scale: 1, EnterEase: ui.EaseOut, ExitEase: ui.EaseOut}
	if Reduced() {
		s.Enter = 100 * time.Millisecond
		return s
	}
	switch e {
	case Segment:
		s.Enter = 160 * time.Millisecond
		s.EnterEase = ui.EaseInOut
	case Dropdown:
		s.Enter, s.Exit, s.Scale = 140*time.Millisecond, 100*time.Millisecond, 0.97
	case Detail:
		s.Enter, s.Exit, s.TranslateX = 180*time.Millisecond, 120*time.Millisecond, 8
	case Dialog:
		s.Enter, s.Exit, s.Scale = 200*time.Millisecond, 140*time.Millisecond, 0.97
	case Expand, Row:
		s.Enter, s.Exit = 180*time.Millisecond, 140*time.Millisecond
	}
	return s
}
