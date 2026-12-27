package registry_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

const originalText = "---\nname: demo\ndescription: isolated original\n---\n# Demo\n"

func originalAt(t *testing.T, path string) p.Original {
	t.Helper()
	o, err := discovery.OriginalAt(p.CanonicalPath(path))
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func localInstall(o p.Original, targets map[p.Host]p.ExposureLevel) p.Registration {
	return p.Registration{Original: o, Install: &p.FirstInstall{
		ID: p.SkillID{Source: p.SourceKey(o.Path)}, Root: o.Path, Slug: filepath.Base(string(o.Path)), Targets: targets,
	}}
}

func migrationCopies(t *testing.T, l p.Locations, want ...string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(registryPath(l)), "registry.v*.pre-migration-*.json"))
	if err != nil || len(paths) != len(want) {
		t.Fatalf("迁移前文件数不符，路径 %v，错误 %v", paths, err)
	}
	for i, path := range paths {
		checkFile(t, path, want[i])
		t.Logf("保留迁移前原字节 %s", path)
	}
}

func TestRegisterOriginalsS4S11(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%t", batch), func(t *testing.T) {
			l := testkit.New(t)
			root := filepath.Join(filepath.Dir(registryPath(l)), "Sources", "97FC440B-5760-45BC-B13D-EC43B70090B3")
			source := p.SourceKey("github.com/Owner/repo")
			var selected []p.Registration
			for _, slug := range []string{"one", "two", "three"} {
				testkit.Write(t, filepath.Join(root, slug, "SKILL.md"), originalText)
				testkit.Write(t, filepath.Join(root, slug, "asset"), slug)
			}
			testkit.Repository(t, root, "https://"+string(source)+".git")
			for _, slug := range []string{"one", "two", "three"} {
				selected = append(selected, p.Registration{Original: originalAt(t, filepath.Join(root, slug)), Install: &p.FirstInstall{
					ID: p.SkillID{Source: source, RelativeDir: slug}, Root: p.CanonicalPath(root), Slug: slug,
					Targets: map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Indexed},
				}})
			}
			r := registry.New(l)
			load(t, r)
			var wantOriginals []p.Original
			var wantClaims []p.Claim
			var wantManaged []p.ManagedSkill
			installed := selected
			if !batch {
				for _, choice := range selected[:2] {
					wantOriginals = append(wantOriginals, choice.Original)
				}
				commit(t, r, registry.RegisterOriginals([]p.Registration{
					{Original: selected[0].Original}, {Original: selected[1].Original},
				}))
				first := load(t, registry.New(l))
				if first.SchemaVersion != 3 || !reflect.DeepEqual(first.Originals, wantOriginals) ||
					len(first.Managed)+len(first.Claims)+len(first.IndexModes)+len(first.ProjectRoots) != 0 {
					t.Fatalf("仅入库结果不符 %+v", first)
				}
				installed = selected[:1]
				installed[0].Install.Targets = map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
			}
			for _, choice := range installed {
				if batch {
					wantOriginals = append(wantOriginals, choice.Original)
				}
				i := choice.Install
				wantManaged = append(wantManaged, p.ManagedSkill{ID: i.ID, CheckoutRoot: i.Root, DirectorySlug: i.Slug})
				for _, host := range []p.Host{p.Claude, p.Codex} {
					if level, ok := i.Targets[host]; ok {
						wantClaims = append(wantClaims, p.Claim{ID: i.ID, Host: host, Level: level})
					}
				}
			}
			got := commit(t, r, registry.RegisterOriginals(installed))
			reopened := load(t, registry.New(l))
			if !reflect.DeepEqual(got, reopened) || got.SchemaVersion != 3 || !reflect.DeepEqual(got.Originals, wantOriginals) ||
				!reflect.DeepEqual(got.Managed, wantManaged) || !reflect.DeepEqual(got.Claims, wantClaims) || len(got.IndexModes) != 0 {
				t.Fatalf("首装读回不符 %+v", got)
			}
			if !batch {
				otherRoot := filepath.Join(filepath.Dir(root), "C157598A-E824-42A3-96DD-26028B0325B4")
				other := filepath.Join(otherRoot, "one")
				testkit.Write(t, filepath.Join(other, "SKILL.md"), originalText)
				testkit.Repository(t, otherRoot, "https://"+string(source)+".git")
				install := *installed[0].Install
				install.Root = p.CanonicalPath(otherRoot)
				install.Targets = map[p.Host]p.ExposureLevel{p.Claude: p.Direct}
				rejected(t, r, registry.RegisterOriginals([]p.Registration{{Original: originalAt(t, other), Install: &install}}), "已关联其他安装根")
				if got := load(t, registry.New(l)); !reflect.DeepEqual(got, reopened) {
					t.Fatalf("换根失败后登记发生变化 %+v", got)
				}
			}
			checkFile(t, filepath.Join(root, "three", "asset"), "three")
			migrationCopies(t, l)
			t.Logf("重开得到 v%d，%d 条原件、%d 条受管记录、%d 个目标", got.SchemaVersion, len(got.Originals), len(got.Managed), len(got.Claims))
		})
	}
}

