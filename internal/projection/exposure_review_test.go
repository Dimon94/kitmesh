package projection_test

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// S4：共享根指向同一原件时，改档目标保留该入口并列出其全部读者。
func TestS4PreservesSharedReaders(t *testing.T) {
	r := newExposureRig(t)
	shared := filepath.Join(r.x.Locations.Home, ".agents", "skills", "demo")
	if err := os.Symlink(r.x.MainDir, shared); err != nil {
		t.Fatal(err)
	}
	impact, readbacks := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	if len(impact.Targets) != 1 {
		t.Fatalf("共享入口阻断了改档 %+v", impact.Skipped)
	}
	exposureVerified(t, readbacks)
	for _, kept := range impact.Targets[0].Preserved {
		if kept.AsFound == shared && len(kept.Hosts) == 3 && present(shared) {
			return
		}
	}
	t.Fatalf("未保留共享读者 %+v", impact.Targets[0].Preserved)
}

// S6：确认后读者或正文变化，Reconcile 拒绝旧影响：入口、索引旧行与未建入口均不动。
func TestS6StaleConfirmKeepsOldImpact(t *testing.T) {
	for _, level := range []p.ExposureLevel{p.Disabled, p.Direct, p.ManualOnly} {
		t.Run(string(level), func(t *testing.T) {
			r := newExposureRig(t)
			host := p.Codex
			if level == p.ManualOnly {
				host = p.Pi
			}
			catalog := r.catalog(t, r.records)
			impact, err := r.projector.PreviewExposure(r.selection(t, catalog, map[p.Host]p.ExposureLevel{host: level}), catalog, r.records)
			if err != nil || len(impact.Targets) != 1 {
				t.Fatalf("预览失败 %v %+v", err, impact.Skipped)
			}
			entry := entryOf(r, host)
			if level == p.Disabled {
				// 停用走撤回：确认后入口出现外来内容，Withdraw 失败，FinishExit 拒绝，主张保持启用。
				i := slices.IndexFunc(r.records.Claims, func(c p.Claim) bool { return c.ID == r.x.ID && c.Host == host })
				stop := p.ExitScope{ID: r.x.ID, Claims: []p.Claim{r.records.Claims[i]}, Targets: impact.Targets}
				testkit.Write(t, filepath.Join(entry, "notes.txt"), "确认后改动\n")
				w := r.projector.Withdraw(stop)
				if len(w.Failed) == 0 {
					t.Fatalf("过期影响未拒绝 %+v", w)
				}
				if _, err := r.reg.Commit(registry.FinishExit(stop, w)); err == nil || !present(filepath.Join(entry, "notes.txt")) {
					t.Fatal("撤回失败仍提交停用，或删了外来内容")
				}
				return
			} else {
				committed, err := r.reg.Commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim}))
				if err != nil {
					t.Fatal(err)
				}
				body := filepath.Join(r.x.MainDir, "SKILL.md")
				testkit.Write(t, body, read(t, body)+"确认后改动\n")
				if rb := r.projector.Reconcile(impact, committed)[0]; rb.Entry != p.VerificationFailed {
					t.Fatalf("过期影响未拒绝 %+v", rb)
				}
			}
			if host == p.Pi {
				if present(entry) {
					t.Fatal("过期正文仍建了入口")
				}
				return
			}
			index := filepath.Join(filepath.Dir(entry), "kitmesh-skill-index", "catalog.tsv")
			if !present(index) || !strings.Contains(read(t, index), filepath.Join(entry, "SKILL.md")) {
				t.Fatal("失败目标的旧索引行被撤")
			}
			if !present(filepath.Join(entry, "agents", "openai.yaml")) {
				t.Fatal("失败目标的隔离策略被撤")
			}
		})
	}
}

