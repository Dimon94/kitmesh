package testkit_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func registration(t *testing.T, dir string, checkout p.Checkout, id p.SkillID, targets map[p.Host]p.ExposureLevel) p.Registration {
	t.Helper()
	o, err := discovery.OriginalAt(p.CanonicalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	return p.Registration{Original: o, Install: &p.FirstInstall{ID: id, Root: checkout.Root, Slug: "demo", Targets: targets}}
}

// TestExposureSampleThroughPublicEntries 经 Registry 与 Projection 装入样本，读回旧档位、共享读者和两种索引。
func TestExposureSampleThroughPublicEntries(t *testing.T) {
	x := testkit.NewExposure(t)
	shared, err := os.Readlink(x.Shared)
	if err != nil {
		t.Fatal(err)
	}
	reg := registry.New(x.Locations)
	records, err := reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	item := registration(t, x.MainDir, x.Main, x.ID, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed})
	other := registration(t, x.LinkedDir, x.Linked, x.ID, nil)
	if item.Original.Path == other.Original.Path || item.Install.ID != other.Install.ID {
		t.Fatalf("同名工作树未分列 %+v %+v", item.Original, other.Original)
	}
	scan := discovery.ScanProjects(x.Locations.Home, records.ProjectRoots).
		WithPersonal(discovery.Scan(discovery.Roots(x.Locations.Home), records.Originals))
	projector := projection.New(x.Locations, x.Helper)
	impact, err := projector.PreviewInstallation([]p.Registration{item}, identity.Resolve(scan, records, p.LocalEvidence{}), records)
	if err != nil {
		t.Fatal(err)
	}
	if records, err = reg.Commit(registry.RegisterOriginals([]p.Registration{item})); err != nil {
		t.Fatal(err)
	}
	readbacks := projector.Install(impact, records)
	if len(readbacks) != 2 {
		t.Fatalf("读回数 %d", len(readbacks))
	}
	modes := map[p.Host]p.IndexMode{p.Codex: p.StaticIndex, p.Claude: p.CLIIndex}
	for _, r := range readbacks {
		host := r.Target.Claim.Host
		if len(r.Issues) != 0 || r.Entry != p.Verified || r.Index != p.Verified || p.IndexMode(r.Target.IndexMode) != modes[host] {
			t.Fatalf("%s 读回不符 %+v", host, r)
		}
		if host == p.Claude {
			search := exec.Command("./search", "demo")
			search.Dir = r.Target.IndexPath
			out, err := search.CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != filepath.Join(r.Target.Path, "SKILL.md") {
				t.Fatalf("CLI 查询不符 %q %v", out, err)
			}
		} else if _, err := os.Stat(filepath.Join(r.Target.IndexPath, "catalog.tsv")); err != nil {
			t.Fatal(err)
		}
		moved := r.Target
		moved.Original = other.Original
		if got := projector.InspectInstallation(moved); got.Entry == p.Verified {
			t.Fatalf("另一份同名工作树假报已安装 %+v", got)
		}
	}
	if records, err = reg.Load(); err != nil {
		t.Fatal(err)
	}
	pi := false
	for _, c := range records.Claims {
		pi = pi || c.Host == p.Pi && c.ID == x.ID && c.Level == p.Disabled && c.PreviousLevel == p.ManualOnly
	}
	if !pi || p.IndexMode(records.IndexModes[p.Codex]) != p.StaticIndex || p.IndexMode(records.IndexModes[p.Claude]) != p.CLIIndex {
		t.Fatalf("旧档位或索引偏好变化 %+v %+v", records.Claims, records.IndexModes)
	}
	if now, err := os.Readlink(x.Shared); err != nil || now != shared {
		t.Fatalf("共享入口被改 %q %v", now, err)
	}
}

// TestExposureSessionsStayIndependent 核对三个维度各有独立会话，错目标样本可按位置区分。
func TestExposureSessionsStayIndependent(t *testing.T) {
	x := testkit.NewExposure(t)
	seen := map[string]bool{}
	dims := map[p.Dimension]bool{}
	for _, s := range x.Sessions {
		if seen[s.Session] {
			t.Fatalf("会话重复 %s", s.Session)
		}
		seen[s.Session] = true
		if _, err := os.Stat(s.Evidence); err != nil {
			t.Fatal(err)
		}
		if s.Deviation == "" {
			dims[s.Dimension] = true
			if s.Target.Dir != p.CanonicalPath(x.MainDir) {
				t.Fatalf("合格样本目标不符 %+v", s)
			}
		} else if s.Target.Dir == p.CanonicalPath(x.MainDir) {
			t.Fatalf("错目标样本未分列 %+v", s)
		}
	}
	if len(dims) != 3 {
		t.Fatalf("维度不全 %v", dims)
	}
}

// TestSkillSearchWithoutGoOnPATH 验证隔离后仍能编译查询工具，且不放宽 PATH。
func TestSkillSearchWithoutGoOnPATH(t *testing.T) {
	isolated := t.TempDir()
	t.Setenv("PATH", isolated)
	helper := testkit.SkillSearch(t, t.TempDir())
	if _, err := exec.LookPath(helper); err != nil {
		t.Fatal(err)
	}
	if got := os.Getenv("PATH"); got != isolated {
		t.Fatalf("编译后 PATH = %q，期望 %q", got, isolated)
	}
}
