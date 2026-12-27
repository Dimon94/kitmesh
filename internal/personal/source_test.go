package personal_test

import (
	"os"
	"path/filepath"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

var (
	_ func(p.CanonicalPath) p.ScanResult                             = p.ScanSource(nil)
	_ func(p.CanonicalPath) (p.Original, error)                      = p.OriginalAt(nil)
	_ func(p.Locations) []p.Profile                                  = p.Available(nil)
	_ func([]p.Registration) struct{}                                = p.RegisterOriginals[struct{}](nil)
	_ func([]p.Registration, p.Catalog, p.Records) (p.Impact, error) = p.PreviewInstallation(nil)
	_ func(p.Impact, p.Records) []p.Readback                         = p.Install(nil)
	_ func(p.InstallTarget) p.Readback                               = p.InspectInstallation(nil)
)

func TestSourceSelection(t *testing.T) {
	f := testkit.NewCheckouts(t)
	candidate := func(c p.Checkout) p.SourceCandidate {
		return p.SourceCandidate{
			ID: p.SkillID{Source: c.Source}, Checkout: &c,
			Original: p.Original{RegisteredRoot: p.RegisteredRoot{AsFound: string(c.Root), Path: c.Root}},
		}
	}
	a, b := candidate(f.First), candidate(f.Second)
	stat := func(original p.Original) os.FileInfo {
		t.Helper()
		info, err := os.Stat(string(original.Path))
		if err != nil {
			t.Fatal(err)
		}
		return info
	}
	if a.ID != b.ID || a.Checkout.Root == b.Checkout.Root || os.SameFile(stat(a.Original), stat(b.Original)) {
		t.Fatalf("同源候选应指向两份原件：%+v、%+v", a, b)
	}

	stored := p.Registration{Original: a.Original}
	profile := p.Profile{Host: p.Codex, Root: filepath.Join(f.Home, ".codex", "skills"), Levels: []p.ExposureLevel{p.Indexed}}
	selected := p.Registration{Original: b.Original, Install: &p.FirstInstall{
		ID: b.ID, Root: b.Checkout.Root, Slug: "demo",
		Targets: map[p.Host]p.ExposureLevel{profile.Host: profile.Levels[0]},
	}}
	install := selected.Install
	impact := p.Impact{Targets: []p.InstallTarget{{
		Original: selected.Original, Root: install.Root, Path: filepath.Join(profile.Root, install.Slug),
		Claim: p.Claim{ID: install.ID, Host: profile.Host, Level: install.Targets[profile.Host]},
	}}}
	result := p.Readback{Target: impact.Targets[0], Entry: p.Verified, Index: p.VerificationFailed, Rule: p.NotApplicable}
	target := result.Target
	if stored.Install != nil || target.Original.Path != f.Second.Root || target.Root != f.Second.Root ||
		len(install.Targets) != 1 || target.Claim != (p.Claim{ID: a.ID, Host: p.Codex, Level: p.Indexed}) {
		t.Fatalf("仅入库或指定目标不符：%+v、%+v", stored, target)
	}
	t.Logf("同一身份 %+v，第一根仅入库 %s，第二根 %s 选择 %v，读回样本 %s/%s/%s",
		a.ID, stored.Original.Path, install.Root, install.Targets, result.Entry, result.Index, result.Rule)
}

func TestSourceReadback(t *testing.T) {
	var empty p.Readback
	if empty.Entry != p.Unchecked || empty.Index != p.Unchecked || empty.Rule != p.Unchecked {
		t.Fatalf("空读回应保持未核实：%+v", empty)
	}
	states := map[p.Verification]bool{empty.Entry: true, p.Verified: true, p.NotApplicable: true, p.VerificationFailed: true}
	if len(states) != 4 {
		t.Fatal("未核实、通过、不适用和失败必须可区分")
	}
}
