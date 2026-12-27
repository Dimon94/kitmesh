package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func review(t *testing.T, a *app.App, targets map[p.Host]p.ExposureLevel, ids ...p.SkillID) *app.InstallReview {
	t.Helper()
	v := a.Model().Preview
	if len(ids) == 0 {
		for _, c := range v.Candidates {
			ids = append(ids, c.ID)
		}
	}
	a.SelectInstall(ids, targets)
	v = a.Model().Preview
	if v.Err != nil || v.Review == nil {
		t.Fatalf("没有可确认的选择 %+v", v)
	}
	return v.Review
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLibraryOnlyLocalInstallS3S5S10S15(t *testing.T) {
	for _, version := range []int{0, 1, 2, 3} {
		l := testkit.New(t)
		file := filepath.Join(support(l), "registry.json")
		if version != 0 {
			writeJSON(t, file, registration(version))
		}
		root := filepath.Join(l.Home, "local")
		dir := filepath.Join(root, "alpha")
		for _, name := range []string{"alpha", "beta"} {
			testkit.Write(t, filepath.Join(root, name, "SKILL.md"), skill(name))
		}
		testkit.Write(t, filepath.Join(dir, "resource"), "原件")
		testkit.SourceHosts(t, l)
		a := app.Open(l)
		a.PreviewSource(root)
		id := p.SkillID{Source: p.SourceKey(dir)}
		a.SelectInstall([]p.SkillID{id}, nil)
		if v := a.Model().Preview; v.Review != nil || len(v.Profiles) != 0 {
			t.Fatal(v)
		}
		store := review(t, a, map[p.Host]p.ExposureLevel{}, id)
		if store.MigrationPath != "" {
			t.Fatal(store)
		}
		a.ConfirmInstall(store.ID)
		if v := a.Model().Preview; v.Err != nil || v.Result == nil || len(v.Result.Readbacks) != 0 {
			t.Fatal(v)
		}
		alias := filepath.Join(l.Home, "alias")
		if err := os.Symlink(dir, alias); err != nil {
			t.Fatal(err)
		}
		a.PreviewSource(alias)
		a.ConfirmInstall(review(t, a, map[p.Host]p.ExposureLevel{}).ID)
		before := readFile(t, file)
		if _, err := os.Stat(filepath.Join(support(l), "remembered-source-hosts.json")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
		testkit.SourceHosts(t, l, "codex")
		a = app.Open(l)
		m := a.Model()
		if m.Library.Count != 1 || len(m.Records.Originals) != 1 || m.Records.Originals[0].Anchor == nil || len(m.Records.Managed)+len(m.Records.Claims) != 0 || version != 0 && m.Records.SchemaVersion != version {
			t.Fatal(m.Records)
		}
		a.SelectScope(app.Projects)
		a.Search("说明 alpha")
		row := a.Model().Library.Groups[0].Rows[0]
		a.Read(row.RowID, "")
		if r := a.Model().Reader; r.Err != nil || r.Text != skill("alpha") {
			t.Fatal(r)
		}
		a.CloseReader()
		a.PreviewRetained(row.RowID, row.Dir)
		targets := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
		old := review(t, a, targets)
		a.CancelPreview()
		a.ConfirmInstall(old.ID)
		if !bytes.Equal(before, readFile(t, file)) {
			t.Fatal("取消后登记变化")
		}
		a.PreviewRetained(row.RowID, row.Dir)
		plan := review(t, a, targets)
		a.ConfirmInstall(old.ID)
		if a.Model().Preview.Review != plan {
			t.Fatal("旧确认被消费")
		}
		a.ConfirmInstall(plan.ID)
		m = a.Model()
		if m.Preview.Err != nil || m.Preview.Result == nil || len(m.Preview.Result.Readbacks) != 1 || !app.Installed(m.Preview.Result.Readbacks[0]) || m.Query != "说明 alpha" || m.Scope != app.Projects {
			t.Fatal(m.Preview)
		}
		copies, _ := filepath.Glob(filepath.Join(support(l), "registry.v*.json"))
		if version == 1 || version == 2 {
			if len(copies) != 1 || plan.MigrationPath != copies[0] || !bytes.Equal(readFile(t, copies[0]), before) {
				t.Fatal(plan, copies)
			}
		} else if len(copies) != 0 || plan.MigrationPath != "" {
			t.Fatal(plan, copies)
		}
		entry := filepath.Join(l.Home, ".codex/skills/alpha")
		if target, err := filepath.EvalSymlinks(filepath.Join(entry, "resource")); err != nil || target != filepath.Join(dir, "resource") {
			t.Fatal(target, err)
		}
		if string(readFile(t, filepath.Join(dir, "SKILL.md"))) != skill("alpha") {
			t.Fatal("原件被改动")
		}
		m = app.Open(l).Model()
		if len(m.Records.Managed) != 1 || len(m.Records.Claims) != 1 || len(m.Records.Originals) != 1 || len(m.Catalog.Installations) != 1 || m.Catalog.Installations[0].AsFound != entry {
			t.Fatal(m.Records, m.Catalog.Installations)
		}
		t.Log("重开原件、安装入口及原登记", version, dir, entry, copies)
	}
}

func TestLibraryOnlyRejectsRenamedOriginal(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l)
	old, renamed := filepath.Join(l.Home, "alpha"), filepath.Join(l.Home, "beta")
	testkit.Write(t, filepath.Join(old, "SKILL.md"), skill("alpha"))
	a := app.Open(l)
	only := map[p.Host]p.ExposureLevel{}
	a.PreviewSource(old)
	a.ConfirmInstall(review(t, a, only).ID)
	if v := a.Model().Preview; v.Result == nil {
		t.Fatal(v)
	}
	file := filepath.Join(support(l), "registry.json")
	prior := readFile(t, file)
	if err := os.Rename(old, renamed); err != nil {
		t.Fatal(err)
	}
	a = app.Open(l)
	a.PreviewSource(renamed)
	a.ConfirmInstall(review(t, a, only).ID)
	m := a.Model()
	if v := m.Preview; m.Blocked != nil || v == nil || v.Result != nil || v.Review != nil || v.Err == nil ||
		!strings.Contains(v.Err.Error(), old) || !strings.Contains(v.Err.Error(), "移回登记位置") {
		t.Fatalf("应指出原登记位置并允许重选，得到 %+v，受限错误 %v", v, m.Blocked)
	}
	if err := os.Rename(renamed, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(old, renamed); err != nil {
		t.Fatal(err)
	}
	a.PreviewSource(renamed)
	a.ConfirmInstall(review(t, a, only).ID)
	m = a.Model()
	if m.Preview.Result == nil || !slices.Equal(m.Preview.Result.Originals, []p.CanonicalPath{p.CanonicalPath(old)}) ||
		m.Library.Count != 1 || len(m.Records.Originals) != 1 || !bytes.Equal(prior, readFile(t, file)) {
		t.Fatal("恢复原位后别名应复用原登记", m.Preview, m.Records)
	}
	a.CancelPreview()
	a.Search("说明 alpha")
	groups := a.Model().Library.Groups
	if len(groups) != 1 || len(groups[0].Rows) != 1 {
		t.Fatal("搜索未定位恢复原位的原件", groups)
	}
	row := groups[0].Rows[0]
	a.Read(row.RowID, "")
	if r := a.Model().Reader; r.Err != nil || r.Text != skill("alpha") {
		t.Fatal(r)
	}
	t.Log("拒绝从改名目录假入库，恢复原位后别名去重并能阅读", old)
}

func TestInstallRejectChangesS3S6S7S8S10(t *testing.T) {
	for _, change := range []string{"move", "replace", "asset", "link", "host", "entry", "index", "registry", "migration"} {
		t.Run(change, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			dir := filepath.Join(l.Home, "notes")
			file := filepath.Join(support(l), "registry.json")
			writeJSON(t, file, registration(1))
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("notes"))
			a := app.Open(l)
			a.PreviewSource(dir)
			targets := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
			plan := review(t, a, targets)
			id := a.Model().Preview.Candidates[0].ID
			a.SelectInstall([]p.SkillID{id, id}, targets)
			a.ConfirmInstall(plan.ID)
			if v := a.Model().Preview; v.Review != nil || v.Err == nil {
				t.Fatal(v)
			}
			plan = review(t, a, targets)
			switch change {
			case "move", "replace":
				if err := os.Rename(dir, dir+"-old"); err != nil {
					t.Fatal(err)
				}
				if change == "replace" {
					testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("notes"))
				}
			case "asset":
				testkit.Write(t, filepath.Join(dir, "extra"), "changed")
			case "link":
				if err := os.Symlink(file, filepath.Join(dir, "extra")); err != nil {
					t.Fatal(err)
				}
			case "host":
				if err := os.Rename(filepath.Join(l.Home, "bin"), filepath.Join(l.Home, "removed")); err != nil {
					t.Fatal(err)
				}
			case "entry":
				testkit.Write(t, plan.Impact.Targets[0].Path, "occupied")
			case "index":
				testkit.Write(t, plan.Impact.Targets[0].IndexPath, "occupied")
			case "registry":
				testkit.Write(t, file, string(readFile(t, file))+"\n")
			case "migration":
				testkit.Write(t, plan.MigrationPath, "occupied")
			}
			original := readFile(t, file)
			a.ConfirmInstall(plan.ID)
			m := a.Model()
			if m.Blocked != nil {
				if change != "registry" && change != "migration" {
					t.Fatal(m.Blocked)
				}
				a.Rescan()
				if a.Model().Blocked != nil {
					t.Fatal(a.Model().Blocked)
				}
			} else if m.Preview == nil || m.Preview.Err == nil || m.Preview.Review != nil || m.Preview.Result != nil || change == "registry" || change == "migration" {
				t.Fatal(m.Preview)
			}
			a.ConfirmInstall(plan.ID)
			if !bytes.Equal(original, readFile(t, file)) {
				t.Fatal("登记变化")
			}
			if change == "entry" {
				if string(readFile(t, plan.Impact.Targets[0].Path)) != "occupied" {
					t.Fatal("覆盖已有入口")
				}
			} else if change == "index" {
				target := plan.Impact.Targets[0]
				if string(readFile(t, target.IndexPath)) != "occupied" {
					t.Fatal("覆盖索引占位")
				}
				if _, err := os.Lstat(target.Path); !os.IsNotExist(err) {
					t.Fatal("确认前索引变化仍写入入口", err)
				}
			} else if _, err := os.Stat(filepath.Join(l.Home, ".codex")); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}

func TestInstallConflictAndRepairS8S12S13S14(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
	root := filepath.Join(l.Home, "local")
	for _, dir := range []string{"a/shared", "b/shared"} {
		testkit.Write(t, filepath.Join(root, dir, "SKILL.md"), skill("shared"))
	}
	a := app.Open(l)
	a.PreviewSource(root)
	v := a.Model().Preview
	ids := []p.SkillID{v.Candidates[0].ID, v.Candidates[1].ID}
	targets := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.ManualOnly, p.Claude: p.Direct, p.Antigravity: p.Indexed}
	a.SelectInstall(ids, targets)
	if v := a.Model().Preview; v.Review != nil || v.Err == nil || !strings.Contains(v.Err.Error(), "shared") {
		t.Fatal(v)
	}
	plan := review(t, a, targets, ids[0])
	if len(plan.Impact.Targets) != 4 {
		t.Fatal(plan)
	}
	var rule, index string
	for _, target := range plan.Impact.Targets {
		if target.Claim.Host == p.Antigravity {
			rule = target.RulePath
			if rule == "" || target.Undo == "" || target.Guidance == "" {
				t.Fatal(target)
			}
		}
		if target.Claim.Host == p.Codex {
			index = target.IndexPath
		}
	}
	testkit.Write(t, index, "个人文件")
	testkit.Write(t, rule, "个人正文\n")
	plan = review(t, a, targets, ids[0])
	a.ConfirmInstall(plan.ID)
	v = a.Model().Preview
	if v.Result == nil || len(v.Result.Readbacks) != 4 {
		t.Fatal(v)
	}
	var failed int
	for i, r := range v.Result.Readbacks {
		if r.Target.Claim.Host == p.Codex {
			failed = i
			if app.Installed(r) || r.Entry != p.Verified || r.Index != p.VerificationFailed || len(r.Issues) == 0 {
				t.Fatal(r)
			}
		} else if !app.Installed(r) {
			t.Fatal(r)
		}
		t.Log(r.Target.Claim.Host, r.Target.Path, r.Entry, r.Index, r.Rule, r.Issues)
	}
	if string(readFile(t, index)) != "个人文件" || !strings.HasPrefix(string(readFile(t, rule)), "个人正文\n") {
		t.Fatal("占位或个人正文被改动")
	}
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	a.RetryInstall(failed)
	a.SelectInstall(ids[:1], targets)
	if a.Model().Preview.Review != nil {
		t.Fatal("补齐扩大了目标")
	}
	old := a.Model().Records
	same := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	retry := review(t, a, same, ids[0])
	if len(retry.Impact.Targets) != 1 {
		t.Fatal(retry)
	}
	a.ConfirmInstall(retry.ID)
	m := a.Model()
	if m.Preview.Result == nil || !app.Installed(m.Preview.Result.Readbacks[0]) || !slices.Equal(old.Claims, m.Records.Claims) || len(m.Records.Claims) != 4 {
		t.Fatal(m.Preview, m.Records)
	}
	if lines := strings.Count(string(readFile(t, filepath.Join(index, "catalog.tsv"))), "shared/SKILL.md"); lines != 1 {
		t.Fatal(lines)
	}
	a.CancelPreview()
	a.PreviewSource(root)
	a.SelectInstall(ids[:1], map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
	if v := a.Model().Preview; v.Err == nil || v.Review != nil {
		t.Fatal("改档未拒绝", v)
	}
}

func TestInstallMigrationAfterProjectChangeS10(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	file := filepath.Join(support(l), "registry.json")
	writeJSON(t, file, registration(2))
	dir := filepath.Join(l.Home, "notes")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("notes"))
	a := app.Open(l)
	a.PreviewSource(dir)
	targets := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	old := review(t, a, targets)
	project := filepath.Join(l.Home, "project")
	if err := os.Mkdir(project, 0755); err != nil {
		t.Fatal(err)
	}
	if err := a.AddProject(project); err != nil {
		t.Fatal(err)
	}
	before := readFile(t, file)
	a.ConfirmInstall(old.ID)
	m := a.Model()
	if m.Blocked != nil || m.Preview == nil || m.Preview.Err == nil || m.Preview.Review != nil || m.Preview.Result != nil {
		t.Fatalf("项目登记后旧确认未失效，当前版本 v%d，主张 %v", m.Records.SchemaVersion, m.Records.Claims)
	}
	copies, err := filepath.Glob(filepath.Join(support(l), "registry.v*.json"))
	if err != nil || len(copies) != 0 || !bytes.Equal(before, readFile(t, file)) {
		t.Fatal("旧确认修改了登记或留存副本", copies, err)
	}
	if _, err := os.Stat(filepath.Join(l.Home, ".codex")); !os.IsNotExist(err) {
		t.Fatal("旧确认写入宿主", err)
	}
	a.PreviewSource(dir)
	next := review(t, a, targets)
	if next.MigrationPath == old.MigrationPath {
		t.Fatal("未重新披露留存位置", next.MigrationPath)
	}
	a.ConfirmInstall(next.ID)
	m = a.Model()
	if m.Preview.Result == nil || len(m.Preview.Result.Readbacks) != 1 || !app.Installed(m.Preview.Result.Readbacks[0]) ||
		!bytes.Equal(before, readFile(t, next.MigrationPath)) || len(m.Records.ProjectRoots) != 1 || m.Records.ProjectRoots[0].Path != p.CanonicalPath(project) {
		t.Fatal(m.Preview, m.Records)
	}
	t.Log("原确认失效，重选后按新位置保留项目登记原字节", old.MigrationPath, next.MigrationPath)
}
