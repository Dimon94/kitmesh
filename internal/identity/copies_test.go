package identity_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestCompareCopiesS12S14(t *testing.T) {
	loc := testkit.New(t)
	app := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh")
	const repository = "Fixture/Tools"
	const folder = "skills/demo"
	repo := filepath.Join(app, "GitHubHistory", repository)
	originals := map[string]string{}
	writeSkill := func(dir, body, resource string) {
		for file, data := range map[string]string{"SKILL.md": body, "assets/data": resource, "assets.txt": "index"} {
			name := filepath.Join(dir, file)
			testkit.Write(t, name, data)
			if !strings.HasPrefix(dir, repo) {
				originals[name] = data
			}
		}
	}
	writeSkill(filepath.Join(repo, folder), "demo", "old")
	writeSkill(filepath.Join(repo, "other"), "demo", "local")
	writeSkill(filepath.Join(repo, "gone"), "gone", "old")
	testkit.Repository(t, repo, "https://github.com/Fixture/Tools.git")
	git := func(args ...string) string { return strings.TrimSpace(testkit.Git(t, repo, args...)) }
	version := func(dir string) p.TreeVersion {
		return p.TreeVersion{Commit: git("rev-parse", "HEAD"), Tree: git("rev-parse", "HEAD:"+dir)}
	}
	base, other, gone := version(folder), version("other"), version("gone")
	git("rm", "-qr", "gone")
	testkit.Write(t, filepath.Join(repo, folder, "new.txt"), "added")
	git("add", folder)
	git("commit", "-qam", "只更新附带文件，移除 gone")
	tip := version(folder)
	history := p.History{
		Repository: repository,
		Current:    map[string]p.TreeVersion{folder: tip, "other": version("other")},
		Previous:   map[string][]p.TreeVersion{folder: {base}, "other": {other}, "gone": {gone}},
	}

	saved := p.Upstream{Repository: repository, File: folder + "/SKILL.md", Revision: base.Commit, MatchesContent: true}
	records := p.Records{}
	scan := p.ScanResult{Outcome: p.Complete}
	for _, name := range []string{"old", "new", "local", "ambiguous", "gone"} {
		dir := p.CanonicalPath(filepath.Join(app, "TakeoverSources", "batch", repository, name))
		m := p.ManagedSkill{ID: p.SkillID{Source: p.SourceKey(dir)}, CheckoutRoot: dir, DirectorySlug: name}
		switch name {
		case "ambiguous":
			writeSkill(string(dir), "demo", "old")
		case "gone":
			writeSkill(string(dir), "gone", "old")
		default:
			link := saved
			m.Upstream = &link
			resource := "old"
			if name == "local" {
				resource = "local"
			}
			writeSkill(string(dir), "demo", resource)
			if name == "new" {
				file := filepath.Join(string(dir), "new.txt")
				testkit.Write(t, file, "added")
				originals[file] = "added"
			}
		}
		records.Managed = append(records.Managed, m)
		scan.Entries = append(scan.Entries, p.Entry{Dir: dir, Original: true})
	}
	evidence := identity.ReadEvidence(loc, scan, records)
	if len(evidence.Issues) != 0 {
		t.Fatal(evidence.Issues)
	}
	want := map[string]p.CopyState{"old": p.CopyUpdateAvailable, "new": p.CopyCurrent, "local": p.CopyModified, "ambiguous": p.CopyAmbiguous, "gone": p.CopyDeleted}
	for _, a := range identity.CompareCopies(records.Managed, evidence, history) {
		name := filepath.Base(string(a.Dir))
		t.Logf("%s → %s，来源 %+v，基准 %+v，目标 %+v，%s%s", name, a.State, a.Source, a.Base, a.Tip, a.Reason, a.Recovery)
		if a.State != want[name] || string(a.Dir) != filepath.Join(app, "TakeoverSources", "batch", repository, name) {
			t.Fatalf("预期 %s，实际 %+v", want[name], a)
		}
		delete(want, name)
		if a.State == p.CopyUpdateAvailable {
			source := p.SkillID{Source: "github.com/Fixture/Tools", RelativeDir: folder}
			if a.Source != source || a.Base != base || a.Tip != tip {
				t.Fatalf("候选版本不符：%+v", a)
			}
		} else if a.Base != (p.TreeVersion{}) || a.Tip != (p.TreeVersion{}) {
			t.Fatalf("非候选带有更新版本：%+v", a)
		} else if a.State != p.CopyCurrent && (a.Reason == "" || a.Recovery == "") {
			t.Fatalf("缺少原因或恢复动作：%+v", a)
		}
	}
	if len(want) != 0 {
		t.Fatalf("缺少结果：%v", want)
	}

	history.Err = errors.New("取回失败")
	failed := identity.CompareCopies(records.Managed[:1], evidence, history)
	if len(failed) != 1 || failed[0].State != p.CopyCheckFailed || failed[0].Reason == "" || failed[0].Recovery == "" ||
		failed[0].Base != (p.TreeVersion{}) || failed[0].Tip != (p.TreeVersion{}) {
		t.Fatalf("取回失败后仍采信旧历史：%+v", failed)
	}
	t.Logf("取回失败 → %s，%s%s", failed[0].State, failed[0].Reason, failed[0].Recovery)
	for _, m := range records.Managed {
		if m.Upstream != nil && (*m.Upstream != saved || evidence.Associations[m.CheckoutRoot].Revision != tip.Commit) {
			t.Fatalf("上游关联变化：%+v", m)
		}
	}
	for file, want := range originals {
		data, err := os.ReadFile(file)
		if err != nil || string(data) != want {
			t.Fatalf("原件变化：%s，%v", file, err)
		}
	}
	if git("status", "--porcelain") != "" || git("rev-parse", "HEAD") != tip.Commit {
		t.Fatal("历史仓库发生变化")
	}
}
