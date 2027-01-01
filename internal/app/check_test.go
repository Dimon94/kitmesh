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

func managedCopy(t *testing.T, l p.Locations) (map[string]string, p.History) {
	t.Helper()
	support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	dir := filepath.Join(support, "Sources", "97FC440B-5760-45BC-B13D-EC43B70090B3", "demo")
	const body = "---\nname: demo\ndescription: 示例\n---\n正文\n"
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), body)
	remote := filepath.Join(l.Home, "copy-upstream")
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
	return map[string]string{file: content, filepath.Join(dir, "SKILL.md"): body}, p.History{
		Current: map[string]p.TreeVersion{"": tip}, Previous: map[string][]p.TreeVersion{"": {base}},
	}
}

func TestManagedOnlyS12(t *testing.T) {
	l := testkit.New(t)
	files, history := managedCopy(t, l)
	base, tip := history.Previous[""][0], history.Current[""]
	a := Open(l)
	a.history = func(ctx context.Context, name string) (p.History, error) {
		history.Repository = name
		return history, nil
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
	for path, want := range files {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatal(path, err)
		}
	}
	t.Logf("副本独立核对 %+v", m.Copies)
	local := filepath.Join(l.Home, ".agents", "skills", "notes")
	testkit.Write(t, filepath.Join(local, "SKILL.md"), "---\nname: notes\ndescription: 示例\n---\n")
	testkit.Repository(t, local, "")
	a.Rescan()
	a.CheckNow()
	if mixed := a.Model(); mixed.Summary.Skipped != 1 || len(mixed.ByRoot) != 1 || len(mixed.Copies) != 1 || mixed.Copies[0] != m.Copies[0] || len(mixed.Records.Observations) != 0 {
		t.Fatal(mixed.CheckView)
	}
}

func TestMixedFreezeS7S12(t *testing.T) {
	f := testkit.NewCheckouts(t)
	_, history := managedCopy(t, f.Locations)
	a := Open(f.Locations)
	wait := desktop(t, a)
	a.fetch = testkit.NewTransport(f.Remote).Fetch
	entered, release := make(chan struct{}), make(chan struct{})
	a.history = func(ctx context.Context, name string) (p.History, error) {
		close(entered)
		select {
		case <-ctx.Done():
			return p.History{}, ctx.Err()
		case <-release:
			history.Repository = name
			return history, nil
		}
	}
	a.WindowOpened()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("未读到副本历史")
	}
	testkit.Git(t, string(f.First.Root), "checkout", "-qb", "replacement", "--track", "origin/main")
	close(release)
	wait(finished)
	m := a.Model()
	rec, err := registry.New(f.Locations).Load()
	if err != nil || len(rec.Observations) != 1 || !rec.Observations[f.Second.Root].Succeeded || m.Summary.Succeeded != 1 || m.Summary.Failed != 1 || len(m.Copies) != 1 || m.Copies[0].State != p.CopyUpdateAvailable {
		t.Fatal(err, rec.Observations, *m.Summary, m.Copies)
	}
}

