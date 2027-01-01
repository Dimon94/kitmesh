package app_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestProjectScopeS1S2S3S11(t *testing.T) {
	l := testkit.New(t)
	main, linked := filepath.Join(l.Home, "Atlas"), filepath.Join(l.Home, "a")
	const file = ".claude/skills/release/SKILL.md"
	testkit.Write(t, filepath.Join(main, file), skill("release")+"主树")
	testkit.Repository(t, main, "")
	testkit.Git(t, main, "worktree", "add", "--detach", linked)
	testkit.Write(t, filepath.Join(linked, file), skill("release")+"链接树")
	claude, codex := filepath.Join(l.Home, ".claude.json"), filepath.Join(l.Home, ".codex/config.toml")
	writeJSON(t, claude, map[string]any{"projects": map[string]bool{main: true, linked: true}, "mcpServers": map[string]bool{"keep": true}})
	testkit.Write(t, codex, "[projects.")
	before := disk(t, l)
	a := app.Open(l)
	m := a.Model()
	if m.ActiveScope() != app.Projects || len(m.Projects.Issues) != 1 || m.Projects.Issues[0].Path != codex || len(m.Catalog.Checkouts) != 2 || m.Library.Count != 1 {
		t.Fatal(m)
	}
	a.Toggle(m.Library.Groups[0].ID)
	row := a.Model().Library.Groups[0].Rows[0]
	a.Read(row.RowID, "")
	if r := a.Model().Reader; r.Path != filepath.Join(main, file) || r.Text != skill("release")+"主树" {
		t.Fatal(r)
	}
	a.CloseReader()
	if !a.Model().Library.Groups[0].Expanded || !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal("阅读后分组或磁盘内容变化")
	}
	a.SelectScope(app.Personal)
	testkit.Write(t, claude, "{}")
	testkit.Write(t, codex, "[projects.'"+linked+"']")
	a.Rescan()
	if m = a.Model(); m.Library.Count != 0 || m.ActiveScope() != app.Personal || len(m.Projects.Issues) != 0 {
		t.Fatal(m)
	}
	a.Search("ReLeAsE")
	if m = a.Model(); m.Library.Count != 1 || len(m.Catalog.Checkouts) != 1 {
		t.Fatal(m)
	}
	a.Read(m.Library.Groups[0].Rows[0].RowID, "")
	if r := a.Model().Reader; r.Path != filepath.Join(linked, file) || r.Text != skill("release")+"链接树" {
		t.Fatal(r)
	}
	a.CloseReader()
	a.Search("")
	if a.Model().Library.Count != 0 {
		t.Fatal("未恢复个人范围")
	}
	t.Log("主树与链接树归并，保留两处检出，重扫后只读链接树")
	if err := a.AddProject(main); err != nil {
		t.Fatal(err)
	}
	a.SelectScope(app.Projects)
	m = a.Model()
	auto := readmodel.AutomaticProjects(m.Catalog)
	if len(auto) != 1 || auto[0].Workspace != p.CanonicalPath(linked) || auto[0].Count != 1 ||
		len(m.Catalog.Projects[p.CanonicalPath(main)].Hosts) != 0 || len(m.Catalog.Checkouts) != 2 ||
		m.Library.Count != 1 || m.Library.Groups[0].Workspace != p.CanonicalPath(main) {
		t.Fatalf("自动来源、展示代表或实际检出错误 %+v %+v", auto, m)
	}
}

