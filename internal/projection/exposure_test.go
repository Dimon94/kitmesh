package projection_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func (f *fixture) selection(item p.Registration, host p.Host, level p.ExposureLevel) p.ExposureSelection {
	f.t.Helper()
	for _, row := range f.catalog().Skills {
		if row.ID == item.Install.ID {
			for _, entry := range discovery.Scan(nil, []p.Original{item.Original}).Entries {
				if entry.Dir == item.Original.Path {
					return p.ExposureSelection{RowID: row.RowID, Entry: entry, Host: host, Level: level}
				}
			}
		}
	}
	f.t.Fatalf("未发现 %s", item.Original.Path)
	return p.ExposureSelection{}
}

func (f *fixture) prepareSurface(op p.SurfaceOperation, items ...p.ExposureSelection) p.Impact {
	f.t.Helper()
	impact, err := f.projector.PreviewExposure(p.SelectionSet{Operation: op, Items: items}, f.catalog(), f.records)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.projector.ValidateExposure(impact, f.catalog(), f.records); err != nil {
		f.t.Fatal(err)
	}
	return impact
}

func (f *fixture) changeSurface(items ...p.ExposureSelection) []p.Readback {
	f.t.Helper()
	impact := f.prepareSurface(p.ChangeExposure, items...)
	var claims []p.Claim
	for _, target := range impact.Targets {
		claims = append(claims, target.Claim)
	}
	f.commit(registry.SetExposure(claims))
	return f.projector.Reconcile(impact, f.records)
}

func (f *fixture) exitSurface(op p.SurfaceOperation, items ...p.ExposureSelection) p.Withdrawal {
	f.t.Helper()
	impact := f.prepareSurface(op, items...)
	if impact.Exit == nil {
		f.t.Fatal("缺少撤回作用域")
	}
	withdrawn := f.projector.Withdraw(*impact.Exit)
	if !withdrawn.Verified {
		f.t.Fatalf("撤回失败 %+v", withdrawn)
	}
	f.commit(registry.FinishExit(*impact.Exit, withdrawn))
	return withdrawn
}

func (f *fixture) setSurfaceMode(host p.Host, op p.SurfaceOperation, mode p.IndexMode) p.Readback {
	f.t.Helper()
	impact, err := f.projector.PreviewExposure(p.SelectionSet{
		Scope: p.SurfaceScope{Host: host}, Operation: op, IndexMode: mode,
	}, f.catalog(), f.records)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.projector.ValidateExposure(impact, f.catalog(), f.records); err != nil {
		f.t.Fatal(err)
	}
	if op == p.SelectIndexMode {
		f.commit(registry.SetIndexMode(host, mode))
	}
	return f.projector.Reconcile(impact, f.records)[0]
}

func projectionDir(f *fixture, host p.Host, item p.Registration) string {
	return filepath.Join(hostprofile.ProfileFor(f.locations.Home, host).Root, item.Install.Slug)
}

