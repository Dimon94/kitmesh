package registry_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// exposureHome 写入两份受管原件：demo 有三宿主主张，other 只有 Antigravity。
func exposureHome(t *testing.T) (p.Locations, string, string, string) {
	t.Helper()
	l := testkit.New(t)
	demo, other := filepath.Join(l.Home, "demo"), filepath.Join(l.Home, "other")
	for _, dir := range []string{demo, other} {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), originalText)
	}
	root := func(dir string) string {
		o := originalAt(t, dir)
		return fmt.Sprintf(`{"canonicalPath":%q,"asFoundPath":%q,"localSkillDirectory":{"volume":%d,"inode":%d,"created":%v}}`,
			o.Path, o.AsFound, o.Anchor.Volume, o.Anchor.Inode, o.Anchor.Created)
	}
	managed := func(dir string) string {
		return fmt.Sprintf(`{"skillSourceKey":%q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,"directorySlug":%q}`, dir, filepath.Base(dir))
	}
	claim := func(dir, host, level, extra string) string {
		return fmt.Sprintf(`{"skillSourceKey":%q,"repositoryRelativePath":"","host":%q,"exposureLevel":%q%s}`, dir, host, level, extra)
	}
	raw := fmt.Sprintf(`{"schemaVersion":3,"projectScanRoots":[%s,%s],"sourceMappings":{},"checkoutObservations":{},"managedSkills":[%s,%s],"visibilityClaims":[%s,%s,%s,%s],"indexModes":{"claude":"cliTop5"},"extension":{"big":18446744073709551610}}`,
		root(demo), root(other), managed(demo), managed(other),
		claim(demo, "claude", "indexed", ""), claim(demo, "codex", "direct", ""),
		claim(demo, "pi", "disabled", `,"previousLevel":"manualOnly","extension":{"keep":true}`),
		claim(other, "antigravity", "indexed", ""))
	testkit.Write(t, registryPath(l), raw)
	return l, demo, other, raw
}

func id(dir string) p.SkillID { return p.SkillID{Source: p.SourceKey(dir)} }

func reopen(t *testing.T, l p.Locations) p.Records {
	t.Helper()
	return load(t, registry.New(l))
}

func claimsOf(records p.Records, dir string) map[p.Host]p.Claim {
	out := make(map[p.Host]p.Claim)
	for _, c := range records.Claims {
		if c.ID == id(dir) {
			out[c.Host] = c
		}
	}
	return out
}

