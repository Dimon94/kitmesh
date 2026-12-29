package main

import (
	"embed"
	"image"
	"image/color"
	"image/png"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed assets
var assets embed.FS

func setTheme() {
	light, dark := *ui.LightTheme(), *ui.DarkTheme()
	light.Background, light.Surface, light.SurfaceHover = s.Hex("#ffffff"), s.Hex("#fafafa"), s.RGBA(0, 0, 0, 20.0/255)
	dark.Background, dark.Surface, dark.SurfaceHover = s.Hex("#1b1b1d"), s.Hex("#222225"), s.RGBA(255, 255, 255, 30.0/255)
	light.Text, light.TextMuted, light.Border = s.Hex("#272727"), s.Hex("#777777"), s.RGBA(0, 0, 0, 31.0/255)
	dark.Text, dark.TextMuted, dark.Border = s.Hex("#dddddd"), s.Hex("#9a9a9b"), s.RGBA(255, 255, 255, 33.0/255)
	light.AccentText, dark.AccentText = light.Background, s.Hex("#161616")
	for _, t := range []*ui.Theme{&light, &dark} {
		t.Accent, t.Focus = t.Text, t.Text
		t.FontSize = 13
		t.Font = "Helvetica Neue, PingFang SC, Microsoft YaHei, Noto Sans CJK SC"
	}
	light.Accent = s.Hex("#161616")
	ui.Current().SetThemes(&light, &dark)
}

func tone(light, dark s.Color) func() s.Color {
	c := ui.Current()
	return func() s.Color {
		if c.Theme().Dark {
			return dark
		}
		return light
	}
}

// 深色模式下，系统前景色随控件和画布的底色变化。
func controlText() func() s.Color  { return tone(s.Palette.Text, s.Hex("#dfdfe0")) }
func controlMuted() func() s.Color { return tone(s.Palette.TextMuted, s.Hex("#a0a0a0")) }
func canvasMuted() func() s.Color  { return tone(s.Palette.TextMuted, s.Hex("#989899")) }
func inset() func() s.Color        { return tone(s.RGBA(0, 0, 0, 13.0/255), s.RGBA(255, 255, 255, 20.0/255)) }
func pop() func() s.Color          { return tone(s.Hex("#ffffff"), s.Hex("#2c2c30")) }
func hairline() {
	scale := ui.Current().Scale()
	ui.Box().Style(s.Height(func() float32 { return 1 / scale.Get() }), s.Background(s.Palette.Border), s.NoShrink(true))
}

// 禁用时改用中性底色，避免整组淡化后文字和底色一起失去对比。
func disabledButton() s.Attr {
	bg, fg := inset(), tone(s.Hex("#505053"), s.Hex("#c4c4c7"))
	return s.Dynamic(func() s.Attr { return s.Disabled(s.Opacity(1), s.Background(bg()), s.TextColor(fg())) })
}

func pill(label string, primary bool) ui.Element {
	return ui.ButtonBase().Style(
		s.Height(26), s.Padding(0, 11), disabledButton(),
		s.Radius(7), s.Background(inset()), s.TextColor(controlText()), s.FontWeight(s.Regular), s.Hover(s.Background(s.Palette.SurfaceHover)), s.When(primary, s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))).
		Children(func() { ui.Text(label) })
}

var symbols = map[string]*ui.SVG{}

func symbol(name string, size int) ui.Element {
	if symbols[name] == nil {
		data, err := assets.ReadFile("assets/" + name + ".svg")
		if err != nil {
			panic(err)
		}
		symbols[name] = ui.MustParseSVG(data)
	}
	return ui.Icon(symbols[name]).Style(s.Width(size), s.Height(size), s.TextColor(s.Palette.TextMuted))
}

var logos sync.Map

func logo(name string, off, negative bool) *ui.Bitmap {
	key := struct {
		name          string
		off, negative bool
	}{name, off, negative}
	if b, ok := logos.Load(key); ok {
		return b.(*ui.Bitmap)
	}
	file, err := assets.Open("assets/host-" + name + ".png")
	if err != nil {
		panic(err)
	}
	defer file.Close()
	src, err := png.Decode(file)
	if err != nil {
		panic(err)
	}
	if off || negative {
		dst := image.NewNRGBA(src.Bounds())
		for y := 0; y < dst.Bounds().Dy(); y++ {
			for x := 0; x < dst.Bounds().Dx(); x++ {
				pixel := src.At(x, y)
				rgb := color.NRGBAModel.Convert(pixel).(color.NRGBA)
				v := uint8((2126*int(rgb.R) + 7152*int(rgb.G) + 722*int(rgb.B)) / 10000)
				if negative {
					v = 255
				}
				dst.SetNRGBA(x, y, color.NRGBA{v, v, v, rgb.A})
			}
		}
		src = dst
	}
	b := ui.NewBitmap(src)
	logos.Store(key, b)
	return b
}