// S8：末位按需消费者已停用但规则段残留，原件失联时解除预览须列出规则，不能只去登记。
func TestS8LostOriginalRuleResidue(t *testing.T) {
	r := newExposureRig(t)
	_, rb := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Disabled, p.Claude: p.Disabled, p.Antigravity: p.Indexed})
	exposureVerified(t, rb)
	rule := filepath.Join(r.x.Locations.Home, ".gemini", "GEMINI.md")
	ruled := read(t, rule)
	_, rb = r.apply(t, map[p.Host]p.ExposureLevel{p.Antigravity: p.Disabled})
	exposureVerified(t, rb)
	testkit.Write(t, rule, ruled)
	if err := os.RemoveAll(string(r.x.Main.Root)); err != nil {
		t.Fatal(err)
	}
	release := p.SelectionSet{Operation: p.ReleaseManaged, Items: []p.Selection{{ID: r.x.ID}}}
	impact, err := r.projector.PreviewExposure(release, p.Catalog{}, r.records)
	if err != nil || len(impact.Targets) != 1 || impact.Targets[0].RulePath != rule {
		t.Fatalf("规则残留未列为待撤 %v %+v", err, impact)
	}
	scope := p.ExitScope{ID: r.x.ID, Claims: r.records.Claims, Release: true, Targets: impact.Targets}
	if _, err := r.reg.Commit(registry.FinishExit(scope, p.Withdrawal{})); err == nil {
		t.Fatal("规则残留时只去登记")
	}
	if w := r.projector.Withdraw(scope); len(w.Failed)+len(w.NotRun) != 0 || present(rule) && strings.Contains(read(t, rule), "kitmesh-skill-index") {
		t.Fatalf("规则未撤回 %+v", w)
	}
	impact, err = r.projector.PreviewExposure(release, p.Catalog{}, r.records)
	if err != nil || len(impact.Targets) != 0 {
		t.Fatalf("撤回后仍有待撤 %v %+v", err, impact)
	}
	scope.Targets = nil
	if _, err := r.reg.Commit(registry.FinishExit(scope, r.projector.Withdraw(scope))); err != nil {
		t.Fatal(err)
	}
}

// S9：解除预览后主张另有提交，旧范围的 Withdraw 首次写入前失败，全部记为未执行。
func TestS9StaleExitNotRun(t *testing.T) {
	r := newExposureRig(t)
	impact, err := r.projector.PreviewExposure(p.SelectionSet{Operation: p.ReleaseManaged, Items: []p.Selection{{ID: r.x.ID}}}, p.Catalog{}, r.records)
	if err != nil {
		t.Fatal(err)
	}
	scope := p.ExitScope{ID: r.x.ID, Claims: r.records.Claims, Release: true, Targets: impact.Targets}
	_, rb := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	exposureVerified(t, rb)
	w := r.projector.Withdraw(scope)
	if len(w.Failed) == 0 || len(w.NotRun) != len(scope.Targets) || len(w.Removed) != 0 {
		t.Fatalf("过期范围仍执行 %+v", w)
	}
	if !present(entryOf(r, p.Codex)) || !present(entryOf(r, p.Claude)) {
		t.Fatal("过期范围删除了入口")
	}
}

// S15：索引同步失败时，依赖撤行的改档不写入口，并给出同步错误。
func TestS15FailedSyncKeepsEntry(t *testing.T) {
	r := newExposureRig(t)
	codex := entryOf(r, p.Codex)
	index := filepath.Join(filepath.Dir(codex), "kitmesh-skill-index")
	if err := os.Remove(filepath.Join(index, "catalog.tsv")); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(index, "notes.txt"), "用户笔记\n")
	_, rb := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	if rb[0].Entry != p.VerificationFailed || len(rb[0].Issues) == 0 {
		t.Fatalf("同步失败仍报入口完成 %+v", rb[0])
	}
	if !present(filepath.Join(codex, "agents", "openai.yaml")) || !present(filepath.Join(index, "notes.txt")) {
		t.Fatal("同步失败仍撤了隔离或改了索引目录")
	}
}