// S5、S6：改档、停用与重开读回，未选槽和扩展字段保持原样。
func TestSetExposureS5S6(t *testing.T) {
	l, demo, other, raw := exposureHome(t)
	r := registry.New(l)
	load(t, r)
	for _, c := range []struct {
		items   []p.Claim
		message string
	}{
		{nil, "没有选中的宿主"},
		{[]p.Claim{{ID: id(demo), Host: p.Claude, Level: p.Unselected}}, "未停用"},
		{[]p.Claim{{ID: id(demo), Host: p.Claude, Level: p.Direct}, {ID: id(demo), Host: p.Claude, Level: p.Disabled}}, "重复出现"},
		{[]p.Claim{{ID: id(filepath.Join(l.Home, "none")), Host: p.Claude, Level: p.Direct}}, "尚未接管"},
		{[]p.Claim{{ID: id(demo), Host: p.Antigravity, Level: p.Disabled}}, "没有已有主张"},
		{[]p.Claim{{ID: id(demo), Host: p.Codex, Level: p.ManualOnly}, {ID: id(demo), Host: "unknown", Level: p.Direct}}, "不支持档位"},
	} {
		rejected(t, r, registry.SetExposure(c.items), c.message)
		checkOnlyRegistry(t, registryPath(l), raw)
	}
	if _, err := r.Commit(registry.SetExposure([]p.Claim{{ID: id(demo), Host: p.Codex, Level: p.Direct}})); !errors.Is(err, registry.ErrNoChange) {
		t.Fatalf("同值应不写入，得到 %v", err)
	}
	checkOnlyRegistry(t, registryPath(l), raw)

	got := commit(t, r, registry.SetExposure([]p.Claim{
		{ID: id(demo), Host: p.Codex, Level: p.ManualOnly},
		{ID: id(demo), Host: p.Antigravity, Level: p.Direct},
	}))
	reopened := reopen(t, l)
	if !reflect.DeepEqual(got, reopened) {
		t.Fatalf("提交返回与重开不一致\n%+v\n%+v", got, reopened)
	}
	want := map[p.Host]p.Claim{
		p.Claude:      {ID: id(demo), Host: p.Claude, Level: p.Indexed},
		p.Codex:       {ID: id(demo), Host: p.Codex, Level: p.ManualOnly},
		p.Pi:          {ID: id(demo), Host: p.Pi, Level: p.Disabled, PreviousLevel: p.ManualOnly},
		p.Antigravity: {ID: id(demo), Host: p.Antigravity, Level: p.Direct},
	}
	if c := claimsOf(reopened, demo); !reflect.DeepEqual(c, want) {
		t.Fatalf("重开主张不符 %+v", c)
	}
	if c := claimsOf(reopened, other); c[p.Antigravity].Level != p.Indexed || len(c) != 1 {
		t.Fatalf("未选技能被改动 %+v", c)
	}
	if !reflect.DeepEqual(reopened.IndexModes, map[p.Host]string{p.Claude: "cliTop5"}) || len(reopened.Managed) != 2 || len(reopened.Originals) != 2 {
		t.Fatalf("其他登记被改动 %+v", reopened)
	}
	text := disk(t, l)
	if !strings.Contains(text, `"extension":{"keep":true}`) || !strings.Contains(text, `"big":18446744073709551610`) {
		t.Fatal("未选槽或顶层扩展字段丢失")
	}

	commit(t, r, registry.SetExposure([]p.Claim{{ID: id(demo), Host: p.Pi, Level: p.Indexed}}))
	if c := claimsOf(reopen(t, l), demo)[p.Pi]; c.Level != p.Indexed || c.PreviousLevel != "" {
		t.Fatalf("启用后应清除上次档位 %+v", c)
	}
	if !strings.Contains(disk(t, l), `"extension":{"keep":true}`) {
		t.Fatal("改动槽的扩展字段丢失")
	}
}

// S10、S11：按路径与宿主保存项目例外，不支持的宿主档位拒写。
func TestSetProjectExposureS10S11(t *testing.T) {
	l, _, _, raw := exposureHome(t)
	a, b := filepath.Join(l.Home, "A", ".pi", "skills", "x"), filepath.Join(l.Home, "B", ".codex", "skills", "x")
	r := registry.New(l)
	load(t, r)
	for _, c := range []struct {
		item    p.ProjectClaim
		message string
	}{
		{p.ProjectClaim{Path: p.CanonicalPath(b), Host: p.Codex, Level: p.Indexed}, "常驻自动或停用"},
		{p.ProjectClaim{Path: p.CanonicalPath(b), Host: p.Codex, Level: p.ManualOnly}, "常驻自动或停用"},
		{p.ProjectClaim{Path: p.CanonicalPath(b), Host: p.Claude, Level: p.Disabled}, "不支持档位"},
		{p.ProjectClaim{Path: p.CanonicalPath(b), Host: p.Antigravity, Level: p.Direct}, "不支持档位"},
		{p.ProjectClaim{Path: "relative", Host: p.Pi, Level: p.Disabled}, "不是可设置的项目技能路径"},
	} {
		rejected(t, r, registry.SetProjectExposure([]p.ProjectClaim{c.item}), c.message)
		checkOnlyRegistry(t, registryPath(l), raw)
	}
	commit(t, r, registry.SetProjectExposure([]p.ProjectClaim{
		{Path: p.CanonicalPath(a), Host: p.Pi, Level: p.ManualOnly},
		{Path: p.CanonicalPath(b), Host: p.Codex, Level: p.Disabled},
	}))
	got := reopen(t, l)
	want := []p.ProjectClaim{{Path: p.CanonicalPath(a), Host: p.Pi, Level: p.ManualOnly}, {Path: p.CanonicalPath(b), Host: p.Codex, Level: p.Disabled}}
	if !reflect.DeepEqual(got.ProjectClaims, want) || len(got.Claims) != 4 {
		t.Fatalf("项目主张不符 %+v", got)
	}
	commit(t, r, registry.SetProjectExposure([]p.ProjectClaim{{Path: p.CanonicalPath(a), Host: p.Pi, Level: p.Direct}}))
	if got := reopen(t, l).ProjectClaims; !reflect.DeepEqual(got, want[1:]) {
		t.Fatalf("恢复常驻应撤掉 A 的例外，保留 B，得到 %+v", got)
	}
	before := disk(t, l)
	if _, err := r.Commit(registry.SetProjectExposure([]p.ProjectClaim{{Path: p.CanonicalPath(a), Host: p.Pi, Level: p.Direct}})); !errors.Is(err, registry.ErrNoChange) {
		t.Fatalf("撤掉不存在的例外应不写入，得到 %v", err)
	}
	checkFile(t, registryPath(l), before)
}