func TestRescanQueuedS7S9S14(t *testing.T) {
	f := testkit.NewCheckouts(t)
	a := Open(f.Locations)
	wait := desktop(t, a)
	a.fetch = testkit.NewTransport(f.Remote).Fetch
	a.WindowOpened()
	<-a.inFlight.done
	root := string(f.First.Root)
	testkit.Git(t, root, "checkout", "-qb", "local-only")
	a.Rescan()
	wait(finished)
	m := a.Model()
	if v := m.ByRoot[f.First.Root]; v.State != p.NoUpstream || v.Facts.Identity.Branch != "local-only" || v.Last != nil || len(m.Candidates()) != 1 {
		t.Errorf("重扫后分支 %s 状态 %s，候选 %d，另一根 %+v，摘要 %+v，错误 %v", v.Facts.Identity.Branch, v.State, len(m.Candidates()), m.ByRoot[f.Second.Root], *m.Summary, m.Errors)
	}

	testkit.Git(t, root, "checkout", "-q", "main")
	a.CheckNow()
	<-a.inFlight.done
	testkit.Write(t, filepath.Join(root, "local.txt"), "本地")
	second := string(f.Second.Root)
	testkit.Git(t, second, "commit", "--allow-empty", "-qm", "本地提交")
	head := strings.TrimSpace(testkit.Git(t, second, "rev-parse", "HEAD"))
	testkit.Git(t, second, "update-ref", "refs/remotes/origin/main", head)
	a.Rescan()
	wait(finished)
	m = a.Model()
	first, other := m.ByRoot[f.First.Root], m.ByRoot[f.Second.Root]
	if first.State != p.Dirty || first.Last == nil || other.Facts.Head != head || other.Facts.TrackingSHA != head || other.Last != nil || len(m.Candidates()) != 0 {
		t.Fatalf("重扫后状态 %s，HEAD %s，跟踪 %s，候选 %d", first.State, other.Facts.Head, other.Facts.TrackingSHA, len(m.Candidates()))
	}
}

func TestInterdiffRejectedQueued(t *testing.T) {
	for _, consumed := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("已发布%d项", consumed), func(t *testing.T) {
			f := testkit.NewCheckouts(t)
			t.Setenv("HOME", f.Home)
			a := Open(f.Locations)
			// 拒写回放要求重扫前后身份一致。Git 超时会使身份不完整，另由 TestRescanBeforeCommitTimeoutS9S14 覆盖。
			a.inspectCheckout = behindInspector(t, f)
			wait := desktop(t, a)
			a.fetch = testkit.NewTransport(f.Remote).Fetch
			a.WindowOpened()
			wait(finished)
			if len(a.Model().Candidates()) != 2 {
				t.Fatal("seed", a.Model().CheckView)
			}
			file := filepath.Join(f.ConfigDir, "com.dimon.kitmesh", "registry.json")
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, file, string(data)+"\n")
			a.SelectScope(Personal)
			a.Search("demo")
			a.CheckNow()
			<-a.inFlight.done
			if consumed > 0 {
				wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == consumed })
				before := a.Model()
				if len(before.Errors) != consumed || len(before.Candidates()) != 2-consumed {
					t.Fatal(before.CheckView)
				}
			}
			a.Rescan()
			wait(finished)
			m := a.Model()
			t.Logf("summary=%+v errors=%d candidates=%d state=%s", m.Summary, len(m.Errors), len(m.Candidates()), m.ByRoot[f.First.Root].State)
			for _, root := range []p.CanonicalPath{f.First.Root, f.Second.Root} {
				var rejected *registry.CommitError
				if !errors.As(m.Errors[root], &rejected) || rejected.Reason != registry.ExternallyModified {
					t.Errorf("%s 未保留登记外部变更错误，实际 %v", root, m.Errors[root])
				}
			}
			if m.Summary.Failed != 2 || len(m.Errors) != 2 || len(m.Candidates()) != 0 {
				t.Error("拒写后的失败数、错误数或候选数不符", m.CheckView)
			}
			got, err := os.ReadFile(file)
			if err != nil || string(got) != string(data)+"\n" || m.Scope != Personal || m.Query != "demo" {
				t.Fatal("拒写改变登记或浏览状态", err, m.Scope, m.Query)
			}
		})
	}
}