func TestExposureS5S14S18(t *testing.T) {
	artifact := os.Getenv("KITMESH_254_SEARCH")
	if artifact == "" {
		t.Skip("设置 KITMESH_254_SEARCH 为本机 #194 预构建工件")
	}
	locations := testkit.New(t)
	helperName, searchName := "kitmesh-skill-search", "search"
	if runtime.GOOS == "windows" {
		helperName, searchName = helperName+".exe", searchName+".exe"
	}
	helper := filepath.Join(locations.Home, "app", helperName)
	symlink(t, artifact, helper)
	f := newFixture(t, locations, helper, "claude", "codex", "pi", "antigravity")
	hosts := []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity}
	for _, host := range hosts {
		targets := map[p.Host]p.ExposureLevel{host: p.Indexed}
		probe := f.local("sources/probe-"+string(host), m06Body("probe-"+string(host), "唯一 "+string(host), "读取 resource.txt"), targets)
		keep := f.local("sources/control-"+string(host), m06Body("control", "正对照", "control"), map[p.Host]p.ExposureLevel{host: p.Direct})
		resource := "独有资源 " + string(host)
		testkit.Write(t, filepath.Join(string(probe.Original.Path), "resource.txt"), resource)
		for _, r := range f.finish(f.preview(probe, keep), probe, keep) {
			verified(t, r)
		}
		dir, other := projectionDir(f, host, probe), projectionDir(f, host, keep)
		body := filepath.Join(dir, "SKILL.md")
		policy := filepath.Join(dir, "agents", "openai.yaml")
		otherUnchanged := frozen(t, filepath.Join(other, "SKILL.md"))
		for _, level := range []p.ExposureLevel{p.Direct, p.ManualOnly, p.Indexed} {
			items := f.selection(probe, host, level)
			got := f.changeSurface(items)[0]
			if host == p.Antigravity && level == p.Direct {
				if got.Entry != p.Verified || got.Index != p.NotApplicable || got.Rule != p.Verified || got.Target.RulePath == "" {
					t.Fatalf("末位按需切档未核实规则撤回 %+v", got)
				}
				absent(t, got.Target.RulePath)
			} else {
				verified(t, got)
			}
			verified(t, f.projector.InspectInstallation(got.Target))
			equal(t, filepath.Join(dir, "resource.txt"), resource)
			linkTo(t, filepath.Join(dir, "resource.txt"), filepath.Join(string(probe.Original.Path), "resource.txt"))
			if strings.Contains(read(t, body), "disable-model-invocation: true") != (level != p.Direct) {
				t.Fatalf("%s 双原语状态错误", level)
			}
			if level == p.Direct {
				absent(t, policy)
			} else {
				equal(t, policy, "policy:\n  allow_implicit_invocation: false\n")
			}
			before := frozen(t, body)
			verified(t, f.changeSurface(items)[0])
			before()
		}
		static := f.projector.InspectExpectedIndex(host, f.records)
		if static.RowCount == nil || *static.RowCount != 1 {
			t.Fatalf("静态表缺少所选技能 %+v", static)
		}
		disk := read(t, filepath.Join(static.Path, "catalog.tsv"))
		if !strings.Contains(disk, "\t"+body+"\n") {
			t.Fatalf("静态索引缺少精确路径 %s", body)
		}
		r := f.setSurfaceMode(host, p.SelectIndexMode, p.IndexCLITop5)
		if r.Index != p.Verified {
			t.Fatalf("%s 切换未核实 %+v", host, r)
		}
		runProbe := func() {
			t.Helper()
			cmd := exec.CommandContext(t.Context(), "."+string(filepath.Separator)+searchName, "probe")
			cmd.Dir = static.Path
			if runtime.GOOS == "windows" {
				cmd.Path = filepath.Join(static.Path, searchName)
			}
			cmd.Stderr = new(strings.Builder)
			out, err := cmd.Output()
			if err != nil || string(out) != body+"\n" || cmd.Stderr.(*strings.Builder).Len() != 0 {
				t.Fatalf("%s probe %q %v %q", host, out, err, cmd.Stderr)
			}
			t.Logf("%s ./search probe exit=0 stdout=%q stderr=空，资源=%q", host, out, resource)
		}
		runProbe()
		if host == p.Codex {
			remove(t, filepath.Join(static.Path, searchName))
			readback := f.projector.InspectDistribution(probe.Install.ID, host, f.records)
			health := f.projector.InspectExpectedIndex(host, f.records)
			if readback.Entry != p.Verified || readback.Index != p.VerificationFailed || health.Command != p.VerificationFailed ||
				health.RowCount == nil || *health.RowCount != 1 {
				t.Fatalf("入口与命令健康混淆 %+v %+v", readback, health)
			}
			if r := f.setSurfaceMode(host, p.RepairIndex, ""); r.Index != p.Verified {
				t.Fatalf("所选宿主查询链接修复失败 %+v", r)
			}
			runProbe()
		}
		bypass := ""
		if slices.Contains([]p.Host{p.Codex, p.Pi, p.Antigravity}, host) {
			bypass = filepath.Join(locations.Home, ".agents", "skills", "bypass-"+string(host))
			symlink(t, string(probe.Original.Path), bypass)
		}
		result := f.exitSurface(p.DisableExposure, f.selection(probe, host, p.Disabled))
		if len(result.Items) < 2 {
			t.Fatalf("缺少退出读回 %+v", result)
		}
		absent(t, dir, static.Path)
		if r := f.projector.InspectDistribution(probe.Install.ID, host, f.records); r.Entry != p.Verified || r.Index != p.NotApplicable {
			t.Fatalf("停用实物读回失败 %+v", r)
		}
		if bypass != "" {
			linkTo(t, bypass, string(probe.Original.Path))
			equal(t, filepath.Join(bypass, "resource.txt"), resource)
		}
		f.reopen()
		restore := slices.IndexFunc(f.records.Claims, func(c p.Claim) bool { return c.ID == probe.Install.ID && c.Host == host })
		if restore < 0 || f.records.IndexModes[host] != p.IndexCLITop5 || f.records.Claims[restore].ResumeLevel() != p.Indexed {
			t.Fatal("零条重开后缺失已选模式或上次档位")
		}
		verified(t, f.changeSurface(f.selection(probe, host, f.records.Claims[restore].ResumeLevel()))[0])
		runProbe()
		r = f.setSurfaceMode(host, p.SelectIndexMode, p.IndexCatalog)
		if r.Index != p.Verified {
			t.Fatalf("切回静态失败 %+v", r)
		}
		absent(t, filepath.Join(static.Path, searchName), filepath.Join(static.Path, "index.json"))
		otherUnchanged()
	}
}

