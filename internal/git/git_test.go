package git_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/eligibility"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func inspect(t *testing.T, g *git.Git, c p.Checkout) p.Facts {
	t.Helper()
	f, err := g.Inspect(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func target(t *testing.T, g *git.Git, c p.Checkout) p.Target {
	t.Helper()
	f := inspect(t, g, c)
	return p.Target{Checkout: c, Identity: f.Identity, Upstream: f.Upstream}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func script(t *testing.T, dir, name, body string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("受控传输样本使用 POSIX shell")
	}
	path := filepath.Join(dir, name)
	testkit.Write(t, path, "#!/bin/sh\n"+body+"\n")
	if err := os.Chmod(path, 0755); err != nil {
		t.Fatal(err)
	}
}

// 保留真实 Git 和原始远程配置，只把传输改到隔离仓库。
func localTransport(t *testing.T, url, remote string) {
	t.Helper()
	bin := t.TempDir()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	script(t, bin, "git", `export GIT_ALLOW_PROTOCOL=file
exec "`+realGit+`" -c "url.file://`+remote+`.insteadOf=`+url+`" "$@"`)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestOnlySelectedUpstreamMoves(t *testing.T) {
	f := testkit.NewCheckouts(t)
	g := git.New(f.Locations)
	testkit.Git(t, f.Remote, "branch", "other")
	testkit.Git(t, f.Remote, "tag", "new-tag")
	tip := strings.TrimSpace(testkit.Git(t, f.Remote, "rev-parse", "HEAD"))
	localTransport(t, "https://example.invalid/Demo/Repo.git", f.Remote)
	marker := filepath.Join(f.Home, "hook")
	ids := map[string]bool{}
	for i, c := range []p.Checkout{f.First, f.Second} {
		root := string(c.Root)
		run := func(args ...string) string { return strings.TrimSpace(testkit.Git(t, root, args...)) }
		run("config", "fetch.prune", "true")
		run("config", "--add", "remote.origin.fetch", "+refs/heads/main:refs/heads/keep")
		run("branch", "keep")
		run("update-ref", "refs/remotes/origin/other", "HEAD")
		run("tag", "local-tag")
		script(t, filepath.Join(root, ".git", "hooks"), "reference-transaction", `touch "`+marker+`"`)
		unchanged := func() []string {
			return []string{run("rev-parse", "HEAD"), run("symbolic-ref", "HEAD"), run("show-ref", "--heads", "--tags"), run("rev-parse", "origin/other"),
				read(t, filepath.Join(root, ".git", "index")), read(t, filepath.Join(root, ".git", "config")), read(t, filepath.Join(root, "SKILL.md")), read(t, filepath.Join(f.Alias, "SKILL.md"))}
		}
		before := unchanged()
		item := target(t, g, c)
		if err := g.Fetch(t.Context(), item); err != nil {
			t.Fatal(err)
		}
		after := inspect(t, g, c)
		id := after.Identity
		if id != item.Identity || id.CheckoutRoot != c.Root || id.NormalizedRemoteURL != string(c.Source) || id.Branch != "main" || id.UpstreamRef != "origin/main" ||
			id.CommonDirID == "" || ids[id.CommonDirID] || string(after.CommonDir) != filepath.Join(root, ".git") || after.Head != before[0] ||
			after.TrackingSHA != tip || run("rev-parse", "FETCH_HEAD") != tip || after.Position == nil || *after.Position != (p.Position{Behind: 2 - i}) || after.Dirty {
			t.Fatalf("取回后事实错误 %+v", after)
		}
		ids[id.CommonDirID] = true
		for j, v := range unchanged() {
			if v != before[j] {
				t.Fatalf("取回改动了第 %d 项", j)
			}
		}
		t.Logf("%s HEAD=%s，%s=%s，落后 %d，公共目录 %s", root, after.Head, id.UpstreamRef, tip, after.Position.Behind, after.CommonDir)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("取回触发了钩子", err)
	}
}

func TestLocalBlockers(t *testing.T) {
	f := testkit.NewCheckouts(t)
	g := git.New(f.Locations)
	c := f.First
	root := string(c.Root)
	run := func(args ...string) { testkit.Git(t, root, args...) }
	run("worktree", "add", "-qf", filepath.Join(f.Home, "linked"), "main")
	if !inspect(t, g, c).SiblingConflict {
		t.Fatal("未报告同分支冲突")
	}
	run("checkout", "--detach", "-q")
	if a := inspect(t, g, c); a.Identity.Branch != "" || a.Identity.UpstreamRef != "" || a.Head == "" || a.SiblingConflict {
		t.Fatal(a)
	}
	run("checkout", "-qb", "feat/a.b+c(1)$2")
	if a := inspect(t, g, c); a.Identity.UpstreamRef != "" || a.Identity.Branch == "" {
		t.Fatal(a)
	}
	run("remote", "add", "else", "git@Other.invalid:Team/Repo.git")
	run("update-ref", "refs/remotes/else/main", "HEAD")
	run("branch", "--set-upstream-to=else/main")
	if a := inspect(t, g, c); a.Upstream.NormalizedRemoteURL != "other.invalid/Team/Repo" || a.Upstream.RemoteName != "else" || a.Identity.UpstreamRef != "else/main" {
		t.Fatal(a)
	}
	run("remote", "remove", "else")
	run("remote", "remove", "origin")
	head := testkit.Git(t, root, "rev-parse", "HEAD")
	if a := inspect(t, g, c); a.Identity.NormalizedRemoteURL != "" || a.Head+"\n" != head || a.Position != nil {
		t.Fatal(a)
	}
}

func TestDirtyAndPosition(t *testing.T) {
	f := testkit.NewCheckouts(t)
	c := f.First
	g := git.New(f.Locations)
	root := string(c.Root)
	run := func(args ...string) { testkit.Git(t, root, args...) }
	dirty := func(want bool) {
		t.Helper()
		if a := inspect(t, g, c); a.Dirty != want {
			t.Fatalf("脏状态应为 %t，实际 %+v", want, a)
		}
	}
	testkit.Write(t, filepath.Join(root, ".git", "info", "exclude"), "ignore\n")
	testkit.Write(t, filepath.Join(root, "ignore"), "ignored")
	dirty(false)
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "rebase-merge", "rebase-apply"} {
		path := filepath.Join(root, ".git", name)
		testkit.Write(t, path, "pending")
		dirty(true)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	testkit.Write(t, filepath.Join(root, "new"), "new")
	dirty(true)
	run("add", "new")
	dirty(true)
	run("commit", "-qm", "local")
	testkit.Write(t, filepath.Join(root, "new"), "change")
	dirty(true)
	if a := inspect(t, g, c); a.Position == nil || *a.Position != (p.Position{Ahead: 1}) {
		t.Fatal(a)
	}
	run("restore", "new")
	run("-c", "protocol.file.allow=always", "submodule", "add", "-q", f.Remote, "child")
	run("commit", "-qam", "submodule")
	run("config", "submodule.child.ignore", "all")
	dirty(false)
	testkit.Write(t, filepath.Join(root, "child", "local"), "change")
	dirty(true)
	run("fetch", "--", f.Remote, "+refs/heads/main:refs/remotes/origin/main")
	if a := inspect(t, g, c); a.Position == nil || *a.Position != (p.Position{Ahead: 2, Behind: 2}) || !a.Dirty {
		t.Fatal(a)
	}
	testkit.Write(t, filepath.Join(root, ".git", "index"), "broken")
	if a, err := g.Inspect(t.Context(), c); err == nil || a.InspectionError == nil {
		t.Fatal("损坏的索引被当作干净工作树")
	}
}

func TestPendingCherryPickS10(t *testing.T) {
	f := testkit.NewCheckouts(t)
	root := string(f.First.Root)
	run := func(args ...string) string { return testkit.Git(t, root, args...) }
	writeSkill := func(body string) { testkit.Write(t, filepath.Join(root, "SKILL.md"), body) }
	run("switch", "-qc", "topic")
	writeSkill("topic")
	run("commit", "-qam", "one")
	writeSkill("next")
	run("commit", "-qam", "two")
	run("switch", "-q", "main")
	writeSkill("main")
	run("commit", "-qam", "base")
	cmd := exec.CommandContext(t.Context(), "git", "cherry-pick", "topic~1", "topic")
	cmd.Dir = root
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_COMMITTER_NAME=KitMesh", "GIT_COMMITTER_EMAIL=test@example.invalid"}
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("预期首个提交冲突：%s %v", out, err)
	}
	writeSkill("merged")
	run("commit", "-qam", "resolve first")
	remote := filepath.Join(f.Home, "mirror")
	run("clone", "-q", "--no-local", root, remote)
	testkit.Write(t, filepath.Join(remote, "SKILL.md"), "later")
	testkit.Git(t, remote, "commit", "-qam", "later")
	localTransport(t, "https://example.invalid/Demo/Repo.git", remote)
	g := git.New(f.Locations)
	item := target(t, g, f.First)
	if err := g.Fetch(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	facts := inspect(t, g, f.First)
	id := facts.Identity
	last := p.Observation{CheckoutRoot: id.CheckoutRoot, CommonDirID: id.CommonDirID, NormalizedRemoteURL: id.NormalizedRemoteURL,
		Branch: id.Branch, UpstreamRef: id.UpstreamRef, Succeeded: true, RemoteTipSHA: facts.TrackingSHA}
	got := eligibility.Evaluate(f.First, facts, &last)
	status := run("status")
	t.Logf("git status=%q，脏状态=%t，资格=%s", status, facts.Dirty, got.State)
	if run("status", "--porcelain") != "" || facts.Position == nil || *facts.Position != (p.Position{Behind: 1}) ||
		!facts.Dirty || got.State != p.Dirty || eligibility.Evaluate(f.First, facts, nil).State != p.CheckUnknown {
		t.Fatalf("未完成拣选的事实或裁决错误：%+v", got)
	}
	run("cherry-pick", "--quit")
	if got := eligibility.Evaluate(f.First, inspect(t, g, f.First), &last); got.State != p.UpdateAvailable {
		t.Fatalf("拣选结束后应恢复资格：%+v", got)
	}
}

func TestFetchBoundaries(t *testing.T) {
	f := testkit.NewCheckouts(t)
	g := git.New(f.Locations)
	root := string(f.First.Root)
	run := func(args ...string) { testkit.Git(t, root, args...) }
	item := target(t, g, f.First)
	run("config", "extensions.worktreeConfig", "true")
	run("config", "--worktree", "core.sshCommand", "false")
	if _, err := g.Inspect(t.Context(), f.First); !errors.Is(err, git.ErrUnsafeConfig) {
		t.Fatal(err)
	}
	if err := g.Fetch(t.Context(), item); !errors.Is(err, git.ErrUnsafeConfig) {
		t.Fatal(err)
	}
	run("config", "--worktree", "--unset", "core.sshCommand")
	for _, url := range []string{"file://" + f.Remote, "ext::false"} {
		run("remote", "set-url", "origin", url)
		if err := g.Fetch(t.Context(), target(t, g, f.First)); err == nil {
			t.Fatal("协议未拒绝", url)
		}
	}
	run("remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
	localTransport(t, "https://example.invalid/Demo/Repo.git", f.Remote)
	run("symbolic-ref", "refs/remotes/origin/main", "refs/heads/main")
	head := testkit.Git(t, root, "rev-parse", "HEAD")
	if err := g.Fetch(t.Context(), item); err == nil || testkit.Git(t, root, "rev-parse", "HEAD") != head {
		t.Fatal("跟踪引用不能改写本地分支", err)
	}
}

func TestHistory(t *testing.T) {
	loc := testkit.New(t)
	g := git.New(loc)
	remote := filepath.Join(loc.Home, "upstream")
	dir := "skills/示例"
	testkit.Write(t, filepath.Join(remote, "SKILL.md"), "root")
	testkit.Write(t, filepath.Join(remote, dir, "SKILL.md"), "same")
	testkit.Write(t, filepath.Join(remote, dir, "data"), "v1")
	testkit.Repository(t, remote, "")
	version := func() p.TreeVersion {
		return p.TreeVersion{Commit: strings.TrimSpace(testkit.Git(t, remote, "rev-parse", "HEAD")), Tree: strings.TrimSpace(testkit.Git(t, remote, "rev-parse", "HEAD:"+dir))}
	}
	base := version()
	repo := "Demo/Repo"
	localTransport(t, "https://github.com/"+repo+".git", remote)
	cache := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "GitHubHistory", repo)
	ctx := t.Context()
	h, err := g.History(ctx, repo)
	if err != nil || h.Current[dir] != base || h.Current[""].Tree == "" {
		t.Fatal(h, err)
	}
	if _, err := os.Stat(filepath.Join(cache, "skills")); !os.IsNotExist(err) {
		t.Fatal("检出了文件", err)
	}
	testkit.Write(t, filepath.Join(remote, dir, "data"), "v2")
	testkit.Git(t, remote, "commit", "-qam", "change")
	tip := version()
	h, err = g.History(ctx, repo)
	if err != nil || h.Repository != repo || h.Current[dir] != tip || len(h.Previous[dir]) != 1 || h.Previous[dir][0] != base {
		t.Fatal(h, err)
	}
	t.Logf("%s/%s 历史=%+v，当前=%+v", repo, dir, base, tip)
	testkit.Git(t, remote, "rm", "-qr", dir)
	testkit.Git(t, remote, "commit", "-qm", "delete")
	h, err = g.History(ctx, repo)
	if err != nil || h.Current[dir].Tree != "" || len(h.Previous[dir]) != 2 {
		t.Fatal(h, err)
	}
	if err := os.Rename(remote, remote+"-offline"); err != nil {
		t.Fatal(err)
	}
	h, err = g.History(ctx, repo)
	if err == nil || h.Err == nil || h.Current != nil || h.Previous != nil {
		t.Fatal("取回失败不能沿用过期历史", h, err)
	}
	if _, err := g.History(ctx, "../outside"); err == nil {
		t.Fatal("越过缓存目录")
	}
}

func TestHistoryRequiresRegularSkillEntryS12(t *testing.T) {
	loc := testkit.New(t)
	remote := filepath.Join(loc.Home, "upstream")
	const repository = "Demo/Repo"
	localTransport(t, "https://github.com/"+repository+".git", remote)
	var records []p.ManagedSkill
	for i, folder := range []string{"", "skills/demo", "linked", "directory"} {
		local := p.CanonicalPath(filepath.Join(loc.Home, "copy", strconv.Itoa(i)))
		for _, root := range []string{filepath.Join(remote, folder), string(local)} {
			testkit.Write(t, filepath.Join(root, "SKILL.md"), "demo")
			testkit.Write(t, filepath.Join(root, "README"), "保留")
		}
		records = append(records, p.ManagedSkill{ID: p.SkillID{Source: p.SourceKey(local)}, CheckoutRoot: local,
			Upstream: &p.Upstream{Repository: repository, File: filepath.ToSlash(filepath.Join(folder, "SKILL.md"))}})
	}
	testkit.Repository(t, remote, "")
	testkit.Git(t, remote, "rm", "SKILL.md", "skills/demo/SKILL.md", "linked/SKILL.md", "directory/SKILL.md")
	testkit.Write(t, filepath.Join(remote, "directory", "SKILL.md", "README"), "目录")
	testkit.Write(t, filepath.Join(remote, "other", "SKILL.md"), "另一个技能")
	if err := os.Symlink("README", filepath.Join(remote, "linked", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	testkit.Git(t, remote, "add", ".")
	testkit.Git(t, remote, "commit", "-qm", "移除技能入口")
	h, err := git.New(loc).History(t.Context(), repository)
	if err != nil {
		t.Fatal(err)
	}
	got := identity.CompareCopies(records, p.LocalEvidence{}, h)
	if len(got) != len(records) {
		t.Fatalf("结果数不符：%+v", got)
	}
	for i, a := range got {
		t.Logf("%s → %s", records[i].Upstream.File, a.State)
		if a.Dir != records[i].CheckoutRoot || a.State != p.CopyDeleted || a.Base != (p.TreeVersion{}) || a.Tip != (p.TreeVersion{}) {
			t.Errorf("预期入口已删除且无候选：%+v", a)
		}
		if read(t, filepath.Join(string(a.Dir), "SKILL.md")) != "demo" || read(t, filepath.Join(string(a.Dir), "README")) != "保留" {
			t.Error("本地原件发生变化")
		}
	}
}

func TestHistoryRejectsRedirectedCacheBeforeWriting(t *testing.T) {
	loc := testkit.New(t)
	cache := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "GitHubHistory")
	if err := os.Mkdir(filepath.Dir(cache), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(loc.Home, cache); err != nil {
		t.Fatal(err)
	}
	if _, err := git.New(loc).History(t.Context(), "Demo/Repo"); err == nil {
		t.Fatal("缓存链接未被拒绝")
	}
	if _, err := os.Stat(filepath.Join(loc.Home, "Demo")); !os.IsNotExist(err) {
		t.Fatal("在历史缓存外创建了目录", err)
	}
}
