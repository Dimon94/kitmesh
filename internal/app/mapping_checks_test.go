package app

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestMappingKeepsCopyFindingsS11(t *testing.T) {
	l := testkit.New(t)
	_, h := managedCopy(t, l)
	h.Repository = "Demo/Tools"
	install := filepath.Join(l.Home, ".codex/skills/other")
	testkit.Write(t, filepath.Join(install, "SKILL.md"), "---\nname: other\ndescription: 本地\n---\n")
	a := Open(l)
	record := a.Model().Records.Managed[0]
	calls := 0
	a.history = func(context.Context, string) (p.History, error) { calls++; return h, nil }
	a.WindowOpened()
	a.CheckNow()
	if got := a.Model().Copies; len(got) != 1 || got[0].State != p.CopyUpdateAvailable {
		t.Fatal(got)
	}
	a.DismissCheckSummary()
	asset := filepath.Join(string(record.CheckoutRoot), "extra")
	for i, op := range []func(p.CanonicalPath, p.SkillID) error{a.CreateMapping, a.RemoveMapping} {
		testkit.Write(t, asset, []string{"本地修改", "附带文件"}[i])
		if err := op(p.CanonicalPath(install), record.ID); err != nil {
			t.Fatal(err)
		}
		m := a.Model()
		want := []p.CopyState{p.CopyModified, p.CopyCurrent}[i]
		if calls != 1 || m.Summary != nil || len(m.Copies) != 1 || m.Copies[0].State != want || m.Copies[0].Base != (p.TreeVersion{}) || m.Copies[0].Tip != (p.TreeVersion{}) {
			t.Fatal(calls, m.CheckView)
		}
		t.Logf("检查后改动资源，映射后重核为 %s，历史取回 %d 次", m.Copies[0].State, calls)
	}
	testkit.Write(t, asset, "本地修改")
	for i, state := range []p.CopyState{p.CopyModified, p.CopyDeleted} {
		a.CheckNow()
		got := a.Model().Copies
		if len(got) != 1 || got[0].State != state {
			t.Fatal(got)
		}
		for _, op := range []func(p.CanonicalPath, p.SkillID) error{a.CreateMapping, a.RemoveMapping} {
			if err := op(p.CanonicalPath(install), record.ID); err != nil {
				t.Fatal(err)
			}
			if calls != i+2 || a.Model().Summary == nil || !slices.Equal(a.Model().Copies, got) {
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

func TestMappingReceiptAtScanCompletionS10(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(l.Home, ".codex/skills/local")
	source := filepath.Join(l.Home, ".agents/skills/source")
	for _, path := range []string{dir, source} {
		testkit.Write(t, filepath.Join(path, "SKILL.md"), "---\nname: local\ndescription: 本地\n---\n")
	}
	testkit.Repository(t, source, "")
	a := Open(l)
	wait := desktop(t, a)
	if err := os.MkdirAll(filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "audit-history.json"), 0700); err != nil {
		t.Fatal(err)
	}
	a.WindowOpened()
	a.CheckNow()
	wait(finished)
	checked := a.Model()
	if checked.HistoryError == nil {
		t.Fatal("检查历史写入应失败")
	}
	var published *MappingReceipt
	ui.Watch(func() bool { return a.Model().Loading }, func(loading, wasLoading bool) {
		if wasLoading && !loading {
			published = a.Model().Mapping
		}
	})
	path, target := p.CanonicalPath(dir), p.SkillID{Source: p.SourceKey(source)}
	for i, op := range []func(p.CanonicalPath, p.SkillID) error{a.CreateMapping, a.RemoveMapping} {
		if err := op(path, target); err != nil {
			t.Fatal(err)
		}
		wait(func(m SkillReadModel) bool { return !m.Loading })
		want := []audit.MappingOutcome{audit.MappingCreated, audit.MappingDeleted}[i]
		if published == nil || published.Outcome != want || published.Path != path || published.Target != target || published.HistoryError == nil {
			t.Fatal(published)
		}
		if m := a.Model(); m.Summary != checked.Summary || m.HistoryError != checked.HistoryError || m.HistoryError == published.HistoryError {
			t.Fatal(m.CheckView, published)
		}
		t.Logf("首次发布 %s，%v", published.Outcome, published.HistoryError)
	}
	a.Rescan()
	wait(func(m SkillReadModel) bool { return !m.Loading })
	if published != nil {
		t.Fatal("普通重扫重放映射回执", published)
	}
}
