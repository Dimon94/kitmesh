package registry_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func exposureID(name string) p.SkillID {
	return p.SkillID{Source: "github.com/Owner/skills", RelativeDir: name}
}

const exposureClaims = `[
	{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"alpha","host":"codex","exposureLevel":"indexed","extension":18446744073709551610},
	{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"beta","host":"claude","exposureLevel":"direct"},
	{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"gamma","host":"claude","exposureLevel":"manualOnly","extension":{"keep":true}},
	{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"gamma","host":"pi","exposureLevel":"disabled"}]`

func exposureFixture(t *testing.T, claims, gamma string) (p.Locations, *registry.Registry, string) {
	t.Helper()
	l := testkit.New(t)
	raw := fmt.Sprintf(`{"schemaVersion":3,%s,"managedSkills":[
		{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"alpha","upstreamCheckoutCanonicalPath":"/checkout","directorySlug":"alpha"},
		{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"beta","upstreamCheckoutCanonicalPath":"/checkout","directorySlug":"beta"},
		{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"gamma","upstreamCheckoutCanonicalPath":"/checkout","directorySlug":"gamma"%s}
		],"visibilityClaims":%s,"indexModes":{"claude":"cliTop5"},"extension":{"keep":"root"}}`, common, gamma, claims)
	testkit.Write(t, registryPath(l), raw)
	r := registry.New(l)
	loadExposure(t, r)
	return l, r, raw
}