// S14：模式只改目标宿主。
func TestSetIndexModeS14(t *testing.T) {
	l, _, _, raw := exposureHome(t)
	r := registry.New(l)
	load(t, r)
	rejected(t, r, registry.SetIndexMode(p.Codex, ""), "不支持索引模式")
	rejected(t, r, registry.SetIndexMode("unknown", p.StaticIndex), "不支持索引模式")
	if _, err := r.Commit(registry.SetIndexMode(p.Claude, p.CLIIndex)); !errors.Is(err, registry.ErrNoChange) {
		t.Fatalf("同值应不写入，得到 %v", err)
	}
	checkOnlyRegistry(t, registryPath(l), raw)
	commit(t, r, registry.SetIndexMode(p.Codex, p.StaticIndex))
	commit(t, r, registry.SetIndexMode(p.Claude, p.StaticIndex))
	got := reopen(t, l)
	if !reflect.DeepEqual(got.IndexModes, map[p.Host]string{p.Claude: "catalog", p.Codex: "catalog"}) || len(got.Claims) != 4 {
		t.Fatalf("模式不符 %+v", got)
	}
}

// S16：v1、v2 只在需要 v3 字段时升级，保留一份迁移前原字节。
func TestExposureMigratesS16(t *testing.T) {
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			l := testkit.New(t)
			raw := fmt.Sprintf(`{"schemaVersion":%d,%s}`, version, common)
			if version == 2 {
				raw = fmt.Sprintf(`{"schemaVersion":2,%s,"visibilityClaims":%s}`, common, legacyLevels)
			}
			testkit.Write(t, registryPath(l), raw)
			r := registry.New(l)
			before := load(t, r)
			rejected(t, r, registry.SetExposure([]p.Claim{{ID: p.SkillID{Source: "github.com/Owner/repo", RelativeDir: "a"}, Host: p.Claude, Level: p.Disabled}}), "尚未接管")
			rejected(t, r, registry.SetIndexMode(p.Pi, "bogus"), "不支持索引模式")
			checkOnlyRegistry(t, registryPath(l), raw)
			commit(t, r, registry.SetIndexMode(p.Pi, p.CLIIndex))
			commit(t, r, registry.SetProjectExposure([]p.ProjectClaim{{Path: p.CanonicalPath(filepath.Join(l.Home, "A", "x")), Host: p.Pi, Level: p.Disabled}}))
			migrationCopies(t, l, raw)
			got := reopen(t, l)
			if got.SchemaVersion != 3 || !reflect.DeepEqual(got.Claims, before.Claims) || !reflect.DeepEqual(got.Mappings, before.Mappings) ||
				!reflect.DeepEqual(got.IndexModes, map[p.Host]string{p.Pi: "cliTop5"}) || len(got.ProjectClaims) != 1 {
				t.Fatalf("升级后登记不符\n%+v\n%+v", before, got)
			}
		})
	}
}