func TestRegisterOriginalsS5(t *testing.T) {
	l := testkit.New(t)
	dir, alias := filepath.Join(l.Home, "original"), filepath.Join(l.Home, "alias")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), originalText)
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	original := originalAt(t, dir)
	r := registry.New(l)
	load(t, r)
	commit(t, r, registry.RegisterOriginals([]p.Registration{{Original: original}}))
	raw := disk(t, l)
	commit(t, r, registry.RegisterOriginals([]p.Registration{{Original: originalAt(t, alias)}}))
	checkFile(t, registryPath(l), raw)
	reopened := load(t, registry.New(l))
	scan := discovery.Scan(nil, reopened.Originals)
	if !reflect.DeepEqual(reopened.Originals, []p.Original{original}) || scan.Outcome != p.Complete ||
		len(scan.Entries) != 1 || scan.Entries[0].Dir != original.Path {
		t.Fatalf("重开未找到同一原件 %+v，%+v", reopened.Originals, scan)
	}
	choice := localInstall(original, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	got := commit(t, r, registry.RegisterOriginals([]p.Registration{choice}))
	if len(got.Originals) != 1 || len(got.Managed) != 1 || got.Managed[0].CheckoutRoot != original.Path ||
		len(got.Claims) != 1 || got.Claims[0].ID != choice.Install.ID {
		t.Fatalf("从本机原件首装不符 %+v", got)
	}
	manual := project(t, l, filepath.Join(l.Home, "project"))
	commit(t, r, registry.AddProject(manual))
	testkit.Write(t, filepath.Join(string(manual.Path), "SKILL.md"), originalText)
	raw = disk(t, l)
	rejected(t, r, registry.RegisterOriginals([]p.Registration{{Original: originalAt(t, string(manual.Path))}}), "项目根")
	if err := os.Rename(dir, dir+"-saved"); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), originalText)
	rejected(t, r, registry.RegisterOriginals([]p.Registration{{Original: originalAt(t, dir)}}), "与登记的原件不符")
	checkFile(t, registryPath(l), raw)
	t.Logf("别名重开仅定位 %s，替换路径和项目根均被拒绝", original.Path)
}

const legacyLevels = `[
 {"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"a","host":"claude","exposureLevel":"nameOnly","extension":{"counter":18446744073709551610}},
 {"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"b","host":"claude","exposureLevel":"fullyExposed"},
 {"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"c","host":"codex","exposureLevel":"explicitOnly"},
 {"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"d","host":"codex","exposureLevel":"fullyDisabled"}
]`

