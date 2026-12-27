package testkit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type SurfaceFixture struct {
	p.Locations
	First, Second p.Checkout
	SharedPath    string
	RegistryPath  string
	CatalogPath   string
	SearchDir     string
}

func NewSurface(t testing.TB) SurfaceFixture {
	t.Helper()
	locations, first := NewSource(t)
	second := p.Checkout{
		Source: first.Source,
		Root:   p.CanonicalPath(filepath.Join(locations.Home, "other", filepath.Base(string(first.Root)))),
	}
	Git(t, locations.Home, "clone", "-q", "--no-local", string(first.Root), string(second.Root))
	Git(t, string(second.Root), "remote", "set-url", "origin", "https://"+string(first.Source)+".git")

	alpha := filepath.Join(string(first.Root), "alpha")
	shared := filepath.Join(locations.Home, ".agents", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(alpha, shared); err != nil {
		t.Fatal(err)
	}

	inputs := filepath.Join(locations.Home, "surface-inputs")
	catalog := filepath.Join(inputs, "catalog", "catalog.tsv")
	search := filepath.Join(inputs, "cli")
	markdown := filepath.Join(alpha, "SKILL.md")
	Write(t, catalog, "name\tdescription\tskill_md_path\nalpha\t隔离查找\t"+markdown+"\n")
	writeSurfaceJSON(t, filepath.Join(search, "index.json"), []map[string]string{
		{"name": "alpha", "description": "隔离查找", "skill_md_path": markdown},
	})

	registryPath := filepath.Join(locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
	root := func(path p.CanonicalPath) map[string]p.CanonicalPath {
		return map[string]p.CanonicalPath{"canonicalPath": path, "asFoundPath": path}
	}
	writeSurfaceJSON(t, registryPath, map[string]any{
		"schemaVersion":        3,
		"projectScanRoots":     []map[string]p.CanonicalPath{root(first.Root), root(second.Root)},
		"sourceMappings":       map[string]string{},
		"checkoutObservations": map[string]string{},
		"managedSkills": []map[string]any{{
			"skillSourceKey": first.Source, "repositoryRelativePath": "beta",
			"upstreamCheckoutCanonicalPath": first.Root, "directorySlug": "beta",
		}},
		"visibilityClaims": []map[string]any{{
			"skillSourceKey": first.Source, "repositoryRelativePath": "beta",
			"host": p.Claude, "exposureLevel": p.Disabled, "previousLevel": p.ManualOnly,
		}},
		"indexModes": map[p.Host]p.IndexMode{p.Antigravity: p.IndexCatalog, p.Codex: p.IndexCLITop5},
	})
	Write(t, filepath.Join(inputs, "evidence", "first-round.txt"), "合成首轮样本\n")
	Write(t, filepath.Join(inputs, "evidence", "on-demand.txt"), "合成按需样本\n")

	return SurfaceFixture{
		Locations: locations, First: first, Second: second, SharedPath: shared,
		RegistryPath: registryPath, CatalogPath: catalog, SearchDir: search,
	}
}

func writeSurfaceJSON(t testing.TB, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	Write(t, path, string(data))
}

func (f SurfaceFixture) SessionObservations(target p.Entry) []p.SessionObservation {
	base := p.SessionObservation{
		Scope: p.SurfaceScope{Host: p.Pi, Workspace: target.Workspace}, Dir: target.Dir,
		DirectoryID: target.DirectoryID, MarkdownID: target.MarkdownID,
		Platform: "synthetic", Version: "fixture", RuntimeForm: "cli", Level: p.Indexed, ActualMode: p.IndexCatalog,
		At: time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC),
	}
	evidence := filepath.Join(f.Home, "surface-inputs", "evidence")
	first, search, invoke := base, base, base
	first.Dimension, first.Alias, first.Result = p.FirstRoundVisible, "first-round", p.SessionYes
	first.EvidencePath, first.ObservedPath = filepath.Join(evidence, "first-round.txt"), target.Dir
	search.Dimension, search.Alias, search.Result = p.OnDemandFound, "on-demand", p.SessionNo
	search.EvidencePath = filepath.Join(evidence, "on-demand.txt")
	invoke.Dimension, invoke.Alias, invoke.Result = p.NativeInvoked, "native", p.SessionUnknown
	invoke.Reason = "合成样本没有点名证据"
	return []p.SessionObservation{first, search, invoke}
}