func TestExposureS3S4S12S16(t *testing.T) {
	f := newFixture(t, testkit.New(t), "", "codex", "antigravity")
	probe := f.local("sources/probe", m06Body("probe", "旧入口", "正文"), nil)
	registered := probe
	registered.Install = nil
	f.commit(registry.RegisterOriginals([]p.Registration{registered}))
	legacy := projectionDir(f, p.Codex, probe)
	symlink(t, string(probe.Original.Path), legacy)
	shared := filepath.Join(f.locations.Home, ".agents", "skills", "probe")
	symlink(t, string(probe.Original.Path), shared)
	item := f.selection(probe, p.Codex, p.Indexed)
	approved := f.prepareSurface(p.ChangeExposure, item)
	if len(approved.Targets) != 1 || len(approved.Targets[0].Preserved) != 1 ||
		!reflect.DeepEqual(approved.Targets[0].Preserved[0].Hosts, []p.Host{p.Codex, p.Pi, p.Antigravity}) {
		t.Fatalf("未完整披露共享读者 %+v", approved)
	}
	linkTo(t, legacy, string(probe.Original.Path))
	alias := filepath.Join(f.locations.Home, ".pi", "agent", "skills", "also-probe")
	symlink(t, string(probe.Original.Path), alias)
	if err := f.projector.ValidateExposure(approved, f.catalog(), f.records); err == nil {
		t.Fatal("读者变化后旧确认仍有效")
	}
	remove(t, alias)
	approved = f.prepareSurface(p.ChangeExposure, item)
	if r := f.projector.Reconcile(approved, f.records)[0]; r.Entry == p.Verified {
		t.Fatal("未提交接管却写入旧入口")
	}
	linkTo(t, legacy, string(probe.Original.Path))
	approved = f.prepareSurface(p.ChangeExposure, item)
	fresh := probe
	first := *probe.Install
	first.Targets = map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	fresh.Install = &first
	f.commit(registry.RegisterOriginals([]p.Registration{fresh}))
	verified(t, f.projector.Reconcile(approved, f.records)[0])
	linkTo(t, shared, string(probe.Original.Path))
	rule := filepath.Join(f.locations.Home, ".gemini", "GEMINI.md")
	external := filepath.Join(f.locations.Home, "external-rule")
	testkit.Write(t, external, "独立用户规则\n")
	symlink(t, external, rule)
	agy := projectionDir(f, p.Antigravity, probe)
	symlink(t, string(probe.Original.Path), agy)
	impact := f.prepareSurface(p.ChangeExposure, f.selection(probe, p.Antigravity, p.Indexed))
	if len(impact.Targets) != 1 || impact.Targets[0].Work.RuleIssue == nil {
		t.Fatalf("规则冲突未披露 %+v", impact)
	}
	f.commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim}))
	if r := f.projector.Reconcile(impact, f.records)[0]; r.Entry == p.Verified || len(r.Issues) == 0 {
		t.Fatalf("规则失败而旧链未受保护 %+v", r)
	}
	linkTo(t, agy, string(probe.Original.Path))
	equal(t, external, "独立用户规则\n")
	remove(t, rule)
	testkit.Write(t, rule, "独立用户规则\n")
	verified(t, f.changeSurface(f.selection(probe, p.Antigravity, p.Indexed))[0])
	f.exitSurface(p.DisableExposure, f.selection(probe, p.Antigravity, p.Disabled))
	equal(t, rule, "独立用户规则\n")
	linkTo(t, shared, string(probe.Original.Path))
}

