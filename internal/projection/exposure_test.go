package projection_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type exposureRig struct {
	x         testkit.Exposure
	reg       *registry.Registry
	projector *projection.Projection
	records   p.Records
	original  p.Original
	linked    p.Original
}

func TestReconcileRegistryReadFailureReportsRegistryLocation(t *testing.T) {
	r := newExposureRig(t)
	impact, _ := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	path := filepath.Join(r.x.Locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
	testkit.Write(t, path, `{"schemaVersion":99}`)
	_, err := r.reg.Load()
	if err == nil {
		t.Fatal("未来版本登记应拒绝读取")
	}
	reason, raw := registry.ErrorDetails(err)
	got := r.projector.ReconcileContext(context.Background(), impact, r.records)
	want := []p.Issue{{Path: path, Reason: reason, RawErr: raw}}
	if len(got) != 1 || !got[0].RegistryUnknown || !slices.Equal(got[0].Issues, want) {
		t.Fatalf("投影读回丢失登记位置或原始原因：%+v", got)
	}
}

// newExposureRig 经首装入口把主工作树装给 Codex 与 Claude Code 的按需档位。
func newExposureRig(t *testing.T) *exposureRig {
	t.Helper()
	x := testkit.NewExposure(t)
	r := &exposureRig{x: x, reg: registry.New(x.Locations), projector: projection.New(x.Locations, x.Helper)}
	records, err := r.reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	main, err := discovery.OriginalAt(p.CanonicalPath(x.MainDir))
	if err != nil {
		t.Fatal(err)
	}
	if r.linked, err = discovery.OriginalAt(p.CanonicalPath(x.LinkedDir)); err != nil {
		t.Fatal(err)
	}
	item := p.Registration{Original: main, Install: &p.FirstInstall{ID: x.ID, Root: x.Main.Root, Slug: "demo",
		Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}}}
	impact, err := r.projector.PreviewInstallation([]p.Registration{item}, r.catalog(t, records), records)
	if err != nil {
		t.Fatal(err)
	}
	if r.records, err = r.reg.Commit(registry.RegisterOriginals([]p.Registration{item})); err != nil {
		t.Fatal(err)
	}
	for _, rb := range r.projector.Install(impact, r.records) {
		if len(rb.Issues) != 0 {
			t.Fatalf("首装失败 %+v", rb)
		}
	}
	r.original = r.records.Originals[slices.IndexFunc(r.records.Originals, func(o p.Original) bool { return o.Path == main.Path })]
	return r
}

func (r *exposureRig) catalog(t *testing.T, records p.Records) p.Catalog {
	t.Helper()
	scan := discovery.ScanProjects(r.x.Locations.Home, records.ProjectRoots).
		WithPersonal(discovery.Scan(discovery.Roots(r.x.Locations.Home), records.Originals))
	return identity.Resolve(scan, records, p.LocalEvidence{})
}

func (r *exposureRig) selection(t *testing.T, catalog p.Catalog, levels map[p.Host]p.ExposureLevel) p.SelectionSet {
	t.Helper()
	i := slices.IndexFunc(catalog.Skills, func(k p.Skill) bool { return k.ID == r.x.ID && k.Workspace == "" })
	if i < 0 {
		t.Fatal("目录缺少受管行")
	}
	row := catalog.Skills[i]
	set := p.SelectionSet{Operation: p.PersonalLevel}
	for _, host := range []p.Host{p.Codex, p.Claude, p.Pi, p.Antigravity} {
		set.Items = append(set.Items, p.Selection{
			Location: p.Location{RowID: row.RowID, Dir: row.Dir, DirectoryID: row.DirectoryID},
			ID:       r.x.ID, Original: r.original, Host: host, Level: levels[host],
		})
	}
	return set
}

