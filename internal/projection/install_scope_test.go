package projection_test

import (
	"path/filepath"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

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
