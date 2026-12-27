package testkit_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestSurfaceFixture(t *testing.T) {
	f := testkit.NewSurface(t)
	before := surfaceFile(t, f.RegistryPath)
	records, err := registry.New(f.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	wantClaim := p.Claim{
		ID: p.SkillID{Source: f.First.Source, RelativeDir: "beta"}, Host: p.Claude,
		Level: p.Disabled, PreviousLevel: p.ManualOnly,
	}
	if records.SchemaVersion != 3 || !slices.Equal(records.Claims, []p.Claim{wantClaim}) ||
		records.IndexModes[p.Antigravity] != p.IndexCatalog || records.IndexModes[p.Codex] != p.IndexCLITop5 {
		t.Fatalf("旧档位或索引偏好丢失 %+v", records)
	}

	scan := discovery.ScanProjects(f.Home, records.ProjectRoots).WithPersonal(discovery.Scan(discovery.Roots(f.Home), records.Originals))
	catalog := identity.Resolve(scan, records, identity.ReadEvidence(f.Locations, scan, records))
	shared := slices.ContainsFunc(catalog.Installations, func(entry p.Installation) bool {
		return entry.AsFound == f.SharedPath && entry.Workspace == "" &&
			slices.Equal(entry.Hosts, []p.Host{p.Codex, p.Pi, p.Antigravity})
	})
	if !shared {
		t.Fatalf("共享入口应保留三位实际读者 %+v", catalog.Installations)
	}
	var targets []p.Entry
	for _, checkout := range []p.Checkout{f.First, f.Second} {
		index := slices.IndexFunc(scan.Entries, func(entry p.Entry) bool {
			return entry.Name == "alpha" && entry.Workspace == checkout.Root &&
				entry.Dir == p.CanonicalPath(filepath.Join(string(checkout.Root), "alpha"))
		})
		if index < 0 || !slices.Contains(catalog.Checkouts, checkout) {
			t.Fatalf("缺少实际检出 %v，扫描问题 %v", checkout, scan.Issues)
		}
		targets = append(targets, scan.Entries[index])
	}
	first, second := targets[0], targets[1]
	if first.DirectoryID == "" || first.MarkdownID == "" || first.DirectoryID == second.DirectoryID ||
		first.MarkdownID == second.MarkdownID || first.DirectoryID == first.MarkdownID {
		t.Fatalf("应分别识别两份同名原件的目录及正文 %+v %+v", first, second)
	}
	markdown := filepath.Join(string(first.Dir), "SKILL.md")
	var cli []struct {
		Path string `json:"skill_md_path"`
	}
	err = json.Unmarshal([]byte(surfaceFile(t, filepath.Join(f.SearchDir, "index.json"))), &cli)
	if err != nil || len(cli) != 1 || cli[0].Path != markdown ||
		surfaceFile(t, f.CatalogPath) != "name\tdescription\tskill_md_path\nalpha\t隔离查找\t"+markdown+"\n" {
		t.Fatalf("两种索引应独立收录同一正文 %+v，%v", cli, err)
	}

	samples := f.SessionObservations(first)
	aliases := make(map[string]bool)
	results := make(map[p.SessionDimension]p.SessionResult)
	for _, sample := range samples {
		if sample.Scope.Workspace != first.Workspace || sample.Dir != first.Dir ||
			sample.DirectoryID != first.DirectoryID || sample.MarkdownID != first.MarkdownID ||
			sample.Dir == second.Dir || sample.Alias == "" || aliases[sample.Alias] {
			t.Fatalf("会话维度必须绑定独立会话和实际目标 %+v", sample)
		}
		aliases[sample.Alias] = true
		results[sample.Dimension] = sample.Result
	}
	want := map[p.SessionDimension]p.SessionResult{p.FirstRoundVisible: p.SessionYes, p.OnDemandFound: p.SessionNo, p.NativeInvoked: p.SessionUnknown}
	if !reflect.DeepEqual(results, want) || surfaceFile(t, f.RegistryPath) != before {
		t.Fatalf("三个会话维度应独立且读取保留登记，得到 %+v", results)
	}
	t.Logf("两份同名检出、共享三读者、停用前档位 %s、两种索引和会话维度 %+v", wantClaim.PreviousLevel, results)
}

func surfaceFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
