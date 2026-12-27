package hostprofile_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestProfileSurfaceS1S3S5S10S11S19(t *testing.T) {
	testGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	f := testkit.NewSurface(t)
	projectPath := func(root p.CanonicalPath, folder string) string {
		return filepath.Join(string(root), folder, "skills", "alpha")
	}
	first, second := projectPath(f.First.Root, ".agents"), projectPath(f.Second.Root, ".agents")
	candidate, claude := projectPath(f.First.Root, ".pi"), projectPath(f.First.Root, ".claude")
	for _, path := range []string{first, candidate, claude} {
		testkit.Write(t, filepath.Join(path, "SKILL.md"), "---\nname: alpha\ndescription: 同名项目技能\n---\n"+path)
	}
	testkit.Write(t, filepath.Join(second, "SKILL.md"), "---\ndescription: 同名目录，原文未提供名称\n---\n正文\n")
	before, err := os.ReadFile(f.RegistryPath)
	if err != nil {
		t.Fatal(err)
	}
	records, err := registry.New(f.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	scan := discovery.ScanProjects(f.Home, records.ProjectRoots).WithPersonal(discovery.Scan(discovery.Roots(f.Home), records.Originals))
	catalog := identity.Resolve(scan, records, p.LocalEvidence{})
	installation := func(path string, workspace p.CanonicalPath) p.Installation {
		t.Helper()
		for _, entry := range catalog.Installations {
			if entry.AsFound == path && entry.Workspace == workspace {
				return entry
			}
		}
		t.Fatalf("缺少入口 %s，工作区 %s", path, workspace)
		return p.Installation{}
	}
	shared := installation(f.SharedPath, "")
	if shared.Dir != p.CanonicalPath(filepath.Join(string(f.First.Root), "alpha")) {
		t.Fatal(shared)
	}
	for _, entry := range catalog.Installations {
		if entry.AsFound == filepath.Join(string(f.First.Root), "beta") || entry.AsFound == filepath.Join(string(f.Second.Root), "alpha") {
			t.Fatalf("纯源码或预期登记变成实际安装：%+v", entry)
		}
	}
	if len(records.Claims) != 1 || records.Claims[0].Level != p.Disabled || records.Claims[0].ResumeLevel() != p.ManualOnly ||
		(p.Claim{Level: p.Disabled}).ResumeLevel() != p.Indexed {
		t.Fatal(records.Claims)
	}

	testkit.SourceHosts(t, f.Locations, "codex", "claude", "pi", "agy")
	profiles, blocked := hostprofile.InstallOptions(f.Locations)
	if len(profiles) != 4 || len(blocked) != 0 {
		t.Fatalf("宿主资格不完整：%+v %+v", profiles, blocked)
	}
	var sharedReaders []p.Host
	for _, profile := range profiles {
		for _, reach := range profile.Readers(shared) {
			if reach.Scope.Workspace != "" || reach.Dir != shared.Dir || reach.AsFound != f.SharedPath || reach.Candidate != nil {
				t.Fatalf("个人共享读者没有绑定实际入口：%+v", reach)
			}
			sharedReaders = append(sharedReaders, reach.Scope.Host)
		}
		scope := p.SurfaceScope{Host: profile.Host}
		levels := profile.Support(scope).Levels
		if !slices.Equal(levels, []p.ExposureLevel{p.Indexed, p.Direct, p.ManualOnly, p.Disabled}) ||
			!slices.Equal(profile.Levels, levels[:3]) {
			t.Fatalf("个人改档和首装未分开：%s %+v", profile.Host, profile)
		}
		scope.Workspace = f.First.Root
		entry := installation(first, f.First.Root)
		switch profile.Host {
		case p.Pi:
			other := installation(second, f.Second.Root)
			legacy := installation(candidate, f.First.Root)
			readers := profile.Readers(legacy)
			if len(readers) != 1 || readers[0].Candidate == nil || readers[0].Scope != scope ||
				len(profile.ProjectSupport(scope, legacy).Levels) != 0 || len(profile.ProjectSupport(scope, other).Levels) != 0 ||
				!slices.Equal(profile.ProjectSupport(scope, entry).Levels, levels) ||
				profile.ProjectCommand(scope, entry) != "/skill:alpha" || profile.ProjectCommand(scope, other) != "" ||
				profile.ProjectCommand(scope, legacy) != "" || other.Name != "alpha" ||
				profile.ProjectCommand(p.SurfaceScope{Host: p.Pi, Workspace: f.Second.Root}, other) != "/skill:<name>" {
				t.Fatalf("Pi 项目入口、候选或工作区错误：%+v %+v", entry, readers)
			}
			t.Logf("Pi %s %s，另一工作区 %s 和版本候选 %s 各自分列", profile.ProjectCommand(scope, entry), entry.Dir, other.Dir, legacy.AsFound)
		case p.Codex:
			support := profile.ProjectSupport(scope, entry)
			if !slices.Equal(support.Levels, []p.ExposureLevel{p.Direct, p.Disabled}) ||
				support.Rejection(p.Indexed) != profile.Support(scope).Rejection(p.Indexed) || support.Rejection(p.Indexed) == "" ||
				support.Rejection(p.ManualOnly) == "" || profile.ProjectCommand(scope, entry) != "$alpha" {
				t.Fatalf("Codex 项目支持或提示错误：%+v", support)
			}
			t.Logf("Codex %s %s，%s", profile.ProjectCommand(scope, entry), entry.Dir, support.Rejection(p.Indexed))
		case p.Claude, p.Antigravity:
			if profile.Host == p.Claude {
				entry = installation(claude, f.First.Root)
			}
			reach := profile.Readers(entry)
			support := profile.ProjectSupport(scope, entry)
			reason := support.Rejection(p.Direct)
			if len(reach) == 0 || reach[0].Candidate != nil || len(support.Levels) != 0 || profile.ProjectCommand(scope, entry) != "" ||
				reason != profile.Support(scope).Rejection(p.Direct) ||
				profile.Host == p.Claude && !strings.Contains(reason, "同名") ||
				profile.Host == p.Antigravity && (!strings.Contains(reason, "项目外") || len(reach) != 2 || reach[1].Candidate == nil) {
				t.Fatalf("应保留可查看入口与各自限制：%+v %+v", reach, support)
			}
		}
	}
	if !slices.Equal(sharedReaders, []p.Host{p.Codex, p.Pi, p.Antigravity}) {
		t.Fatal(sharedReaders)
	}
	t.Logf("个人共享 %s → %s，读者 %v，缺件的 Claude Code 仍可恢复仅手动", shared.AsFound, shared.Dir, sharedReaders)

	projector := projection.New(f.Locations, "")
	item := func(root p.CanonicalPath) p.Registration {
		path := p.CanonicalPath(filepath.Join(string(root), "alpha"))
		return p.Registration{Original: p.Original{Path: path}, Install: &p.FirstInstall{
			ID: p.SkillID{Source: f.First.Source, RelativeDir: "alpha"}, Root: root, Slug: "alpha",
			Targets: map[p.Host]p.ExposureLevel{p.Claude: p.ManualOnly},
		}}
	}
	// PreviewInstallation 用 Git 核实两个独立检出。仅为该步恢复测试入口的 Git。
	t.Setenv("PATH", filepath.Join(f.Home, "bin")+string(os.PathListSeparator)+filepath.Dir(testGit))
	for _, root := range []p.CanonicalPath{f.First.Root, f.Second.Root} {
		plan, err := projector.PreviewInstallation([]p.Registration{item(root)}, catalog, records)
		if err != nil || len(plan.Targets) != 1 || plan.Targets[0].Root != root || plan.Targets[0].Claim.Level != p.ManualOnly {
			t.Fatalf("未保留所选同名物理检出：%+v %v", plan, err)
		}
	}
	occupied := filepath.Join(f.Home, ".claude", "skills", "alpha", "SKILL.md")
	testkit.Write(t, occupied, "---\nname: alpha\n---\n异源占位\n")
	if plan, err := projector.PreviewInstallation([]p.Registration{item(f.Second.Root)}, catalog, records); err == nil || len(plan.Targets) != 0 {
		t.Fatalf("异源占位获得首装授权：%+v %v", plan, err)
	}
	if after, err := os.ReadFile(f.RegistryPath); err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("只读查询改变登记：%v", err)
	}
}