func TestFirstInstallMigratesS10(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			l := testkit.New(t)
			oldLocal, selected := filepath.Join(l.Home, "old-local"), filepath.Join(l.Home, "selected")
			for _, dir := range []string{oldLocal, selected} {
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), originalText)
			}
			old := originalAt(t, oldLocal)
			priorRoot := fmt.Sprintf(`{"canonicalPath":%q,"asFoundPath":%q,"localSkillDirectory":{"volume":%d,"inode":%d,"created":%v,"extension":true}}`,
				old.Path, old.AsFound, old.Anchor.Volume, old.Anchor.Inode, old.Anchor.Created)
			roots := strings.Replace(common, `"asFoundPath":"/alias"}]`, `"asFoundPath":"/alias"},`+priorRoot+`,{"canonicalPath":"/project2","asFoundPath":"/project2"}]`, 1)
			extra := `,"extension":{"big":18446744073709551610},"indexModes":{"pi":"cliTop5"}`
			if version == 2 {
				extra += `,"visibilityClaims":` + legacyLevels
			}
			testkit.Write(t, registryPath(l), fmt.Sprintf(`{"schemaVersion":%d,%s%s}`, version, roots, extra))
			r := registry.New(l)
			before := load(t, r)
			o := originalAt(t, selected)
			only := registry.RegisterOriginals([]p.Registration{{Original: o}})
			temporary := project(t, l, filepath.Join(l.Home, "temporary"))
			keeping := project(t, l, filepath.Join(l.Home, "keeping"))
			observation := before.Observations["/checkout"]
			observation.CompletedAt = observation.CompletedAt.Add(time.Hour)
			observation.RemoteTipSHA = "def012"
			mapping := p.SkillID{Source: "github.com/Owner/new", RelativeDir: "selected"}
			for _, change := range []registry.Change{registry.AddProject(temporary), only, registry.PutObservation(observation),
				registry.AddMapping("/new-copy", mapping), registry.AddProject(keeping), registry.RemoveProject(temporary.Path)} {
				if got := commit(t, r, change); got.SchemaVersion != version {
					t.Fatalf("普通增量升级了 v%d %+v", version, got)
				}
			}
			prior := disk(t, l)
			before = load(t, registry.New(l))
			migrationCopies(t, l)
			if before.SchemaVersion != version || !reflect.DeepEqual(before.Originals, []p.Original{old, o}) ||
				before.Observations["/checkout"] != observation || before.Mappings["/new-copy"] != mapping {
				t.Fatalf("升级前旧版重开不符 %+v", before)
			}
			choice := localInstall(o, map[p.Host]p.ExposureLevel{p.Pi: p.Indexed})
			got := commit(t, r, registry.RegisterOriginals([]p.Registration{choice}))
			want := before
			want.SchemaVersion = 3
			want.IndexModes = map[p.Host]string{p.Pi: "cliTop5"}
			want.Managed = []p.ManagedSkill{{ID: choice.Install.ID, CheckoutRoot: o.Path, DirectorySlug: "selected"}}
			want.Claims = append(want.Claims, p.Claim{ID: choice.Install.ID, Host: p.Pi, Level: p.Indexed})
			if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(got, load(t, registry.New(l))) {
				t.Fatalf("迁移读回不符\n实际 %+v\n预期 %+v", got, want)
			}
			var previous, current map[string]jsontext.Value
			if err := json.Unmarshal([]byte(prior), &previous); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(disk(t, l)), &current); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"projectScanRoots", "sourceMappings", "checkoutObservations", "extension", "indexModes"} {
				if string(previous[key]) != string(current[key]) {
					t.Fatalf("未涉字段 %s 变化\n升级前 %s\n升级后 %s", key, previous[key], current[key])
				}
			}
			if version == 2 {
				var oldClaims, newClaims []map[string]jsontext.Value
				if err := errors.Join(json.Unmarshal(previous["visibilityClaims"], &oldClaims), json.Unmarshal(current["visibilityClaims"], &newClaims)); err != nil {
					t.Fatal(err)
				}
				for i, level := range []string{`"indexed"`, `"direct"`, `"manualOnly"`, `"disabled"`} {
					oldClaims[i]["exposureLevel"] = jsontext.Value(level)
					if !reflect.DeepEqual(newClaims[i], oldClaims[i]) {
						t.Fatalf("v2 主张 %d 转换不符 %+v", i, newClaims[i])
					}
				}
			}
			migrationCopies(t, l, prior)
			t.Logf("从 v%d 直接读回 v3，本批新增 1 条受管记录，主张共 %d 条", version, len(got.Claims))
		})
	}
}

func TestFirstInstallS10Restricted(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		reason    registry.Reason
	}{
		{"pi", `{"schemaVersion":2,` + common + `,"visibilityClaims":[{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"","host":"pi","exposureLevel":"fullyDisabled"}]}`, registry.Corrupt},
		{"codex", `{"schemaVersion":2,` + common + `,"visibilityClaims":[{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"","host":"codex","exposureLevel":"nameOnly"}]}`, registry.Corrupt},
		{"future", `{"schemaVersion":4,` + common + `}`, registry.FutureVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.Write(t, registryPath(l), tc.raw)
			r := registry.New(l)
			restricted(t, r, tc.reason)
			dir := filepath.Join(l.Home, "original")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), originalText)
			choice := localInstall(originalAt(t, dir), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			rejected(t, r, registry.RegisterOriginals([]p.Registration{choice}), "重新读取")
			checkOnlyRegistry(t, registryPath(l), tc.raw)
		})
	}
}

