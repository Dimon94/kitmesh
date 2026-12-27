package app_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func mappingPair(t *testing.T) (p.Locations, p.CanonicalPath, p.CanonicalPath, p.SkillID) {
	t.Helper()
	l := testkit.New(t)
	first := filepath.Join(l.Home, ".claude/skills/release")
	second := filepath.Join(l.Home, ".codex/skills/release")
	for _, dir := range []string{first, second} {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), strings.Replace(skill("release"), "说明 release", "本地编辑", 1))
		testkit.Write(t, filepath.Join(dir, "asset"), "本地资源")
	}
	repo := filepath.Join(l.Home, ".agents/skills/book")
	testkit.Write(t, filepath.Join(repo, "tools/release/SKILL.md"), skill("release"))
	testkit.Write(t, filepath.Join(repo, "other/SKILL.md"), skill("notes"))
	testkit.Repository(t, repo, "")
	return l, p.CanonicalPath(first), p.CanonicalPath(second), p.SkillID{Source: p.SourceKey(repo), RelativeDir: "tools/release"}
}

func requireMapping(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type mappingAction struct {
	Outcome string
	Path    p.CanonicalPath
	Target  p.SkillID
}

func mappingHistory(t *testing.T, l p.Locations) []mappingAction {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(support(l), "audit-history.json"))
	requireMapping(t, err)
	var doc struct {
		Records []struct {
			Action, Outcome           string
			InstallationCanonicalPath p.CanonicalPath
			Target                    struct {
				SkillSourceKey         p.SourceKey
				RepositoryRelativePath string
			}
		}
	}
	requireMapping(t, json.Unmarshal(data, &doc))
	var actions []mappingAction
	for _, r := range doc.Records {
		if r.Action == "source-mapping" {
			actions = append(actions, mappingAction{r.Outcome, r.InstallationCanonicalPath, p.SkillID{Source: r.Target.SkillSourceKey, RelativeDir: r.Target.RepositoryRelativePath}})
		}
	}
	t.Logf("历史读回 %+v", actions)
	return actions
}

func TestMappingGroupedRestartAndRebindS1S2S7(t *testing.T) {
	l, first, second, target := mappingPair(t)
	before := disk(t, l)
	a := app.Open(l)
	a.Search("本地编辑")
	m := a.Model()
	if m.Library.Count != 1 {
		t.Fatal(m.Library)
	}
	copies := m.Library.Groups[0].Rows[0].BindableCopies
	if len(copies) != 2 || copies[0].RowID != copies[1].RowID || copies[1].Dir != second || !slices.Equal(copies[1].Hosts, []p.Host{p.Codex}) {
		t.Fatal(copies)
	}
	other := p.SkillID{Source: target.Source, RelativeDir: "other"}
	if choices := readmodel.MappingTargets(m.Catalog, second); len(choices) != 2 || choices[0].ID != target || choices[1].ID != other {
		t.Fatal(choices)
	}
	requireMapping(t, a.CreateMapping(second, target))
	a = app.Open(l)
	if c := a.Model().Catalog; len(c.Mappings) != 1 || c.Mappings[second].Target != target || c.Mappings[second].State != p.Valid || len(c.BindableCopies) != 1 || c.BindableCopies[0].Dir != first {
		t.Fatal(c)
	}
	requireMapping(t, a.CreateMapping(first, target))
	c := a.Model().Catalog
	if len(c.Mappings) != 2 || c.Mappings[first].State != p.Valid || len(c.Unattributed) != 0 {
		t.Fatal(c)
	}
	if err := a.CreateMapping(first, other); err == nil {
		t.Fatal("直接改绑")
	}
	if err := a.RemoveMapping(first, other); err == nil {
		t.Fatal("误删其他目标")
	}
	requireMapping(t, a.RemoveMapping(first, target))
	if c = a.Model().Catalog; len(c.Unattributed) != 1 || c.Unattributed[0].Dir != first || c.Mappings[second].Target != target {
		t.Fatal(c)
	}
	requireMapping(t, a.CreateMapping(first, other))
	after := disk(t, l)
	for path, value := range before {
		if after[path] != value {
			t.Fatalf("映射改动了 %s", path)
		}
	}
	requireMapping(t, os.Rename(string(first), filepath.Join(l.Home, "moved")))
	a.Rescan()
	requireMapping(t, a.RemoveMapping(first, other))
	if got := app.Open(l).Model().Records.Mappings; len(got) != 1 || got[second] != target {
		t.Fatal(got)
	}
	want := []mappingAction{{"created", second, target}, {"created", first, target}, {"deleted", first, target}, {"created", first, other}, {"deleted", first, other}}
	if !slices.Equal(mappingHistory(t, l), want) {
		t.Fatal(want)
	}
}

