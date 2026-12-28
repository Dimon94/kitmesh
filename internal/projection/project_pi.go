package projection

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

const projectIndexName = "kitmesh-project-index"
const projectIndexDescription = "按名称和描述搜索当前工作区的按需技能。"
const piProjectHeader = "// KitMesh managed Pi extension for project-scoped skill exposure (schema v1)."

const piProjectExtension = piProjectHeader + `
import fs from "node:fs";
import path from "node:path";

export default function (pi) {
  const agentDir = process.env.PI_CODING_AGENT_DIR || path.join(process.env.HOME || process.env.USERPROFILE, ".pi", "agent");
  const config = path.join(agentDir, "kitmesh-project-skills.json");
  const read = () => JSON.parse(fs.readFileSync(config, "utf8"));
  const real = (file) => {
    try { return fs.realpathSync(file); }
    catch (err) { if (err.code === "ENOENT") return file; throw err; }
  };

  pi.on("before_agent_start", (event, ctx) => {
    const { skills, skillMeta, projectIndexes } = read();
    const opts = event.systemPromptOptions;
    const cwd = real(opts.cwd || ctx.cwd);
    opts.skills = opts.skills.filter(({ filePath }) => {
      const file = real(filePath);
      return !skills[file] || skillMeta[file].projectRoot !== cwd;
    });
    const index = projectIndexes[cwd];
    if (index) opts.skills.push({ ...index, source: "kitmesh", disableModelInvocation: false });
  });

  pi.on("input", (event, ctx) => {
    const command = event.text.match(/^\/skill:([^\s]+)(?:\s|$)/);
    if (!command) return { action: "continue" };
    const { skills, skillMeta } = read();
    const cwd = real(ctx.cwd);
    for (const file of Object.keys(skills)) {
      const meta = skillMeta[file];
      if (skills[file] === "disabled" && meta.projectRoot === cwd && meta.name === command[1]) {
        return { action: "handled" };
      }
    }
    return { action: "continue" };
  });
}
`

type piProjectConfig struct {
	Skills  map[string]p.ExposureLevel `json:"skills"`
	Meta    map[string]piProjectMeta   `json:"skillMeta"`
	Indexes map[string]piProjectIndex  `json:"projectIndexes"`
}

type piProjectMeta struct {
	Name      string          `json:"name"`
	Workspace p.CanonicalPath `json:"projectRoot"`
}

type piProjectIndex struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	FilePath    string `json:"filePath"`
	BaseDir     string `json:"baseDir"`
}

func (s *Projection) projectPaths(scope p.SurfaceScope) projectPaths {
	switch scope.Host {
	case p.Codex:
		return projectPaths{config: filepath.Join(s.locations.Home, ".codex", "config.toml")}
	case p.Pi:
		agent := filepath.Join(s.locations.Home, ".pi", "agent")
		hash := sha256.Sum256([]byte(scope.Workspace))
		return projectPaths{
			config:    filepath.Join(agent, "kitmesh-project-skills.json"),
			extension: filepath.Join(agent, "extensions", "kitmesh-project-skills", "index.ts"),
			index:     filepath.Join(s.locations.ConfigDir, "com.dimon.kitmesh", "project-indexes", "pi", fmt.Sprintf("%x", hash[:8])),
		}
	default:
		return projectPaths{}
	}
}

func readPiProject(path string) (projectFile, piProjectConfig, error) {
	file, err := openProjectFile(path)
	cfg := piProjectConfig{
		Skills:  make(map[string]p.ExposureLevel),
		Meta:    make(map[string]piProjectMeta),
		Indexes: make(map[string]piProjectIndex),
	}
	if err != nil || file.info == nil {
		return file, cfg, err
	}
	if err := json.Unmarshal(file.data, &cfg, json.RejectUnknownMembers(true)); err != nil {
		return file, cfg, projectConfigError(path, err)
	}
	if cfg.Skills == nil || cfg.Meta == nil || cfg.Indexes == nil || len(cfg.Skills) != len(cfg.Meta) {
		return file, cfg, projectConfigError(path, errors.New("Pi 项目技能和路径信息不完整。"))
	}
	for file, level := range cfg.Skills {
		if !filepath.IsAbs(file) || !filepath.IsAbs(string(cfg.Meta[file].Workspace)) ||
			(level != p.Indexed && level != p.ManualOnly && level != p.Disabled) {
			return projectFile{}, cfg, projectConfigError(path, errors.New("Pi 项目技能路径或档位无效。"))
		}
	}
	return file, cfg, nil
}

func projectIndexBody() []byte {
	return []byte("---\nname: " + projectIndexName + "\ndescription: " + projectIndexDescription +
		"\n---\n\n打开本技能同目录的 catalog.tsv，按名称和描述查找技能，再读取 skill_md_path 指向的 SKILL.md。\n")
}

