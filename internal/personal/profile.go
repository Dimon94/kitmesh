package personal

import (
	"path/filepath"
	"slices"
	"strings"
)

type Support struct {
	Levels []ExposureLevel
	reason string
}

func (s Support) Rejection(level ExposureLevel) string {
	if slices.Contains(s.Levels, level) {
		return ""
	}
	if s.reason != "" {
		return s.reason
	}
	return "请选择此范围支持的调用面档位。"
}

// Support 表达档位能力。选择目标前还须核对宿主资格和实际入口。
func (p Profile) Support(scope SurfaceScope) Support {
	if p.Host != scope.Host {
		return Support{reason: "宿主已变化。请重新选择。"}
	}
	if scope.Workspace != "" {
		return p.Host.ProjectSupport()
	}
	switch p.Host {
	case Claude, Codex, Pi, Antigravity:
		return Support{Levels: append(InstallLevels(), Disabled)}
	default:
		return Support{reason: "请选择支持的宿主。"}
	}
}

// ProjectSupport 只判断档位。旧登记只保存技能路径，无需取得工作区或探测宿主。
func (h Host) ProjectSupport() Support {
	switch h {
	case Pi:
		return Support{Levels: append(InstallLevels(), Disabled)}
	case Codex:
		return Support{Levels: []ExposureLevel{Direct, Disabled}, reason: "Codex 项目按路径只支持常驻自动和停用。请选择这两档之一。"}
	case Claude:
		return Support{reason: "Claude Code 的全局覆盖按名称生效，会串扰同名的个人和其他项目技能。"}
	case Antigravity:
		return Support{reason: "Antigravity 的工作区发现缺少独立的项目外控制。"}
	default:
		return Support{reason: "请选择支持的宿主。"}
	}
}

// InstallLevels 返回首装档位，首项是默认档位。
func InstallLevels() []ExposureLevel {
	return []ExposureLevel{Indexed, Direct, ManualOnly}
}

// ProjectSupport 仅对同一实际工作区内由宿主读取的入口开放档位。
func (p Profile) ProjectSupport(scope SurfaceScope, entry Installation) Support {
	if scope.Workspace == "" || entry.Workspace != scope.Workspace || p.Host != scope.Host {
		return Support{reason: "请重新选择当前工作区和宿主的实际技能入口。"}
	}
	support := p.Support(scope)
	if len(support.Levels) == 0 {
		return support
	}
	for _, reach := range p.Readers(entry) {
		if reach.Candidate == nil {
			return support
		}
	}
	return Support{reason: "当前工作区缺少此宿主已核实的技能入口。请查看使用位置。"}
}

type Reach struct {
	Scope     SurfaceScope
	AsFound   string
	Dir       CanonicalPath
	Candidate *RouteVersion
}

type RouteVersion struct {
	Runtime, Version string
}

type projectReader struct {
	host      Host
	candidate RouteVersion
}

var projectReaders = map[string][]projectReader{
	".claude": {{host: Claude}},
	".agents": {{host: Codex}, {host: Pi}, {host: Antigravity},
		{host: Antigravity, candidate: RouteVersion{Runtime: "Antigravity ACP", Version: "1.5.25"}}},
	".codex":  {{host: Codex, candidate: RouteVersion{Runtime: "Codex", Version: "0.177.0"}}},
	".pi":     {{host: Pi, candidate: RouteVersion{Runtime: "Pi", Version: "1.9.1"}}},
	".agent":  {{host: Antigravity, candidate: RouteVersion{Runtime: "Antigravity App", Version: "2.39.0"}}},
	"_agents": {{host: Antigravity, candidate: RouteVersion{Runtime: "Antigravity App", Version: "2.39.0"}}},
	"_agent":  {{host: Antigravity, candidate: RouteVersion{Runtime: "Antigravity App", Version: "2.39.0"}}},
}

// ProjectDiscoveryFolders 保留所有已知扫描位置，包括版本候选。
func ProjectDiscoveryFolders() map[string][]Host {
	folders := make(map[string][]Host, len(projectReaders))
	for folder, readers := range projectReaders {
		for _, reader := range readers {
			if !slices.Contains(folders[folder], reader.host) {
				folders[folder] = append(folders[folder], reader.host)
			}
		}
	}
	return folders
}

// Readers 只解释本轮发现的入口。Candidate 有值时，仅列出该版本的路由证据。
func (p Profile) Readers(entry Installation) []Reach {
	if entry.Dir == "" || !slices.Contains(entry.Hosts, p.Host) {
		return nil
	}
	reach := Reach{Scope: SurfaceScope{Host: p.Host, Workspace: entry.Workspace}, AsFound: entry.AsFound, Dir: entry.Dir}
	if entry.Workspace == "" {
		return []Reach{reach}
	}
	relative, err := filepath.Rel(string(entry.Workspace), entry.Root)
	if err != nil || filepath.Base(relative) != "skills" {
		return nil
	}
	var readers []Reach
	for _, reader := range projectReaders[filepath.Dir(relative)] {
		if reader.host != p.Host {
			continue
		}
		fact := reach
		if reader.candidate.Version != "" {
			fact.Candidate = new(reader.candidate)
		}
		readers = append(readers, fact)
	}
	return readers
}

// ProjectCommand 用实际发现的原文名称。无名称时给出命令格式。
func (p Profile) ProjectCommand(scope SurfaceScope, entry Installation) string {
	if len(p.ProjectSupport(scope, entry).Levels) == 0 {
		return ""
	}
	return p.NativeCommand(entry.InvocationName)
}

// NativeCommand 只格式化提示。调用结果需要独立会话证据。
func (p Profile) NativeCommand(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "<name>"
	}
	switch p.Host {
	case Codex:
		return "$" + name
	case Pi:
		return "/skill:" + name
	case Claude, Antigravity:
		return "/" + name
	default:
		return ""
	}
}
