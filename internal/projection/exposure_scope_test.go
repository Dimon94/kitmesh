package projection_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestExposureS3S21PhysicalRoots(t *testing.T) {
	l := testkit.New(t)
	source := p.SourceKey("example.invalid/demo/repo")
	var repos []p.Checkout
	for i, label := range []string{"a", "b"} {
		slug := []string{"97FC440B-5760-45BC-B13D-EC43B70090B3", "97FC440B-5760-45BC-B13D-EC43B70090B4"}[i]
		root := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "Sources", slug)
		testkit.Write(t, filepath.Join(root, "alpha", "SKILL.md"), m06Body("alpha", "检出 "+label, "版本一"))
		testkit.Write(t, filepath.Join(root, "alpha", "resource.txt"), label)
		testkit.Repository(t, root, "https://example.invalid/demo/repo.git")
		repos = append(repos, p.Checkout{Source: source, Root: p.CanonicalPath(root)})
	}
	f := newFixture(t, l, "", "codex")
	a := registration(t, filepath.Join(string(repos[0].Root), "alpha"), repos[0], nil)
	b := registration(t, filepath.Join(string(repos[1].Root), "alpha"), repos[1], nil)
	f.commit(registry.RegisterOriginals([]p.Registration{{Original: a.Original}, {Original: b.Original}}))
	keepRegistry := frozen(t, registryPath(l))
	path := projectionDir(f, p.Codex, a)
	symlink(t, string(b.Original.Path), path)
	selection := f.selection(a, p.Codex, p.Indexed)
	preview := func(item p.ExposureSelection) (p.Impact, error) {
		return f.projector.PreviewExposure(p.SelectionSet{Operation: p.ChangeExposure, Items: []p.ExposureSelection{item}}, f.catalog(), f.records)
	}
	if _, err := preview(selection); err == nil {
		t.Fatal("同源异物理检出的占位被当作同一原件")
	}
	linkTo(t, path, string(b.Original.Path))
	remove(t, path)
	keepRegistry()
	magpie := f.local(".config/magpie/library/skills/foreign", m06Body("foreign", "外部库", "外部正文"), nil)
	f.commit(registry.RegisterOriginals([]p.Registration{{Original: magpie.Original}}))
	if _, err := preview(f.selection(magpie, p.Codex, p.Indexed)); err == nil || !strings.Contains(err.Error(), "Magpie") {
		t.Fatalf("外部分发未被单列 %v", err)
	}
	if _, err := preview(p.ExposureSelection{Host: p.Codex, Level: p.Indexed, Entry: p.Entry{AsFound: path}}); err == nil {
		t.Fatal("未归因入口获写入许可")
	}
	symlink(t, string(a.Original.Path), path)
	impact := f.prepareSurface(p.ChangeExposure, selection)
	if len(impact.Targets) != 1 || impact.Targets[0].Root != repos[0].Root || len(impact.Targets[0].Candidates) != 1 ||
		impact.Targets[0].Candidates[0].Checkout.Root != repos[1].Root {
		t.Fatalf("未冻结物理来源或候选 %+v", impact)
	}
	a.Install.Targets = map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	f.commit(registry.RegisterOriginals([]p.Registration{a}))
	verified(t, f.projector.Reconcile(impact, f.records)[0])
	equal(t, filepath.Join(path, "resource.txt"), "a")
	if _, err := preview(f.selection(b, p.Codex, p.ManualOnly)); err == nil {
		t.Fatal("已接管主张被换绑到同源 B")
	}
	if got := f.projector.Reconcile(f.projector.PreviewRefresh(repos[1:], f.catalog(), f.records), f.records); len(got) != 0 {
		t.Fatalf("错误检出 B 获得刷新范围 %+v", got)
	}
	testkit.Write(t, filepath.Join(string(a.Original.Path), "SKILL.md"), m06Body("alpha", "检出 a", "版本二"))
	testkit.Git(t, string(repos[0].Root), "add", "alpha/SKILL.md")
	testkit.Git(t, string(repos[0].Root), "commit", "-qm", "已授权成功版")
	head := testkit.Git(t, string(repos[0].Root), "rev-parse", "HEAD")
	beforeB := frozen(t, filepath.Join(string(b.Original.Path), "SKILL.md"))
	verified(t, f.projector.Reconcile(f.projector.PreviewRefresh(repos[:1], f.catalog(), f.records), f.records)[0])
	if !strings.Contains(read(t, filepath.Join(path, "SKILL.md")), "版本二") || testkit.Git(t, string(repos[0].Root), "rev-parse", "HEAD") != head ||
		testkit.Git(t, string(repos[0].Root), "status", "--porcelain") != "" {
		t.Fatal("刷新未限定于实际成功的 A 或改变 Git 状态")
	}
	beforeB()
	t.Logf("A 更新到 %s，B 原件与 Git 业务结论保全", strings.TrimSpace(head))
}

