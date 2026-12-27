package registry_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestMappingByInstallation(t *testing.T) {
	l := testkit.New(t)
	r := registry.New(l)
	p := registryPath(l)
	first := personal.CanonicalPath(filepath.Join(l.Home, ".claude", "skills", "example"))
	second := personal.CanonicalPath(filepath.Join(l.Home, ".codex", "skills", "example"))
	a := personal.SkillID{Source: "github.com/Owner/repo", RelativeDir: "skills/example"}
	b := personal.SkillID{Source: a.Source}
	load(t, r)
	if _, err := r.Commit(registry.RemoveMapping(first, a)); !errors.Is(err, registry.ErrNoChange) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(p)); !os.IsNotExist(err) {
		t.Fatalf("缺项移除不应创建登记目录 %v", err)
	}

	if err := os.MkdirAll(filepath.Join(filepath.Dir(p), "audit-history.json"), 0700); err != nil {
		t.Fatal(err)
	}
	commit(t, r, registry.AddMapping(second, a))
	r = registry.New(l)
	if got := load(t, r); got.SchemaVersion != 3 || len(got.Mappings) != 1 || got.Mappings[second] != a {
		t.Fatal(got)
	}
	both := commit(t, r, registry.AddMapping(first, a))
	if !maps.Equal(both.Mappings, map[personal.CanonicalPath]personal.SkillID{first: a, second: a}) {
		t.Fatal(both.Mappings)
	}
	raw := disk(t, l)
	rejected(t, r, registry.AddMapping(first, b), "重新读取")
	rejected(t, r, registry.RemoveMapping(first, personal.SkillID{Source: "/elsewhere", RelativeDir: a.RelativeDir}), "重新读取")
	checkFile(t, p, raw)
	commit(t, r, registry.RemoveMapping(first, a))
	if got := load(t, registry.New(l)); len(got.Mappings) != 1 || got.Mappings[second] != a {
		t.Fatal(got)
	}
	commit(t, r, registry.AddMapping(first, b))
	rejected(t, r, registry.RemoveMapping(first, a), "重新读取")
	if got := load(t, registry.New(l)); !maps.Equal(got.Mappings, map[personal.CanonicalPath]personal.SkillID{first: b, second: a}) {
		t.Fatal(got.Mappings)
	}
	want := fmt.Sprintf(`"sourceMappings":{%q:{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":""},%q:{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"skills/example"}}`, first, second)
	checkDocument(t, l, strings.Replace(minimal, `"sourceMappings":{}`, want, 1))
}

func TestMappingInterleavedVersions(t *testing.T) {
	const full = `3,"managedSkills":[{"skillSourceKey":"/local","repositoryRelativePath":"","upstreamCheckoutCanonicalPath":"/local","directorySlug":"local",
		"externalHandoff":{"host":"codex","entryPath":"/entry","distributor":"magpie","entryID":"original","stoppedAt":"2026-09-01T01:02:03Z"},
		"githubUpstream":{"repository":"Owner/repo","file":"gone/SKILL.md","revision":"0123456789012345678901234567890123456789","historical":true,"matchesContent":false}}],
		"visibilityClaims":[{"skillSourceKey":"/local","repositoryRelativePath":"","host":"pi","exposureLevel":"disabled","previousLevel":"indexed"}],
		"projectVisibilityClaims":[{"canonicalSkillPath":"/projects/a","host":"pi","exposureLevel":"manualOnly"}],"indexModes":{"pi":"cliTop5"}`
	for name, header := range map[string]string{
		"v1":      "1",
		"v2":      `2,"visibilityClaims":[{"skillSourceKey":"/local","repositoryRelativePath":"","host":"claude","exposureLevel":"nameOnly"}]`,
		"old-v3":  `3,"managedSkills":[],"visibilityClaims":[]`,
		"full-v3": full,
	} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			p := registryPath(l)
			raw := `{"schemaVersion":` + header + `,"extra":true,` + common + `}`
			raw = strings.Replace(raw, `"projectScanRoots":[`, `"projectScanRoots":[{"canonicalPath":"/local","asFoundPath":"/local","localSkillDirectory":{"volume":1,"inode":18446744073709551610,"created":1.25}},`, 1)
			raw = strings.Replace(raw, `"/copy":{`, `"/copy":{"extra":{"keep":1},`, 1)
			testkit.Write(t, p, raw)
			r := registry.New(l)
			want := load(t, r)
			checkOnlyRegistry(t, p, raw)
			root := project(t, l, filepath.Join(l.Home, "new"))
			target := personal.SkillID{Source: "/source", RelativeDir: "group/demo"}
			commit(t, r, registry.AddProject(root))
			commit(t, r, registry.AddMapping("/gone", target))
			value := want.Observations["/checkout"]
			value.RemoteTipSHA = "new"
			commit(t, r, registry.PutObservation(value))
			commit(t, r, registry.RemoveProject(root.Path))
			want.Observations["/checkout"] = value
			want.Mappings["/gone"] = target
			if got := load(t, registry.New(l)); !reflect.DeepEqual(got, want) {
				t.Fatal(got)
			}
			updated := strings.Replace(raw, `"abc123"`, `"new"`, 1)
			checkDocument(t, l, strings.Replace(updated, `"sourceMappings":{`, `"sourceMappings":{"/gone":{"skillSourceKey":"/source","repositoryRelativePath":"group/demo"},`, 1))
			before, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, change := range []registry.Change{registry.AddMapping("/gone", target), registry.RemoveMapping("/missing", target)} {
				if _, err := r.Commit(change); !errors.Is(err, registry.ErrNoChange) {
					t.Fatalf("应返回无变化，得到 %v", err)
				}
			}
			if after, err := os.Stat(p); err != nil || !os.SameFile(before, after) {
				t.Fatalf("无变化时替换了登记 %v", err)
			}
			got := commit(t, r, registry.RemoveMapping("/gone", target))
			delete(want.Mappings, "/gone")
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(load(t, registry.New(l)), want) {
				t.Fatal(got)
			}
			checkDocument(t, l, updated)
		})
	}
}

func TestMappingDrift(t *testing.T) {
	l := testkit.New(t)
	p := registryPath(l)
	raw := `{"schemaVersion":1,` + common + `}`
	testkit.Write(t, p, raw)
	r := registry.New(l)
	a := load(t, r).Mappings["/copy"]
	other := registry.New(l)
	load(t, other)
	external := strings.Replace(raw, `"repositoryRelativePath":""`, `"repositoryRelativePath":"other"`, 1)
	testkit.Write(t, p, external)
	rejected(t, other, registry.AddMapping("/copy", a), "重新读取")
	rejected(t, r, registry.RemoveMapping("/copy", a), "重新读取")
	checkOnlyRegistry(t, p, external)
	b := load(t, r).Mappings["/copy"]
	if b.RelativeDir != "other" {
		t.Fatal(b)
	}
	rejected(t, r, registry.RemoveMapping("/copy", a), "重新读取")
	checkOnlyRegistry(t, p, external)
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		dir := filepath.Dir(p)
		if err := os.Chmod(dir, 0500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0700)
		rejected(t, r, registry.RemoveMapping("/copy", b), "权限")
		checkOnlyRegistry(t, p, external)
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	load(t, r)
	commit(t, r, registry.RemoveMapping("/copy", b))
	if got := load(t, registry.New(l)); len(got.Mappings) != 0 {
		t.Fatal(got.Mappings)
	}
}
