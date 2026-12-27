package testkit_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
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
	shared := slices.IndexFunc(catalog.Installations, func(entry p.Installation) bool {
		return entry.AsFound == f.SharedPath && entry.Workspace == "" &&
			slices.Equal(entry.Hosts, []p.Host{p.Codex, p.Pi, p.Antigravity})
	})
	if shared < 0 {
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
	checkSurfaceImpact(t, f, catalog.Installations[shared], first, second)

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

func checkSurfaceImpact(t *testing.T, f testkit.SurfaceFixture, shared p.Installation, first, second p.Entry) {
	t.Helper()
	claim := p.Claim{Host: p.Pi, ID: p.SkillID{Source: f.First.Source, RelativeDir: "alpha"}, Level: p.Indexed}
	selected := p.InstallTarget{
		Claim: claim, Root: f.First.Root, SelectedEntry: first, Path: first.AsFound,
		Preserved:  []p.Installation{shared},
		Candidates: []p.SourceCandidate{{ID: claim.ID, Checkout: &f.Second}},
	}
	unselected := p.InstallTarget{Claim: claim, Root: f.Second.Root, SelectedEntry: second, Path: second.AsFound}
	row := p.IndexRow{Name: "alpha", Path: filepath.Join(string(first.Dir), "SKILL.md")}
	indexChange := p.IndexChange{
		Host: p.Pi, Path: filepath.Dir(f.CatalogPath),
		Before: p.IndexSnapshot{Mode: p.IndexCatalog, Rows: []p.IndexRow{row}},
		After:  p.IndexSnapshot{Mode: p.IndexCatalog, Rows: []p.IndexRow{}},
	}
	retained := p.ExitArtifact{Host: p.Pi, Kind: p.ExitEntry, Path: shared.AsFound}
	impact := p.Impact{
		Operation: p.DisableExposure, Scope: p.SurfaceScope{Host: p.Pi, Workspace: first.Workspace},
		Skipped: []p.Readback{{
			Target: unselected, Entry: p.VerificationNotExecuted,
			Issues: []p.Issue{{Path: unselected.Path, Reason: "请从该工作区重新选择"}},
		}},
		Exit: &p.ExitScope{
			Operation: p.DisableExposure, Targets: []p.InstallTarget{selected},
			IndexChanges: []p.IndexChange{indexChange}, Preserve: []p.ExitArtifact{retained},
		},
	}
	target := impact.Exit.Targets[0]
	if target.SelectedEntry.Workspace != impact.Scope.Workspace || target.Root == impact.Skipped[0].Target.Root ||
		target.Claim.ID != impact.Skipped[0].Target.Claim.ID ||
		target.Preserved[0].AsFound != impact.Exit.Preserve[0].Path || target.Candidates[0].Checkout.Root != f.Second.Root ||
		len(impact.Exit.Withdraw) != 0 || impact.Skipped[0].Entry == p.Verified || len(impact.Exit.IndexChanges[0].Before.Rows) != 1 {
		t.Fatalf("退出披露混入未授权的同名位置或共享读者 %+v", impact)
	}
}

func TestSurfaceInstallHandoff(t *testing.T) {
	locations := testkit.New(t)
	testkit.SourceHosts(t, locations, "antigravity", "pi")
	blocker := filepath.Join(locations.Home, ".pi")
	testkit.Write(t, blocker, "占位")
	var options p.InstallOptions = hostprofile.InstallOptions
	available, blocked := options(locations)
	if len(available) != 1 || available[0].Host != p.Antigravity ||
		len(blocked) != 1 || blocked[0].Host != p.Pi || blocked[0].Path != blocker || blocked[0].Reason == "" ||
		!reflect.DeepEqual(available, hostprofile.Available(locations)) {
		t.Fatalf("可选与阻断宿主应分列 %+v %+v", available, blocked)
	}

	dir := filepath.Join(locations.Home, "original")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: original\ndescription: 隔离原件\n---\n正文\n")
	testkit.Write(t, filepath.Join(dir, "resource.txt"), "隔离资源")
	original, err := discovery.OriginalAt(p.CanonicalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	item := p.Registration{Original: original, Install: &p.FirstInstall{
		ID: p.SkillID{Source: p.SourceKey(original.Path)}, Root: original.Path, Slug: "original",
		Targets: map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed},
	}}
	projector := projection.New(locations, "")
	var preview p.PreviewInstallation = projector.PreviewInstallation
	impact, err := preview([]p.Registration{item}, p.Catalog{}, p.Records{})
	if err != nil || len(impact.Targets) != 1 {
		t.Fatalf("首装预览未返回唯一目标 %+v，%v", impact, err)
	}
	target := impact.Targets[0]
	if !slices.Contains(target.Work.EntryFiles, filepath.Join(target.Path, "resource.txt")) ||
		!slices.Contains(target.Work.IndexFiles, filepath.Join(target.IndexPath, "catalog.tsv")) ||
		!target.Work.AddIndexRow || !target.Work.AppendRule {
		t.Fatalf("首装预览未携带逐目标 Work %+v", target.Work)
	}

	var inspect p.InspectInstallation = projector.InspectInstallation
	readback := inspect(target)
	if readback.Entry != p.VerificationFailed || readback.Index != p.VerificationFailed || readback.Rule != p.VerificationFailed ||
		len(readback.Issues) != 3 || !reflect.DeepEqual(readback.Target.Work, target.Work) {
		t.Fatalf("未执行的首装应分别读回缺项 %+v", readback)
	}
	for _, path := range []string{target.Path, target.IndexPath, target.RulePath} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("预览和磁盘读回应保留缺项 %s，得到 %v", path, err)
		}
	}
	t.Log("可选与阻断分列，首装 Work 原样进入读回，三个缺项无写入")
}

func surfaceFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
