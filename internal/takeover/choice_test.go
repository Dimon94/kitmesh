package takeover_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func choiceBatch(t *testing.T) (fixture, p.Batch) {
	t.Helper()
	x := sample(t, nil)
	ok(t, os.Remove(filepath.Join(filepath.Dir(x.Journal), "registry.json")))
	x.manifest(func(rows []map[string]any) []map[string]any {
		rows[1]["source"].(map[string]any)["repo"] = "other/tools"
		return rows
	})
	const body = "---\r\nmetadata:\r\n  name: sample-other\r\nname: 'Sample-Other' # sample-other\r\ndescription: second\r\n---\r\nname: sample-other\r\n"
	testkit.Write(t, filepath.Join(x.Second, "SKILL.md"), body)
	sel := p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{"sample": {p.Codex}, "sample-other": {p.Claude}}}
	s, err := x.Preview(sel)
	ok(t, err)
	if len(s.Items[1].Options) != 2 || s.Items[1].Group != "sample" {
		t.Fatalf("别名未归组 %+v", s.Items[1])
	}
	if _, err = x.Start(s); err == nil {
		t.Fatal("未选来源仍接管")
	}
	absent(t, x.Calls)
	absent(t, x.Journal)
	sel.Sources = map[p.GroupID]p.CanonicalPath{"SAMPLE": p.CanonicalPath(x.Second)}
	s, err = x.Preview(sel)
	ok(t, err)
	if !slices.Equal(s.Items[1].GroupHosts, []p.Host{p.Claude, p.Codex}) || filepath.Base(s.Impact.Targets[1].Path) != "sample" {
		t.Fatal("预览缺少原名或组内授权宿主")
	}
	b, err := x.Start(s)
	ok(t, err)
	if b.Status != p.BatchCompleted {
		t.Fatalf("%+v", b)
	}
	d := named(t, b, "sample-other")
	if string(bytesAt(t, filepath.Join(d.BackupSourcePath, "SKILL.md"))) != body || string(bytesAt(t, filepath.Join(string(d.RelocatedSourcePath), "SKILL.md"))) != strings.Replace(body, "'Sample-Other'", "'sample'", 1) {
		t.Fatal("副本修改越界或备份改变")
	}
	assertInstalled(t, x.Locations, d, p.Codex, p.Claude)
	return x, b
}

