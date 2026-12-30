package git_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestStageCopyS8S12(t *testing.T) {
	x := testkit.NewUpdate(t)
	g := git.New(x.Locations)
	testkit.Git(t, x.CopyRemote, "config", "uploadpack.allowFilter", "true")
	localTransport(t, "https://github.com/Demo/Tools.git", x.CopyRemote)
	a := p.CopyAssessment{Dir: x.Original.Path, Source: p.SkillID{Source: "github.com/Demo/Tools", RelativeDir: "probe"}, State: p.CopyUpdateAvailable, Base: x.History.Previous["probe"][0], Tip: x.History.Current["probe"]}
	stage := func(a p.CopyAssessment) {
		t.Helper()
		s, err := g.StageCopy(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(string(s.Dir))
		dir := string(s.Dir)
		link := p.Upstream{Repository: "Demo/Tools", File: "SKILL.md"}
		if a.Source.RelativeDir != "" {
			link.File = "probe/SKILL.md"
		}
		results := identity.CompareCopies([]p.ManagedSkill{{ID: p.SkillID{Source: p.SourceKey(s.Dir)}, CheckoutRoot: s.Dir, Upstream: &link}}, p.LocalEvidence{Associations: map[p.CanonicalPath]p.Upstream{s.Dir: link}}, p.History{Repository: link.Repository, Current: map[string]p.TreeVersion{a.Source.RelativeDir: a.Tip}})
		if len(results) != 1 || results[0].State != p.CopyCurrent || s.Version != a.Tip || read(t, filepath.Join(dir, "resource.txt")) != "目标资源\n" || read(t, filepath.Join(dir, "scripts", "run")) != "echo new\n" || read(t, filepath.Join(string(a.Dir), "scripts", "run")) != "echo old\n" {
			t.Fatal(s, results)
		}
		t.Log(a.Source, s.Version)
	}
	stage(a)
	reject := func(t *testing.T, b p.CopyAssessment, want p.UpdateFailure) {
		t.Helper()
		s, err := g.StageCopy(t.Context(), b)
		if s != (p.StagedTree{}) {
			defer os.RemoveAll(string(s.Dir))
			t.Fatal(s)
		}
		wantFailure(t, err, want)
	}
	b := a
	b.Source.RelativeDir = "../probe"
	reject(t, b, p.PreconditionChanged)
	b = a
	b.Tip.Tree = b.Base.Tree
	reject(t, b, p.UpdateVerificationFailed)
	t.Run("内容不符", func(t *testing.T) {
		intercept(t, `case " $* " in *" cat-file blob "*) echo corrupt; exit 0;; esac`)
		reject(t, a, p.UpdateVerificationFailed)
	})
	testkit.Git(t, x.CopyRemote, "commit", "--allow-empty", "-qm", "同树新提交")
	reject(t, a, p.TipChanged)
	for _, name := range []string{"SKILL.md", "scripts"} {
		testkit.Git(t, x.CopyRemote, "mv", "probe/"+name, name)
	}
	testkit.Write(t, filepath.Join(x.CopyRemote, "scripts", "run"), "echo old\n")
	testkit.Git(t, x.CopyRemote, "rm", "probe/resource.txt")
	testkit.Git(t, x.CopyRemote, "commit", "-qam", "根技能")
	reject(t, a, p.PreconditionChanged)
	h, err := g.History(t.Context(), "Demo/Tools")
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(x.CopyRemote, "resource.txt"), "目标资源\n")
	testkit.Write(t, filepath.Join(x.CopyRemote, "scripts", "run"), "echo new\n")
	testkit.Git(t, x.CopyRemote, "add", "resource.txt", "scripts")
	testkit.Git(t, x.CopyRemote, "commit", "-qm", "更新根技能资源与脚本")
	a.Source.RelativeDir = ""
	a.Base = h.Current[""]
	rev := func(ref string) string { return strings.TrimSpace(testkit.Git(t, x.CopyRemote, "rev-parse", ref)) }
	a.Tip = p.TreeVersion{Commit: rev("HEAD"), Tree: rev("HEAD^{tree}")}
	stage(a)
	cache := filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "GitHubHistory", "Demo", "Tools")
	testkit.Git(t, cache, "remote", "set-url", "origin", "https://example.invalid/other")
	reject(t, a, p.FetchFailure)
}
