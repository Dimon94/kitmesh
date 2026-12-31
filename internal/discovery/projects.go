package discovery

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// Sources 按 Claude Code、Codex 排列。Manual 与登记顺序一致，包含空目录和失联项。
// Warnings 记录预期排除和缺少宿主记录。Issues 表示本轮读取不完整。
type ProjectScan struct {
	p.ScanResult
	Sources, Manual []p.RootReport
	Warnings        []p.Issue
}

// WithPersonal 保留个人根的报告，合并后只需读取一次本地证据并归因一次。
func (s ProjectScan) WithPersonal(personal p.ScanResult) p.ScanResult {
	if (s.Outcome != p.Complete && personal.Outcome == p.Complete) ||
		(personal.Outcome == p.Failed && len(s.Entries) > 0) {
		personal.Outcome = p.Partial
	}
	personal.Projects = s.Projects
	personal.Entries = append(personal.Entries, s.Entries...)
	personal.Worktrees = append(personal.Worktrees, s.Worktrees...)
	personal.Issues = append(personal.Issues, s.Issues...)
	return personal
}

var projectFolders = map[string][]p.Host{
	".claude": {p.Claude},
	".agents": {p.Codex, p.Pi, p.Antigravity},
	".codex":  {p.Codex},
	".pi":     {p.Pi},
	".agent":  {p.Antigravity},
	"_agents": {p.Antigravity},
	"_agent":  {p.Antigravity},
}

// ProjectRoots 列出宿主在项目内读取的全部技能根。
func ProjectRoots(workspace p.CanonicalPath, host p.Host) []string {
	var roots []string
	for _, folder := range slices.Sorted(maps.Keys(projectFolders)) {
		if slices.Contains(projectFolders[folder], host) {
			roots = append(roots, filepath.Join(string(workspace), folder, "skills"))
		}
	}
	return roots
}

// ScanProjects 只从本轮宿主记录和已加载的手动根发现项目。先保留全部实际入口，再选展示代表。
func ScanProjects(home string, manual []p.RegisteredRoot) ProjectScan {
	return ScanProjectsContext(context.Background(), home, manual)
}

func ScanProjectsContext(ctx context.Context, home string, manual []p.RegisteredRoot) ProjectScan {
	var result ProjectScan
	candidates := make(map[p.CanonicalPath]p.Project)
	result.readHosts(home, candidates)
	for _, saved := range manual {
		root, err := ProjectRoot(home, saved.AsFound)
		if err == nil && !pathmatch.Directory(string(saved.Path), string(root.Path)) {
			err = fmt.Errorf("项目文件夹已改指其他目录。请恢复 %s 后重新扫描。", saved.Path)
		}
		result.Manual = append(result.Manual, p.RootReport{Path: saved.AsFound, Missing: err != nil})
		if err != nil {
			result.Issues = append(result.Issues, p.Issue{Path: saved.AsFound, Reason: err.Error()})
			continue
		}
		project := candidates[root.Path]
		project.Manual = true
		candidates[root.Path] = project
	}
	s := scan{ctx: ctx, ScanResult: result.ScanResult, worktrees: make(map[string]bool)}
	folders := slices.Sorted(maps.Keys(projectFolders))
	for _, workspace := range slices.Sorted(maps.Keys(candidates)) {
		r := rootScan{scan: &s, workspace: workspace, projects: candidates, warnings: &result.Warnings, home: home}
		if candidates[workspace].Manual {
			r.root.Path = string(workspace)
			r.seen = make(map[p.FileID]bool)
			r.visit(r.root.Path, os.ModeDir, "", 0)
		}
		entryDepth := 0
		if len(candidates[workspace].Hosts) == 0 {
			entryDepth = 2
		}
		for _, folder := range folders {
			path := filepath.Join(string(workspace), folder, "skills")
			info, err := os.Lstat(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				s.issue(path, err.Error())
				continue
			}
			if !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			r.root = p.PersonalRoot{Path: path, Hosts: projectFolders[folder]}
			r.seen = make(map[p.FileID]bool)
			r.visit(path, info.Mode(), "", entryDepth)
		}
	}
	s.selectProjects(candidates)
	s.canceled(home)
	s.Outcome = p.Complete
	if len(s.Issues) > 0 {
		s.Outcome = p.Partial
		if len(s.Entries) == 0 {
			s.Outcome = p.Failed
		}
	}
	result.ScanResult = s.ScanResult
	return result
}