func TestExposureS6S7S9(t *testing.T) {
	f := newFixture(t, testkit.New(t), os.Getenv("KITMESH_254_SEARCH"), "claude", "codex", "pi")
	a := f.local("sources/alpha", m06Body("alpha", "alpha", "甲"), map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Indexed, p.Pi: p.Direct})
	b := f.local("sources/beta", m06Body("beta", "beta", "乙"), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	c := f.local("sources/gamma", m06Body("gamma", "gamma", "丙"), map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
	for _, r := range f.finish(f.preview(a, b, c), a, b, c) {
		verified(t, r)
	}
	keepPi := frozen(t, filepath.Join(projectionDir(f, p.Pi, a), "SKILL.md"))
	keepRegistry := frozen(t, registryPath(f.locations))
	beta := filepath.Join(projectionDir(f, p.Codex, b), "SKILL.md")
	selectBeta := f.selection(b, p.Codex, p.Direct)
	impact := f.prepareSurface(p.ChangeExposure, selectBeta, f.selection(c, p.Codex, p.Indexed))
	if _, err := f.projector.PreviewExposure(p.SelectionSet{Operation: p.ChangeExposure,
		Items: []p.ExposureSelection{selectBeta, selectBeta}}, f.catalog(), f.records); err == nil {
		t.Fatal("重复目标获得确认")
	}
	impact = f.prepareSurface(p.ChangeExposure, selectBeta, f.selection(c, p.Codex, p.Indexed))
	testkit.Write(t, beta, "手改正文\n")
	if err := f.projector.ValidateExposure(impact, f.catalog(), f.records); err == nil {
		t.Fatal("手改正文后的旧确认仍可用")
	}
	keepRegistry()
	impact = f.prepareSurface(p.ChangeExposure, selectBeta, f.selection(c, p.Codex, p.Indexed), f.selection(c, p.Claude, p.Disabled))
	if len(impact.Skipped) != 1 || len(impact.Targets) != 1 || impact.Exit == nil {
		t.Fatalf("混合选择未分列 %+v", impact)
	}
	r := f.projector.Withdraw(*impact.Exit)
	if !r.Verified {
		t.Fatalf("混合停用失败 %+v", r)
	}
	f.commit(registry.FinishExit(*impact.Exit, r))
	f.commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim}))
	gamma := projectionDir(f, p.Codex, c)
	testkit.Write(t, filepath.Join(gamma, "late.txt"), "晚到占位\n")
	got := f.projector.Reconcile(impact, f.records)
	if len(got) != 2 || got[1].Entry == p.Verified {
		t.Fatalf("晚占位未分报 %+v", got)
	}
	equal(t, filepath.Join(gamma, "late.txt"), "晚到占位\n")
	remove(t, filepath.Join(gamma, "late.txt"), gamma)
	verified(t, f.changeSurface(f.selection(c, p.Codex, p.Indexed))[0])
	table := read(t, filepath.Join(f.projector.InspectExpectedIndex(p.Codex, f.records).Path, "catalog.tsv"))
	for _, item := range []p.Registration{a, b, c} {
		if !strings.Contains(table, filepath.Join(projectionDir(f, p.Codex, item), "SKILL.md")) {
			t.Fatalf("缺少索引行 %s\n%s", item.Original.Path, table)
		}
	}
	if os.Getenv("KITMESH_254_SEARCH") != "" {
		r := f.setSurfaceMode(p.Codex, p.SelectIndexMode, p.IndexCLITop5)
		if r.Index != p.Verified {
			t.Fatalf("保留手改行时 CLI 切换失败 %+v", r)
		}
		table := read(t, filepath.Join(r.Target.IndexPath, "index.json"))
		for _, item := range []p.Registration{a, b, c} {
			if !strings.Contains(table, filepath.Join(projectionDir(f, p.Codex, item), "SKILL.md")) {
				t.Fatalf("CLI 表缺少 %s\n%s", item.Install.Slug, table)
			}
		}
	}
	equal(t, beta, "手改正文\n")
	keepPi()

	releasing := f.prepareSurface(p.ReleaseManagement, f.selection(a, "", p.Disabled))
	codex := filepath.Join(projectionDir(f, p.Codex, a), "SKILL.md")
	testkit.Write(t, codex, "撤回时外部更新\n")
	report := f.projector.Withdraw(*releasing.Exit)
	if report.Verified || !slices.ContainsFunc(report.Items, func(item p.WithdrawalItem) bool {
		return item.Host == p.Claude && item.Kind == p.ExitEntry && item.State == p.WithdrawalRemoved
	}) || !slices.ContainsFunc(report.Items, func(item p.WithdrawalItem) bool {
		return item.Host == p.Pi && item.Kind == p.ExitEntry && item.State == p.WithdrawalNotExecuted
	}) {
		t.Fatalf("撤回中断未如实分列 %+v", report)
	}
	if _, err := f.registry.Commit(registry.FinishExit(*releasing.Exit, report)); err == nil {
		t.Fatal("撤回未完成却提交")
	}
	if f.projector.Withdraw(*releasing.Exit).Verified {
		t.Fatal("过期撤回发生重放")
	}
	equal(t, codex, "撤回时外部更新\n")
	keepPi()
	t.Logf("撤回中断逐项读回 %+v", report.Items)
}