// S7–S9、S26：只接受已核实完成的撤回，失败、未执行与漂移不改登记。
func TestFinishExitS7S9(t *testing.T) {
	l, demo, other, raw := exposureHome(t)
	target := filepath.Join(l.Home, ".claude", "skills", "demo")
	claude := p.Claim{ID: id(demo), Host: p.Claude, Level: p.Indexed}
	codex := p.Claim{ID: id(demo), Host: p.Codex, Level: p.Direct}
	pi := p.Claim{ID: id(demo), Host: p.Pi, Level: p.Disabled, PreviousLevel: p.ManualOnly}
	scope := p.ExitScope{ID: id(demo), Claims: []p.Claim{claude}, Targets: []p.InstallTarget{{Claim: claude, Path: target}}}
	r := registry.New(l)
	load(t, r)
	for _, c := range []struct {
		scope   p.ExitScope
		result  p.Withdrawal
		message string
	}{
		{scope, p.Withdrawal{Removed: []string{target}, Failed: []p.Issue{{Path: target, Reason: "busy"}}}, "撤回未完成"},
		{scope, p.Withdrawal{NotRun: []string{target}}, "撤回未完成"},
		{scope, p.Withdrawal{}, "未核实"},
		{p.ExitScope{ID: id(demo), Claims: []p.Claim{{ID: id(demo), Host: p.Claude, Level: p.Direct}}}, p.Withdrawal{}, "已变化"},
		{p.ExitScope{ID: id(demo), Claims: []p.Claim{claude}, Release: true}, p.Withdrawal{}, "全部宿主主张"},
		{p.ExitScope{Scope: p.SurfaceScope{Workspace: "/project"}, ID: id(demo), Claims: []p.Claim{claude}}, p.Withdrawal{}, "项目范围"},
		{p.ExitScope{ID: id(filepath.Join(l.Home, "none"))}, p.Withdrawal{}, "未接管"},
	} {
		rejected(t, r, registry.FinishExit(c.scope, c.result), c.message)
		checkOnlyRegistry(t, registryPath(l), raw)
	}

	commit(t, r, registry.FinishExit(scope, projection.New(l, "").Withdraw(scope)))
	got := reopen(t, l)
	if c := claimsOf(got, demo); c[p.Claude].Level != p.Disabled || c[p.Claude].PreviousLevel != p.Indexed || c[p.Codex] != codex || len(got.Managed) != 2 {
		t.Fatalf("单宿主停用后不符 %+v", got)
	}
	claude = p.Claim{ID: id(demo), Host: p.Claude, Level: p.Disabled, PreviousLevel: p.Indexed}

	release := p.ExitScope{ID: id(demo), Claims: []p.Claim{claude, codex, pi}, Release: true}
	rejected(t, r, registry.FinishExit(release, p.Withdrawal{}), "撤回结果为空")
	commit(t, r, registry.FinishExit(release, projection.New(l, "").Withdraw(release)))
	got = reopen(t, l)
	if len(claimsOf(got, demo)) != 0 || len(got.Managed) != 1 || got.Managed[0].ID != id(other) || len(got.Originals) != 2 ||
		claimsOf(got, other)[p.Antigravity].Level != p.Indexed {
		t.Fatalf("解除后应只去掉 demo 的接管与主张 %+v", got)
	}
	if _, err := r.Commit(registry.FinishExit(p.ExitScope{ID: id(demo), Release: true}, p.Withdrawal{})); err == nil || !strings.Contains(err.Error(), "未接管或已解除") {
		t.Fatalf("重复解除应拒绝，得到 %v", err)
	}
}