func TestExposureS7S12RemainingConsumers(t *testing.T) {
	f := newFixture(t, testkit.New(t), "", "antigravity", "codex")
	agy := p.Antigravity
	a := f.local("src/alpha", m06Body("alpha", "第一消费者", "正文"), map[p.Host]p.ExposureLevel{agy: p.Indexed, p.Codex: p.ManualOnly})
	b := f.local("src/beta", m06Body("beta", "第二消费者", "正文"), map[p.Host]p.ExposureLevel{agy: p.Indexed})
	rule := filepath.Join(f.locations.Home, ".gemini", "GEMINI.md")
	testkit.Write(t, rule, "用户规则\r\n")
	for _, got := range f.finish(f.preview(a, b), a, b) {
		verified(t, got)
	}
	keepRule := frozen(t, rule)
	codex := projectionDir(f, p.Codex, a)
	before := frozen(t, filepath.Join(codex, "SKILL.md"))
	result := f.exitSurface(p.DisableExposure, f.selection(a, agy, p.Disabled))
	if !slices.ContainsFunc(result.Items, func(item p.WithdrawalItem) bool {
		return item.Kind == p.ExitRule && item.State == p.WithdrawalPreserved
	}) {
		t.Fatalf("规则剩余消费者未分列 %+v", result)
	}
	keepRule()
	before()
	f.exitSurface(p.DisableExposure, f.selection(a, "", p.Disabled))
	absent(t, codex)
	f.reopen()
	previous := slices.IndexFunc(f.records.Claims, func(c p.Claim) bool { return c.ID == a.Install.ID && c.Host == p.Codex })
	if previous < 0 || f.records.Claims[previous].ResumeLevel() != p.ManualOnly {
		t.Fatal("全停没有保留仅手动档")
	}
	verified(t, f.changeSurface(f.selection(a, p.Codex, f.records.Claims[previous].ResumeLevel()))[0])
	independent := projectionDir(f, p.Pi, a)
	symlink(t, string(a.Original.Path), independent)
	f.exitSurface(p.ReleaseManagement, f.selection(a, "", p.Unselected))
	absent(t, codex)
	linkTo(t, independent, string(a.Original.Path))
	keepRule()
	f.exitSurface(p.ReleaseManagement, f.selection(b, "", p.Unselected))
	equal(t, rule, "用户规则\r\n")
	absent(t, projectionDir(f, agy, a), projectionDir(f, agy, b), f.projector.InspectExpectedIndex(agy, f.records).Path)
	if got := f.load(); len(got.Managed) != 0 || len(got.Claims) != 0 || len(got.Originals) != 2 {
		t.Fatalf("解除没有限定为已核实接管 %+v", got)
	}
}

