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
	light.Text, light.TextMuted, light.Border = s.Hex("#161616"), s.Hex("#777777"), s.RGBA(0, 0, 0, 31.0/255)
	dark.Text, dark.TextMuted, dark.Border = s.Hex("#f2f2f2"), s.Hex("#aaaaac"), s.RGBA(255, 255, 255, 33.0/255)
	light.AccentText, dark.AccentText = light.Background, light.Text
	for _, t := range []*ui.Theme{&light, &dark} {
		t.Accent, t.Focus = t.Text, t.Text
		t.FontSize = 13
		t.Font = "PingFang SC, Microsoft YaHei, Noto Sans CJK SC"
	}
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

func inset() func() s.Color { return tone(s.RGBA(0, 0, 0, 13.0/255), s.RGBA(255, 255, 255, 20.0/255)) }
func pop() func() s.Color   { return tone(s.Hex("#ffffff"), s.Hex("#2c2c30")) }
func hairline() {
	scale := ui.Current().Scale()
	ui.Box().Style(s.Height(func() float32 { return 1 / scale.Get() }), s.Background(s.Palette.Border), s.NoShrink(true))
}

func pill(label string, primary bool) ui.Element {
	return ui.ButtonBase().Style(
		s.Height(26), s.Padding(0, 11),
		s.Radius(7), s.Background(inset()), s.FontWeight(s.Medium), s.Hover(s.Background(s.Palette.SurfaceHover)), s.When(primary, s.Background(s.Palette.Accent), s.TextColor(s.Palette.AccentText))).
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
				v := color.GrayModel.Convert(pixel).(color.Gray).Y
				if negative {
					v = 235
				}
				_, _, _, a := pixel.RGBA()
				dst.SetNRGBA(x, y, color.NRGBA{v, v, v, uint8(a >> 8)})
			}
		}
		src = dst
	}
	b := ui.NewBitmap(src)
	logos.Store(key, b)
	return b
}