func TestMappingRootAndLegacyS3S8(t *testing.T) {
	l, first, _, local := mappingPair(t)
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(l.Home, ".agents/skills", name)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("notes"))
		testkit.Repository(t, dir, "https://example.invalid/org/tools.git")
	}
	reg := filepath.Join(support(l), "registry.json")
	doc := registration(1)
	doc["extra"] = "保留"
	writeJSON(t, reg, doc)
	history := filepath.Join(support(l), "audit-history.json")
	testkit.Write(t, history, `{"schemaVersion":1,"records":[{"id":"legacy","recordedAt":"2026-08-25T00:00:00Z","outcome":"created","installationCanonicalPath":"/installation","target":{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"skills/example"}}]}`)
	log := audit.New(l)
	requireMapping(t, log.RecordCheckRun(p.Summary{Outcome: p.RunPartial, Succeeded: 2, Failed: 1, Skipped: 4}))
	old, err := log.History()
	requireMapping(t, err)
	if len(old.Items) != 2 {
		t.Fatal(old)
	}
	check, legacy := old.Items[0], old.Items[1]
	if check.Action != "check-run" || check.Outcome != "partial" || check.Scope == nil || *check.Scope != (audit.CheckRunScope{Checkable: 3, Succeeded: 2, Failed: 1, Skipped: 4}) ||
		legacy.ID != "legacy" || legacy.Action != "source-mapping" || legacy.Outcome != "created" || legacy.Path != "/installation" || legacy.Target != (p.SkillID{Source: "github.com/Owner/repo", RelativeDir: "skills/example"}) {
		t.Fatal(old)
	}
	a := app.Open(l)
	root := p.SkillID{Source: "example.invalid/org/tools"}
	requireMapping(t, a.CreateMapping(first, root))
	project := filepath.Join(l.Home, "project")
	testkit.Write(t, filepath.Join(project, "SKILL.md"), skill("project"))
	requireMapping(t, a.AddProject(project))
	a = app.Open(l)
	m := a.Model()
	i := slices.IndexFunc(m.Catalog.Skills, func(s p.Skill) bool { return s.ID == root })
	if i < 0 || len(m.Catalog.Skills[i].Checkouts) != 2 || m.Catalog.Mappings[first].Target != root || m.Catalog.Mappings[first].State != p.Valid || !slices.ContainsFunc(m.Catalog.Skills, func(s p.Skill) bool { return s.ID == local }) {
		t.Fatal(m.Catalog)
	}
	before := disk(t, l)
	if !strings.Contains(before[reg], `"repositoryRelativePath":""`) || !errors.Is(a.CreateMapping(first, root), registry.ErrNoChange) || !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal(before[reg])
	}
	requireMapping(t, a.RemoveMapping(first, root))
	before = disk(t, l)
	if !errors.Is(a.RemoveMapping(first, root), registry.ErrNoChange) || !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal("移除缺项产生写入")
	}
	m = app.Open(l).Model()
	if m.Records.SchemaVersion != 1 || len(m.Records.ProjectRoots) != 1 || !strings.Contains(before[reg], "保留") {
		t.Fatal(m.Records)
	}
	got, err := audit.New(l).History()
	requireMapping(t, err)
	if len(got.Items) != 4 || !reflect.DeepEqual(got.Items[2:], old.Items) {
		t.Fatal(got)
	}
	for i, want := range []string{"deleted", "created"} {
		item := got.Items[i]
		if item.Action != "source-mapping" || item.Outcome != want || item.Path != first || item.Target != root {
			t.Fatal(item)
		}
	}
	t.Logf("重开读回 %s、%s，保留旧检查 %+v 和旧映射 %+v", got.Items[0].Outcome, got.Items[1].Outcome, check.Scope, legacy)
}

