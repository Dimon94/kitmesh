package uimotion

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func skeleton(label string, content func()) ui.Element {
	pulse := ui.Loop(pulsePeriod, ui.Bounce(ui.EaseInOut))
	return ui.Column().Role(ui.RoleStatus).Label(label).Style(s.Gap(8), s.NoShrink(true), s.Opacity(func() float32 { return 0.55 + 0.45*pulse.Get() })).Children(content)
}

func block(width, height, radius float32) {
	ui.Box().Style(s.Width(width), s.Height(height), s.Radius(radius), s.NoShrink(true), s.Background(s.Palette.Border))
}

// SkeletonRows 在 count 小于 1 时显示六行。
func SkeletonRows(count int) ui.Element {
	if count < 1 {
		count = 6
	}
	return skeleton("正在加载列表", func() {
		for range count {
			ui.Box().Style(s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface), s.Radius(9)).Children(func() {
				ui.Row().Style(s.MinHeight(50), s.Padding(6, 9), s.Align(s.Center), s.Gap(10)).Children(func() {
					block(28, 28, 7)
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(6), s.Align(s.Start)).Children(func() {
						block(112, 11, 4)
						block(164, 9, 4)
					})
					ui.Row().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
						for range 4 {
							block(30, 30, 8)
						}
					})
				})
			})
		}
	})
}

func SkeletonBody() ui.Element {
	return skeleton("正在加载正文", func() {
		for _, width := range []float32{92, 100, 83, 96, 64} {
			ui.Box().Style(s.Width(s.Percent(width)), s.Height(12), s.Radius(4), s.Background(s.Palette.Border))
		}
	})
}

// Spinner 固定图标槽宽，文字在两种模式下占用相同空间。
func Spinner(size float32, label string) ui.Element {
	return ui.Row().Role(ui.RoleStatus).Label(label).Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
		SpinnerIcon(size, label).AccessHidden(true)
		ui.Text(label).AccessHidden(true)
	})
}

// SpinnerIcon 用于只能容纳图标的按钮，提示和读屏共用操作名称。
func SpinnerIcon(size float32, label string) ui.Element {
	return ui.Box().Role(ui.RoleStatus).Label(label).Tooltip(label).Style(
		s.Width(size), s.Height(size), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	).Children(func() {
		ui.Show(Reduced, func() { ui.Text("⋯").AccessHidden(true).Style(s.FontSize(size)) }, func() {
			ui.Spinner().AccessHidden(true).Style(s.Width(size), s.Height(size))
		})
	})
}