// apply 预览、提交并调和一批个人档位，返回读回。
func (r *exposureRig) apply(t *testing.T, levels map[p.Host]p.ExposureLevel) (p.Impact, []p.Readback) {
	t.Helper()
	catalog := r.catalog(t, r.records)
	impact, err := r.projector.PreviewExposure(r.selection(t, catalog, levels), catalog, r.records)
	if err != nil {
		t.Fatal(err)
	}
	var claims []p.Claim
	var stops []p.InstallTarget
	var readbacks []p.Readback
	active := impact
	active.Targets = nil
	batch := projection.NewExitBatch(r.records, nil)
	batch.WatchIndex(impact.Targets)
	for _, target := range impact.Targets {
		switch {
		case target.Claim.Level == p.Disabled:
			stops = append(stops, target)
		case target.Work.IndexExit != nil:
			checked, _ := r.projector.WithdrawIndexChange(context.Background(), target, &batch)
			if len(checked.Issues) != 0 {
				checked.Entry = p.VerificationFailed
				readbacks = append(readbacks, checked)
				continue
			}
			records, err := r.reg.Commit(registry.SetExposure([]p.Claim{target.Claim}))
			if err != nil {
				t.Fatal(err)
			}
			batch.Records, r.records = records, records
			active.Targets = append(active.Targets, target)
		default:
			claims = append(claims, target.Claim)
			active.Targets = append(active.Targets, target)
		}
	}
	if len(claims) > 0 {
		if records, err := r.reg.Commit(registry.SetExposure(claims)); err == nil {
			batch.Records, r.records = records, records
		} else if !errors.Is(err, registry.ErrNoChange) {
			t.Fatal(err)
		}
	}
	readbacks = append(readbacks, r.projector.ReconcileBatch(context.Background(), active, r.records, &batch)...)

	for _, target := range stops {
		rb := p.Readback{Target: target, Entry: p.Verified}
		i := slices.IndexFunc(r.records.Claims, func(c p.Claim) bool { return c.ID == target.Claim.ID && c.Host == target.Claim.Host })
		stop := p.ExitScope{ID: target.Claim.ID, Claims: []p.Claim{r.records.Claims[i]}, Targets: []p.InstallTarget{target}}
		w := r.projector.Withdraw(stop)
		if records, err := r.reg.Commit(registry.FinishExit(stop, w)); err == nil {
			r.records = records
		} else if !errors.Is(err, registry.ErrNoChange) {
			rb.Entry, rb.Issues = p.VerificationFailed, slices.Concat(w.Failed, []p.Issue{{Path: target.Path, Reason: err.Error()}})
		}
		readbacks = append(readbacks, rb)
	}
	return impact, readbacks
}

func entryOf(r *exposureRig, host p.Host) string {
	roots := map[p.Host]string{p.Codex: ".codex/skills", p.Claude: ".claude/skills", p.Pi: ".pi/agent/skills", p.Antigravity: ".gemini/config/skills"}
	return filepath.Join(r.x.Locations.Home, roots[host], "demo")
}

