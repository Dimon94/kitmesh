package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func desktop(t *testing.T, a *App) func(func(SkillReadModel) bool) {
	t.Helper()
	queue := make(chan func(), 32)
	a.post = func(f func()) { queue <- f }
	t.Cleanup(a.TerminateInFlight)
	return func(until func(SkillReadModel) bool) {
		t.Helper()
		timeout := time.After(10 * time.Second)
		for !until(a.Model()) {
			select {
			case f := <-queue:
				f()
			case <-timeout:
				t.Fatalf("等待发布超时 %+v", a.Model().CheckView)
			}
		}
	}
}

func finished(m SkillReadModel) bool { return m.Progress == nil && m.Summary != nil }

func TestCheckWindowS1S2S8S9(t *testing.T) {
	f := testkit.NewCheckouts(t)
	a := Open(f.Locations)
	tr := testkit.NewTransport(f.Remote)
	a.fetch = tr.Fetch
	wait := desktop(t, a)
	a.CheckNow()
	if a.Model().Progress != nil {
		t.Fatal("关窗后仍可检查")
	}
	a.WindowOpened()
	wait(finished)
	first := a.Model()
	if first.Summary.Succeeded != 2 || len(first.Candidates()) != 2 {
		t.Fatal(first.CheckView)
	}
	a.DismissCheckSummary()
	if m := a.Model(); m.Summary != nil || m.ByRoot[f.First.Root].Last == nil {
		t.Fatal(m.CheckView)
	}
	a.WindowOpened()
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	if len(tr.Events()) != 4 || a.Model().Progress != nil || len(a.Model().Candidates()) != 2 {
		t.Fatal(tr.Events())
	}
	file := filepath.Join(f.ConfigDir, "com.dimon.kitmesh", "registry.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, file, string(data)+"\n")
	a.CheckNow()
	wait(finished)
	if m := a.Model(); m.Summary.Failed != 2 || len(m.Candidates()) != 0 || len(m.Errors) != 2 {
		t.Fatal(m.CheckView)
	}
	found := false
	for _, err := range a.Model().Errors {
		found = found || strings.Contains(err.Error(), file)
	}
	if !found {
		t.Fatal(a.Model().Errors)
	}
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })

	a.fetch = func(context.Context, p.Target) error { return errors.New("离线") }
	a.CheckNow()
	wait(finished)
	if a.Model().Summary.Outcome != p.RunFailed {
		t.Fatal(a.Model().Summary)
	}
	last := a.Model().LastChecked()
	for _, hours := range []int{23, 24, 25} {
		a.WindowClosed()
		a.now = func() time.Time { return last.Add(time.Duration(hours) * time.Hour) }
		a.WindowOpened()
		if (a.Model().Progress != nil) != (hours > 24) {
			t.Fatalf("%d 小时意外触发", hours)
		}
		t.Logf("距失败 %d 小时，启动 %t", hours, a.Model().Progress != nil)
	}
	wait(finished)
	a.WindowClosed()
	testkit.Git(t, string(f.First.Root), "remote", "remove", "origin")
	testkit.Git(t, string(f.Second.Root), "remote", "remove", "origin")
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	a.WindowOpened()
	if a.Model().Progress != nil || a.Model().ByRoot[f.First.Root].Last != nil {
		t.Fatal(a.Model().CheckView)
	}
	a.CheckNow()
	wait(finished)
	if a.Model().Summary.Skipped != 2 || len(a.Model().Candidates()) != 0 {
		t.Fatal(a.Model().CheckView)
	}
	t.Setenv("PATH", t.TempDir())
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	a.CheckNow()
	if a.Model().Progress != nil || !strings.Contains(a.Model().CheckBlocked, "Git") {
		t.Fatal(a.Model().CheckView)
	}
}

