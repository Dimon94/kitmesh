package app_test

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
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
		if err == nil || !strings.Contains(err.Error(), reg) || len(a.Model().Projects.Manual) != 1 || !reflect.DeepEqual(before, disk(t, l)) {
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