// S6：确认只写用户看过的那份内容。摘要随 Impact 传递，与实例无关。
func TestS6ConfirmBindsPreviewedBody(t *testing.T) {
	previewPi := func(r *exposureRig, s *projection.Projection) p.Impact {
		t.Helper()
		catalog := r.catalog(t, r.records)
		impact, err := s.PreviewExposure(r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Pi: p.ManualOnly}), catalog, r.records)
		if err != nil || len(impact.Targets) != 1 {
			t.Fatalf("预览失败 %v %+v", err, impact.Skipped)
		}
		return impact
	}
	commitPi := func(r *exposureRig, impact p.Impact) p.Records {
		t.Helper()
		committed, err := r.reg.Commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim}))
		if err != nil {
			t.Fatal(err)
		}
		return committed
	}
	t.Run("同实例二次预览后旧确认被拒", func(t *testing.T) {
		r := newExposureRig(t)
		old := previewPi(r, r.projector)
		body := filepath.Join(r.x.MainDir, "SKILL.md")
		testkit.Write(t, body, read(t, body)+"确认后改动\n")
		previewPi(r, r.projector)
		rb := r.projector.Reconcile(old, commitPi(r, old))[0]
		if rb.Entry != p.VerificationFailed || present(entryOf(r, p.Pi)) {
			t.Fatalf("旧确认写入了新正文 %+v", rb)
		}
	})
	t.Run("新实例确认仍有效的预览", func(t *testing.T) {
		r := newExposureRig(t)
		impact := previewPi(r, r.projector)
		fresh := projection.New(r.x.Locations, r.x.Helper)
		exposureVerified(t, fresh.Reconcile(impact, commitPi(r, impact)))
		if !present(entryOf(r, p.Pi)) {
			t.Fatal("有效预览未写入")
		}
	})
	t.Run("预览后正文改动零写入", func(t *testing.T) {
		r := newExposureRig(t)
		impact := previewPi(r, r.projector)
		body := filepath.Join(r.x.MainDir, "SKILL.md")
		testkit.Write(t, body, read(t, body)+"确认后改动\n")
		committed := commitPi(r, impact)
		before := mtimes(t, r.x.Locations.Home)
		rb := projection.New(r.x.Locations, r.x.Helper).Reconcile(impact, committed)[0]
		if rb.Entry != p.VerificationFailed || !strings.Contains(rb.Issues[0].Reason, "重新预览") {
			t.Fatalf("正文改动未拒绝 %+v", rb)
		}
		after := mtimes(t, r.x.Locations.Home)
		if len(after) != len(before) {
			t.Fatalf("拒绝后仍有写入")
		}
		for path, at := range after {
			if !before[path].Equal(at) {
				t.Fatalf("拒绝后写入了 %s", path)
			}
		}
	})
	retarget := func(t *testing.T, link, dest string) {
		t.Helper()
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dest, link); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("预览后只改资源字节零写入", func(t *testing.T) {
		r := newExposureRig(t)
		impact := previewPi(r, r.projector)
		testkit.Write(t, filepath.Join(r.x.MainDir, "resource.txt"), "换过的资源\n")
		committed := commitPi(r, impact)
		before := mtimes(t, r.x.Locations.Home)
		rb := r.projector.Reconcile(impact, committed)[0]
		if rb.Entry != p.VerificationFailed || !strings.Contains(rb.Issues[0].Reason, "重新预览") {
			t.Fatalf("资源改动未拒绝 %+v", rb)
		}
		if after := mtimes(t, r.x.Locations.Home); len(after) != len(before) || present(entryOf(r, p.Pi)) {
			t.Fatal("拒绝后仍有写入")
		}
	})
	t.Run("预览后同目录改指资源链接被拒", func(t *testing.T) {
		r := newExposureRig(t)
		resource := filepath.Join(r.x.MainDir, "resource.txt")
		testkit.Write(t, resource+".alt", "另一份资源\n")
		retarget(t, resource, "SKILL.md")
		impact := previewPi(r, r.projector)
		retarget(t, resource, "resource.txt.alt")
		rb := r.projector.Reconcile(impact, commitPi(r, impact))[0]
		if rb.Entry != p.VerificationFailed || present(entryOf(r, p.Pi)) {
			t.Fatalf("链接改指未拒绝 %+v", rb)
		}
	})
	t.Run("内容和指向不变时确认有效", func(t *testing.T) {
		r := newExposureRig(t)
		resource := filepath.Join(r.x.MainDir, "resource.txt")
		retarget(t, resource, "SKILL.md")
		impact := previewPi(r, r.projector)
		retarget(t, resource, "SKILL.md")
		testkit.Write(t, filepath.Join(r.x.MainDir, "SKILL.md"), read(t, filepath.Join(r.x.MainDir, "SKILL.md")))
		exposureVerified(t, r.projector.Reconcile(impact, commitPi(r, impact)))
		if !present(entryOf(r, p.Pi)) {
			t.Fatal("有效预览未写入")
		}
	})
}

// 个人调和与撤回不接受项目范围：带非空 Scope.Workspace 时整批拒绝，Home 与个人层零写入。
func TestPersonalReconcileAndWithdrawRejectProjectScope(t *testing.T) {
	r := newExposureRig(t)
	project := p.CanonicalPath(r.x.Main.Root)
	catalog := r.catalog(t, r.records)
	impact, err := r.projector.PreviewExposure(r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Codex: p.Disabled}), catalog, r.records)
	if err != nil || len(impact.Targets) == 0 {
		t.Fatalf("预览 %v %+v", err, impact)
	}
	committed := r.records
	before := tree(t, r.x.Locations.Home, r.x.Locations.ConfigDir)
	impact.Scope.Workspace = project
	for _, rb := range r.projector.Reconcile(impact, committed) {
		if rb.Entry != p.VerificationFailed || len(rb.Issues) != 1 {
			t.Fatalf("项目范围的调和应被拒绝 %+v", rb)
		}
	}
	if diff := changed(before, tree(t, r.x.Locations.Home, r.x.Locations.ConfigDir)); len(diff) != 0 {
		t.Fatalf("拒绝的调和写入了 %v", diff)
	}

	release, err := r.projector.PreviewExposure(p.SelectionSet{Operation: p.ReleaseManaged, Items: []p.Selection{{ID: r.x.ID}}}, p.Catalog{}, committed)
	if err != nil || len(release.Targets) == 0 {
		t.Fatalf("解除预览 %v %+v", err, release)
	}
	scope := p.ExitScope{Scope: p.SurfaceScope{Workspace: project}, ID: r.x.ID, Claims: committed.Claims, Release: true, Targets: release.Targets}
	if w := r.projector.Withdraw(scope); len(w.Failed) != 1 || len(w.NotRun) != len(scope.Targets) || len(w.Removed) != 0 {
		t.Fatalf("项目范围的撤回应全部未执行 %+v", w)
	}
	if diff := changed(before, tree(t, r.x.Locations.Home, r.x.Locations.ConfigDir)); len(diff) != 0 {
		t.Fatalf("拒绝的撤回写入了 %v", diff)
	}
}

