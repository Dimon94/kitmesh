package readmodel_test

import (
	"path/filepath"
	"slices"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestEntryDiscrepanciesScope(t *testing.T) {
	home := t.TempDir()
	dir := p.CanonicalPath(filepath.Join(home, "original"))
	id := p.SkillID{Source: p.SourceKey(dir)}
	records := p.Records{Managed: []p.ManagedSkill{{ID: id, CheckoutRoot: dir, DirectorySlug: "alpha"}}}
	old := p.Entry{Dir: dir, AsFound: filepath.Join(home, ".claude", "skills", "alias"), LinkTarget: string(dir), Hosts: []p.Host{p.Claude}}
	project, other := old, old
	project.Workspace = dir
	other.Dir = p.CanonicalPath(filepath.Join(home, "other"))
	got := readmodel.EntryDiscrepancies(home, records, []p.Entry{project, other, old})[id]
	if len(got) != 1 || got[0].Kind != readmodel.OldLinkReadable || got[0].Host != p.Claude || got[0].Path != old.AsFound {
		t.Fatalf("只应匹配该原件的个人链接：%+v", got)
	}
}

func TestEntryIndexByPath(t *testing.T) {
	home := t.TempDir()
	dir := p.CanonicalPath(filepath.Join(home, "original"))
	id := p.SkillID{Source: p.SourceKey(dir)}
	records := p.Records{Managed: []p.ManagedSkill{{ID: id, CheckoutRoot: dir, DirectorySlug: "alpha"}}, Claims: []p.Claim{{ID: id, Host: p.Codex, Level: p.Indexed}}}
	root := filepath.Join(home, ".codex", "skills")
	table := filepath.Join(root, "kitmesh-skill-index", "catalog.tsv")
	for _, tc := range []struct {
		data    string
		missing bool
	}{
		{"invalid", false},
		{"name\tdescription\tskill_md_path\nalpha\tother\t" + filepath.Join(root, "other", "SKILL.md") + "\n", true},
		{"name\tdescription\tskill_md_path\nalpha\told\t" + filepath.Join(root, "alpha", "SKILL.md") + "\n", false},
	} {
		testkit.Write(t, table, tc.data)
		got := readmodel.EntryDiscrepancies(home, records, nil)[id]
		missing := false
		for _, d := range got {
			if d.Kind == readmodel.IndexRowMissing && d.Path == table {
				missing = true
			}
		}
		if missing != tc.missing {
			t.Errorf("只能按完整路径判断已读表中的缺行，表=%q 差异=%+v", tc.data, got)
		}
	}
}

func TestEntryDiscrepanciesSharedUnselected(t *testing.T) {
	home := t.TempDir()
	dir := p.CanonicalPath(filepath.Join(home, "original"))
	id := p.SkillID{Source: p.SourceKey(dir)}
	records := p.Records{
		Managed: []p.ManagedSkill{{ID: id, CheckoutRoot: dir, DirectorySlug: "alpha"}},
		Claims:  []p.Claim{{ID: id, Host: p.Pi, Level: p.Disabled}},
	}
	shared := p.Entry{Dir: dir, AsFound: filepath.Join(home, ".agents", "skills", "alpha"), Hosts: []p.Host{p.Codex, p.Pi}}
	got := readmodel.EntryDiscrepancies(home, records, []p.Entry{shared})[id]
	want := []readmodel.EntryDiscrepancy{
		{Kind: readmodel.SharedEntryReadable, Host: p.Codex, Path: shared.AsFound, Level: p.Unselected},
		{Kind: readmodel.SharedEntryReadable, Host: p.Pi, Path: shared.AsFound, Level: p.Disabled},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("共享读者应分别保留未选与停用状态，得到 %+v", got)
	}
}

func TestEntryDiscrepanciesRegularFile(t *testing.T) {
	home := t.TempDir()
	dir := p.CanonicalPath(filepath.Join(home, "original"))
	id := p.SkillID{Source: p.SourceKey(dir)}
	records := p.Records{
		Managed: []p.ManagedSkill{{ID: id, CheckoutRoot: dir, DirectorySlug: "alpha"}},
		Claims:  []p.Claim{{ID: id, Host: p.Codex, Level: p.Direct}},
	}
	path := filepath.Join(home, ".codex", "skills", "alpha")
	testkit.Write(t, path, "占位文件")
	got := readmodel.EntryDiscrepancies(home, records, nil)[id]
	want := readmodel.EntryDiscrepancy{Kind: readmodel.ContentMismatch, Host: p.Codex, Path: path, Level: p.Direct}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("入口目录被普通文件占位应定位到文件本身并报内容不符，得到 %+v", got)
	}
}