func TestCheckProjectGateAndDanglingRegistryS2S8(t *testing.T) {
	f := testkit.NewCheckouts(t)
	testkit.Git(t, string(f.First.Root), "remote", "remove", "origin")
	codex := filepath.Join(f.Home, ".codex", "config.toml")
	project := filepath.Join(f.Home, "Broken")
	testkit.Write(t, filepath.Join(project, ".codex/skills/release/SKILL.md"), "---\nname: release\ndescription: 发布\n---\n")
	testkit.Write(t, codex, fmt.Sprintf("[projects.%q]\ntrust_level = # 缺值", project))
	a := Open(f.Locations)
	wait := desktop(t, a)
	tr := testkit.NewTransport(f.Remote)
	a.fetch = tr.Fetch
	a.WindowOpened()
	a.CheckNow()
	if m := a.Model(); m.CheckBlocked == "" || m.Progress != nil || len(m.Catalog.Projects) != 0 || len(m.Candidates()) != 0 || len(tr.Events()) != 0 {
		t.Fatal(m.CheckView, m.Projects)
	}
	testkit.Write(t, codex, "")
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	if m := a.Model(); m.Progress != nil || m.CheckBlocked != "" {
		t.Fatal(m.CheckView)
	}
	_, release := tr.Pause(f.Second.Root)
	a.CheckNow()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Total == 1 })
	file := filepath.Join(f.ConfigDir, "com.dimon.kitmesh", "registry.json")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing.json", file); err != nil {
		t.Fatal(err)
	}
	release()
	wait(finished)
	m := a.Model()
	link, err := os.Readlink(file)
	failure := m.Errors[f.Second.Root]
	if err != nil || link != "missing.json" || m.Summary.Outcome != p.RunFailed || failure == nil || !strings.Contains(failure.Error(), file) || len(m.Candidates()) != 0 || len(m.Records.Observations) != 0 || m.ByRoot[f.Second.Root].Last != nil {
		t.Fatal(link, err, m.CheckView)
	}
	t.Logf("损坏来源零取回，修复后手动检查，首次写入保留外部链接 %s，%v", link, failure)
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	a.CheckNow()
	if m := a.Model(); m.Blocked == nil || m.Progress != nil || len(m.Candidates()) != 0 || len(tr.Events()) != 2 {
		t.Fatal(m.CheckView, tr.Events())
	}
}

func TestCheckProjectS4S6S11S14(t *testing.T) {
	f := testkit.NewCheckouts(t)
	a := Open(f.Locations)
	wait := desktop(t, a)
	tr := testkit.NewTransport(f.Remote)
	a.fetch = tr.Fetch
	_, release := tr.Pause(f.Second.Root)
	a.Toggle(a.Model().Library.Groups[0].ID)
	a.WindowOpened()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == 1 })
	if m := a.Model(); m.Progress.Total != 2 || len(m.Candidates()) != 1 || !m.Library.Groups[0].Expanded {
		t.Fatal(m.CheckView)
	}
	a.WindowClosed()
	a.WindowOpened()
	a.CheckNow()
	leaf := filepath.Join(f.Home, "actual", "leaf")
	if err := os.MkdirAll(leaf, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.Home, "link")
	if err := os.Symlink(leaf, link); err != nil {
		t.Fatal(err)
	}
	b := filepath.Join(filepath.Dir(leaf), "Manual")
	testkit.Git(t, f.Home, "clone", "-q", f.Remote, b)
	testkit.Git(t, b, "remote", "set-url", "origin", "https://example.invalid/Other/Manual.git")
	installed := filepath.Join(b, ".claude/skills/publish/SKILL.md")
	testkit.Write(t, installed, "---\nname: publish\ndescription: 发布\n---\n")
	testkit.Write(t, filepath.Join(f.Home, ".claude.json"), fmt.Sprintf(`{"projects":{%q:{}}}`, b))
	if err := a.AddProject(link + "/../Manual"); err != nil {
		t.Fatal(err)
	}
	wait(func(m SkillReadModel) bool { return !m.Loading })
	a.SelectScope(Projects)
	a.Search("publish")
	selected := a.Model().Library.Groups[0].Rows[0].RowID
	a.Read(selected, "")
	release()
	wait(finished)
	m := a.Model()
	auto := readmodel.AutomaticProjects(m.Catalog)
	row := m.Library.Groups[0].Rows[0]
	if row.RowID != selected || len(auto) != 1 || auto[0].Workspace != p.CanonicalPath(b) || auto[0].Count != 2 || len(row.Hosts) != 1 || row.Hosts[0] != p.Claude || len(row.Checkouts) != 1 || row.Checkouts[0].Root != p.CanonicalPath(b) || m.ByRoot[p.CanonicalPath(b)].Last != nil {
		t.Fatal(auto, row, m.CheckView)
	}
	if m.Query != "publish" || m.Scope != Projects || m.Reader == nil || m.Reader.RowID != row.RowID || m.Reader.Path != installed || m.Library.Count != 1 || m.Summary.Succeeded != 2 || len(tr.Events()) != 4 || len(m.Candidates()) != 2 {
		t.Fatal(m.CheckView, m.Library, m.Reader, tr.Events())
	}
	a.CloseReader()
	rec, err := registry.New(f.Locations).Load()
	if err != nil || len(rec.ProjectRoots) != 1 || rec.ProjectRoots[0].Path != p.CanonicalPath(b) || len(rec.Observations) != 2 || !rec.Observations[f.Second.Root].Succeeded {
		t.Fatal(rec, err)
	}
	t.Logf("A 成功，B %s、页签 %d、搜索 %s、原文 %s，取回 %v", b, m.Scope, m.Query, m.Reader.Path, tr.Events())
	_, release = tr.Pause(f.Second.Root)
	a.fetch = func(ctx context.Context, target p.Target) error {
		err := tr.Fetch(ctx, target)
		if target.Checkout == f.Second {
			return errors.New("远端不可用")
		}
		return err
	}
	a.CheckNow()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == 2 })
	if m := a.Model(); m.Progress.Total != 3 || m.ByRoot[f.Second.Root].Last == nil || !m.ByRoot[f.Second.Root].Last.Succeeded {
		t.Fatal(m.CheckView)
	}
	c := filepath.Join(filepath.Dir(leaf), "Another")
	testkit.Write(t, filepath.Join(c, "SKILL.md"), "---\nname: added\ndescription: another\n---\n")
	if err := a.AddProject(link + "/../Another"); err != nil {
		t.Fatal(err)
	}
	wait(func(m SkillReadModel) bool { return !m.Loading })
	a.Search("Another")
	release()
	wait(finished)
	m = a.Model()
	rec, err = registry.New(f.Locations).Load()
	if err != nil || len(rec.ProjectRoots) != 2 || rec.ProjectRoots[1].Path != p.CanonicalPath(c) || len(rec.Observations) != 3 || !rec.Observations[p.CanonicalPath(b)].Succeeded || rec.Observations[f.Second.Root].RemoteTipSHA != "" || m.ByRoot[f.Second.Root].Last.Succeeded || m.Summary.Outcome != p.RunPartial || m.Query != "Another" || m.Library.Count != 1 || m.Scope != Projects || len(tr.Events()) != 10 {
		t.Fatal(m.CheckView, rec, err, tr.Events())
	}
	t.Logf("A 失败，已保存项目 %v，失败槽 %+v", rec.ProjectRoots, rec.Observations[f.Second.Root])
}

