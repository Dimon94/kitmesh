package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestMappingKeepsCopyFindingsS11(t *testing.T) {
	l := testkit.New(t)
	support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	const body = "---\nname: demo\ndescription: demo\n---\n正文\n"
	dir := filepath.Join(support, "Sources/97FC440B-5760-45BC-B13D-EC43B70090B3/demo")
	install := filepath.Join(l.Home, ".codex/skills/other")
	for _, path := range []string{dir, install} {
		testkit.Write(t, filepath.Join(path, "SKILL.md"), body)
	}
	testkit.Write(t, filepath.Join(dir, "asset"), "本地修改")
	repo := filepath.Join(l.Home, "repo")
	testkit.Write(t, filepath.Join(repo, "SKILL.md"), body)
	testkit.Write(t, filepath.Join(repo, "asset"), "原件")
	testkit.Repository(t, repo, "")
	rev := func(ref string) string { return strings.TrimSpace(testkit.Git(t, repo, "rev-parse", ref)) }
	v := p.TreeVersion{Commit: rev("HEAD"), Tree: rev("HEAD^{tree}")}
	testkit.Write(t, filepath.Join(support, "registry.json"), fmt.Sprintf(`{"schemaVersion":3,"projectScanRoots":[{"canonicalPath":%q,"asFoundPath":%q}],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[],"managedSkills":[{"skillSourceKey":%q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%q,"directorySlug":"demo","githubUpstream":{"repository":"Demo/Tools","file":"SKILL.md","revision":%q,"historical":true,"matchesContent":true}}]}`, dir, dir, dir, dir, v.Commit))
	a := Open(l)
	h := p.History{Repository: "Demo/Tools", Current: map[string]p.TreeVersion{"": v}, Previous: map[string][]p.TreeVersion{"": {v}}}
	calls := 0
	a.history = func(context.Context, string) (p.History, error) { calls++; return h, nil }
	a.WindowOpened()
	for i, state := range []p.CopyState{p.CopyModified, p.CopyDeleted} {
		a.CheckNow()
		got := a.Model().Copies
		if len(got) != 1 || got[0].State != state {
			t.Fatal(got)
		}
		for _, op := range []func(p.CanonicalPath, p.SkillID) error{a.CreateMapping, a.RemoveMapping} {
			if err := op(p.CanonicalPath(install), p.SkillID{Source: p.SourceKey(dir)}); err != nil {
				t.Fatal(err)
			}
			if calls != i+1 || a.Model().Summary == nil || !slices.Equal(a.Model().Copies, got) {
				t.Fatal(calls, a.Model().Copies)
			}
		}
		h.Current = nil
	}
}

func TestMappingDuringCheckS8S11(t *testing.T) {
	f := testkit.NewCheckouts(t)
	dir := filepath.Join(f.Home, ".codex/skills/local")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: local\ndescription: 本地\n---\n")
	a := Open(f.Locations)
	tr := testkit.NewTransport(f.Remote)
	a.fetch = tr.Fetch
	wait := desktop(t, a)
	_, release := tr.Pause(f.Second.Root)
	a.WindowOpened()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == 1 })
	a.Search("demo")
	path, target := p.CanonicalPath(dir), p.SkillID{Source: f.First.Source}
	if err := a.CreateMapping(path, target); err != nil {
		t.Fatal(err)
	}
	wait(func(m SkillReadModel) bool { return !m.Loading })
	if m := a.Model(); m.Progress == nil || m.Progress.Completed != 1 || len(m.Records.Observations) != 1 || m.Catalog.Mappings[path].State != p.Valid || len(m.Library.Groups[0].Rows[0].Checkouts) != 2 {
		t.Fatal(m)
	}
	release()
	wait(finished)
	m := a.Model()
	if len(tr.Events()) != 4 || len(m.Records.Observations) != 2 || m.Records.Mappings[path] != target || m.Query != "demo" || m.Summary.Succeeded != 2 {
		t.Fatal(m, tr.Events())
	}
	if err := a.RemoveMapping(path, target); err != nil {
		t.Fatal(err)
	}
	wait(func(m SkillReadModel) bool { return !m.Loading })
	reopened := Open(f.Locations).Model()
	if len(reopened.Records.Mappings) != 0 || len(reopened.Records.Observations) != 2 || len(tr.Events()) != 4 {
		t.Fatal(reopened, tr.Events())
	}
}