func applyPiProject(paths projectPaths, scope p.SurfaceScope, profile p.Profile, choices map[p.CanonicalPath]p.ExposureLevel, entries []p.Entry, checkLocation func(string) error) error {
	config, cfg, err := readPiProject(paths.config)
	if err != nil {
		return err
	}
	workspace := scope.Workspace
	found := make(map[string]p.Entry)
	for _, entry := range entries {
		if len(profile.ProjectSupport(scope, projectInstallation(entry)).Levels) != 0 {
			found[projectMarkdown(entry.Dir)] = entry
		}
	}
	for dir, level := range choices {
		file := projectMarkdown(dir)
		if meta, exists := cfg.Meta[file]; exists && meta.Workspace != workspace {
			return blocked(file, "Pi 配置中的此路径归属另一工作区。请重新核对实际入口。")
		}
		if level == p.Direct {
			delete(cfg.Skills, file)
			delete(cfg.Meta, file)
		} else {
			entry := found[file]
			cfg.Skills[file] = level
			cfg.Meta[file] = piProjectMeta{Name: cmp.Or(entry.InvocationName, entry.Name), Workspace: workspace}
		}
	}
	if config.info == nil && len(cfg.Skills) == 0 {
		return nil
	}
	if err := checkLocation(paths.extension); err != nil {
		return err
	}
	extension, err := openProjectFile(paths.extension)
	if err != nil {
		return err
	}
	if extension.info != nil && !bytes.HasPrefix(extension.data, []byte(piProjectHeader+"\n")) {
		return blocked(paths.extension, "此位置已有其他扩展。请核对归属并移走占位。")
	}
	indexPath := filepath.Join(paths.index, "SKILL.md")
	index, hadIndex := cfg.Indexes[string(workspace)]
	if hadIndex && (index.FilePath != indexPath || index.BaseDir != paths.index || index.Name != projectIndexName) {
		return blocked(paths.config, "Pi 项目索引位置与实际工作区不符。请核对配置后重新确认。")
	}
	rows := make(map[string]indexRow)
	for file, level := range cfg.Skills {
		if level != p.Indexed || cfg.Meta[file].Workspace != workspace {
			continue
		}
		entry, ok := found[file]
		if !ok {
			return blocked(file, "按需技能已失联。请恢复实际入口后重新确认。")
		}
		if !validIndexPath(file) {
			return invalidIndexPath(file)
		}
		rows[file] = rowFor(p.InstallTarget{Path: string(entry.Dir)}, entry)
	}
	var skill, catalog projectFile
	if hadIndex || len(rows) > 0 {
		if err := checkLocation(indexPath); err != nil {
			return err
		}
		skill, err = openProjectFile(indexPath)
		if err != nil {
			return err
		}
		catalog, err = openProjectFile(filepath.Join(paths.index, "catalog.tsv"))
		if err != nil {
			return err
		}
		if !hadIndex && (skill.info != nil || catalog.info != nil) {
			return blocked(paths.index, "此位置已有未归属的项目索引。请核对后移走占位。")
		}
	}
	if len(rows) == 0 {
		delete(cfg.Indexes, string(workspace))
	} else {
		cfg.Indexes[string(workspace)] = piProjectIndex{projectIndexName, projectIndexDescription, indexPath, paths.index}
		data, err := encodeRows(rows, p.IndexCatalog)
		if err != nil {
			return err
		}
		if err := skill.replace(projectIndexBody(), nil); err != nil {
			return err
		}
		if err := catalog.replace(data, nil); err != nil {
			return err
		}
	}
	data, err := json.Marshal(cfg, json.Deterministic(true))
	if err != nil {
		return err
	}
	if err := config.replace(data, nil); err != nil {
		return err
	}
	if err := extension.replace([]byte(piProjectExtension), nil); err != nil {
		return err
	}
	if hadIndex && len(rows) == 0 {
		for _, file := range []projectFile{skill, catalog} {
			if file.info == nil {
				continue
			}
			if err := file.verifyUnchanged(); err != nil {
				return err
			}
			if err := os.Remove(file.path); err != nil {
				return err
			}
		}
	}
	return nil
}

func inspectPiProject(paths projectPaths, workspace p.CanonicalPath, entry p.Entry) (p.ExposureLevel, error) {
	_, cfg, err := readPiProject(paths.config)
	if err != nil {
		return p.Unselected, err
	}
	file := projectMarkdown(entry.Dir)
	level := cfg.Skills[file]
	if level == p.Unselected || cfg.Meta[file].Workspace != workspace {
		return p.Direct, nil
	}
	source, err := readRegular(paths.extension)
	if err != nil {
		return p.Unselected, err
	}
	if !bytes.Equal(source, []byte(piProjectExtension)) {
		return p.Unselected, blocked(paths.extension, "Pi 扩展内容与当前协议不符。请重新核对本机设置。")
	}
	if level != p.Indexed {
		return level, nil
	}
	index := cfg.Indexes[string(workspace)]
	path := filepath.Join(paths.index, "SKILL.md")
	if index.FilePath != path || index.BaseDir != paths.index || index.Name != projectIndexName {
		return level, blocked(paths.config, "Pi 项目索引位置与实际工作区不符。请重新核对本机设置。")
	}
	body, err := readRegular(path)
	if err != nil {
		return level, err
	}
	if !bytes.Equal(body, projectIndexBody()) {
		return level, blocked(path, "Pi 项目索引正文与当前协议不符。请重新核对本机设置。")
	}
	catalog := filepath.Join(paths.index, "catalog.tsv")
	data, err := readRegular(catalog)
	if err != nil {
		return level, err
	}
	row := rowFor(p.InstallTarget{Path: string(entry.Dir)}, entry)
	if line := row.Name + "\t" + row.Description + "\t" + row.Path; !slices.Contains(strings.Split(string(data), "\n"), line) {
		return level, blocked(catalog, "Pi 项目静态表缺少目标技能。请重新核对当前索引。")
	}
	return level, nil
}