func TestExposureS8RegistryOnly(t *testing.T) {
	f := newFixture(t, testkit.New(t), "", "codex", "antigravity")
	probe := f.local("sources/probe", m06Body("probe", "失联原件", "原件"), map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	verified(t, f.finish(f.preview(probe), probe)[0])
	f.exitSurface(p.DisableExposure, f.selection(probe, p.Codex, p.Disabled))
	path := string(probe.Original.Path)
	if err := os.Rename(path, path+"-lost"); err != nil {
		t.Fatal(err)
	}
	item := p.ExposureSelection{Entry: p.Entry{Dir: probe.Original.Path, AsFound: path}}
	selection := p.SelectionSet{Operation: p.ReleaseManagement, Items: []p.ExposureSelection{item}}
	residual := projectionDir(f, p.Pi, probe)
	testkit.Write(t, filepath.Join(residual, "SKILL.md"), original)
	if _, err := f.projector.PreviewExposure(selection, f.catalog(), f.records); err == nil {
		t.Fatal("其他宿主有残留仍允许只去登记")
	}
	remove(t, filepath.Join(residual, "SKILL.md"), residual)
	dangling := filepath.Join(f.locations.Home, ".agents", "skills", "old-probe")
	symlink(t, path, dangling)
	approved := f.prepareSurface(p.ReleaseManagement, item)
	if approved.Exit == nil || approved.Exit.RegistryOnly == nil || len(approved.Exit.Withdraw) != 0 || len(approved.Exit.IndexChanges) != 0 {
		t.Fatalf("未生成零写作用域 %+v", approved)
	}
	released := f.projector.Withdraw(*approved.Exit)
	if !released.Verified || len(released.Items) != 7 ||
		!slices.ContainsFunc(released.Items, func(item p.WithdrawalItem) bool {
			return item.Host == p.Pi && item.Path == dangling && item.State == p.WithdrawalPreserved
		}) {
		t.Fatalf("全空受管盘面和独立断链未完整核实 %+v", released)
	}
	linkTo(t, dangling, path)
	f.commit(registry.FinishExit(*approved.Exit, released))
	if got := f.load(); len(got.Managed) != 0 || len(got.Claims) != 0 || len(got.Originals) != 1 {
		t.Fatalf("只去登记范围错误 %+v", got)
	}
	equal(t, filepath.Join(path+"-lost", "resource.txt"), "上游资源")
	t.Logf("核实四宿主均无待撤专属入口 %+v", released.Items)
}

func TestExposureS13S15S21(t *testing.T) {
	f := newFixture(t, testkit.New(t), "", "codex", "claude", "pi")
	a := f.local("src/alpha", m06Body("alpha", "原简介", "版本一"), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Direct})
	b := f.local("src/beta", m06Body("beta", "未选", "版本一"), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	copyDir := filepath.Join(f.locations.ConfigDir, "com.dimon.kitmesh", "TakeoverSources", "copied")
	testkit.Write(t, filepath.Join(copyDir, "SKILL.md"), m06Body("copy", "副本", "版本一"))
	c := registration(t, copyDir, p.Checkout{}, map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
	missing := f.local("src/missing", m06Body("missing", "未补装", "原件"), map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
	deleted := f.local("src/deleted", m06Body("deleted", "上游删除", "原件"), map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
	untrusted := f.local("src/untrusted", m06Body("untrusted", "旧标记", "原件"), map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
	items := []p.Registration{a, b, c, missing, deleted, untrusted}
	for _, r := range f.finish(f.preview(items...), items...) {
		verified(t, r)
	}
	missingTarget := projectionDir(f, p.Pi, missing)
	remove(t, filepath.Join(missingTarget, "resource.txt"), filepath.Join(missingTarget, "SKILL.md"),
		filepath.Join(missingTarget, ".kitmesh-managed.json"), missingTarget)
	deletedBody := filepath.Join(projectionDir(f, p.Pi, deleted), "SKILL.md")
	keepDeleted := frozen(t, deletedBody)
	remove(t, filepath.Join(string(deleted.Original.Path), "SKILL.md"))
	legacyMarker := filepath.Join(projectionDir(f, p.Pi, untrusted), ".kitmesh-managed.json")
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(read(t, legacyMarker)), &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "generatedBodySHA256")
	data, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, legacyMarker, string(data))
	keepLegacy := frozen(t, legacyMarker)
	cd := projectionDir(f, p.Codex, a)
	claude := filepath.Join(projectionDir(f, p.Claude, a), "SKILL.md")
	copyBody := filepath.Join(projectionDir(f, p.Pi, c), "SKILL.md")
	keepB := frozen(t, filepath.Join(projectionDir(f, p.Codex, b), "SKILL.md"))
	testkit.Write(t, claude, "手改正文\n")
	testkit.Write(t, filepath.Join(string(a.Original.Path), "SKILL.md"), m06Body("alpha", "新版简介", "版本二"))
	testkit.Write(t, filepath.Join(string(c.Original.Path), "SKILL.md"), m06Body("copy", "新版副本", "版本二"))
	testkit.Write(t, filepath.Join(string(a.Original.Path), "new.txt"), "新增资源")
	table := filepath.Join(f.projector.InspectExpectedIndex(p.Codex, f.records).Path, "catalog.tsv")
	unknown := read(t, table) + fmt.Sprintf("未知\t未知\t%s\n", filepath.Join(f.locations.Home, "unknown", "SKILL.md"))
	testkit.Write(t, table, unknown)
	keepTable := frozen(t, table)
	var completed []p.Checkout
	for _, item := range []p.Registration{a, c, missing, deleted, untrusted} {
		completed = append(completed, p.Checkout{Source: item.Install.ID.Source, Root: item.Install.Root})
	}
	approved := f.projector.PreviewRefresh(completed, f.catalog(), f.records)
	report := f.projector.Reconcile(approved, f.records)
	if len(report) != 6 || len(approved.Skipped) != 4 ||
		!slices.ContainsFunc(report, func(r p.Readback) bool {
			return r.Target.Path == cd && r.Entry == p.Verified && r.Index == p.VerificationFailed
		}) ||
		!slices.ContainsFunc(report, func(r p.Readback) bool { return r.Target.Claim.ID == c.Install.ID && r.Entry == p.Verified }) {
		t.Fatalf("限定刷新未分列保留项与独立成功 %+v", report)
	}
	equal(t, claude, "手改正文\n")
	equal(t, copyBody, m06Body("copy", "新版副本", "版本二"))
	equal(t, filepath.Join(cd, "new.txt"), "新增资源")
	absent(t, missingTarget)
	keepB()
	keepTable()
	keepDeleted()
	keepLegacy()
	unchanged := frozen(t, filepath.Join(cd, "SKILL.md"))
	f.projector.Reconcile(f.projector.PreviewRefresh(completed, f.catalog(), f.records), f.records)
	unchanged()
	keepTable()
	impact, err := f.projector.PreviewExposure(p.SelectionSet{Operation: p.RepairIndex, Scope: p.SurfaceScope{Host: p.Codex}}, f.catalog(), f.records)
	if err == nil || len(impact.Targets) != 0 {
		t.Fatalf("不明表被授权修复 %+v %v", impact, err)
	}
	keepTable()
}
