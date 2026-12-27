package discovery_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestProjectRecordsS1S2(t *testing.T) {
	l := testkit.New(t)
	home := l.Home
	claude, codex := filepath.Join(home, ".claude.json"), filepath.Join(home, ".codex/config.toml")
	a, b := filepath.Join(home, "A #1"), filepath.Join(home, "B #2")
	other := filepath.Join(home, "other")
	empty := filepath.Join(home, "empty")
	must(t, os.Mkdir(empty, 0755))
	testkit.Write(t, filepath.Join(a, ".claude/skills/a/SKILL.md"), markdown)
	testkit.Write(t, filepath.Join(a, "source/SKILL.md"), markdown)
	testkit.Write(t, filepath.Join(other, ".agents/skills/x/SKILL.md"), markdown)
	testkit.Write(t, filepath.Join(home, ".agents/skills/personal/SKILL.md"), markdown)
	for _, folder := range []string{".agents", ".codex", ".pi", ".agent", "_agents", "_agent"} {
		testkit.Write(t, filepath.Join(b, folder, "skills/demo/SKILL.md"), markdown)
	}
	manual, err := discovery.ProjectRoot(home, other)
	must(t, err)
	scan := discovery.ScanProjects(home, nil)
	if len(scan.Warnings) != 1 || !strings.Contains(scan.Warnings[0].Reason, "手动") || len(scan.Projects) != 0 {
		t.Fatalf("缺记录提示错误 %+v", scan)
	}
	data, err := json.Marshal(map[string]any{"projects": map[string]any{a: nil, empty: nil, home: nil, claude: nil, filepath.Join(home, "deleted"): nil}, "mcpServers": map[string]any{other: nil}})
	must(t, err)
	config := fmt.Sprintf("[projects.'%s'] # 重复\n[projects.%s] # 带转义\ntrust_level = 'trusted'\n[other.%q]\n[[skills.config]]\npath = %q\n", a, strings.Replace(fmt.Sprintf("%q", b), "#", "\\u0023", 1), other, other)
	testkit.Write(t, claude, string(data))
	testkit.Write(t, codex, config)
	scan = discovery.ScanProjects(home, nil)
	if len(scan.Projects) != 2 || len(scan.Entries) != 7 || scan.Outcome != p.Complete || len(scan.Warnings) != 0 ||
		!slices.Equal(scan.Projects[p.CanonicalPath(a)].Hosts, []p.Host{p.Claude, p.Codex}) || len(scan.Projects[p.CanonicalPath(b)].Hosts) != 1 {
		t.Fatalf("自动项目或七种入口不符 %+v", scan)
	}
	for path, want := range map[string]string{claude: string(data), codex: config} {
		got, err := os.ReadFile(path)
		must(t, err)
		if string(got) != want {
			t.Fatal("宿主文件被改写", path)
		}
	}
	files, err := os.ReadDir(l.ConfigDir)
	must(t, err)
	if len(files) != 0 {
		t.Fatal("自动项目被登记", files)
	}
	for _, tc := range []struct {
		file, invalid, restore, host string
		count                        int
	}{
		{claude, `{"projects":null}`, string(data), "Claude Code", 3},
		{codex, "[projects.\"bad]", config, "Codex", 2},
	} {
		testkit.Write(t, tc.file, tc.invalid)
		scan = discovery.ScanProjects(home, []p.RegisteredRoot{manual})
		if len(scan.Projects) != tc.count || scan.Outcome != p.Partial || len(scan.Issues) != 1 || scan.Issues[0].Path != tc.file ||
			!strings.Contains(scan.Issues[0].Reason, tc.host) || !strings.Contains(scan.Issues[0].Reason, "重新扫描") {
			t.Fatalf("坏来源影响其他项目或缺少恢复动作 %+v", scan)
		}
		testkit.Write(t, tc.file, tc.restore)
	}
	header := fmt.Sprintf("[projects.%q]", b)
	for _, tc := range []struct{ config, reason string }{
		{fmt.Sprintf("[projects.%q. ]", b), "第 1 行项目路径格式有误"},
		{header + "\ntrust_level =  # 缺值", "第 2 行缺少赋值"},
		{header + "\n[projects.'" + b + "']", "第 2 行重复定义项目表"},
		{fmt.Sprintf("[projects.%q..tools]", b), "第 1 行项目路径格式有误"},
		{fmt.Sprintf("[projects.%q.tools]\n[projects.%q . 'tools']", b, b), "第 2 行重复定义项目表"},
		{fmt.Sprintf("[projects.%q.tools]\n[projects.%q . tools ]", b, b), "第 2 行重复定义项目表"},
	} {
		testkit.Write(t, codex, tc.config)
		scan = discovery.ScanProjects(home, []p.RegisteredRoot{manual})
		if scan.Outcome != p.Partial || len(scan.Issues) != 1 || scan.Issues[0].Path != codex ||
			!strings.Contains(scan.Issues[0].Reason, tc.reason) || !strings.Contains(scan.Issues[0].Reason, "重新扫描") ||
			len(scan.Projects) != 2 || !scan.Projects[manual.Path].Manual || !slices.Equal(scan.Projects[p.CanonicalPath(a)].Hosts, []p.Host{p.Claude}) {
			t.Errorf("未隔离错误的 Codex 项目表 %q %+v", tc.config, scan)
		}
	}
	testkit.Write(t, codex, header+"\ntrust_level = 'trusted'\n"+fmt.Sprintf(`[projects.%q.tools]
args = [
'#=',
]
[projects.%q.tools.release]
[projects.%q."tools\u002erelease"]
`, b, b, b))
	if scan = discovery.ScanProjects(home, nil); scan.Outcome != p.Complete || len(scan.Projects) != 2 {
		t.Fatal(scan)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		must(t, os.Chmod(codex, 0000))
		denied := discovery.ScanProjects(home, []p.RegisteredRoot{manual})
		must(t, os.Chmod(codex, 0600))
		if len(denied.Projects) != 2 || len(denied.Issues) != 1 || denied.Issues[0].Path != codex || !strings.Contains(denied.Issues[0].Reason, "权限") {
			t.Fatalf("拒读影响其他来源或没有恢复动作 %+v", denied)
		}
	}
	testkit.Write(t, codex, fmt.Sprintf("[other]\ntext = \"\"\"\n[projects.%q]\n\"\"\"\n[projects.relative]\n", other))
	scan = discovery.ScanProjects(home, nil)
	if len(scan.Projects) != 1 || len(scan.Entries) != 1 || len(scan.Issues)+len(scan.Warnings) != 0 {
		t.Fatal(scan)
	}
}