func TestFirstInstallS13KeepsOriginalClaim(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(l.Home, "original")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), originalText)
	o := originalAt(t, dir)
	id := p.SkillID{Source: p.SourceKey(dir)}
	newManaged := fmt.Sprintf(`{"skillSourceKey":%[1]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,
		"directorySlug":"original","githubUpstream":{"repository":"Owner/repo","file":"SKILL.md","revision":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"historical":true,"matchesContent":true,"extension":"keep"},"extension":{"keep":true}}`, dir)
	claims := fmt.Sprintf(`[
		{"skillSourceKey":%[1]q,"repositoryRelativePath":"","host":"claude","exposureLevel":"manualOnly","extension":"keep"},
		{"skillSourceKey":%[1]q,"repositoryRelativePath":"","host":"codex","exposureLevel":"disabled","previousLevel":"direct"},
		{"skillSourceKey":%[1]q,"repositoryRelativePath":"","host":"pi","exposureLevel":"indexed"}]`, dir)
	raw := fmt.Sprintf(`{"schemaVersion":3,"projectScanRoots":[{"canonicalPath":%[1]q,"asFoundPath":%[1]q,
		"localSkillDirectory":{"volume":%[2]d,"inode":%[3]d,"created":%[4]v}}],
		"sourceMappings":{},"checkoutObservations":{},"managedSkills":[%[5]s],"visibilityClaims":%[6]s,"indexModes":{"codex":"catalog"}}`,
		dir, o.Anchor.Volume, o.Anchor.Inode, o.Anchor.Created, newManaged, claims)
	testkit.Write(t, registryPath(l), raw)
	r := registry.New(l)
	before := load(t, r)
	approve := localInstall(o, map[p.Host]p.ExposureLevel{p.Pi: p.Indexed})
	if got := commit(t, r, registry.RegisterOriginals([]p.Registration{approve})); !reflect.DeepEqual(got, before) {
		t.Fatalf("重复首装修改了原主张 %+v", got)
	}
	for _, tc := range []struct {
		host  p.Host
		level p.ExposureLevel
	}{
		{p.Pi, p.ManualOnly},
		{p.Codex, p.Direct},
		{p.Pi, p.Disabled},
	} {
		choice := localInstall(o, map[p.Host]p.ExposureLevel{tc.host: tc.level})
		rejected(t, r, registry.RegisterOriginals([]p.Registration{choice}), "目标")
	}
	approve.Install.Root = p.CanonicalPath(filepath.Join(l.Home, "other"))
	rejected(t, r, registry.RegisterOriginals([]p.Registration{approve}), "安装根不一致")
	approve.Install.Root = o.Path
	approve.Install.Slug = "other"
	rejected(t, r, registry.RegisterOriginals([]p.Registration{approve}), "其他安装根或目录名")
	checkFile(t, registryPath(l), raw)

	choice := localInstall(o, map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct, p.Pi: p.Indexed})
	got := commit(t, r, registry.RegisterOriginals([]p.Registration{choice}))
	before.Claims = append(before.Claims, p.Claim{ID: id, Host: p.Antigravity, Level: p.Direct})
	if !reflect.DeepEqual(got, before) || !reflect.DeepEqual(got, load(t, registry.New(l))) {
		t.Fatalf("新增目标覆盖了其他记录 %+v", got)
	}
	wantClaims := strings.TrimSuffix(claims, "]") + fmt.Sprintf(`,{"skillSourceKey":%q,"repositoryRelativePath":"","host":"antigravity","exposureLevel":"direct"}]`, dir)
	checkDocument(t, l, strings.Replace(raw, claims, wantClaims, 1))
	migrationCopies(t, l)
	t.Log("同档补齐零写，拒绝改档、启用、停用、改根和改目录名，保留 previousLevel、上游与扩展")
}

func TestFirstInstallRejectsLegacyClaimWithoutManagedRoot(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(l.Home, "original")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), originalText)
	raw := fmt.Sprintf(`{"schemaVersion":2,%s,"visibilityClaims":[{"skillSourceKey":%q,"repositoryRelativePath":"","host":"claude","exposureLevel":"nameOnly"}]}`, common, dir)
	testkit.Write(t, registryPath(l), raw)
	r := registry.New(l)
	load(t, r)
	choice := localInstall(originalAt(t, dir), map[p.Host]p.ExposureLevel{p.Claude: p.Indexed})
	rejected(t, r, registry.RegisterOriginals([]p.Registration{choice}), "缺少匹配的首装授权")
	checkOnlyRegistry(t, registryPath(l), raw)
}
