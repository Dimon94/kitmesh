package projection_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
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
			committed, err := r.reg.Commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim}))
			if err != nil {
				t.Fatal(err)
			}
			if level == p.Disabled {
				if err := os.Symlink(r.x.MainDir, filepath.Join(r.x.Locations.Home, ".agents", "skills", "demo")); err != nil {
					t.Fatal(err)
				}
			} else {
				body := filepath.Join(r.x.MainDir, "SKILL.md")
				testkit.Write(t, body, read(t, body)+"确认后改动\n")
			}
			rb := r.projector.Reconcile(impact, committed)[0]
			entry := entryOf(r, host)
			if rb.Entry != p.VerificationFailed {
				t.Fatalf("过期影响未拒绝 %+v", rb)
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
	if _, err := r.reg.Commit(registry.FinishExit(scope, p.Withdrawal{})); err != nil {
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