func TestManualProjectsS5S6(t *testing.T) {
	l := testkit.New(t)
	a, b := filepath.Join(l.Home, "A"), filepath.Join(l.Home, "B")
	testkit.Write(t, filepath.Join(a, ".agents/skills/installed/SKILL.md"), markdown)
	testkit.Write(t, filepath.Join(a, "source/SKILL.md"), markdown)
	testkit.Write(t, filepath.Join(a, "vendor/ignored/SKILL.md"), markdown)
	must(t, os.Symlink(filepath.Join(a, "vendor"), filepath.Join(a, "alias")))
	must(t, os.Mkdir(b, 0755))
	r := registry.New(l)
	_, err := r.Load()
	must(t, err)
	for _, path := range []string{a, b} {
		root, err := discovery.ProjectRoot(l.Home, path)
		must(t, err)
		_, err = r.Commit(registry.AddProject(root))
		must(t, err)
	}
	rescan := func() discovery.ProjectScan {
		t.Helper()
		records, err := registry.New(l).Load()
		must(t, err)
		return discovery.ScanProjects(l.Home, records.ProjectRoots)
	}
	testkit.Write(t, filepath.Join(l.Home, ".claude.json"), fmt.Sprintf(`{"projects":{%q:{}}}`, a))
	scan := rescan()
	project := scan.Projects[p.CanonicalPath(a)]
	c := identity.Resolve(scan.ScanResult, p.Records{}, p.LocalEvidence{})
	if !project.Manual || !slices.Equal(project.Hosts, []p.Host{p.Claude}) || len(scan.Projects) != 1 || len(scan.Manual) != 2 || scan.Manual[1].Missing ||
		len(c.Unattributed) != 2 || len(c.Installations) != 1 || c.Installations[0].Workspace != p.CanonicalPath(a) || len(c.Installations[0].Hosts) == 0 ||
		len(scan.Warnings) != 2 || scan.Outcome != p.Complete {
		t.Fatalf("手动范围、排除或零安装错误 %+v %+v", scan, c)
	}
	must(t, os.Remove(b))
	scan = rescan()
	if scan.Outcome != p.Partial || !scan.Manual[1].Missing || len(scan.Issues) != 1 {
		t.Fatal(scan)
	}
	records := p.Records{Mappings: map[p.CanonicalPath]p.SkillID{"missing": {Source: "missing"}}}
	if identity.Resolve(scan.WithPersonal(discovery.Scan(nil, nil)), records, p.LocalEvidence{}).Mappings["missing"].State != p.Unverified {
		t.Fatal("失联导致映射误失效")
	}
	_, err = r.Commit(registry.RemoveProject(p.CanonicalPath(a)))
	must(t, err)
	ten := filepath.Join(b, strings.Repeat("d/", 10))
	eleven := filepath.Join(b, strings.Repeat("e/", 11))
	testkit.Write(t, filepath.Join(ten, "SKILL.md"), markdown)
	testkit.Write(t, filepath.Join(eleven, "SKILL.md"), markdown)
	scan = rescan()
	if len(scan.Entries) != 2 || scan.Projects[p.CanonicalPath(a)].Manual || len(scan.Manual) != 1 || scan.Manual[0].Missing ||
		scan.Outcome != p.Partial || len(scan.Issues) != 1 || scan.Issues[0].Path != eleven || !strings.Contains(scan.Issues[0].Reason, "10") ||
		!slices.ContainsFunc(scan.Entries, func(e p.Entry) bool { return string(e.Dir) == ten }) {
		t.Fatal(scan)
	}
	testkit.Write(t, filepath.Join(l.Home, ".claude.json"), "{}")
	scan = discovery.ScanProjects(l.Home, []p.RegisteredRoot{{Path: p.CanonicalPath(l.Home), AsFound: l.Home}})
	if len(scan.Entries) != 0 || len(scan.Issues) == 0 {
		t.Fatal("禁用根被扫描", scan)
	}
}

