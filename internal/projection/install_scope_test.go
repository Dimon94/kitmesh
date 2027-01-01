package projection_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestCanceledLibraryOnlyPreview(t *testing.T) {
	f := newFixture(t, testkit.New(t), "")
	item := f.local("alpha", original, nil)
	item.Install = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	impact, err := f.projector.PreviewInstallationContext(ctx, []p.Registration{item}, f.catalog(), f.records)
	if err != context.Canceled || len(impact.Targets) != 0 {
		t.Fatal("仅入库预览未返回取消错误", impact, err)
	}
}

func TestInstallLeavesGapsThatAppearAfterCommit(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "codex", "antigravity")
	item := f.local("alpha", original, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Antigravity: p.Indexed})
	for _, r := range f.finish(f.preview(item), item) {
		verified(t, r)
	}
	impact := f.preview(item)
	f.commit(registry.RegisterOriginals([]p.Registration{item}))
	for _, target := range impact.Targets {
		if target.Claim.Host == p.Codex {
			remove(t, filepath.Join(target.IndexPath, "SKILL.md"))
		} else {
			remove(t, target.RulePath)
		}
	}
	for _, r := range f.projector.Install(impact, f.records) {
		if r.Entry != p.Verified {
			t.Fatal(r)
		}
		if target := r.Target; target.Claim.Host == p.Codex {
			body := filepath.Join(target.IndexPath, "SKILL.md")
			absent(t, body)
			if r.Index != p.VerificationFailed {
				t.Fatal(r)
			}
			failedAt(t, r, body)
		} else {
			absent(t, target.RulePath)
			if r.Index != p.Verified || r.Rule != p.VerificationFailed {
				t.Fatal(r)
			}
			failedAt(t, r, target.RulePath)
		}
	}
}

// 取消后的扫描不完整，看不到同名入口。安装必须在写入前停下，不写入口与索引。
func TestCanceledInstallWritesNothing(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "codex")
	item := f.local("alpha", original, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	impact := f.preview(item)
	f.commit(registry.RegisterOriginals([]p.Registration{item}))
	target := impact.Targets[0]
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if scan := discovery.ScanContext(ctx, discovery.Roots(l.Home), nil); scan.Outcome == p.Complete {
		t.Fatal("取消的扫描报告完整", scan)
	}
	if got, err := f.projector.PreviewInstallationContext(ctx, []p.Registration{item}, f.catalog(), f.records); err == nil || len(got.Targets) != 0 {
		t.Fatal("取消的预览返回影响", got, err)
	}
	canceled := func() {
		t.Helper()
		r := f.projector.InstallContext(ctx, impact, f.records)[0]
		if r.Entry != p.VerificationFailed || r.Index == p.Verified {
			t.Fatal(r)
		}
		failedAt(t, r, target.Path)
		absent(t, target.Path, target.IndexPath)
	}
	canceled()
	testkit.Write(t, filepath.Join(l.Home, ".codex/skills/other/SKILL.md"), original)
	canceled()
	if r := f.projector.Install(impact, f.records)[0]; r.Entry != p.VerificationFailed {
		t.Fatal("同名入口未阻断", r)
	}
	absent(t, target.Path, target.IndexPath)
}