func loadExposure(t *testing.T, r *registry.Registry) p.Records {
	t.Helper()
	records, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func commitExposure(t *testing.T, r *registry.Registry, change registry.Change) p.Records {
	t.Helper()
	records, err := r.Commit(change)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func rejectExposure(t *testing.T, r *registry.Registry, change registry.Change) error {
	t.Helper()
	records, err := r.Commit(change)
	if err == nil || !reflect.DeepEqual(records, p.Records{}) {
		t.Fatalf("拒绝时返回了记录 %+v，错误 %v", records, err)
	}
	return err
}

func exposureExit(records p.Records, id p.SkillID, operation p.SurfaceOperation, hosts ...p.Host) p.ExitScope {
	scope := p.ExitScope{Operation: operation}
	for _, m := range records.Managed {
		if m.ID == id {
			scope.Managed = append(scope.Managed, m)
		}
	}
	for _, c := range records.Claims {
		if c.ID == id && (operation == p.ReleaseManagement || slices.Contains(hosts, c.Host)) {
			scope.Targets = append(scope.Targets, p.InstallTarget{Claim: c})
		}
	}
	return scope
}

func TestExposureClaimsS4S5S6S7(t *testing.T) {
	const links = `,"confirmedSharedLinks":[{"path":"/shared/gamma","device":1,"inode":12,"creationSeconds":123,"creationNanoseconds":456}], "extension":{"legacy":true}`
	l, r, raw := exposureFixture(t, exposureClaims, links)
	before := loadExposure(t, r)
	id := exposureID("gamma")
	scope := exposureExit(before, id, p.DisableExposure, p.Claude)
	scope.Withdraw = []p.ExitArtifact{{Host: p.Claude, Kind: p.ExitEntry, Path: "/managed/gamma"}}
	scope.Preserve = []p.ExitArtifact{{Host: p.Pi, Kind: p.ExitEntry, Path: "/shared/gamma"}}
	scope.IndexChanges = []p.IndexChange{{Host: p.Claude, Path: "/index", After: p.IndexSnapshot{
		Mode: p.IndexCatalog, Rows: []p.IndexRow{{Name: "alpha", Path: "/managed/alpha/SKILL.md"}},
	}}}
	result := p.Withdrawal{Verified: true, Items: []p.WithdrawalItem{
		{Host: p.Claude, Kind: p.ExitEntry, Path: "/managed/gamma", State: p.WithdrawalRemoved},
		{Host: p.Pi, Kind: p.ExitEntry, Path: "/shared/gamma", State: p.WithdrawalRemoved},
		{Host: p.Claude, Kind: p.ExitIndex, Path: "/index", State: p.WithdrawalRemoved},
	}}
	rejectExposure(t, r, registry.FinishExit(scope, result))
	result.Items[1].State = p.WithdrawalPreserved
	result.Items[2].State = p.WithdrawalAbsent
	rejectExposure(t, r, registry.FinishExit(scope, result))
	rejectExposure(t, r, registry.SetExposure([]p.Claim{{ID: id, Host: p.Claude, Level: p.Disabled}}))
	checkFile(t, registryPath(l), raw)

	sharedArtifact := result.Items[1]
	result.Items[2].State = p.WithdrawalRemoved
	commitExposure(t, r, registry.FinishExit(scope, result))
	current := commitExposure(t, r, registry.SetExposure([]p.Claim{
		{ID: id, Host: p.Codex, Level: p.Indexed},
		{ID: id, Host: p.Pi, Level: p.Unselected},
	}))
	want := append(slices.Clone(before.Claims[:2]),
		p.Claim{ID: id, Host: p.Claude, Level: p.Disabled, PreviousLevel: p.ManualOnly},
		before.Claims[3], p.Claim{ID: id, Host: p.Codex, Level: p.Indexed})
	if !slices.Equal(current.Claims, want) || !reflect.DeepEqual(current, loadExposure(t, registry.New(l))) ||
		!reflect.DeepEqual(current.Managed, before.Managed) {
		t.Fatalf("切换所选槽后得到 %+v", current)
	}
	if current.Claims[2].ResumeLevel() != p.ManualOnly || current.Claims[3].ResumeLevel() != p.Indexed {
		t.Fatalf("恢复档位错误 %+v", current.Claims)
	}

	for _, host := range []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity} {
		for _, level := range []p.ExposureLevel{p.Direct, p.Indexed, p.ManualOnly} {
			commitExposure(t, r, registry.SetExposure([]p.Claim{{ID: id, Host: host, Level: level}}))
		}
		scope := exposureExit(loadExposure(t, r), id, p.DisableExposure, host)
		commitExposure(t, r, registry.FinishExit(scope, p.Withdrawal{Verified: true}))
		slot := slices.IndexFunc(loadExposure(t, registry.New(l)).Claims, func(c p.Claim) bool { return c.ID == id && c.Host == host })
		claim := loadExposure(t, registry.New(l)).Claims[slot]
		if claim.Level != p.Disabled || claim.PreviousLevel != p.ManualOnly {
			t.Fatalf("%s 停用档位错误 %+v", host, claim)
		}
		claim.Level, claim.PreviousLevel = claim.ResumeLevel(), p.Unselected
		current = commitExposure(t, r, registry.SetExposure([]p.Claim{claim}))
		if got := loadExposure(t, registry.New(l)).Claims[slot]; got != claim {
			t.Fatalf("%s 恢复后得到 %+v", host, got)
		}
	}
	scope = exposureExit(current, id, p.DisableExposure, p.Claude, p.Codex, p.Pi, p.Antigravity)
	current = commitExposure(t, r, registry.FinishExit(scope, p.Withdrawal{Verified: true}))
	if len(current.Managed) != 3 || slices.ContainsFunc(current.Claims[2:], func(c p.Claim) bool { return c.Level != p.Disabled }) {
		t.Fatalf("全停未保留接管和停用槽 %+v", current)
	}
	got, err := os.ReadFile(registryPath(l))
	if err != nil || !strings.Contains(string(got), `"extension":{"keep":true}`) || !strings.Contains(string(got), `"extension":{"legacy":true}`) {
		t.Fatalf("改档未保留扩展，读取错误 %v", err)
	}

	scope = exposureExit(current, id, p.ReleaseManagement)
	scope.Preserve = []p.ExitArtifact{{Host: sharedArtifact.Host, Kind: sharedArtifact.Kind, Path: sharedArtifact.Path}}
	current = commitExposure(t, r, registry.FinishExit(scope, p.Withdrawal{Verified: true, Items: []p.WithdrawalItem{sharedArtifact}}))
	if !slices.Equal(current.Claims, before.Claims[:2]) || !reflect.DeepEqual(current.Managed, before.Managed[:2]) ||
		!reflect.DeepEqual(current.Mappings, before.Mappings) || !reflect.DeepEqual(current.Observations, before.Observations) ||
		!reflect.DeepEqual(current, loadExposure(t, registry.New(l))) {
		t.Fatalf("解除改变了其他记录或保留了目标 %+v", current)
	}
}

func TestExposureRegistryOnlyS8S26(t *testing.T) {
	for _, scenario := range []string{"全停解除", "无主张", "启用槽", "重复锚点", "残留入口", "静态索引行", "命令索引行", "待撤规则", "待交接", "缺少核实", "登记受限"} {
		t.Run(scenario, func(t *testing.T) {
			l := testkit.New(t)
			lost := filepath.Join(l.Home, "lost")
			id := p.SkillID{Source: p.SourceKey(lost)}
			anchor := fmt.Sprintf(`{"canonicalPath":%q,"asFoundPath":%q,"localSkillDirectory":{"volume":1,"inode":2,"created":3}}`, lost, lost)
			roots, claims, links := anchor, fmt.Sprintf(`{"skillSourceKey":%q,"repositoryRelativePath":"","host":"claude","exposureLevel":"disabled","previousLevel":"indexed"}`, lost), ""
			switch scenario {
			case "无主张":
				claims = ""
			case "启用槽":
				claims = strings.Replace(claims, `"disabled","previousLevel":"indexed"`, `"indexed"`, 1)
			case "重复锚点":
				roots += "," + strings.ReplaceAll(anchor, fmt.Sprintf("%q", lost), fmt.Sprintf("%q", filepath.Join(l.Home, "alias")))
			case "待交接":
				links = `,"confirmedSharedLinks":[{"path":"/shared/lost","device":1,"inode":12,"creationSeconds":123,"creationNanoseconds":456}]`
			}
			raw := fmt.Sprintf(`{"schemaVersion":3,"projectScanRoots":[%s],"sourceMappings":{},"checkoutObservations":{},"managedSkills":[{"skillSourceKey":%q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%q,"directorySlug":"lost"%s}],"visibilityClaims":[%s]}`, roots, lost, lost, links, claims)
			path := registryPath(l)
			testkit.Write(t, path, raw)
			r := registry.New(l)
			before := loadExposure(t, r)
			scope := exposureExit(before, id, p.ReleaseManagement)
			scope.RegistryOnly = &before.Originals[0]
			result := p.Withdrawal{Verified: true}
			switch scenario {
			case "残留入口", "待撤规则":
				kind := p.ExitEntry
				if scenario == "待撤规则" {
					kind = p.ExitRule
				}
				scope.Withdraw = []p.ExitArtifact{{Host: p.Claude, Kind: kind, Path: "/leftover"}}
				result.Items = []p.WithdrawalItem{{Host: p.Claude, Kind: kind, Path: "/leftover", State: p.WithdrawalRemoved}}
			case "静态索引行", "命令索引行":
				mode := p.IndexCatalog
				if scenario == "命令索引行" {
					mode = p.IndexCLITop5
				}
				scope.IndexChanges = []p.IndexChange{{Host: p.Codex, Path: "/index", Before: p.IndexSnapshot{Mode: mode, Rows: []p.IndexRow{{Path: lost}}}}}
				result.Items = []p.WithdrawalItem{{Host: p.Codex, Kind: p.ExitIndex, Path: "/index", State: p.WithdrawalRemoved}}
			case "缺少核实":
				result.Verified = false
			case "登记受限":
				raw = `{"schemaVersion":4}`
				testkit.Write(t, path, raw)
				if records, err := r.Load(); err == nil || records.SchemaVersion != 0 {
					t.Fatalf("受限登记发布了用法依据 %+v %v", records, err)
				}
			}
			change := registry.FinishExit(scope, result)
			if scenario != "全停解除" {
				rejectExposure(t, r, change)
				checkOnlyRegistry(t, path, raw)
				return
			}
			if len(before.Managed) != 1 || len(before.Claims) != 1 || before.Claims[0].Level != p.Disabled {
				t.Fatalf("全停仍须保留用法槽 %+v", before)
			}
			after := commitExposure(t, r, change)
			if len(after.Managed) != 0 || len(after.Claims) != 0 || !reflect.DeepEqual(after.Originals, before.Originals) ||
				!reflect.DeepEqual(after, loadExposure(t, registry.New(l))) {
				t.Fatalf("末项解除结果 %+v", after)
			}
		})
	}
}

func TestExposureWithdrawalS9(t *testing.T) {
	for _, state := range []p.WithdrawalState{p.WithdrawalNotExecuted, p.WithdrawalFailed, p.WithdrawalAbsent} {
		t.Run(string(state), func(t *testing.T) {
			l, r, raw := exposureFixture(t, exposureClaims, "")
			scope := exposureExit(loadExposure(t, r), exposureID("gamma"), p.DisableExposure, p.Claude)
			scope.Withdraw = []p.ExitArtifact{{Host: p.Claude, Kind: p.ExitEntry, Path: "/managed/gamma"}}
			scope.IndexChanges = []p.IndexChange{{Host: p.Claude, Path: "/index"}}
			result := p.Withdrawal{Verified: true, Items: []p.WithdrawalItem{
				{Host: p.Claude, Kind: p.ExitEntry, Path: "/managed/gamma", State: state},
				{Host: p.Claude, Kind: p.ExitIndex, Path: "/index", State: p.WithdrawalRemoved},
			}}
			if state == p.WithdrawalAbsent {
				external := strings.Replace(raw, `"extension":{"keep":"root"}`, `"extension":{"keep":"external"}`, 1)
				testkit.Write(t, registryPath(l), external)
				raw = external
			}
			err := rejectExposure(t, r, registry.FinishExit(scope, result))
			if state == p.WithdrawalAbsent {
				var failure *registry.CommitError
				if !errors.As(err, &failure) || failure.Reason != registry.ExternallyModified {
					t.Fatal(err)
				}
			}
			got := loadExposure(t, r)
			if got.Claims[2].Level != p.ManualOnly {
				t.Fatalf("重读发布了拟议停用 %+v", got.Claims)
			}
			checkOnlyRegistry(t, registryPath(l), raw)
		})
	}
}

func TestExposureProjectsAndModeS10S11S14(t *testing.T) {
	l, r, _ := exposureFixture(t, exposureClaims, "")
	before := loadExposure(t, r)
	a := p.ProjectClaim{Path: "/A/.agents/skills/gamma", Host: p.Pi, Level: p.Indexed}
	b := p.ProjectClaim{Path: "/B/.agents/skills/gamma", Host: p.Pi, Level: p.ManualOnly}
	c := p.ProjectClaim{Path: a.Path, Host: p.Codex, Level: p.Disabled}
	commitExposure(t, r, registry.SetProjectExposure([]p.ProjectClaim{a, b, c}))
	for _, level := range []p.ExposureLevel{p.ManualOnly, p.Disabled, p.Direct} {
		a.Level = level
		commitExposure(t, r, registry.SetProjectExposure([]p.ProjectClaim{a}))
	}
	got := loadExposure(t, registry.New(l))
	if !slices.Equal(got.ProjectClaims, []p.ProjectClaim{b, c}) || !slices.Equal(got.Claims, before.Claims) {
		t.Fatalf("恢复 A 后读回 %+v", got)
	}
	path := registryPath(l)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []p.ProjectClaim{
		{Path: a.Path, Host: p.Codex, Level: p.Indexed},
		{Path: a.Path, Host: p.Codex, Level: p.ManualOnly},
		{Path: a.Path, Host: p.Claude, Level: p.Disabled},
		{Path: a.Path, Host: p.Antigravity, Level: p.Direct},
	} {
		err := rejectExposure(t, r, registry.SetProjectExposure([]p.ProjectClaim{b, invalid}))
		if !strings.Contains(err.Error(), invalid.Host.ProjectSupport().Rejection(invalid.Level)) {
			t.Fatalf("拒绝原因与宿主不一致 %v", err)
		}
		checkFile(t, path, string(raw))
	}

	commitExposure(t, r, registry.SetIndexMode(p.Codex, p.IndexCLITop5))
	scope := exposureExit(loadExposure(t, r), exposureID("alpha"), p.DisableExposure, p.Codex)
	commitExposure(t, r, registry.FinishExit(scope, p.Withdrawal{Verified: true}))
	r = registry.New(l)
	got = loadExposure(t, r)
	if got.IndexModes[p.Codex] != p.IndexCLITop5 || slices.ContainsFunc(got.Claims, func(c p.Claim) bool { return c.Host == p.Codex && c.Level == p.Indexed }) {
		t.Fatalf("Codex 零按需后读回 %+v", got)
	}
	got = commitExposure(t, r, registry.SetExposure([]p.Claim{{ID: exposureID("gamma"), Host: p.Codex, Level: p.Indexed}}))
	if got.IndexModes[p.Codex] != p.IndexCLITop5 {
		t.Fatal(got.IndexModes)
	}
	commitExposure(t, r, registry.SetIndexMode(p.Codex, p.IndexCatalog))
	got = loadExposure(t, registry.New(l))
	if got.IndexModes[p.Codex] != p.IndexCatalog || got.IndexModes[p.Claude] != p.IndexCLITop5 {
		t.Fatal(got.IndexModes)
	}
}

func TestExposureMigrationS16(t *testing.T) {
	project := p.ProjectClaim{Path: "/A/skills/alpha", Host: p.Pi, Level: p.ManualOnly}
	for _, version := range []int{0, 1, 2} {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			l := testkit.New(t)
			path := registryPath(l)
			if version != 0 {
				extra := `,"extension":{"keep":18446744073709551610}`
				if version == 2 {
					extra += `,"visibilityClaims":[{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"alpha","host":"claude","exposureLevel":"explicitOnly","extension":true}]`
				}
				testkit.Write(t, path, fmt.Sprintf("{\"schemaVersion\":%d,%s%s}\n", version, common, extra))
			}
			r := registry.New(l)
			before := loadExposure(t, r)
			defaultProject := project
			defaultProject.Level = p.Direct
			commitExposure(t, r, registry.SetProjectExposure([]p.ProjectClaim{defaultProject}))
			commitExposure(t, r, registry.SetIndexMode(p.Codex, p.IndexCatalog))
			if got := loadExposure(t, r); got.SchemaVersion != version {
				t.Fatalf("缺省选择升级了旧档 %+v", got)
			}
			var preserved, raw string
			if version != 0 {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				raw = string(data)
				preserved = r.MigrationPath(version)
				if _, err := os.Stat(preserved); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("尚未升级已留存 %v", err)
				}
			}
			if version == 2 {
				commitExposure(t, r, registry.SetIndexMode(p.Codex, p.IndexCLITop5))
			}
			commitExposure(t, r, registry.SetProjectExposure([]p.ProjectClaim{project}))
			observation := before.Observations["/checkout"]
			if version == 0 {
				observation = p.Observation{CheckoutRoot: "/checkout", CommonDirID: "git-dir", NormalizedRemoteURL: "github.com/Owner/repo", Branch: "main", UpstreamRef: "origin/main"}
			}
			observation.CompletedAt = time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
			commitExposure(t, r, registry.PutObservation(observation))
			got := loadExposure(t, registry.New(l))
			if got.SchemaVersion != 3 || !slices.Equal(got.ProjectClaims, []p.ProjectClaim{project}) ||
				!slices.Equal(got.Claims, before.Claims) || got.Observations["/checkout"] != observation {
				t.Fatalf("迁移及交错增量读回 %+v", got)
			}
			copies, err := filepath.Glob(filepath.Join(filepath.Dir(path), "registry.v*.pre-migration-*.json"))
			if err != nil || version == 0 && len(copies) != 0 || version != 0 && !slices.Equal(copies, []string{preserved}) {
				t.Fatalf("留存文件 %v %v", copies, err)
			}
			if version != 0 {
				checkFile(t, preserved, raw)
				data, err := os.ReadFile(path)
				if err != nil || !strings.Contains(string(data), `"extension":{"keep":18446744073709551610}`) {
					t.Fatalf("未保留旧档扩展 %v", err)
				}
			}
		})
	}
}