func TestProjectDanglingRegistryS8(t *testing.T) {
	l := testkit.New(t)
	a := app.Open(l)
	reg := filepath.Join(support(l), "registry.json")
	if err := os.Mkdir(support(l), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("offline.json", reg); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(l.Home, "Atlas")
	testkit.Write(t, filepath.Join(root, "SKILL.md"), skill("draft"))
	err := a.AddProject(root)
	target, readErr := os.Readlink(reg)
	if err == nil || !strings.Contains(err.Error(), reg) || !strings.Contains(err.Error(), "重新读取") ||
		readErr != nil || target != "offline.json" || len(a.Model().Records.ProjectRoots) != 0 || a.Model().Library.Count != 0 {
		t.Fatal(err, target, readErr, a.Model())
	}
	a.Rescan()
	if a.Model().Blocked == nil {
		t.Fatal("悬空链接被当作空登记")
	}
	if err := os.Remove(reg); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	if m := a.Model(); m.Blocked != nil || len(m.Records.ProjectRoots) != 0 {
		t.Fatal(m)
	}
}

func TestProjectParentAfterLinkS4(t *testing.T) {
	l := testkit.New(t)
	leaf := filepath.Join(l.Home, "other", "leaf")
	if err := os.MkdirAll(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(l.Home, "link")
	if err := os.Symlink(leaf, link); err != nil {
		t.Fatal(err)
	}
	for _, base := range []string{l.Home, filepath.Dir(leaf)} {
		testkit.Write(t, filepath.Join(base, "source", "SKILL.md"), skill("source"))
	}
	chosen := link + "/../source"
	want, err := os.Stat(chosen)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Open(l).AddProject(chosen); err != nil {
		t.Fatal(err)
	}
	m := app.Open(l).Model()
	if len(m.Records.ProjectRoots) != 1 || m.Library.Count != 1 || m.Library.Groups[0].Workspace != m.Records.ProjectRoots[0].Path {
		t.Fatal(m)
	}
	got, err := os.Stat(string(m.Records.ProjectRoots[0].Path))
	if err != nil || !os.SameFile(want, got) {
		t.Fatal(chosen, m.Records.ProjectRoots, err)
	}
}

func TestProjectRootSkillAndInstallationS5S6(t *testing.T) {
	for _, host := range []string{".claude", ".agents", ".codex", ".pi", ".agent", "_agents", "_agent"} {
		t.Run(host, func(t *testing.T) {
			l := testkit.New(t)
			root := filepath.Join(l.Home, "Atlas")
			claude := filepath.Join(l.Home, ".claude.json")
			installed := filepath.Join(root, host, "skills/publish")
			testkit.Write(t, filepath.Join(root, "SKILL.md"), skill("build"))
			testkit.Write(t, filepath.Join(installed, "SKILL.md"), skill("publish"))
			a := app.Open(l)
			check := func(stage string, rows, saved, sources int) {
				t.Helper()
				m := a.Model()
				project := m.Catalog.Projects[p.CanonicalPath(root)]
				if m.Library.Count != rows || len(m.Catalog.Installations) != 1 || len(m.Projects.Entries) != rows ||
					len(m.Records.ProjectRoots) != saved || len(project.Hosts) != sources ||
					m.Catalog.Installations[0].Dir != p.CanonicalPath(installed) || len(m.Projects.Issues) != 0 {
					t.Errorf("%s: %+v", stage, m)
				}
				a.Search("build")
				if m := a.Model(); m.Library.Count != saved || saved == 1 && len(m.Library.Groups[0].Rows[0].Hosts) != 0 {
					t.Errorf("%s: 根源码搜索 %+v", stage, m.Library)
				}
				a.Search("publish")
				if m := a.Model(); m.Library.Count != 1 || len(m.Library.Groups[0].Rows[0].Hosts) == 0 {
					t.Errorf("%s: 安装搜索 %+v", stage, m.Library)
				}
				a.Search("")
			}
			if err := a.AddProject(root); err != nil {
				t.Fatal(err)
			}
			check("直接添加", 2, 1, 0)
			records := map[string]any{"projects": map[string]bool{root: true}}
			writeJSON(t, claude, records)
			a.Rescan()
			check("双来源", 2, 1, 1)
			testkit.Write(t, claude, "{}")
			a.Rescan()
			check("移去宿主记录后重扫", 2, 1, 0)
			a = app.Open(l)
			check("移去宿主记录后重开", 2, 1, 0)
			writeJSON(t, claude, records)
			a.Rescan()
			if err := a.RemoveProject(p.CanonicalPath(root)); err != nil {
				t.Fatal(err)
			}
			check("移去手动登记", 1, 0, 1)
		})
	}
}

func TestProjectSettingsS4S5S6S8S9(t *testing.T) {
	l := testkit.New(t)
	project, empty := filepath.Join(l.Home, "Handbook"), filepath.Join(l.Home, "empty")
	path := filepath.Join(project, "draft/SKILL.md")
	testkit.Write(t, path, skill("draft"))
	if err := os.Mkdir(empty, 0755); err != nil {
		t.Fatal(err)
	}
	a := app.Open(l)
	if err := a.AddProject(l.Home); err == nil || !strings.Contains(err.Error(), "主目录") {
		t.Fatal(err)
	}
	if err := a.AddProject(project); err != nil {
		t.Fatal(err)
	}
	a.Search("handbook")
	if m := a.Model(); m.Library.Count != 1 || len(m.Library.Groups[0].Rows[0].Hosts) != 0 || m.Records.SchemaVersion != 3 {
		t.Fatal(m)
	}
	if err := a.AddProject(project); err == nil || !strings.Contains(err.Error(), "已添加") {
		t.Fatal(err)
	}
	reg := filepath.Join(support(l), "registry.json")
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		before := disk(t, l)
		if err := os.Chmod(support(l), 0555); err != nil {
			t.Fatal(err)
		}
		err := a.AddProject(empty)
		if restore := os.Chmod(support(l), 0755); restore != nil {
			t.Fatal(restore)
		}
		var pathErr *os.PathError
		if !errors.Is(err, os.ErrPermission) || !errors.As(err, &pathErr) || filepath.Dir(pathErr.Path) != filepath.Dir(reg) ||
			!strings.HasPrefix(err.Error(), "无法保存登记 "+reg+"。请恢复配置目录写入权限后重试。") ||
			len(a.Model().Projects.Manual) != 1 || !reflect.DeepEqual(before, disk(t, l)) {
			t.Fatal(err, a.Model())
		}
	}
	if err := a.AddProject(empty); err != nil {
		t.Fatal(err)
	}
	a = app.Open(l)
	if m := a.Model(); len(m.Projects.Manual) != 2 || m.Projects.Manual[0].Path != project || m.Projects.Manual[1].Path != empty || m.Library.Count != 1 {
		t.Fatal(m)
	}
	if err := a.RemoveProject(p.CanonicalPath(project)); err != nil {
		t.Fatal(err)
	}
	a = app.Open(l)
	if m := a.Model(); m.Library.Count != 0 || len(m.Projects.Manual) != 1 || m.Projects.Manual[0].Path != empty || disk(t, l)[path] != skill("draft") {
		t.Fatal(m)
	}
	if err := os.Remove(empty); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	if !a.Model().Projects.Manual[0].Missing {
		t.Fatal(a.Model())
	}
	testkit.Write(t, filepath.Join(empty, ".claude/skills/live/SKILL.md"), skill("live"))
	writeJSON(t, filepath.Join(l.Home, ".claude.json"), map[string]any{"projects": map[string]bool{empty: true}})
	a.Rescan()
	if m := a.Model(); m.Library.Count != 1 || m.Projects.Manual[0].Missing || !m.Catalog.Projects[p.CanonicalPath(empty)].Manual {
		t.Fatal(m)
	}
	writeJSON(t, reg, registration(3))
	before := disk(t, l)
	if err := a.AddProject(project); err == nil || !strings.Contains(err.Error(), "重新读取") || len(a.Model().Projects.Manual) != 1 || !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal(err, a.Model())
	}
	a.Rescan()
	if m := a.Model(); len(m.Projects.Manual) != 0 || m.Library.Count != 1 || m.Catalog.Projects[p.CanonicalPath(empty)].Manual || !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal(m)
	}
	t.Log("拒写保留旧清单，重试和重开保序，失联复原，外部改写后按盘面重读")
}