func TestMappingRevalidateS4S5(t *testing.T) {
	l, first, second, target := mappingPair(t)
	a := app.Open(l)
	repo := string(target.Source)
	source := filepath.Join(repo, target.RelativeDir)
	if err := a.CreateMapping(p.CanonicalPath(source), target); err == nil {
		t.Fatal("仓库本体可绑定")
	}
	out := filepath.Join(l.Home, "outside")
	move := func(from, to string) { t.Helper(); requireMapping(t, os.Rename(from, to)) }
	reject := func(reason string) {
		t.Helper()
		before := disk(t, l)
		err := a.CreateMapping(first, target)
		if err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), string(first)) || !reflect.DeepEqual(before, disk(t, l)) {
			t.Fatal(err)
		}
		a.Rescan()
		if len(a.Model().Records.Mappings) != 0 {
			t.Fatal("重读重放了变更")
		}
	}
	move(string(first), out)
	reject("安装")
	requireMapping(t, os.Symlink(source, string(first)))
	reject("安装")
	requireMapping(t, os.Remove(string(first)))
	move(out, string(first))
	a.Rescan()
	move(source, out)
	reject("来源")
	move(out, source)
	a.Rescan()
	requireMapping(t, a.CreateMapping(first, target))
	requireMapping(t, a.CreateMapping(second, p.SkillID{Source: target.Source, RelativeDir: "other"}))
	before := disk(t, l)
	for _, tc := range []struct{ path, reason string }{{string(first), "安装"}, {repo, "来源"}, {source, "相对路径"}} {
		move(tc.path, out)
		a.Rescan()
		c := a.Model().Catalog
		if got := c.Mappings[first]; got.State != p.Invalid || got.Target != target || !strings.Contains(got.Reason, tc.reason) {
			t.Fatal(got)
		}
		if tc.path == string(first) {
			requireMapping(t, os.Symlink(source, string(first)))
			a.Rescan()
			c = a.Model().Catalog
			if c.Mappings[first].State != p.Invalid || !slices.ContainsFunc(c.Installations, func(i p.Installation) bool { return i.AsFound == string(first) && i.Dir == p.CanonicalPath(source) }) {
				t.Fatal(c)
			}
			requireMapping(t, os.Remove(string(first)))
		} else if !slices.ContainsFunc(c.Unattributed, func(r p.Row) bool { return r.Dir == first }) {
			t.Fatal(c)
		}
		move(out, tc.path)
		a.Rescan()
		if c = a.Model().Catalog; c.Mappings[first].State != p.Valid || c.Mappings[second].State != p.Valid || !reflect.DeepEqual(before, disk(t, l)) {
			t.Fatal(c)
		}
	}
}

func TestMappingCombinedScanS6(t *testing.T) {
	l, first, second, target := mappingPair(t)
	a := app.Open(l)
	bad := filepath.Join(l.Home, ".claude.json")
	testkit.Write(t, bad, "{")
	requireMapping(t, a.CreateMapping(first, target))
	m := a.Model()
	if m.Outcome != p.Complete || m.Projects.Outcome == p.Complete || m.Mapping == nil || m.Catalog.Mappings[first].State != p.Unverified || len(m.Catalog.Unattributed) != 1 {
		t.Fatal(m)
	}
	requireMapping(t, os.Remove(bad))
	a.Rescan()
	if a.Model().Catalog.Mappings[first].State != p.Valid {
		t.Fatal(a.Model().Catalog)
	}
	link := filepath.Join(l.Home, ".claude/skills/broken")
	requireMapping(t, os.Symlink("missing", link))
	requireMapping(t, a.CreateMapping(second, target))
	if m = a.Model(); m.Outcome != p.Partial || m.Catalog.Mappings[second].State != p.Unverified || m.Catalog.Mappings[first].State != p.Unverified {
		t.Fatal(m)
	}
	for _, host := range []string{".claude", ".codex", ".agents"} {
		requireMapping(t, os.Rename(filepath.Join(l.Home, host), filepath.Join(l.Home, host+"-off")))
	}
	testkit.Write(t, filepath.Join(l.Home, ".agents/skills"), "bad")
	a = app.Open(l)
	if m = a.Model(); m.Outcome != p.Failed || m.Catalog.Mappings[second].State != p.Unverified {
		t.Fatal(m)
	}
	requireMapping(t, a.RemoveMapping(second, target))
	requireMapping(t, os.Remove(filepath.Join(l.Home, ".agents/skills")))
	requireMapping(t, os.Remove(filepath.Join(l.Home, ".agents")))
	for _, host := range []string{".claude", ".codex", ".agents"} {
		requireMapping(t, os.Rename(filepath.Join(l.Home, host+"-off"), filepath.Join(l.Home, host)))
	}
	requireMapping(t, os.Remove(link))
	a.Rescan()
	if c := a.Model().Catalog; len(c.Mappings) != 1 || c.Mappings[first].State != p.Valid || len(c.BindableCopies) != 1 || c.BindableCopies[0].Dir != second || len(mappingHistory(t, l)) != 3 {
		t.Fatal(c)
	}
}