func TestChoiceS6S13S14(t *testing.T) {
	x, b := choiceBatch(t)
	first, second := named(t, b, "sample"), named(t, b, "sample-other")
	for _, d := range []p.Distribution{first, second} {
		if !strings.HasSuffix(filepath.ToSlash(string(d.RelocatedSourcePath)), "/"+d.GitHubRepository+"/sample") {
			t.Fatal(d.RelocatedSourcePath)
		}
	}
	project := filepath.Join(x.Locations.Home, "workspace")
	projectSkill := filepath.Join(project, ".codex", "skills", "sample", "SKILL.md")
	const projectText = "---\nname: sample\ndescription: project\n---\nproject"
	testkit.Write(t, projectSkill, projectText)
	root, err := discovery.ProjectRoot(x.Locations.Home, project)
	ok(t, err)
	reg := registry.New(x.Locations)
	_, err = reg.Load()
	ok(t, err)
	saved, err := reg.Commit(registry.AddProject(root))
	ok(t, err)
	id := saved.Managed[0].ID
	options, err := reg.MagpieOptions(id)
	ok(t, err)
	for i, o := range options {
		options[i].Upstream = &p.Upstream{Repository: o.Repository, File: o.File, Revision: strings.Repeat("a", 40), Historical: true, MatchesContent: true}
	}
	install := p.FirstInstall{ID: id, Root: second.RelocatedSourcePath, Slug: "sample", Targets: map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Indexed}}
	_, err = reg.Commit(registry.SelectMagpieSource(id, p.Registration{Original: saved.Originals[0], Install: &install}, options))
	ok(t, err)
	before := string(bytesAt(t, x.Calls))
	for _, d := range []p.Distribution{first, second} {
		_, err := reopened(x).SelectSource("Sample", d.RelocatedSourcePath)
		ok(t, err)
		current, err := reopened(x).Current()
		ok(t, err)
		active := named(t, current, d.SkillName)
		if active.ManagedSourceKey != p.SourceKey(d.RelocatedSourcePath) || len(active.GroupHosts) != 2 || current.Status != p.BatchCompleted {
			t.Fatalf("%+v", current)
		}
		assertInstalled(t, x.Locations, active, p.Claude, p.Codex)
		r := registry.New(x.Locations)
		records, err := r.Load()
		ok(t, err)
		if len(records.Managed) != 1 || len(records.Claims) != 2 || records.Managed[0].CheckoutRoot != d.RelocatedSourcePath {
			t.Fatal(records)
		}
		scan := discovery.ScanProjects(x.Locations.Home, records.ProjectRoots)
		if !slices.ContainsFunc(scan.Entries, func(e p.Entry) bool { return e.AsFound == filepath.Dir(projectSkill) && e.Name == "sample" }) || string(bytesAt(t, projectSkill)) != projectText || named(t, current, "manual").ManagedSourceKey != "" {
			t.Fatal("项目同名行或未完成项归因错误", scan.Entries)
		}
		for _, host := range []string{".claude", ".codex"} {
			root := filepath.Join(x.Locations.Home, host, "skills")
			index := string(bytesAt(t, filepath.Join(root, "kitmesh-skill-index", "catalog.tsv")))
			if strings.Count(index, "\nsample\t") != 1 || strings.Contains(index, "sample-other") || !strings.Contains(index, filepath.Join(root, "sample", "SKILL.md")) {
				t.Fatal(index)
			}
		}
		opts, err := r.MagpieOptions(records.Managed[0].ID)
		ok(t, err)
		if records.Managed[0].Upstream == nil || records.Managed[0].Upstream.Repository != d.GitHubRepository || len(opts) != 2 || opts[0].Path != first.RelocatedSourcePath || opts[1].Path != second.RelocatedSourcePath || opts[1].Repository != "other/tools" || opts[1].File != "sample/SKILL.md" {
			t.Fatal(opts)
		}
		for _, prior := range []p.Distribution{first, second} {
			got := named(t, current, prior.SkillName)
			if !slices.Equal(got.OriginalAgents, prior.OriginalAgents) || got.BackupSourcePath != prior.BackupSourcePath || got.Phase != p.PhaseCompleted {
				t.Fatal(got)
			}
		}
	}
	if string(bytesAt(t, x.Calls)) != before {
		t.Fatal("切换重放停发")
	}
}

func TestChoiceS7Occupied(t *testing.T) {
	x, b := choiceBatch(t)
	path := filepath.Join(x.Locations.Home, ".claude", "skills", "sample")
	ok(t, os.Rename(path, path+".old"))
	testkit.Write(t, filepath.Join(path, "SKILL.md"), "外部占位")
	before := bytesAt(t, x.Journal)
	if _, err := reopened(x).SelectSource("sample", named(t, b, "sample").RelocatedSourcePath); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatal(err)
	}
	if !slices.Equal(before, bytesAt(t, x.Journal)) || string(bytesAt(t, filepath.Join(path, "SKILL.md"))) != "外部占位" || string(bytesAt(t, filepath.Join(x.Target, "resource.txt"))) != "second" {
		t.Fatal("冲突破坏原选择")
	}
}