func TestOverlappingProjectEntrancesS6(t *testing.T) {
	l := testkit.New(t)
	parent := filepath.Join(l.Home, "repo")
	web := filepath.Join(parent, "web")
	source := filepath.Join(parent, "source")
	testkit.Write(t, filepath.Join(source, "SKILL.md"), markdown)
	for _, workspace := range []string{parent, web} {
		dir := filepath.Join(workspace, ".agents/skills")
		must(t, os.MkdirAll(dir, 0755))
		must(t, os.Symlink(source, filepath.Join(dir, "shared")))
	}
	testkit.Write(t, filepath.Join(l.Home, ".claude.json"), fmt.Sprintf(`{"projects":{%q:{}}}`, web))
	manual, err := discovery.ProjectRoot(l.Home, parent)
	must(t, err)
	scan := discovery.ScanProjects(l.Home, []p.RegisteredRoot{manual})
	c := identity.Resolve(scan.ScanResult, p.Records{}, p.LocalEvidence{})
	if len(scan.Entries) != 3 || len(c.Unattributed) != 2 || len(c.Installations) != 2 || c.Installations[0].RowID == c.Installations[1].RowID ||
		c.Installations[0].Workspace == c.Installations[1].Workspace || c.Installations[0].Dir != c.Installations[1].Dir {
		t.Fatalf("同一原件的两个工作区入口有误，发现 %d，安装 %+v", len(scan.Entries), c.Installations)
	}
}
