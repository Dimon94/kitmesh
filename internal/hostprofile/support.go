package hostprofile

import (
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ p.HostSupport   = Support
	_ p.HostReaders   = Readers
	_ p.NativeCommand = NativeCommand
)

// capability 是窗口、Registry 与 Projection 共用的唯一宿主能力表。
type capability struct {
	project      []p.ExposureLevel
	projectLimit string
	command      string
}

var personalLevels = []p.ExposureLevel{p.Indexed, p.Direct, p.ManualOnly, p.Disabled}

var capabilities = map[p.Host]capability{
	p.Codex: {
		project:      []p.ExposureLevel{p.Direct, p.Disabled},
		projectLimit: "Codex 按路径只有启停开关，项目内只能常驻自动或停用。",
		command:      "$",
	},
	p.Claude: {
		projectLimit: "Claude Code 的全局设置按名称覆盖，会串扰其他项目的同名技能；局部设置需要改动项目文件。",
		command:      "/",
	},
	p.Pi: {
		project: personalLevels,
		command: "/skill:",
	},
	p.Antigravity: {
		projectLimit: "Antigravity 按工作区发现技能，没有可在项目外独立设置的覆盖。",
		command:      "/",
	},
}

// Support 只按宿主和范围给出可提交的档位。个人为完整四档，项目按宿主能力表。
func Support(profile p.Profile, scope p.SurfaceScope) p.Support {
	if scope.Workspace == "" {
		return p.Support{Levels: personalLevels}
	}
	c := capabilities[profile.Host]
	return p.Support{Levels: c.project, Limit: c.projectLimit}
}

// Readers 按宿主真实路由判定本宿主是否读取该入口。个人专属根和共读的共享根都是实际读者，
// 调用方汇总各 Profile 即得共享入口的全部读者。项目入口只在所属工作区生效，对个人范围是版本候选，不授予控制。
func Readers(profile p.Profile, entry p.Installation) []p.Reach {
	if !slices.Contains(entry.Hosts, profile.Host) {
		return nil
	}
	kind := p.ReachReader
	if entry.Workspace != "" {
		kind = p.ReachCandidate
	} else if entry.Root != profile.Root && !slices.ContainsFunc(profile.SharedRoots, func(r p.PersonalRoot) bool { return r.Path == entry.Root }) {
		return nil
	}
	return []p.Reach{{Host: profile.Host, Path: entry.AsFound, Kind: kind}}
}

// NativeCommand 只生成复核提示，不代表宿主已经能调用该技能。
func NativeCommand(host p.Host, name string) string {
	return capabilities[host].command + name
}