// S8：原件失联时只有唯一锚点、全部停用且无待撤产物才允许只去登记。
func TestFinishExitLostOriginalS8(t *testing.T) {
	l, _, other, _ := exposureHome(t)
	if err := os.RemoveAll(other); err != nil {
		t.Fatal(err)
	}
	enabled := p.Claim{ID: id(other), Host: p.Antigravity, Level: p.Indexed}
	r := registry.New(l)
	load(t, r)
	before := disk(t, l)
	rejected(t, r, registry.FinishExit(p.ExitScope{ID: id(other), Claims: []p.Claim{enabled}, Release: true}, p.Withdrawal{}), "仍有启用的宿主")
	checkFile(t, registryPath(l), before)

	stop := p.ExitScope{ID: id(other), Claims: []p.Claim{enabled}}
	commit(t, r, registry.FinishExit(stop, projection.New(l, "").Withdraw(stop)))
	disabled := p.Claim{ID: id(other), Host: p.Antigravity, Level: p.Disabled, PreviousLevel: p.Indexed}
	target := filepath.Join(l.Home, ".gemini", "config", "skills", "other")
	before = disk(t, l)
	rejected(t, r, registry.FinishExit(p.ExitScope{ID: id(other), Claims: []p.Claim{disabled}, Release: true, Targets: []p.InstallTarget{{Path: target}}},
		p.Withdrawal{Missing: []string{target}}), "仍有待撤产物")
	checkFile(t, registryPath(l), before)

	release := p.ExitScope{ID: id(other), Claims: []p.Claim{disabled}, Release: true}
	commit(t, r, registry.FinishExit(release, projection.New(l, "").Withdraw(release)))
	got := reopen(t, l)
	if len(got.Managed) != 1 || len(claimsOf(got, other)) != 0 || len(got.Originals) != 2 {
		t.Fatalf("失联解除后不符 %+v", got)
	}
}

// S6：撤回未完成时，同批停用与改档整批拒绝，登记字节不变；重开仍是原档，之后可继续退出或放弃。
func TestSetExposureS6DisableNeedsExit(t *testing.T) {
	l, demo, other, raw := exposureHome(t)
	target := filepath.Join(l.Home, ".claude", "skills", "demo")
	claude := p.Claim{ID: id(demo), Host: p.Claude, Level: p.Indexed}
	stop := p.ExitScope{ID: id(demo), Claims: []p.Claim{claude}, Targets: []p.InstallTarget{{Claim: claude, Path: target}}}
	r := registry.New(l)
	before := load(t, r)
	rejected(t, r, registry.FinishExit(stop, p.Withdrawal{NotRun: []string{target}}), "撤回未完成")
	checkOnlyRegistry(t, registryPath(l), raw)
	rejected(t, r, registry.SetExposure([]p.Claim{
		{ID: id(demo), Host: p.Claude, Level: p.Disabled},
		{ID: id(demo), Host: p.Codex, Level: p.Indexed},
	}), "须先撤回")
	checkOnlyRegistry(t, registryPath(l), raw)
	if got := reopen(t, l); !reflect.DeepEqual(got.Claims, before.Claims) || claimsOf(got, other)[p.Antigravity].Level != p.Indexed {
		t.Fatalf("被拒后重开不是原档 %+v", got.Claims)
	}

	commit(t, r, registry.FinishExit(stop, projection.New(l, "").Withdraw(stop)))
	commit(t, r, registry.SetExposure([]p.Claim{{ID: id(demo), Host: p.Codex, Level: p.Indexed}}))
	c := claimsOf(reopen(t, l), demo)
	if c[p.Claude].Level != p.Disabled || c[p.Claude].PreviousLevel != p.Indexed || c[p.Codex].Level != p.Indexed || c[p.Pi].PreviousLevel != p.ManualOnly {
		t.Fatalf("继续退出后不符 %+v", c)
	}
}