func present(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func mtimes(t *testing.T, home string) map[string]time.Time {
	t.Helper()
	out := make(map[string]time.Time)
	if err := filepath.Walk(home, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		out[path] = info.ModTime()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func exposureVerified(t *testing.T, readbacks []p.Readback) {
	t.Helper()
	for _, rb := range readbacks {
		if len(rb.Issues) != 0 || rb.Entry != p.Verified || rb.Index == p.VerificationFailed || rb.Rule == p.VerificationFailed {
			t.Fatalf("%s 读回失败 %+v", rb.Target.Claim.Host, rb)
		}
	}
}

// TestS5S12S14ReconcileLevels 逐宿主切换四档，核对标记、正文、隔离策略、索引、Antigravity 指引与重跑零写。
func TestS5S12S14ReconcileLevels(t *testing.T) {
	r := newExposureRig(t)
	impact, readbacks := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Claude: p.ManualOnly, p.Antigravity: p.Indexed})
	if len(impact.Targets) != 3 || len(impact.Skipped) != 0 {
		t.Fatalf("影响不符 %+v", impact)
	}
	exposureVerified(t, readbacks)

	codex, claude, gemini := entryOf(r, p.Codex), entryOf(r, p.Claude), entryOf(r, p.Antigravity)
	if present(filepath.Join(codex, "agents", "openai.yaml")) {
		t.Fatal("常驻入口仍有隔离策略")
	}
	body, err := os.ReadFile(filepath.Join(claude, "SKILL.md"))
	if err != nil || !strings.Contains(string(body), "disable-model-invocation") || !present(filepath.Join(claude, "agents", "openai.yaml")) {
		t.Fatalf("仅手动入口未隔离 %q %v", body, err)
	}
	if target, err := os.Readlink(filepath.Join(gemini, "resource.txt")); err != nil || target != filepath.Join(r.x.MainDir, "resource.txt") {
		t.Fatalf("资源链接不符 %q %v", target, err)
	}
	if rule, err := os.ReadFile(filepath.Join(r.x.Locations.Home, ".gemini", "GEMINI.md")); err != nil || len(rule) == 0 {
		t.Fatalf("Antigravity 指引缺失 %v", err)
	}
	index := filepath.Join(r.x.Locations.Home, ".gemini", "config", "skills", "kitmesh-skill-index", "catalog.tsv")
	if data, err := os.ReadFile(index); err != nil || !strings.Contains(string(data), filepath.Join(gemini, "SKILL.md")) {
		t.Fatalf("Antigravity 索引缺行 %q %v", data, err)
	}
	// Codex 与 Claude Code 已无按需技能，索引目录撤回。
	for _, host := range []p.Host{p.Codex, p.Claude} {
		if present(filepath.Join(filepath.Dir(entryOf(r, host)), "kitmesh-skill-index")) {
			t.Fatalf("%s 零行索引未撤回", host)
		}
	}
	if present(filepath.Join(r.x.Locations.Home, ".pi")) {
		t.Fatal("未选 Pi 被改动")
	}

	before := mtimes(t, r.x.Locations.Home)
	again, readbacks := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Claude: p.ManualOnly, p.Antigravity: p.Indexed})
	exposureVerified(t, readbacks)
	for _, target := range again.Targets {
		if len(target.Work.EntryFiles) != 0 || target.Work.AddIndexRow || target.Work.AppendRule {
			t.Fatalf("重跑仍有待写 %+v", target.Work)
		}
	}
	after := mtimes(t, r.x.Locations.Home)
	for path, mod := range before {
		if !strings.Contains(path, "com.dimon.kitmesh") && after[path] != mod {
			t.Fatalf("重跑改写 %s", path)
		}
	}

	// S14：切回按需，Claude Code 按 CLI 生成可查询索引，Codex 仍为常驻。
	_, readbacks = r.apply(t, map[p.Host]p.ExposureLevel{p.Claude: p.Indexed})
	exposureVerified(t, readbacks)
	search := exec.Command("./search", "demo")
	search.Dir = filepath.Join(filepath.Dir(claude), "kitmesh-skill-index")
	if out, err := search.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != filepath.Join(claude, "SKILL.md") {
		t.Fatalf("CLI 查询不符 %q %v", out, err)
	}
	probe := exec.Command("./search", "probe")
	probe.Dir = search.Dir
	if out, err := probe.CombinedOutput(); err != nil && probe.ProcessState.ExitCode() != 1 {
		t.Fatalf("probe 失败 %q %v", out, err)
	}
	if present(filepath.Join(codex, "agents", "openai.yaml")) {
		t.Fatal("切换 Claude Code 改动了 Codex")
	}
}

