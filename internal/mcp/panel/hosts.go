package panel

import (
	_ "embed"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/egoist/mygo/ui"
)

type hostChoice struct {
	id   mcp.AgentHost
	name string
	icon *ui.SVG
}

//go:embed icons/claude.svg
var claudeIcon []byte

//go:embed icons/codex.svg
var codexIcon []byte

//go:embed icons/pi.svg
var piIcon []byte

//go:embed icons/antigravity.svg
var antigravityIcon []byte

var hosts = []hostChoice{
	{personal.Claude, "Claude Code", ui.MustParseSVG(claudeIcon)},
	{personal.Codex, "Codex", ui.MustParseSVG(codexIcon)},
	{personal.Pi, "Pi", ui.MustParseSVG(piIcon)},
	{personal.Antigravity, "Antigravity", ui.MustParseSVG(antigravityIcon)},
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

func referenceLimit(host mcp.AgentHost, environment string) string {
	if environment == "" {
		return ""
	}
	switch host {
	case personal.Antigravity:
		return "Antigravity 的引用展开尚未核实。请移除引用或撤回分配。"
	case personal.Codex:
		for line := range strings.Lines(environment) {
			key, ref, ok := strings.Cut(strings.TrimRight(line, "\r\n"), "=")
			if ok && ref != "${"+key+"}" {
				return "Codex 只转发同名变量。请改用同名引用或撤回分配。"
			}
		}
	}
	return ""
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