// S5：停用后以未选档恢复上次启用档，缺旧档则按需；未停用的槽不接受恢复。
func TestSetExposureS5Restore(t *testing.T) {
	l, demo, other, _ := exposureHome(t)
	r := registry.New(l)
	load(t, r)
	for _, c := range []p.Claim{
		{ID: id(demo), Host: p.Claude, Level: p.ManualOnly},
		{ID: id(demo), Host: p.Codex, Level: p.Indexed},
		{ID: id(other), Host: p.Antigravity, Level: p.Direct},
	} {
		commit(t, r, registry.SetExposure([]p.Claim{c}))
		stop := p.ExitScope{ID: c.ID, Claims: []p.Claim{c}}
		commit(t, r, registry.FinishExit(stop, projection.New(l, "").Withdraw(stop)))
	}
	commit(t, r, registry.SetExposure([]p.Claim{
		{ID: id(demo), Host: p.Claude}, {ID: id(demo), Host: p.Codex}, {ID: id(demo), Host: p.Pi}, {ID: id(other), Host: p.Antigravity},
	}))
	got := reopen(t, l)
	want := map[p.Host]p.ExposureLevel{p.Claude: p.ManualOnly, p.Codex: p.Indexed, p.Pi: p.ManualOnly}
	for host, c := range claimsOf(got, demo) {
		if c.Level != want[host] || c.PreviousLevel != "" {
			t.Fatalf("%s 未恢复上次启用档 %+v", host, c)
		}
	}
	if c := claimsOf(got, other)[p.Antigravity]; c.Level != p.Direct {
		t.Fatalf("Antigravity 未恢复 %+v", c)
	}

	raw := strings.Replace(disk(t, l), `"exposureLevel":"manualOnly"`, `"exposureLevel":"disabled"`, 1)
	testkit.Write(t, registryPath(l), raw)
	r = registry.New(l)
	load(t, r)
	rejected(t, r, registry.SetExposure([]p.Claim{{ID: id(demo), Host: p.Codex}}), "未停用")
	checkOnlyRegistry(t, registryPath(l), raw)
	commit(t, r, registry.SetExposure([]p.Claim{{ID: id(demo), Host: p.Claude}}))
	if c := claimsOf(reopen(t, l), demo)[p.Claude]; c.Level != p.Indexed {
		t.Fatalf("缺旧档应恢复为按需 %+v", c)
	}
}

// 交接事实随管理记录删除。失联时，旧入口重现会使仅移除记录的回执失效。
func TestFinishExitHandoffS8(t *testing.T) {
	for _, test := range []string{"available", "lost"} {
		t.Run(test, func(t *testing.T) {
			l, demo, other, raw := exposureHome(t)
			entry := filepath.Join(l.Home, "entry")
			handoff := fmt.Sprintf(`"directorySlug":"demo","externalHandoff":{"host":"codex","entryPath":%q,"distributor":"magpie","entryID":"original","stoppedAt":"2026-09-01T01:02:03Z"}`, entry)
			testkit.Write(t, registryPath(l), strings.Replace(raw, `"directorySlug":"demo"`, handoff, 1))
			r := registry.New(l)
			before := load(t, r)
			proj := projection.New(l, "")
			scope := p.ExitScope{ID: id(demo), Claims: claimSlice(before, demo), Release: true}
			if test == "available" {
				commit(t, r, registry.FinishExit(scope, proj.Withdraw(scope)))
			} else {
				stop := p.ExitScope{ID: scope.ID, Claims: scope.Claims}
				stopped := commit(t, r, registry.FinishExit(stop, proj.Withdraw(stop)))
				scope.Claims = claimSlice(stopped, demo)
				if err := os.Remove(filepath.Join(demo, "SKILL.md")); err != nil {
					t.Fatal(err)
				}
				change := registry.FinishRecordOnlyExit(scope, proj.WithdrawReviewed(scope, true))
				body := filepath.Join(entry, "SKILL.md")
				testkit.Write(t, body, originalText)
				kept := disk(t, l)
				rejected(t, r, change, "Magpie 交接冲突")
				checkFile(t, registryPath(l), kept)
				checkFile(t, body, originalText)
				if err := os.RemoveAll(entry); err != nil {
					t.Fatal(err)
				}
				commit(t, r, change)
			}
			want := before
			want.Managed = slices.DeleteFunc(want.Managed, func(m p.ManagedSkill) bool { return m.ID == scope.ID })
			want.Claims = claimSlice(before, other)
			if test == "lost" {
				want.Originals = slices.DeleteFunc(want.Originals, func(o p.Original) bool { return string(o.Path) == demo })
			}
			if got := reopen(t, l); !reflect.DeepEqual(got, want) {
				t.Fatalf("解除后的登记不符：得到 %+v，期望 %+v", got, want)
			}
			if raw := disk(t, l); strings.Contains(raw, `"externalHandoff"`) || !strings.Contains(raw, `"extension":{"big":18446744073709551610}`) {
				t.Fatalf("解除后交接事实或无关扩展字段不符：%s", raw)
			}
		})
	}
}

