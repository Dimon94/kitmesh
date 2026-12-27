package projection

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

var _ p.ApplyProject = (*Projection)(nil).ApplyProject

func (s *Projection) ApplyProject(approved p.Impact, current p.Records) []p.Readback {
	if len(approved.Targets) == 0 {
		return nil
	}
	scope := approved.Scope
	results := make([]p.Readback, len(approved.Targets))
	for i, target := range approved.Targets {
		results[i] = s.projectReadback(scope, target)
	}
	err := s.applyProject(scope, approved.Targets, current)
	for i := range results {
		r := &results[i]
		if err != nil {
			fail(r, &r.Entry, r.Target.Path, err)
			continue
		}
		r.Entry = p.Verified
		if r.Index == p.VerificationNotExecuted {
			r.Index = p.Verified
		}
	}
	return results
}

func (s *Projection) applyProject(scope p.SurfaceScope, targets []p.InstallTarget, current p.Records) error {
	for _, t := range targets {
		if reason := scope.Host.ProjectSupport().Rejection(t.Claim.Level); reason != "" {
			return blocked(t.SelectedEntry.AsFound, reason)
		}
		if scope.Workspace == "" || t.Claim.Host != scope.Host || t.SelectedEntry.Workspace != scope.Workspace {
			return blocked(t.SelectedEntry.AsFound, "目标与已确认的实际工作区或宿主不符。请重新选择。")
		}
	}
	actual, err := registry.New(s.locations).Load()
	if err != nil {
		var load *registry.LoadError
		if errors.As(err, &load) {
			return blocked(load.Path, load.Error())
		}
		return err
	}
	scan := discovery.ScanProjects(s.locations.Home, actual.ProjectRoots)
	var profile p.Profile
	for _, status := range hostprofile.Inspect(s.locations) {
		if status.Profile.Host != scope.Host {
			continue
		}
		if status.ProgramIssue.Path != "" {
			return issueError(status.ProgramIssue)
		}
		if status.RootIssue.Path != "" {
			return issueError(status.RootIssue)
		}
		profile = status.Profile
		break
	}
	choices := make(map[p.CanonicalPath]p.ExposureLevel, len(targets))
	for _, t := range targets {
		selected := t.SelectedEntry
		if current.SchemaVersion != actual.SchemaVersion ||
			projectLevel(current, selected.Dir, scope.Host) != projectLevel(actual, selected.Dir, scope.Host) {
			return blocked(selected.AsFound, "项目登记已变化。请重新读取后确认。")
		}
		i := slices.IndexFunc(scan.Entries, func(entry p.Entry) bool {
			return entry.AsFound == selected.AsFound && entry.Dir == selected.Dir &&
				entry.Workspace == scope.Workspace && entry.DirectoryID == selected.DirectoryID &&
				entry.MarkdownID == selected.MarkdownID && entry.Fingerprint == selected.Fingerprint
		})
		if i < 0 {
			return blocked(selected.AsFound, "无法核实已确认的项目入口。请重新扫描后选择。")
		}
		entry := scan.Entries[i]
		if reason := profile.ProjectSupport(scope, projectInstallation(entry)).Rejection(t.Claim.Level); reason != "" {
			return blocked(entry.AsFound, reason)
		}
		if !inside(string(scope.Workspace), string(entry.Dir)) || slices.ContainsFunc(scan.Entries, func(other p.Entry) bool {
			return other.Dir == entry.Dir && other.Workspace != scope.Workspace && slices.Contains(other.Hosts, scope.Host)
		}) {
			return blocked(entry.AsFound, "实际技能路径与其他范围共用。请直接选择此工作区内的独立入口。")
		}
		if _, repeated := choices[entry.Dir]; repeated {
			return blocked(entry.AsFound, "同一实际入口重复选择。请重新确认。")
		}
		choices[entry.Dir] = t.Claim.Level
	}

	paths := s.projectPaths(scope)
	checkLocation := func(file string) error {
		base := s.locations.Home
		if paths.index != "" && inside(paths.index, file) {
			base = s.locations.ConfigDir
		}
		return checkProjectLocation(base, file, scan.Projects, actual.ProjectRoots)
	}
	if err := checkLocation(paths.config); err != nil {
		return err
	}
	switch scope.Host {
	case p.Pi:
		return applyPiProject(paths, scope, profile, choices, scan.Entries, checkLocation)
	case p.Codex:
		return applyCodexProject(paths.config, choices)
	}
	return blocked(string(scope.Workspace), "请选择支持的项目宿主。")
}

func projectLevel(records p.Records, dir p.CanonicalPath, host p.Host) p.ExposureLevel {
	for _, c := range records.ProjectClaims {
		if c.Path == dir && c.Host == host {
			return c.Level
		}
	}
	return p.Direct
}

func projectInstallation(entry p.Entry) p.Installation {
	return p.Installation{
		Workspace: entry.Workspace, Root: entry.Root, AsFound: entry.AsFound, Dir: entry.Dir,
		Hosts: entry.Hosts, Name: entry.Name, InvocationName: entry.InvocationName,
	}
}