func TestMappingDriftAndAuditS9S10(t *testing.T) {
	l, first, _, target := mappingPair(t)
	a := app.Open(l)
	reg := filepath.Join(support(l), "registry.json")
	writeJSON(t, reg, registration(3))
	reject := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), string(first)) || !strings.Contains(err.Error(), "重新读取") || a.Model().Mapping != nil {
			t.Fatal(err)
		}
		t.Log(err)
	}
	reject(a.CreateMapping(first, target))
	a.Rescan()
	if len(a.Model().Records.Mappings) > 0 {
		t.Fatal("重读重放了变更")
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		requireMapping(t, os.Chmod(support(l), 0500))
		err := a.CreateMapping(first, target)
		requireMapping(t, os.Chmod(support(l), 0700))
		reject(err)
	}
	if _, err := os.Stat(filepath.Join(support(l), "audit-history.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	requireMapping(t, a.CreateMapping(first, target))
	if len(mappingHistory(t, l)) != 1 {
		t.Fatal("历史条数错误")
	}
	a = app.Open(l)
	doc := registration(3)
	doc["sourceMappings"] = map[string]any{string(first): map[string]string{"skillSourceKey": string(target.Source), "repositoryRelativePath": "other"}}
	writeJSON(t, reg, doc)
	before := disk(t, l)
	reject(a.RemoveMapping(first, target))
	a.Rescan()
	if a.Model().Records.Mappings[first].RelativeDir != "other" || !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal("误删了新目标")
	}
	reject(a.RemoveMapping(first, target))
	history := filepath.Join(support(l), "audit-history.json")
	requireMapping(t, os.Rename(history, history+".old"))
	requireMapping(t, os.Mkdir(history, 0700))
	for _, op := range []func() error{func() error { return a.RemoveMapping(first, a.Model().Records.Mappings[first]) }, func() error { return a.CreateMapping(first, target) }} {
		requireMapping(t, op())
		if r := a.Model().Mapping; r == nil || r.HistoryError == nil || !strings.Contains(r.HistoryError.Error(), "来源映射已更改，操作记录未保存") {
			t.Fatal(r)
		}
		if !reflect.DeepEqual(a.Model().Catalog.Mappings, app.Open(l).Model().Catalog.Mappings) {
			t.Fatal("历史失败回滚了登记")
		}
	}
}