func TestProfileQualificationS2S22(t *testing.T) {
	f := testkit.New(t)
	testkit.SourceHosts(t, f, "codex", "claude", "pi")
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		if err := os.Remove(claude); err != nil {
			t.Fatal(err)
		}
	} else if err := os.Chmod(claude, 0o644); err != nil {
		t.Fatal(err)
	}
	claudeRoot := filepath.Join(f.Home, ".claude", "skills")
	if err := os.MkdirAll(claudeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	piRoot := filepath.Join(f.Home, ".pi", "agent", "skills")
	if err := os.MkdirAll(filepath.Dir(piRoot), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.Home, "missing"), piRoot); err != nil {
		t.Fatal(err)
	}
	pref := filepath.Join(f.ConfigDir, "com.dimon.kitmesh", "remembered-source-hosts.json")
	testkit.Write(t, pref, `["pi","claude","antigravity"]`)
	status := map[p.Host]hostprofile.Status{}
	for _, item := range hostprofile.Inspect(f) {
		status[item.Profile.Host] = item
	}
	if got := status[p.Claude]; got.Program != "" || got.ProgramIssue.Reason == "" ||
		(runtime.GOOS != "windows" && got.ProgramIssue.Path != claude) || got.Profile.Root != claudeRoot || got.RootIssue.Path != "" {
		t.Fatalf("空目录或不可执行文件被当成安装：%+v", got)
	}
	if got := status[p.Pi]; got.Program == "" || got.RootIssue.Path != piRoot || got.RootIssue.Reason == "" {
		t.Fatalf("失效链接没有保留根阻断：%+v", got)
	}
	opts, blocked := hostprofile.InstallOptions(f)
	if len(opts) != 1 || opts[0].Host != p.Codex || len(blocked) != 1 || blocked[0].Host != p.Pi || blocked[0].Path != piRoot {
		t.Fatalf("可选和阻断未分开：%+v %+v", opts, blocked)
	}
	if got := status[p.Antigravity]; got.Program != "" || got.ProgramIssue.Path == "" || got.ProgramIssue.Reason == "" {
		t.Fatalf("旧偏好或空档案授予宿主资格：%+v", got)
	}
	t.Logf("%s：不可执行 %s，失效链接 %s，Codex 保持可选", runtime.GOOS, status[p.Claude].ProgramIssue.Path, blocked[0].Path)
	if err := os.Remove(piRoot); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		testkit.SourceHosts(t, f, "claude")
	} else if err := os.Chmod(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := hostprofile.Available(f); len(got) != 3 {
		t.Fatalf("恢复程序和根后应立即重新取得资格：%+v", got)
	}
	if _, err := os.Lstat(piRoot); !os.IsNotExist(err) {
		t.Fatalf("资格查询创建根：%v", err)
	}
	if data, err := os.ReadFile(pref); err != nil || string(data) != `["pi","claude","antigravity"]` {
		t.Fatalf("资格查询修改旧偏好：%q %v", data, err)
	}
}