// TestS3S4S16RejectsUnqualified 核对同名副本、读者变化、未提交登记与重复目标均不写入。
func TestS3S4S16RejectsUnqualified(t *testing.T) {
	r := newExposureRig(t)
	catalog := r.catalog(t, r.records)

	// S3：同身份的另一份工作树不能代选。
	set := r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	set.Items[0].Original = r.linked
	impact, err := r.projector.PreviewExposure(set, catalog, r.records)
	if err != nil || len(impact.Targets) != 0 || len(impact.Skipped) != 1 {
		t.Fatalf("另一份工作树未被排除 %+v %v", impact, err)
	}

	// S6：同批重复目标只保留一项。
	set = r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	set.Items = append(set.Items, set.Items[0])
	if impact, _ = r.projector.PreviewExposure(set, catalog, r.records); len(impact.Targets) != 1 || len(impact.Skipped) != 1 {
		t.Fatalf("重复目标未拒绝 %+v", impact)
	}

	// S16：未提交的选择不授权写入。
	impact, _ = r.projector.PreviewExposure(r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Codex: p.Direct}), catalog, r.records)
	uncommitted := r.records
	uncommitted.Claims = slices.Clone(r.records.Claims)
	for i := range uncommitted.Claims {
		if uncommitted.Claims[i].Host == p.Codex {
			uncommitted.Claims[i].Level = p.Direct
		}
	}
	for _, rb := range r.projector.Reconcile(impact, uncommitted) {
		if rb.Entry != p.VerificationFailed {
			t.Fatalf("未提交登记仍写入 %+v", rb)
		}
	}
	if !present(filepath.Join(entryOf(r, p.Codex), "agents", "openai.yaml")) {
		t.Fatal("拒写后入口被改动")
	}

	// S4：确认后共享根新增本技能入口，旧选择失效，共享入口保留。
	if r.records, err = r.reg.Commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim})); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(r.x.Locations.Home, ".agents", "skills", "demo")
	if err := os.Symlink(r.x.MainDir, shared); err != nil {
		t.Fatal(err)
	}
	for _, rb := range r.projector.Reconcile(impact, r.records) {
		if rb.Entry != p.VerificationFailed {
			t.Fatalf("读者变化未拒绝 %+v", rb)
		}
	}
	if !present(shared) {
		t.Fatal("共享入口被删除")
	}
	// 共享入口仍供 Codex 读取，停用无权切断。
	impact, _ = r.projector.PreviewExposure(r.selection(t, r.catalog(t, r.records), map[p.Host]p.ExposureLevel{p.Codex: p.Disabled}), r.catalog(t, r.records), r.records)
	if len(impact.Targets) != 0 || len(impact.Skipped) != 1 {
		t.Fatalf("停用越权切断共享入口 %+v", impact)
	}
}