func TestChoiceS7Legacy(t *testing.T) {
	x, b := choiceBatch(t)
	reg := registry.New(x.Locations)
	records, err := reg.Load()
	ok(t, err)
	m := records.Managed[0]
	project := projection.New(x.Locations, "")
	scope := p.ExitScope{ID: m.ID, Claims: []p.Claim{{ID: m.ID, Host: p.Codex, Level: p.Indexed}}}
	scope.Targets = project.PreviewPersonalExit(scope, records, m, records.Originals[0]).Targets
	_, err = reg.Commit(registry.FinishExit(scope, project.Withdraw(scope)))
	ok(t, err)
	for i := range b.Skills {
		b.Skills[i].GroupName = ""
		b.Skills[i].GroupHosts = nil
	}
	data, err := json.Marshal(b)
	ok(t, err)
	testkit.Write(t, x.Journal, string(data))
	current, err := reopened(x).SelectSource("sample", named(t, b, "sample").RelocatedSourcePath)
	ok(t, err)
	assertInstalled(t, x.Locations, named(t, current, "sample"), p.Claude)
	absent(t, x.Target)
	records, err = registry.New(x.Locations).Load()
	ok(t, err)
	if !slices.Contains(records.Claims, p.Claim{ID: records.Managed[0].ID, Host: p.Codex, Level: p.Disabled, PreviousLevel: p.Indexed}) {
		t.Fatal(records.Claims)
	}
}

func TestChoiceS7Pending(t *testing.T) {
	x := sample(t, nil)
	ok(t, os.Remove(filepath.Join(filepath.Dir(x.Journal), "registry.json")))
	x.manifest(func(rows []map[string]any) []map[string]any {
		rows[1]["source"].(map[string]any)["repo"] = "other/tools"
		return rows
	})
	const rawAlias = "---\nname: sample-other # keep\ndescription: second\n---\nname: sample-other\n"
	testkit.Write(t, filepath.Join(x.Second, "SKILL.md"), rawAlias)
	s, err := x.Preview(p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{"sample": {p.Codex}, "sample-other": {p.Claude}}})
	ok(t, err)
	now := time.Now().UTC()
	b := p.Batch{BatchID: "old", ToolName: "Magpie", CreatedAt: now, UpdatedAt: now, Status: p.BatchInterrupted, BackupDirectory: filepath.Join(s.BackupDirectory, "test")}
	for _, item := range s.Items[:2] {
		item.GroupName = ""
		d := x.revoke(x.secure(s, item))
		b.Skills = append(b.Skills, d)
	}
	raw, err := json.Marshal(b)
	ok(t, err)
	testkit.Write(t, x.Journal, string(raw))
	if _, err = reopened(x).SelectSource("sample", p.CanonicalPath(x.First)); err == nil {
		t.Fatal("按同名误认原库路径")
	}
	got, err := reopened(x).SelectSource("sample", b.Skills[1].RelocatedSourcePath)
	ok(t, err)
	assertInstalled(t, x.Locations, named(t, got, "sample-other"), p.Claude, p.Codex)
	d := got.Skills[1]
	if string(bytesAt(t, filepath.Join(string(d.RelocatedSourcePath), "SKILL.md"))) != strings.Replace(rawAlias, "sample-other", "sample", 1) || string(bytesAt(t, filepath.Join(d.BackupSourcePath, "SKILL.md"))) != rawAlias {
		t.Fatal("旧别名还原或备份不符")
	}
}

func TestChoiceS6SingleAlias(t *testing.T) {
	x := sample(t, nil)
	ok(t, os.Remove(filepath.Join(filepath.Dir(x.Journal), "registry.json")))
	x.manifest(func(rows []map[string]any) []map[string]any {
		rows[1]["source"].(map[string]any)["repo"] = "other/tools"
		return rows[1:]
	})
	const body = "---\nname: sample-other # keep\ndescription: single\n---\nname: sample-other\n"
	testkit.Write(t, filepath.Join(x.Second, "SKILL.md"), body)
	s, _ := x.preview("sample-other", p.Claude)
	b, err := x.Start(s)
	ok(t, err)
	active := named(t, b, "sample-other")
	if b.Status != p.BatchCompleted || string(bytesAt(t, filepath.Join(string(active.RelocatedSourcePath), "SKILL.md"))) != strings.Replace(body, "sample-other", "sample", 1) {
		t.Fatal(active)
	}
	assertInstalled(t, x.Locations, active, p.Claude)
}

