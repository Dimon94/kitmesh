package projection

import (
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type ProjectTarget struct {
	p.SurfaceScope
	Dir p.CanonicalPath
}

type ProjectConfig struct {
	Level p.ExposureLevel
	Gap   p.Issue
}

const (
	malformedProjectConfig  = "项目配置不可解析"
	unreadableProjectConfig = "无法读取项目配置"
	changedProjectConfig    = "配置文件在预览后被改动。"
)

// Malformed 区分配置解析失败与配置可解析但入口或索引无法核实。
func (c ProjectConfig) Malformed() bool {
	return strings.HasPrefix(c.Gap.Reason, malformedProjectConfig)
}

func (c ProjectConfig) BlocksConfirmation() bool {
	return c.Malformed() || strings.HasPrefix(c.Gap.Reason, unreadableProjectConfig) || c.Gap.Reason == changedProjectConfig
}

func projectConfigGap(path, reason string) ProjectConfig {
	return ProjectConfig{Gap: p.Issue{Path: path, Reason: reason}}
}

func (s *Projection) InspectProjectConfigs(targets map[ProjectTarget]string) map[ProjectTarget]ProjectConfig {
	return s.InspectProjectConfigsChecked(targets, nil, nil)
}

// InspectProjectConfigsChecked 从每个宿主的一次读取核对配置字节、解析结果和目标档位。
func (s *Projection) InspectProjectConfigsChecked(targets map[ProjectTarget]string, codex *CodexConfigSnapshot, pi *PiConfigSnapshot) map[ProjectTarget]ProjectConfig {
	out := make(map[ProjectTarget]ProjectConfig, len(targets))
	var readPi, readCodex func(ProjectTarget, string) ProjectConfig
	for target, name := range targets {
		switch target.Host {
		case p.Pi:
			if readPi == nil {
				readPi = s.piProjectReader(pi)
			}
			out[target] = readPi(target, name)
		case p.Codex:
			if readCodex == nil {
				readCodex = s.codexProjectReader(codex)
			}
			out[target] = readCodex(target, name)
		}
	}
	return out
}

func unreadableProjectReader(path string, err error, checked bool) func(ProjectTarget, string) ProjectConfig {
	if !checked {
		return func(ProjectTarget, string) ProjectConfig { return projectConfigGap(path, unreadableProjectConfig) }
	}
	gap := issue(path, err)
	gap.Reason = unreadableProjectConfig + "。" + gap.Reason
	return func(ProjectTarget, string) ProjectConfig { return ProjectConfig{Gap: gap} }
}

func (s *Projection) piProjectReader(expected *PiConfigSnapshot) func(ProjectTarget, string) ProjectConfig {
	path, extension, indexRoot := s.piPaths()
	snap, err := s.ReadPiConfig()
	if err != nil {
		return unreadableProjectReader(path, err, expected != nil)
	}
	cfg, err := parsePi(path, snap.Data, snap.Existed)
	if err != nil {
		gap := issue(path, err)
		gap.Reason = malformedProjectConfig
		if len(snap.Data) == 0 {
			gap.Reason += "，文件为空"
		}
		return func(ProjectTarget, string) ProjectConfig { return ProjectConfig{Gap: gap} }
	}
	if expected != nil && !snap.Equal(*expected) {
		return func(ProjectTarget, string) ProjectConfig { return projectConfigGap(path, changedProjectConfig) }
	}
	readExtension := false
	var extensionGap p.Issue
	type indexRead struct {
		rows string
		gap  p.Issue
	}
	indexes := map[p.CanonicalPath]indexRead{}
	return func(target ProjectTarget, name string) ProjectConfig {
		file := filepath.Join(string(target.Dir), "SKILL.md")
		level, configured := cfg.Skills[file]
		if !configured {
			return ProjectConfig{Level: p.Direct}
		}
		if !readExtension {
			extensionGap = piExtensionGap(extension)
			readExtension = true
		}
		if extensionGap != (p.Issue{}) {
			return ProjectConfig{Gap: extensionGap}
		}
		meta := cfg.SkillMeta[file]
		switch level {
		case p.ManualOnly:
			if meta.ProjectRoot != string(target.Workspace) {
				return projectConfigGap(path, "仅手动设置的工作区不符")
			}
		case p.Disabled:
			if meta.ProjectRoot != string(target.Workspace) || meta.Name != name {
				return projectConfigGap(path, "停用设置的工作区或技能名不符")
			}
		case p.Indexed:
			if meta.ProjectRoot != string(target.Workspace) {
				return projectConfigGap(path, "按需设置的工作区不符")
			}
			index, ok := indexes[target.Workspace]
			if !ok {
				entry := cfg.ProjectIndexes[meta.ProjectRoot]
				expected := filepath.Join(indexRoot, projectHash(meta.ProjectRoot))
				switch {
				case entry.BaseDir != "" && (entry.BaseDir != expected || entry.FilePath != filepath.Join(expected, "SKILL.md")):
					index.gap = p.Issue{Path: path, Reason: "索引位置与工作区不符"}
				default:
					index.rows, index.gap = piIndexRows(path, entry)
				}
				indexes[target.Workspace] = index
			}
			if index.gap != (p.Issue{}) {
				return ProjectConfig{Gap: index.gap}
			}
			if !piIndexContains(index.rows, file) {
				return projectConfigGap(filepath.Join(cfg.ProjectIndexes[meta.ProjectRoot].BaseDir, "catalog.tsv"), "索引缺少该技能")
			}
		default:
			return projectConfigGap(path, "无法识别配置档位")
		}
		return ProjectConfig{Level: level}
	}
}

func piExtensionGap(path string) p.Issue {
	data, _, err := readOptional(path)
	switch {
	case err != nil:
		return p.Issue{Path: path, Reason: "无法读取 Pi 扩展"}
	case string(data) != piExtensionSource:
		return p.Issue{Path: path, Reason: "Pi 扩展缺失或已变化"}
	default:
		return p.Issue{}
	}
}

func piIndexRows(config string, entry piIndex) (string, p.Issue) {
	if entry.BaseDir == "" || entry.FilePath == "" {
		return "", p.Issue{Path: config, Reason: "找不到索引"}
	}
	if _, exists, err := readOptional(entry.FilePath); err != nil {
		return "", p.Issue{Path: entry.FilePath, Reason: "无法读取索引"}
	} else if !exists {
		return "", p.Issue{Path: entry.FilePath, Reason: "找不到索引"}
	}
	catalog := filepath.Join(entry.BaseDir, "catalog.tsv")
	rows, exists, err := readOptional(catalog)
	if err != nil {
		return "", p.Issue{Path: catalog, Reason: "无法读取索引"}
	}
	if !exists {
		return "", p.Issue{Path: catalog, Reason: "找不到索引"}
	}
	return string(rows), p.Issue{}
}

func piIndexContains(rows, skill string) bool {
	return strings.Contains(rows, "\t"+tsvCell(skill)+"\n")
}

func (s *Projection) codexProjectReader(expected *CodexConfigSnapshot) func(ProjectTarget, string) ProjectConfig {
	snap, err := s.ReadCodexConfig()
	if err != nil {
		return unreadableProjectReader(s.codexPath(), err, expected != nil)
	}
	levels, err := parseCodexProjectConfig(snap.Path, snap.Data)
	if err != nil {
		gap := issue(snap.Path, err)
		gap.Reason = malformedProjectConfig
		return func(ProjectTarget, string) ProjectConfig { return ProjectConfig{Gap: gap} }
	}
	if expected != nil && !snap.Equal(*expected) {
		return func(ProjectTarget, string) ProjectConfig { return projectConfigGap(snap.Path, changedProjectConfig) }
	}
	return func(target ProjectTarget, _ string) ProjectConfig {
		if got, ok := levels[filepath.Join(string(target.Dir), "SKILL.md")]; ok {
			return got
		}
		return ProjectConfig{Level: p.Direct}
	}
}

func parseCodexProjectConfig(path string, data []byte) (map[string]ProjectConfig, error) {
	var doc struct {
		Skills struct {
			Config []struct {
				Path    string `toml:"path"`
				Enabled *bool  `toml:"enabled"`
			} `toml:"config"`
		} `toml:"skills"`
	}
	if err := toml.Unmarshal(data, &doc); err != nil {
		return nil, issueError{Path: path, Reason: "Codex 项目配置不可解析。请修复后重新选择。", RawErr: err.Error()}
	}
	levels := map[string]ProjectConfig{}
	for _, config := range doc.Skills.Config {
		level := p.Direct
		if config.Enabled != nil && !*config.Enabled {
			level = p.Disabled
		}
		if existing, ok := levels[config.Path]; ok && existing.Level != level {
			levels[config.Path] = projectConfigGap(path, "同一技能有冲突的设置")
		} else {
			levels[config.Path] = ProjectConfig{Level: level}
		}
	}
	return levels, nil
}