// S8：零目标预览之后才出现的残留，退出执行时须重新发现，逐项写明位置并保留登记。
func TestS8LateResidueAfterPreview(t *testing.T) {
	for _, kind := range []string{"rule", "entry", "index"} {
		t.Run(kind, func(t *testing.T) {
			r := newExposureRig(t)
			_, rb := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Disabled, p.Claude: p.Disabled, p.Antigravity: p.Indexed})
			exposureVerified(t, rb)
			entry := entryOf(r, p.Antigravity)
			index := filepath.Join(filepath.Dir(entry), "kitmesh-skill-index", "catalog.tsv")
			rule := filepath.Join(r.x.Locations.Home, ".gemini", "GEMINI.md")
			saved := map[string]string{"rule": read(t, rule), "index": read(t, index)}
			_, rb = r.apply(t, map[p.Host]p.ExposureLevel{p.Antigravity: p.Disabled})
			exposureVerified(t, rb)
			if err := os.RemoveAll(string(r.x.Main.Root)); err != nil {
				t.Fatal(err)
			}
			impact, err := r.projector.PreviewExposure(p.SelectionSet{Operation: p.ReleaseManaged, Items: []p.Selection{{ID: r.x.ID}}}, p.Catalog{}, r.records)
			if err != nil || len(impact.Targets) != 0 {
				t.Fatalf("应为零目标预览 %v %+v", err, impact)
			}
			late := map[string]string{"rule": rule, "entry": filepath.Join(entry, "SKILL.md"), "index": index}[kind]
			testkit.Write(t, late, cmp.Or(saved[kind], "---\nname: demo\ndescription: 预览后出现\n---\n"))
			registryFile := filepath.Join(r.x.Locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
			before := read(t, registryFile)
			scope := p.ExitScope{ID: r.x.ID, Claims: r.records.Claims, Release: true}
			w := r.projector.Withdraw(scope)
			if len(w.Failed) == 0 {
				t.Fatalf("预览后出现的 %s 未被执行点发现 %+v", kind, w)
			}
			_, err = r.reg.Commit(registry.FinishExit(scope, w))
			if err == nil || !strings.Contains(err.Error(), w.Failed[0].Path) {
				t.Fatalf("残留时仍解除或未写明位置 %v", err)
			}
			if read(t, registryFile) != before || !present(late) {
				t.Fatal("残留时改了登记或删了未确认的实物")
			}
		})
	}
}

func TestS8UnclaimedLateIndex(t *testing.T) {
	r := newExposureRig(t)
	_, rb := r.apply(t, map[p.Host]p.ExposureLevel{p.Codex: p.Disabled, p.Claude: p.Disabled})
	exposureVerified(t, rb)
	if err := os.RemoveAll(string(r.x.Main.Root)); err != nil {
		t.Fatal(err)
	}
	impact, err := r.projector.PreviewExposure(p.SelectionSet{Operation: p.ReleaseManaged, Items: []p.Selection{{ID: r.x.ID}}}, p.Catalog{}, r.records)
	if err != nil || len(impact.Targets) != 0 {
		t.Fatalf("应为零目标预览 %v %+v", err, impact)
	}
	entry := entryOf(r, p.Antigravity)
	dir := filepath.Join(filepath.Dir(entry), "kitmesh-skill-index")
	index := filepath.Join(dir, "catalog.tsv")
	row := "demo\t" + filepath.Join(entry, "SKILL.md") + "\n"
	testkit.Write(t, index, row)
	file := filepath.Join(r.x.Locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
	before := read(t, file)
	scope := p.ExitScope{ID: r.x.ID, Claims: r.records.Claims, Release: true}
	w := r.projector.Withdraw(scope)
	_, err = r.reg.Commit(registry.FinishExit(scope, w))
	if len(w.Failed) == 0 || w.Failed[0].Path != filepath.Join(dir, ".kitmesh-managed.json") || !strings.Contains(w.Failed[0].Reason, "归属") || err == nil || !strings.Contains(err.Error(), w.Failed[0].Path) || !strings.Contains(err.Error(), w.Failed[0].Reason) {
		t.Errorf("未报告首项缺口 %+v %v", w, err)
	}
	if read(t, file) != before || read(t, index) != row {
		t.Fatal("失联解除改动登记或未授权索引")
	}
}