func TestRejectWhileFetchingS8S14(t *testing.T) {
	f := testkit.NewCheckouts(t)
	t.Setenv("HOME", f.Home)
	a := Open(f.Locations)
	wait := desktop(t, a)
	tr := testkit.NewTransport(f.Remote)
	a.fetch = tr.Fetch
	a.WindowOpened()
	wait(finished)
	seed := a.Model()
	if len(seed.Candidates()) != 2 {
		t.Fatal(seed.CheckView)
	}
	file := filepath.Join(f.ConfigDir, "com.dimon.kitmesh", "registry.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, file, string(data)+"\n")
	_, release := tr.Pause(f.Second.Root)
	a.CheckNow()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == 1 })
	printState := func(step string) {
		m := a.Model()
		t.Logf("%s first=%s errors=%d candidates=%d summary=%+v", step, m.ByRoot[f.First.Root].State, len(m.Errors), len(m.Candidates()), m.Summary)
	}
	printState("first rejected, second paused")
	if a.Model().Errors[f.First.Root] == nil {
		t.Fatal("未出现首根拒写")
	}
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	printState("rescan finished, second paused")
	if m := a.Model(); m.Progress.Completed != 1 || m.Progress.Total != 2 || m.Errors[f.First.Root] == nil || len(m.Errors) != 1 || m.ByRoot[f.First.Root].State != p.CheckUnknown || len(m.Candidates()) != 1 {
		t.Fatal(m.CheckView)
	}
	release()
	wait(finished)
	printState("same batch finished")
	m := a.Model()
	disk, err := registry.New(f.Locations).Load()
	if err != nil || disk.Observations[f.First.Root] != seed.Records.Observations[f.First.Root] {
		t.Fatal("原槽已改变", err)
	}
	if m.Summary.Failed != 1 || m.Summary.Succeeded != 1 || len(m.Errors) != 1 || m.Errors[f.First.Root] == nil || m.ByRoot[f.First.Root].State != p.CheckUnknown || len(m.Candidates()) != 1 {
		t.Error("首根拒写丢失或错误恢复了旧资格")
	}
}