func TestExposureS13InvalidIndexPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 文件名禁止制表符")
	}
	f := newFixture(t, testkit.New(t), "", "codex")
	good := f.local("src/good", m06Body("good", "合法路径", "正文"), map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	bad := f.local("src/bad\tpath", m06Body("bad", "非法路径", "正文"), map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	for _, r := range f.finish(f.preview(good, bad), good, bad) {
		verified(t, r)
	}
	got := f.changeSurface(f.selection(good, p.Codex, p.Indexed), f.selection(bad, p.Codex, p.Indexed))
	if len(got) != 2 || got[0].Entry != p.Verified || got[0].Index != p.Verified ||
		got[1].Entry != p.Verified || got[1].Index != p.VerificationFailed {
		t.Fatalf("坏路径污染其他索引行 %+v", got)
	}
	path := filepath.Join(got[0].Target.IndexPath, "catalog.tsv")
	lines := strings.Split(strings.TrimSpace(read(t, path)), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[1], filepath.Join(got[0].Target.Path, "SKILL.md")) {
		t.Fatalf("实际静态行错误 %v", lines)
	}
}

func TestExposureS8RejectsResidualTablesAndRule(t *testing.T) {
	f := newFixture(t, testkit.New(t), "", "codex")
	probe := f.local("src/probe", m06Body("probe", "将失联", "正文"), map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	verified(t, f.finish(f.preview(probe), probe)[0])
	f.exitSurface(p.DisableExposure, f.selection(probe, p.Codex, p.Disabled))
	path := string(probe.Original.Path)
	if err := os.Rename(path, path+"-lost"); err != nil {
		t.Fatal(err)
	}
	item := p.ExposureSelection{Entry: p.Entry{Dir: probe.Original.Path, AsFound: path}}
	selection := p.SelectionSet{Operation: p.ReleaseManagement, Items: []p.ExposureSelection{item}}
	unchanged := frozen(t, registryPath(f.locations))
	index := f.projector.InspectExpectedIndex(p.Pi, f.records).Path
	testkit.Write(t, filepath.Join(index, ".kitmesh-managed.json"), `{"schemaVersion":1,"kind":"skill-index","host":"pi"}`)
	body := filepath.Join(path, "SKILL.md")
	for name, table := range map[string]string{
		"catalog.tsv": "name\tdescription\tskill_md_path\nprobe\t残留\t" + body + "\n",
		"index.json":  `[{"name":"probe","description":"残留","skill_md_path":"` + body + `"}]`,
	} {
		file := filepath.Join(index, name)
		testkit.Write(t, file, table)
		if _, err := f.projector.PreviewExposure(selection, f.catalog(), f.records); err == nil || !strings.Contains(err.Error(), body) {
			t.Fatalf("%s 未识别失联路径 %v", name, err)
		}
		equal(t, file, table)
		remove(t, file)
	}
	remove(t, filepath.Join(index, ".kitmesh-managed.json"), index)
	rule := filepath.Join(f.locations.Home, ".gemini", "GEMINI.md")
	testkit.Write(t, rule, "<!-- kitmesh:skill-discovery:created -->\n无法核实的旧规则\n<!-- kitmesh:skill-discovery:end -->\n")
	if _, err := f.projector.PreviewExposure(selection, f.catalog(), f.records); err == nil || !strings.Contains(err.Error(), rule) {
		t.Fatalf("规则证据缺口未阻断 %v", err)
	}
	unchanged()
}

func TestExposureS16FailedCommitLeavesDisk(t *testing.T) {
	f := newFixture(t, testkit.New(t), "", "codex")
	probe := f.local("sources/probe", m06Body("probe", "原登记", "原件"), nil)
	f.commit(registry.RegisterOriginals([]p.Registration{{Original: probe.Original}}))
	approved := f.prepareSurface(p.ChangeExposure, f.selection(probe, p.Codex, p.Indexed))
	reg := registryPath(f.locations)
	external := read(t, reg) + "\n"
	testkit.Write(t, reg, external)
	probe.Install.Targets = map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	committed, err := f.registry.Commit(registry.RegisterOriginals([]p.Registration{probe}))
	if err == nil {
		t.Fatal("外部登记变化未阻断提交")
	}
	if got := f.projector.Reconcile(approved, committed); len(got) != 1 || got[0].Entry == p.Verified {
		t.Fatalf("不稳定的登记产出可用入口 %+v", got)
	}
	absent(t, projectionDir(f, p.Codex, probe), approved.Targets[0].IndexPath)
	equal(t, reg, external)
}