// TestS7S9DisableAndRelease 停用先撤索引行再删入口；解除逐宿主撤回，完整结果才能提交退出。
func TestS7S9DisableAndRelease(t *testing.T) {
	r := newExposureRig(t)
	other := filepath.Join(r.x.Locations.Home, ".codex", "skills", "keep")
	testkit.Write(t, filepath.Join(other, "SKILL.md"), "---\nname: keep\ndescription: 独立技能\n---\n")

	impact, readbacks := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Disabled})
	if len(impact.Targets) != 1 || len(impact.Targets[0].Work.EntryFiles) == 0 {
		t.Fatalf("停用未列出待删 %+v", impact)
	}
	exposureVerified(t, readbacks)
	codexIndex := filepath.Join(r.x.Locations.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")
	if present(entryOf(r, p.Codex)) || read(t, codexIndex) != "name\tdescription\tskill_md_path\n" {
		t.Fatal("停用未撤回入口或目标索引行")
	}
	if !present(other) || !present(entryOf(r, p.Claude)) {
		t.Fatal("停用波及其他技能或宿主")
	}

	// S9：Claude Code 入口被外部改写时撤回记失败，不能提交退出。
	catalog := r.catalog(t, r.records)
	release := p.SelectionSet{Operation: p.ReleaseManaged, Items: r.selection(t, catalog, nil).Items[:1]}
	impact, err := r.projector.PreviewExposure(release, catalog, r.records)
	if err != nil || len(impact.Targets) != 1 || impact.Targets[0].Claim.Host != p.Claude {
		t.Fatalf("解除目标不符 %+v %v", impact, err)
	}
	var claims []p.Claim
	for _, c := range r.records.Claims {
		if c.ID == r.x.ID {
			claims = append(claims, c)
		}
	}
	scope := p.ExitScope{ID: r.x.ID, Claims: claims, Release: true, Targets: impact.Targets}
	extra := filepath.Join(entryOf(r, p.Claude), "notes.txt")
	testkit.Write(t, extra, "用户笔记\n")
	result := r.projector.Withdraw(scope)
	if len(result.Failed) == 0 || !present(extra) {
		t.Fatalf("外来内容未阻断撤回 %+v", result)
	}
	if _, err := r.reg.Commit(registry.FinishExit(scope, result)); err == nil {
		t.Fatal("未完成撤回仍提交退出")
	}

	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	result = r.projector.Withdraw(scope)
	if len(result.Failed) != 0 || len(result.NotRun) != 0 || !slices.Contains(result.Removed, entryOf(r, p.Claude)) {
		t.Fatalf("撤回结果不符 %+v", result)
	}
	index := filepath.Join(r.x.Locations.Home, ".claude", "skills", "kitmesh-skill-index")
	if present(entryOf(r, p.Claude)) || strings.Contains(read(t, filepath.Join(index, "index.json")), filepath.Join(entryOf(r, p.Claude), "SKILL.md")) {
		t.Fatal("解除未撤回入口或索引行")
	}
	if r.records, err = r.reg.Commit(registry.FinishExit(scope, result)); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(r.records.Claims, func(c p.Claim) bool { return c.ID == r.x.ID }) {
		t.Fatal("退出后仍有主张")
	}
	if !present(r.x.MainDir) || !present(other) {
		t.Fatal("退出删除了原件或其他技能")
	}
}

func TestSharedReaderAlternatives(t *testing.T) {
	r := newExposureRig(t)
	shared := filepath.Join(r.x.Locations.Home, ".agents/skills/demo")
	testkit.Write(t, filepath.Join(shared, "SKILL.md"), "---\nname: demo\ndescription: 另一份\n---\n")
	catalog := r.catalog(t, r.records)
	set := r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
	for _, alternative := range []bool{true, false} {
		if !alternative {
			path, err := exec.LookPath(filepath.Join(r.x.Locations.Home, "bin", "claude"))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		impact, err := r.projector.PreviewExposure(set, catalog, r.records)
		if err != nil || len(impact.Targets) != 0 || !slices.ContainsFunc(impact.Skipped, func(s p.Skip) bool {
			return s.Path == shared && strings.Contains(s.Reason, "Codex、Pi、Antigravity") && strings.Contains(s.Reason, "先处理原入口") && strings.Contains(s.Reason, "改选") == alternative
		}) {
			t.Errorf("可改选=%v：%v %+v", alternative, err, impact.Skipped)
		}
	}
}

func TestEntryFailureLeavesIndexUnchecked(t *testing.T) {
	r := newExposureRig(t)
	catalog := r.catalog(t, r.records)
	impact, err := r.projector.PreviewExposure(r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Pi: p.Indexed}), catalog, r.records)
	if err != nil || len(impact.Targets) != 1 {
		t.Fatal(err, impact.Skipped)
	}
	records, err := r.reg.Commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim}))
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(r.x.MainDir, "SKILL.md"), "---\n[")
	rb := r.projector.Reconcile(impact, records)
	if len(rb) != 1 || rb[0].Entry != p.VerificationFailed || rb[0].Index != p.Unchecked || !slices.ContainsFunc(rb[0].Issues, func(i p.Issue) bool { return strings.Contains(i.Reason, "未核对索引") }) {
		t.Fatalf("%+v", rb)
	}
}