func TestCommittedBeforeDriftS4S6S8(t *testing.T) {
	f := testkit.NewCheckouts(t)
	t.Setenv("HOME", f.Home)
	a := Open(f.Locations)
	wait := desktop(t, a)
	tr := testkit.NewTransport(f.Remote)
	_, release := tr.Pause(f.Second.Root)
	a.fetch = tr.Fetch
	posted := make(chan struct{}, 8)
	post := a.post
	a.post = func(fn func()) { post(fn); posted <- struct{}{} }
	a.WindowOpened()
	<-posted
	<-posted
	file := filepath.Join(f.ConfigDir, "com.dimon.kitmesh", "registry.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, file, string(data)+"\n")
	release()
	<-a.inFlight.done
	wait(finished)
	m := a.Model()
	r, err := registry.New(f.Locations).Load()
	if err != nil || !r.Observations[f.First.Root].Succeeded || m.Summary.Failed != 1 || m.Summary.Succeeded != 1 {
		t.Fatal("precondition", err, r.Observations, *m.Summary, m.Errors)
	}
	t.Logf("first diskSuccess=%v modelSuccess=%v state=%s last=%v candidates=%d errors=%d summary=%+v", r.Observations[f.First.Root].Succeeded, m.Records.Observations[f.First.Root].Succeeded, m.ByRoot[f.First.Root].State, m.ByRoot[f.First.Root].Last, len(m.Candidates()), len(m.Errors), *m.Summary)
	if len(m.Errors) != 1 || m.Errors[f.Second.Root] == nil || m.ByRoot[f.First.Root].Last == nil || *m.ByRoot[f.First.Root].Last != r.Observations[f.First.Root] || m.Records.Observations[f.First.Root] != r.Observations[f.First.Root] || len(m.Candidates()) != 1 {
		t.Error("后根拒写抹去了首根已保存的成功")
	}
}

func TestInterdiffNewerObservation(t *testing.T) {
	f := testkit.NewCheckouts(t)
	t.Setenv("HOME", f.Home)
	a := Open(f.Locations)
	wait := desktop(t, a)
	a.fetch = testkit.NewTransport(f.Remote).Fetch
	a.WindowOpened()
	<-a.inFlight.done
	reg := registry.New(f.Locations)
	r, err := reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	o := r.Observations[f.First.Root]
	if !o.Succeeded {
		t.Fatal(o)
	}
	o.Succeeded = false
	o.RemoteTipSHA = ""
	o.CompletedAt = o.CompletedAt.Add(time.Second)
	if _, err = reg.Commit(registry.PutObservation(o)); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	wait(finished)
	m := a.Model()
	disk, err := registry.New(f.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("diskSuccess=%v modelSuccess=%v state=%s candidates=%d", disk.Observations[f.First.Root].Succeeded, m.Records.Observations[f.First.Root].Succeeded, m.ByRoot[f.First.Root].State, len(m.Candidates()))
	if m.Records.Observations[f.First.Root] != disk.Observations[f.First.Root] || m.ByRoot[f.First.Root].State != p.CheckUnknown || len(m.Candidates()) != 1 {
		t.Error("旧成功覆盖了重扫后的失败")
	}
}

func TestInterdiffCopyRescan(t *testing.T) {
	f := testkit.NewCheckouts(t)
	t.Setenv("HOME", f.Home)
	_, hist := managedCopy(t, f.Locations)
	a := Open(f.Locations)
	wait := desktop(t, a)
	calls := 0
	a.history = func(ctx context.Context, name string) (p.History, error) {
		calls++
		hist.Repository = name
		return hist, nil
	}
	a.fetch = testkit.NewTransport(f.Remote).Fetch
	a.WindowOpened()
	<-a.inFlight.done
	dir := a.Model().Records.Managed[0].CheckoutRoot
	testkit.Write(t, filepath.Join(string(dir), "notes"), "user edit")
	a.Rescan()
	wait(finished)
	m := a.Model()
	t.Logf("queued=%+v", m.Copies)
	if calls != 1 || len(m.Copies) != 1 || m.Copies[0].State != p.CopyModified || m.Copies[0].Base != (p.TreeVersion{}) || m.Copies[0].Tip != (p.TreeVersion{}) {
		t.Error("副本变更后必须撤销候选且不得再次取回", calls, m.Copies)
	}
}

func behindInspector(t *testing.T, f testkit.Checkouts) p.Inspect {
	t.Helper()
	tip := strings.TrimSpace(testkit.Git(t, f.Remote, "rev-parse", "HEAD"))
	return func(_ context.Context, c p.Checkout) (p.Facts, error) {
		return p.Facts{
			Identity:    p.Digest{CheckoutRoot: c.Root, CommonDirID: string(c.Root), NormalizedRemoteURL: string(c.Source), Branch: "main", UpstreamRef: "origin/main"},
			Upstream:    p.GitUpstream{RemoteName: "origin", NormalizedRemoteURL: string(c.Source)},
			TrackingSHA: tip, Position: &p.Position{Behind: 1},
		}, nil
	}
}

func TestRescanBeforeCommitTimeoutS9S14(t *testing.T) {
	f := testkit.NewCheckouts(t)
	t.Setenv("HOME", f.Home)
	a := Open(f.Locations)
	tr := testkit.NewTransport(f.Remote)
	a.fetch = tr.Fetch
	inspect := behindInspector(t, f)
	a.inspectCheckout = inspect
	a.WindowOpened()
	root := f.Second.Root
	last := a.Model().Records.Observations[root]
	if !last.Succeeded || a.Model().ByRoot[root].State != p.UpdateAvailable {
		t.Fatal(a.Model().CheckView)
	}

	head := testkit.Git(t, string(root), "rev-parse", "HEAD")
	testkit.Write(t, filepath.Join(f.Remote, "SKILL.md"), "未确认的内容")
	testkit.Git(t, f.Remote, "commit", "-qam", "修改技能")
	tip := testkit.Git(t, f.Remote, "rev-parse", "HEAD")
	wait := desktop(t, a)
	_, release := tr.Pause(root)
	expire := false
	a.inspectCheckout = func(ctx context.Context, c p.Checkout) (p.Facts, error) {
		if c.Root == root && expire {
			ctx, cancel := context.WithTimeout(ctx, 0)
			defer cancel()
			return a.git.Inspect(ctx, c)
		}
		return inspect(ctx, c)
	}
	a.CheckNow()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == 1 })
	a.Rescan()
	<-a.scanning.done
	expire = true
	release()
	<-a.inFlight.done
	wait(finished)

	m := a.Model()
	v := m.ByRoot[root]
	if m.Summary.Outcome != p.RunPartial || m.Summary.Failed != 1 || m.Summary.Succeeded != 1 || !errors.Is(m.Errors[root], context.DeadlineExceeded) {
		t.Fatal(m.Summary, m.Errors)
	}
	if v.State != p.InspectionFailed || v.Name != "检查失败" || v.Reason != "无法读取此目录的 Git 状态。" || v.Recovery != "确认仓库可读后重新扫描。" || v.Last != nil {
		t.Fatal(v)
	}
	if candidates := m.Candidates(); len(candidates) != 1 || candidates[0].Target.Checkout != f.First {
		t.Fatal(candidates)
	}
	disk, err := registry.New(f.Locations).Load()
	cached, ok := a.registry.Observation(root)
	if err != nil || disk.Observations[root] != last || !ok || cached != last || m.Records.Observations[root] != last {
		t.Fatal(err, disk.Observations[root], cached, m.Records.Observations[root], last)
	}
	if testkit.Git(t, string(root), "rev-parse", "origin/main") != tip || testkit.Git(t, string(root), "rev-parse", "HEAD") != head || testkit.Git(t, string(root), "status", "--porcelain") != "" {
		t.Fatal("取回后应只推进跟踪分支，保留本地提交和工作树")
	}
	t.Logf("%+v %s %s %s %s 保留观察 %s，取回 %s", m.Summary, v.State, v.Name, v.Reason, v.Recovery, last.RemoteTipSHA, strings.TrimSpace(tip))
}