func TestCheckClosingScanS3(t *testing.T) {
	f := testkit.NewCheckouts(t)
	a := Open(f.Locations)
	wait := desktop(t, a)
	a.Rescan()
	a.WindowOpened()
	a.WindowClosed()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	if a.Model().Progress != nil {
		t.Fatal("关窗后迟发")
	}
	if _, err := os.Stat(filepath.Join(f.ConfigDir, "com.dimon.kitmesh", "registry.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestManagedOnlyS12(t *testing.T) {
	l := testkit.New(t)
	support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	dir := filepath.Join(support, "Sources", "97FC440B-5760-45BC-B13D-EC43B70090B3", "demo")
	const body = "---\nname: demo\ndescription: 示例\n---\n正文\n"
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), body)
	remote := filepath.Join(l.Home, "remote")
	testkit.Write(t, filepath.Join(remote, "SKILL.md"), body)
	testkit.Repository(t, remote, "")
	version := func() p.TreeVersion {
		rev := func(ref string) string { return strings.TrimSpace(testkit.Git(t, remote, "rev-parse", ref)) }
		return p.TreeVersion{Commit: rev("HEAD"), Tree: rev("HEAD^{tree}")}
	}
	base := version()
	testkit.Write(t, filepath.Join(remote, "extra"), "附带文件")
	testkit.Git(t, remote, "add", "extra")
	testkit.Git(t, remote, "commit", "-qm", "附带文件")
	tip := version()
	content := fmt.Sprintf(`{"schemaVersion":3,"projectScanRoots":[{"canonicalPath":%q,"asFoundPath":%q}],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[],"managedSkills":[{"skillSourceKey":%q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%q,"directorySlug":"demo","githubUpstream":{"repository":"Demo/Tools","file":"SKILL.md","revision":%q,"historical":true,"matchesContent":true}}]}`, dir, dir, dir, dir, base.Commit)
	file := filepath.Join(support, "registry.json")
	testkit.Write(t, file, content)
	a := Open(l)
	a.history = func(ctx context.Context, name string) (p.History, error) {
		return p.History{Repository: name, Current: map[string]p.TreeVersion{"": tip}, Previous: map[string][]p.TreeVersion{"": {base}}}, nil
	}
	a.WindowOpened()
	if m := a.Model(); m.Progress != nil || m.Summary != nil || m.Blocked != nil {
		t.Fatal(m)
	}
	a.CheckNow()
	m := a.Model()
	if len(m.Copies) != 1 || m.Copies[0].State != p.CopyUpdateAvailable || m.Copies[0].Base != base || m.Copies[0].Tip != tip || len(m.ByRoot) != 0 || m.Summary.Succeeded != 0 {
		t.Fatal(m.CheckView, m.Records)
	}
	for path, want := range map[string]string{file: content, filepath.Join(dir, "SKILL.md"): body} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatal(path, err)
		}
	}
	t.Logf("副本独立核对 %+v", m.Copies)
	local := filepath.Join(l.Home, ".agents", "skills", "notes")
	testkit.Write(t, filepath.Join(local, "SKILL.md"), body)
	testkit.Repository(t, local, "")
	a.Rescan()
	a.CheckNow()
	if mixed := a.Model(); mixed.Summary.Skipped != 1 || len(mixed.ByRoot) != 1 || len(mixed.Copies) != 1 || mixed.Copies[0] != m.Copies[0] || len(mixed.Records.Observations) != 0 {
		t.Fatal(mixed.CheckView)
	}
}