func TestProjectExposureRejectsUnboundAndFailedReadback(t *testing.T) {
	for _, tc := range []string{"入口移出项目", "宿主不读取", "配置损坏", "第二宿主失败", "登记漂移"} {
		t.Run(tc, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "pi")
			root := filepath.Join(l.Home, "demo")
			dir := filepath.Join(root, ".agents", "skills", "lint")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("lint"))
			a := app.Open(l)
			if err := a.AddProject(root); err != nil {
				t.Fatal(err)
			}
			it := p.Selection{Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)}, Host: p.Pi, Level: p.Indexed}
			items := []p.Selection{it}
			if tc == "第二宿主失败" {
				it.Host, it.Level = p.Codex, p.Disabled
				items = append([]p.Selection{it}, items...)
			}
			review, err := a.PreviewExposure(items)
			if err != nil || len(review.Targets) != len(items) {
				t.Fatal(err, review)
			}
			reg := filepath.Join(support(l), "registry.json")
			switch tc {
			case "入口移出项目":
				if err := os.Rename(dir, filepath.Join(l.Home, "moved")); err != nil {
					t.Fatal(err)
				}
			case "宿主不读取":
				other := filepath.Join(root, ".claude", "skills", "lint")
				testkit.Write(t, filepath.Join(other, "SKILL.md"), skill("lint"))
				review.Targets[0].Path = other
			case "配置损坏", "第二宿主失败":
				testkit.Write(t, filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json"), "{")
			case "登记漂移":
				data, err := os.ReadFile(reg)
				if err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, reg, string(data)+" ")
			}
			before, err := os.ReadFile(reg)
			if err != nil {
				t.Fatal(err)
			}
			if err := a.ConfirmExposure(review); err == nil || a.Model().Exposure.Err == nil {
				t.Fatal("未核实项目写入却报告成功")
			}
			after, err := os.ReadFile(reg)
			if err != nil || !bytes.Equal(before, after) || len(a.Model().Records.ProjectClaims) != 0 {
				t.Fatal(err, string(after))
			}
		})
	}
}