func TestChoiceResidualAlias(t *testing.T) {
	var x fixture
	var entry string
	x = sample(t, func(cli takeover.MagpieCLI) p.MagpieCLI {
		return cliFault{cli, func(name string, agents []string) error {
			ok(t, cli.SetAgents(name, agents))
			link(t, x.Second, entry)
			return nil
		}}
	})
	entry = filepath.Join(x.Locations.Home, ".claude", "skills", "sample-other")
	ok(t, os.Remove(filepath.Join(filepath.Dir(x.Journal), "registry.json")))
	x.manifest(func(rows []map[string]any) []map[string]any {
		rows[1]["source"].(map[string]any)["repo"] = "other/tools"
		rows[1]["agents"] = []string{"claude", "cursor"}
		return rows[1:]
	})
	testkit.Write(t, filepath.Join(x.Second, "SKILL.md"), "---\nname: sample-other\ndescription: second\n---\n")
	s, _ := x.preview("sample-other", p.Claude)
	got, err := x.Start(s)
	ok(t, err)
	d := named(t, got, "sample-other")
	if d.Phase != p.PhaseCompleted || d.WasRemovedFromMagpie {
		t.Fatal(d)
	}
	absent(t, entry)
	assertInstalled(t, x.Locations, d, p.Claude)
}

func TestChoiceCaseAndLevels(t *testing.T) {
	x := sample(t, nil)
	ok(t, os.Remove(filepath.Join(filepath.Dir(x.Journal), "registry.json")))
	testkit.Write(t, filepath.Join(x.First, "SKILL.md"), "---\nname: Sample\ndescription: first\ndisable-model-invocation: true\n---\n")
	s, err := x.Preview(p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{"sample": {p.Codex}, "sample-other": {p.Claude}}, Sources: map[p.GroupID]p.CanonicalPath{"sample": p.CanonicalPath(x.Second)}})
	ok(t, err)
	if s.Items[0].Group != "sample" || len(s.Items[1].Options) != 2 {
		t.Fatal("大小写拆分同名组")
	}
	b, err := x.Start(s)
	ok(t, err)
	next, err := reopened(x).SelectSource("sample", named(t, b, "sample").RelocatedSourcePath)
	ok(t, err)
	active := named(t, next, "sample")
	assertInstalled(t, x.Locations, active, p.Codex, p.Claude)
	reg := registry.New(x.Locations)
	records, err := reg.Load()
	ok(t, err)
	m := records.Managed[0]
	if !slices.Contains(records.Claims, p.Claim{ID: m.ID, Host: p.Codex, Level: p.ManualOnly}) {
		t.Fatal(records.Claims)
	}
	project := projection.New(x.Locations, "")
	scope := p.ExitScope{ID: m.ID, Claims: records.Claims}
	for _, o := range records.Originals {
		if o.Path == m.CheckoutRoot {
			scope.Targets = project.PreviewPersonalExit(scope, records, m, o).Targets
		}
	}
	_, err = reg.Commit(registry.FinishExit(scope, project.Withdraw(scope)))
	ok(t, err)
	file := filepath.Join(filepath.Dir(x.Journal), "registry.json")
	before, journal := bytesAt(t, file), bytesAt(t, x.Journal)
	_, err = reopened(x).SelectSource("sample", named(t, b, "sample-other").RelocatedSourcePath)
	if err == nil || !strings.Contains(err.Error(), "均已停用") || !slices.Equal(before, bytesAt(t, file)) || !slices.Equal(journal, bytesAt(t, x.Journal)) {
		t.Fatal("全停用仍切换", err)
	}
	absent(t, x.Target)
	absent(t, filepath.Join(x.Locations.Home, ".claude", "skills", "sample"))
}