func TestMappingScopeAndTakeoverS11(t *testing.T) {
	l, first, _, target := mappingPair(t)
	project := filepath.Join(l.Home, "Atlas")
	testkit.Write(t, filepath.Join(project, ".claude/skills/release/SKILL.md"), skill("release"))
	testkit.Repository(t, project, "")
	writeJSON(t, filepath.Join(l.Home, ".claude.json"), map[string]any{"projects": map[string]any{project: true}})
	original := filepath.Join(l.Home, ".config/magpie/library/skills/launch")
	testkit.Write(t, filepath.Join(original, "SKILL.md"), skill("launch"))
	copyDir := filepath.Join(support(l), "Sources/97FC440B-5760-45BC-B13D-EC43B70090B3/launch")
	testkit.Write(t, filepath.Join(copyDir, "SKILL.md"), skill("launch"))
	testkit.Write(t, filepath.Join(copyDir, "asset"), "本地资源")
	requireMapping(t, os.Symlink(original, filepath.Join(l.Home, ".agents/skills/launch")))
	writeJSON(t, filepath.Join(support(l), "registry.json"), registration(3, copyDir))
	writeJSON(t, filepath.Join(support(l), "magpie-takeover-journal.json"), map[string]any{"skills": []map[string]string{{"phase": "completed", "originalSourcePath": original, "relocatedSourcePath": copyDir, "managedSourceKey": copyDir}}})
	testkit.Write(t, filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv"), "索引")
	a := app.Open(l)
	a.SelectScope(app.Projects)
	a.Toggle(a.Model().Library.Groups[0].ID)
	before := disk(t, l)
	a.Search("release")
	for _, op := range []func(p.CanonicalPath, p.SkillID) error{a.CreateMapping, a.RemoveMapping} {
		requireMapping(t, op(first, target))
		m := a.Model()
		if m.ActiveScope() != app.Projects || m.Query != "release" || m.Library.Layer(true).Count != 1 || m.Library.Layer(false).Count != 2 || len(m.Catalog.Checkouts) != 2 || len(m.Records.Observations) != 0 || len(m.Candidates()) != 0 || m.Progress != nil {
			t.Fatal(m)
		}
		a.Search("launch")
		if lib := a.Model().Library; lib.Count != 1 || lib.Groups[0].Rows[0].Dir != p.CanonicalPath(copyDir) || len(lib.Groups[0].Rows[0].Hosts) != 3 {
			t.Fatal(lib)
		}
		a.Search("")
		if lib := a.Model().Library; lib.Count != 1 || !lib.Groups[0].Expanded || lib.Groups[0].Rows[0].Dir != p.CanonicalPath(filepath.Join(project, ".claude/skills/release")) {
			t.Fatal(lib)
		}
		a.Search("release")
	}
	after := disk(t, l)
	for _, name := range []string{"registry.json", "audit-history.json"} {
		delete(before, filepath.Join(support(l), name))
		delete(after, filepath.Join(support(l), name))
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("宿主、工作树、接管进度或本地资源改变")
	}
}

func TestMappingUnconfirmedS9(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("需要普通用户的 Unix 目录权限")
	}
	l, first, _, target := mappingPair(t)
	writeJSON(t, filepath.Join(support(l), "registry.json"), registration(3))
	a := app.Open(l)
	// 仍能替换登记，但不能打开父目录同步。
	requireMapping(t, os.Chmod(support(l), 0300))
	err := a.CreateMapping(first, target)
	requireMapping(t, os.Chmod(support(l), 0700))
	if err == nil || !strings.Contains(err.Error(), "无法确认保存完成") || !strings.Contains(err.Error(), "重新读取") || a.Model().Mapping != nil || len(a.Model().Records.Mappings) != 0 {
		t.Fatal(err, a.Model().Mapping)
	}
	t.Log(err)
	before := disk(t, l)
	a.Rescan()
	if c := a.Model().Catalog; c.Mappings[first].State != p.Valid || c.Mappings[first].Target != target || !reflect.DeepEqual(before, disk(t, l)) {
		t.Fatal(c)
	}
	if _, err := os.Stat(filepath.Join(support(l), "audit-history.json")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestLocateMappedProjectUsesSource(t *testing.T) {
	l, _, _, target := mappingPair(t)
	project := filepath.Join(l.Home, "project")
	copyDir := filepath.Join(project, ".claude/skills/local")
	testkit.Write(t, filepath.Join(copyDir, "SKILL.md"), skill("local"))
	root := string(target.Source)
	testkit.Write(t, filepath.Join(root, "README"), "本地修改")
	a := app.Open(l)
	requireMapping(t, a.AddProject(project))
	requireMapping(t, a.CreateMapping(p.CanonicalPath(copyDir), target))
	a.OpenHistory()
	a.LocateSkill(a.Model().Activity.Selected)
	m := a.Model()
	if m.Located == nil || m.Located.Root != p.CanonicalPath(root) || string(m.Located.Skill.Dir) != filepath.Join(root, target.RelativeDir) || !m.ByRoot[m.Located.Root].Facts.Dirty {
		t.Fatal(m.Located, m.Activity)
	}
}