func TestProjectExposureQueue(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "pi")
	root := filepath.Join(l.Home, "sample")
	for _, name := range []string{"alpha", "beta"} {
		testkit.Write(t, filepath.Join(root, ".agents", "skills", name, "SKILL.md"), skill(name))
	}
	testkit.Write(t, filepath.Join(l.Home, ".claude.json"), fmt.Sprintf(`{"projects":{%q:{}}}`, root))
	posted := make(chan func(), 4)
	a := app.OpenWithPost(l, func(f func()) { posted <- f })
	defer a.TerminateInFlight()
	(<-posted)()
	for _, name := range []string{"alpha", "alpha", "beta"} {
		dir := filepath.Join(root, ".agents", "skills", name)
		review, err := a.PreviewExposure([]p.Selection{{Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)}, Host: p.Pi, Level: p.Indexed}})
		if err != nil || len(review.Targets) != 1 {
			t.Fatal(err, review)
		}
		review.Origin = name
		if err := a.ConfirmExposure(review); err != nil {
			t.Fatal(err)
		}
	}
	if len(a.Model().PendingExposure) != 2 {
		t.Fatal(a.Model().PendingExposure)
	}
	for _, name := range []string{"alpha", "beta"} {
		(<-posted)()
		if result := a.Model().Exposure; result.Err != nil || result.Origin != name {
			t.Fatal(result)
		}
	}
	data, err := os.ReadFile(filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json"))
	if err != nil || len(a.Model().Records.ProjectClaims) != 2 || !bytes.Contains(data, []byte("alpha/SKILL.md")) || !bytes.Contains(data, []byte("beta/SKILL.md")) {
		t.Fatal(err, string(data))
	}
}