func claimSlice(records p.Records, dir string) []p.Claim {
	var out []p.Claim
	for _, c := range records.Claims {
		if c.ID == id(dir) {
			out = append(out, c)
		}
	}
	return out
}

func TestFinishExitSlotCoverage(t *testing.T) {
	for _, name := range []string{"wrongHost", "partial"} {
		t.Run(name, func(t *testing.T) {
			l, demo, _, raw := exposureHome(t)
			r := registry.New(l)
			claims := claimsOf(load(t, r), demo)
			scope := p.ExitScope{ID: id(demo), Claims: []p.Claim{claims[p.Claude]}}
			codex := p.ExitScope{ID: id(demo), Claims: []p.Claim{claims[p.Codex]}}
			w := projection.New(l, "").Withdraw(codex)
			if len(w.Failed) != 0 || !reflect.DeepEqual(w.Missing, []string{filepath.Join(l.Home, ".codex/skills/demo")}) {
				t.Fatalf("Codex 缺失回执不符 %+v", w)
			}
			if name == "partial" {
				scope.Claims = append(scope.Claims, claims[p.Codex])
			}
			if _, err := r.Commit(registry.FinishExit(scope, w)); err == nil {
				t.Error("缺少 Claude 回执仍提交成功")
			}
			checkOnlyRegistry(t, registryPath(l), raw)
		})
	}
}

func TestFinishExitLegacyRootBytes(t *testing.T) {
	l, demo, _, _ := exposureHome(t)
	r := registry.New(l)
	before := disk(t, l)
	load(t, r)
	_, err := r.Commit(registry.SetExposure([]p.Claim{{ID: id(demo), Host: p.Codex, Level: p.Direct}}))
	if !errors.Is(err, registry.ErrNoChange) {
		t.Fatalf("同值保存应复用旧登记：%v", err)
	}
	checkFile(t, registryPath(l), before)
	root := project(t, l, filepath.Join(l.Home, "project"))
	commit(t, r, registry.AddProject(root))
	var oldDoc, newDoc struct {
		Roots []json.RawMessage `json:"projectScanRoots"`
	}
	if err := json.Unmarshal([]byte(before), &oldDoc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(disk(t, l)), &newDoc); err != nil {
		t.Fatal(err)
	}
	if len(newDoc.Roots) != len(oldDoc.Roots)+1 || !slices.EqualFunc(oldDoc.Roots, newDoc.Roots[:len(oldDoc.Roots)], func(a, b json.RawMessage) bool {
		return bytes.Equal(a, b)
	}) {
		t.Fatal("登记项目时改写了未加标记的旧根记录")
	}
}