func (r *rootScan) enterProject(path, dir string, depth int, isLink bool) bool {
	if depth > 0 || dir != path {
		if denied := deniedProjectDir(filepath.Base(path), dir, string(r.workspace)); denied != "" {
			*r.warnings = append(*r.warnings, p.Issue{Path: path, Reason: "已按项目排除规则跳过目录 " + denied + "。"})
			return false
		}
	}
	if depth > 10 {
		r.issue(path, "项目扫描已达到 10 层深度上限。请单独添加更深的项目文件夹。")
		return false
	}
	if isLink || path == r.root.Path && dir != path {
		if _, err := ProjectRoot(r.home, path); err != nil {
			r.issue(path, err.Error())
			return false
		}
	}
	if depth == 0 {
		return true
	}
	if nested, ok := r.projects[p.CanonicalPath(path)]; ok {
		if nested.Manual {
			return false
		}
		r.workspace = p.CanonicalPath(path)
	}
	folder := filepath.Dir(path)
	hosts := projectFolders[filepath.Base(folder)]
	if filepath.Base(path) == "skills" && hosts != nil {
		if filepath.Dir(folder) == string(r.workspace) {
			return path == r.root.Path
		}
		r.root = p.PersonalRoot{Path: path, Hosts: hosts}
		r.seen = make(map[p.FileID]bool)
	}
	return true
}

func deniedProjectDir(name, dir, root string) string {
	relative, err := filepath.Rel(root, dir)
	if err != nil {
		relative = dir
	}
	for _, part := range append([]string{name}, strings.Split(relative, string(filepath.Separator))...) {
		switch part {
		case ".build", ".git", ".gradle", ".swiftpm", ".venv", "Carthage", "DerivedData", "Pods", "build", "dist", "node_modules", "out", "target", "vendor", "venv":
			return part
		}
	}
	return ""
}

type projectKey struct{ common, relative string }

func (s *scan) selectProjects(candidates map[p.CanonicalPath]p.Project) {
	s.Projects = make(map[p.CanonicalPath]p.Project)
	for _, entry := range s.Entries {
		s.Projects[entry.Workspace] = candidates[entry.Workspace]
	}
	representatives := make(map[projectKey]p.CanonicalPath)
	keys := make(map[p.CanonicalPath]projectKey)
	commonDirs := make(map[p.CanonicalPath]string)
	for _, workspace := range slices.Sorted(maps.Keys(s.Projects)) {
		path := string(workspace)
		key := projectKey{relative: path}
		root, err := s.nearestWorktree(path)
		if err != nil {
			s.issue(path, err.Error())
		}
		main := false
		if root != "" {
			common, ok := commonDirs[root]
			if !ok {
				out, err := localGit(s.ctx, string(root), "rev-parse", "--path-format=absolute", "--git-common-dir")
				if err == nil {
					common, err = filepath.EvalSymlinks(strings.TrimSuffix(string(out), "\n"))
				}
				if err != nil {
					s.issue(string(root), "无法读取 Git 公共目录。请检查工作树后重新扫描。"+err.Error())
				}
				commonDirs[root] = common
			}
			if common != "" {
				key.common = common
				key.relative, _ = filepath.Rel(string(root), path)
				main = common == filepath.Join(string(root), ".git")
			}
		}
		keys[workspace] = key
		if main || representatives[key] == "" {
			representatives[key] = workspace
		}
	}
	for workspace, project := range s.Projects {
		project.Representative = representatives[keys[workspace]]
		s.Projects[workspace] = project
	}
}
