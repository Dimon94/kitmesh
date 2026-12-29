package panel

import (
	"embed"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/egoist/mygo/ui"
)

type hostChoice struct {
	id   mcp.AgentHost
	key  string
	name string
}

//go:embed icons
var iconFS embed.FS

//go:embed icons/chevron-right.svg
var chevronRightSVG []byte

var chevronRightIcon = ui.MustParseSVG(chevronRightSVG)

var hosts = []hostChoice{
	{personal.Claude, "claude", "Claude Code"},
	{personal.Codex, "codex", "Codex"},
	{personal.Pi, "pi", "Pi"},
	{personal.Antigravity, "antigravity", "Antigravity"},
}

type logoCache struct {
	entries sync.Map
	decode  func(string, bool, bool) *ui.Bitmap
}

var hostLogos = logoCache{decode: decodeLogo}

// hostLogo 加载与技能页同款的透明底宿主 PNG；未分配时转灰度，深色模式下 Pi 取反色。
func hostLogo(name string, off, negative bool) *ui.Bitmap { return hostLogos.load(name, off, negative) }

func (c *logoCache) load(name string, off, negative bool) *ui.Bitmap {
	key := struct {
		name          string
		off, negative bool
	}{name, off, negative}
	if b, ok := c.entries.Load(key); ok {
		return b.(func() *ui.Bitmap)()
	}
	load, _ := c.entries.LoadOrStore(key, sync.OnceValue(func() *ui.Bitmap {
		return c.decode(name, off, negative)
	}))
	return load.(func() *ui.Bitmap)()
}

func decodeLogo(name string, off, negative bool) *ui.Bitmap {
	file, err := iconFS.Open("icons/host-" + name + ".png")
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
				rgb := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
				v := uint8((2126*int(rgb.R) + 7152*int(rgb.G) + 722*int(rgb.B)) / 10000)
				if negative {
					v = 255
				}
				dst.SetNRGBA(x, y, color.NRGBA{v, v, v, rgb.A})
			}
		}
		src = dst
	}
	return ui.NewBitmap(src)
}

func hostNames[T any](selected map[mcp.AgentHost]T) string {
	var names []string
	for _, h := range hosts {
		if _, ok := selected[h.id]; ok {
			names = append(names, h.name)
		}
	}
	return strings.Join(names, "、")
}

func configuration(status mcp.HostStatus, assigned, enabled bool) string {
	switch {
	case status.Unverified:
		return "归属未核实"
	case status.State == mcp.Managed:
		if !enabled || !assigned {
			return "入口仍在"
		}
		return "已写入"
	case status.State == mcp.Drifted:
		return "入口已变更"
	case status.State == mcp.Occupied:
		return "名称被占用"
	case status.State != mcp.Missing:
		return "未能核对"
	case !assigned:
		return "未分配"
	case !enabled:
		return "已暂停"
	default:
		return "入口缺失"
	}
}