func TestRescanBeforeCommitS9S14(t *testing.T) {
	f := testkit.NewCheckouts(t)
	t.Setenv("HOME", f.Home)
	a := Open(f.Locations)
	a.inspectCheckout = behindInspector(t, f)
	wait := desktop(t, a)
	tr := testkit.NewTransport(f.Remote)
	_, release := tr.Pause(f.Second.Root)
	a.fetch = tr.Fetch
	a.WindowOpened()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == 1 })
	a.Rescan()
	<-a.scanning.done
	release()
	<-a.inFlight.done
	wait(finished)
	m := a.Model()
	disk, err := registry.New(f.Locations).Load()
	saved := disk.Observations[f.Second.Root]
	if err != nil || !saved.Succeeded || m.Records.Observations[f.Second.Root] != saved || m.ByRoot[f.Second.Root].State != p.UpdateAvailable || len(m.Candidates()) != 2 {
		t.Fatal(err, saved, m.ByRoot[f.Second.Root], m.Records.Observations)
	}
}

func TestRefreshPublishedCopies(t *testing.T) {
	l := testkit.New(t)
	_, history := managedCopy(t, l)
	a := Open(l)
	calls := 0
	a.history = func(ctx context.Context, name string) (p.History, error) {
		calls++
		history.Repository = name
		return history, nil
	}
	a.WindowOpened()
	a.CheckNow()
	a.DismissCheckSummary()
	m := a.Model()
	if len(m.Copies) != 1 || m.Copies[0].State != p.CopyUpdateAvailable {
		t.Fatal(m.Copies)
	}
	testkit.Write(t, filepath.Join(string(m.Records.Managed[0].CheckoutRoot), "notes"), "本地修改")
	wait := desktop(t, a)
	for range 2 {
		previous := a.Model()
		a.refresh(a.registry.Load, func(next *Scan, view *CheckView) {
			view.reuseCheck(*next, previous.CheckView)
		})
		wait(func(m SkillReadModel) bool { return !m.Loading })
		m = a.Model()
		if calls != 1 || m.Progress != nil || m.Summary != nil || len(m.Copies) != 1 || m.Copies[0].State != p.CopyModified || m.Copies[0].Base != (p.TreeVersion{}) || m.Copies[0].Tip != (p.TreeVersion{}) {
			t.Fatal(calls, m.CheckView)
		}
	}
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	if m := a.Model(); len(m.Copies) != 0 || m.copyHistory != nil || calls != 1 {
		t.Fatal(calls, m.CheckView)
	}
}