func (s *Projection) projectReadback(scope p.SurfaceScope, target p.InstallTarget) p.Readback {
	paths := s.projectPaths(scope)
	target.Path = paths.config
	target.IndexPath, target.IndexMode, target.RulePath = "", "", ""
	r := p.Readback{Target: target, Rule: p.NotApplicable, Index: p.NotApplicable}
	if scope.Host == p.Pi && target.Claim.Level == p.Indexed {
		r.Target.IndexPath, r.Target.IndexMode = paths.index, p.IndexCatalog
		r.Index = p.VerificationNotExecuted
	}
	return r
}

func (s *Projection) InspectProject(scope p.SurfaceScope, entry p.Entry) (p.ExposureLevel, p.Readback) {
	target := p.InstallTarget{SelectedEntry: entry, Claim: p.Claim{Host: scope.Host}}
	paths := s.projectPaths(scope)
	profile := hostprofile.ProfileFor(s.locations.Home, scope.Host)
	if support := profile.ProjectSupport(scope, projectInstallation(entry)); len(support.Levels) == 0 {
		r := s.projectReadback(scope, target)
		fail(&r, &r.Entry, entry.AsFound, blocked(entry.AsFound, support.Rejection(p.Direct)))
		return p.Unselected, r
	}
	var level p.ExposureLevel
	var err error
	switch scope.Host {
	case p.Pi:
		level, err = inspectPiProject(paths, scope.Workspace, entry)
	case p.Codex:
		level, err = inspectCodexProject(paths.config, entry.Dir)
	}
	target.Claim.Level = level
	r := s.projectReadback(scope, target)
	if err != nil {
		if level == p.Indexed {
			r.Entry = p.Verified
			fail(&r, &r.Index, r.Target.IndexPath, err)
			return level, r
		}
		fail(&r, &r.Entry, paths.config, err)
		return p.Unselected, r
	}
	r.Entry = p.Verified
	if r.Index == p.VerificationNotExecuted {
		r.Index = p.Verified
	}
	return level, r
}

type projectPaths struct {
	config, extension, index string
}

func checkProjectLocation(base, path string, projects map[p.CanonicalPath]p.Project, manual []p.RegisteredRoot) error {
	relative, err := filepath.Rel(base, path)
	if err != nil || !filepath.IsLocal(relative) {
		return blocked(path, "写入位置超出用户目录。请核对设置路径。")
	}
	var physical string
	for dir := base; ; dir = filepath.Dir(dir) {
		physical, err = filepath.EvalSymlinks(dir)
		if err == nil {
			suffix, err := filepath.Rel(dir, base)
			if err != nil {
				return err
			}
			physical = filepath.Join(physical, suffix)
			break
		}
		if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(dir) == dir {
			return err
		}
	}
	physicalPath := filepath.Join(physical, relative)
	dir := base
	for part := range strings.SplitSeq(filepath.Dir(relative), string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		exists, err := directory(dir)
		if err != nil {
			return err
		}
		if !exists {
			break
		}
	}
	for root := range projects {
		if inside(string(root), physicalPath) {
			return blocked(path, "本机设置位置与项目重叠。请先移出项目目录。")
		}
	}
	for _, root := range manual {
		if inside(string(root.Path), physicalPath) {
			return blocked(path, "本机设置位置与项目重叠。请先移出项目目录。")
		}
	}
	return nil
}

type projectFile struct {
	path string
	info fs.FileInfo
	data []byte
}

func openProjectFile(path string) (projectFile, error) {
	file := projectFile{path: path}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return file, err
	}
	if !info.Mode().IsRegular() {
		return file, blocked(path, "此位置需要普通文件。请移走占位或恢复原文件后重新确认。")
	}
	file.info = info
	file.data, err = os.ReadFile(path)
	return file, err
}

func (file projectFile) verifyUnchanged() error {
	now, err := openProjectFile(file.path)
	if err != nil {
		return err
	}
	equalInfo := file.info == nil && now.info == nil ||
		file.info != nil && now.info != nil && os.SameFile(file.info, now.info)
	if !equalInfo || !bytes.Equal(now.data, file.data) {
		return blocked(file.path, "本机文件在替换前发生变化。请重新读取并确认。")
	}
	return nil
}

func (file projectFile) replace(data []byte, beforeReplace func() error) error {
	if bytes.Equal(file.data, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(file.path), 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file.path), ".kitmesh-project-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	var modeErr error
	if file.info != nil {
		modeErr = tmp.Chmod(file.info.Mode().Perm())
	}
	if err := errors.Join(writeErr, modeErr, tmp.Close()); err != nil {
		return err
	}
	if beforeReplace != nil {
		if err := beforeReplace(); err != nil {
			return err
		}
	}
	if err := file.verifyUnchanged(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), file.path); err != nil {
		return err
	}
	actual, err := readRegular(file.path)
	if err != nil {
		return err
	}
	if !bytes.Equal(actual, data) {
		return blocked(file.path, "本机设置读回与目标不符。请重新读取当前内容。")
	}
	return nil
}

func projectMarkdown(dir p.CanonicalPath) string {
	return filepath.Join(string(dir), "SKILL.md")
}

func projectConfigError(path string, err error) error {
	return blocked(path, fmt.Sprintf("无法核实本机配置。请检查文件格式并重新确认。%v", err))
}
