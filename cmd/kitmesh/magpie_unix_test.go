//go:build !windows

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func magpieWindow(l p.Locations) (*app.App, *windowState, *ui.Tester) {
	a := app.Open(l)
	state := newWindowState(a)
	v := ui.NewTester(func() { windowContent(a, l, state, state.settings) }, 920, 1500)
	return a, state, v
}

func magpieText(t *testing.T, v *ui.Tester, texts ...string) {
	t.Helper()
	all := strings.Join(v.Texts(), "\n")
	for _, text := range texts {
		if !strings.Contains(all, text) {
			t.Fatalf("未显示 %s，当前为 %s", text, all)
		}
	}
}

func magpieRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMagpieWindowS1S6S13(t *testing.T) {
	x := testkit.NewMagpie(t)
	if err := os.Remove(filepath.Join(filepath.Dir(x.Journal), "registry.json")); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(x.Locations.Home, "project")
	body := filepath.Join(project, ".codex/skills/sample/SKILL.md")
	testkit.Write(t, body, "---\nname: sample\ndescription: project\n---\nproject")
	testkit.Write(t, filepath.Join(x.Locations.Home, ".claude.json"), fmt.Sprintf(`{"projects":{%q:true}}`, project))
	manifest := magpieRead(t, x.Manifest)
	a, state, v := magpieWindow(x.Locations)
	clickAll(t, v, "查看接管范围")
	first := a.Model().MagpiePane.Review
	if first.ID != 0 || first.MissingChoice != "sample" || canOpenLoadReport(a, state) || state.modals.Peek() != 1 {
		t.Fatal(first, state.modals.Peek())
	}
	magpieText(t, v, "本机停用 1 条", "保留分发　cursor", x.Shared, filepath.Dir(body), "请先选择", "仅手动")
	clickAll(t, v, "以后再说")
	if state.modals.Peek() != 0 {
		t.Fatal("关闭后仍阻断其他模态")
	}
	v.Key(ui.Cmd, ui.KeyF)
	v.Type("sample")
	v.Frame()
	magpieText(t, v, "个人技能，所有项目都能用", "项目技能，只在各自的项目里用")
	clickAll(t, v, "前往一键接管")
	if !reflect.DeepEqual(first, a.Model().MagpiePane.Review) {
		t.Fatal("行入口清单不一致")
	}
	clickAll(t, v, "以后再说", "关闭提示", "范围：个人", "管理项目文件夹…", "接管其他工具的技能")
	if !reflect.DeepEqual(first, a.Model().MagpiePane.Review) || magpieRead(t, x.Manifest) != manifest {
		t.Fatal("设置入口清单不一致")
	}
	for _, path := range []string{x.Calls, x.Journal, filepath.Join(filepath.Dir(x.Journal), "registry.json"), first.BackupDirectory, filepath.Join(filepath.Dir(x.Journal), "audit-history.json")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("确认前出现写入", path)
		}
	}
	clickAll(t, v, "manual · Claude Code", "选用 second/tools", "一键接管")
	magpieText(t, v, "成功 2 · 未完成 0", "已保留候选", "当前生效", "second/tools")
	clickAll(t, v, "返回技能列表")
	if a.Model().Query != "sample" || magpieRead(t, filepath.Join(x.Target, "resource.txt")) != "second" {
		t.Fatal(a.Model().Query)
	}
	v.Close()
	a, _, v = magpieWindow(x.Locations)
	defer v.Close()
	clickAll(t, v, "查看接管结果", "切换到 first/tools")
	if magpieRead(t, filepath.Join(x.Target, "resource.txt")) != "first" || len(a.Model().Records.Managed) != 1 {
		t.Fatal(a.Model().Magpie)
	}
	clickAll(t, v, "整批撤销", "返回技能列表")
	if !strings.HasSuffix(magpieRead(t, body), "project") || len(a.Model().Records.Managed) > 0 {
		t.Fatal("项目或登记未恢复")
	}
	for link, want := range map[string]string{x.Target: x.First, filepath.Join(x.Locations.Home, ".claude/skills/sample-other"): x.Second} {
		if dir, err := filepath.EvalSymlinks(link); err != nil || dir != want {
			t.Fatal(dir, want, err)
		}
	}
	if err := os.Remove(x.Manifest); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	v.Frame()
	if v.HasExactText("Magpie 正在分发个人技能") {
		t.Error("已撤销且清单已移除，仍显示分发提示")
	}
	clickAll(t, v, "范围：个人", "管理项目文件夹…")
	if btn, ok := v.AccessNamed("查看接管进度"); !ok || btn.Disabled {
		t.Fatal("设置中无法查看已撤销的批次")
	}
	a.InspectSurface(p.SurfaceScope{})
	v.Frame()
	if btn, ok := v.AccessNamed("查看接管进度"); !ok || !btn.Disabled {
		t.Fatal("检查技能索引时仍可打开接管进度")
	}
}

func TestMagpieWindowS3S4(t *testing.T) {
	x := testkit.NewMagpie(t)
	// 不可写的专属目录、未安装的 Pi 和未核实的套件都保留，manual 仍可交接。
	root := filepath.Dir(x.Target)
	if err := os.Chmod(root, 0555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0755)
	reg := filepath.Join(filepath.Dir(x.Journal), "registry.json")
	old := `{"schemaVersion":2,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[]}`
	testkit.Write(t, reg, old)
	testkit.Write(t, x.Manifest, strings.Replace(magpieRead(t, x.Manifest), `"name":"sample-other","agents":["claude"]`, `"name":"sample-other","bundle":"unknown","agents":["claude","pi"]`, 1))
	a, _, v := magpieWindow(x.Locations)
	defer v.Close()
	clickAll(t, v, "查看接管范围")
	magpieText(t, v, "此目录无法写入", root, "分发归属", "本机停用 1 条", "登记将从 v2 升级到 v3")
	r := a.Model().MagpiePane.Review
	if len(r.Impact.Targets) != 1 || r.MigrationPath == "" || magpieRead(t, reg) != old {
		t.Fatal(r)
	}
	clickAll(t, v, "一键接管")
	if magpieRead(t, r.MigrationPath) != old || a.Model().Records.SchemaVersion != 3 || magpieRead(t, x.Calls) != "library skill agents manual cursor\n" {
		t.Fatal(a.Model().Magpie)
	}
}

func TestMagpieWindowS9(t *testing.T) {
	for _, phase := range []p.DistributionPhase{p.PhasePlanned, p.PhaseOriginalSecured, p.PhaseLegacyRevoked, p.PhaseProjectionInstalled, "commandApplied"} {
		t.Run(string(phase), func(t *testing.T) {
			x := testkit.NewMagpie(t)
			if phase == "commandApplied" {
				x.Checkpoint(t, p.PhaseOriginalSecured)
				if err := x.SetAgents("manual", []string{"cursor"}); err != nil {
					t.Fatal(err)
				}
			} else {
				x.Checkpoint(t, phase)
			}
			if phase == p.PhasePlanned {
				testkit.Write(t, x.Journal, strings.Replace(magpieRead(t, x.Journal), "interrupted", "running", 1))
			}
			marker := filepath.Join(x.Locations.Home, ".claude/skills/manual/.kitmesh-managed.json")
			old, _ := os.Stat(marker)
			before := magpieRead(t, x.Journal)
			a, _, v := magpieWindow(x.Locations)
			defer v.Close()
			clickAll(t, v, "查看接管结果")
			magpieText(t, v, "接管待继续", "manual", "继续接管", "整批撤销")
			if magpieRead(t, x.Journal) != before || a.Model().Magpie.BatchID != "legacy" {
				t.Fatal("查看重放了旧批次")
			}
			clickAll(t, v, "继续接管")
			magpieText(t, v, "成功 1 · 未完成 0")
			done := magpieRead(t, x.Journal)
			a.ResumeMagpie("legacy")
			next, err := os.Stat(marker)
			if err != nil || old != nil && !os.SameFile(old, next) || magpieRead(t, x.Journal) != done || len(a.Model().Records.Claims) != 2 {
				t.Fatal("安装或续办次数不符", err, a.Model().Records)
			}
			calls, _ := os.ReadFile(x.Calls)
			want := 1
			if phase == p.PhaseLegacyRevoked || phase == p.PhaseProjectionInstalled {
				want = 0
			}
			if strings.Count(string(calls), "agents manual") != want {
				t.Fatal(string(calls))
			}
		})
	}
}

func TestMagpieWindowS2S4S8S11S15S16(t *testing.T) {
	x := testkit.NewMagpie(t)
	l := x.Locations
	support := filepath.Dir(x.Journal)
	reg := filepath.Join(support, "registry.json")
	history := filepath.Join(support, "audit-history.json")
	if err := os.Remove(reg); err != nil {
		t.Fatal(err)
	}
	exe := os.Getenv("KITMESH_TEST_OFFICIAL_MAGPIE")
	official := exe != ""
	if !official {
		exe = x.CLI
	}
	cli := takeover.MagpieCLI{Locations: l, Executable: exe}
	names := []string{"beta", "alpha", "quick", "manual"}
	agents := [][]string{{"codex", "cursor", "claude"}, {"codex"}, {"codex"}, {"claude"}}
	if official {
		testkit.SourceHosts(t, l, "codex", "claude", "pi", "agy", "cursor")
		agents[1] = []string{"codex", "claude", "pi", "agy"}
	}
	// 替身样本中已有 manual，先释放旧链接，后续全部由命令建立原分发。
	if err := x.Remove("manual"); err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	for _, name := range names {
		dir := filepath.Join(filepath.Dir(x.First), name)
		extra := ""
		if name == "manual" {
			extra = "disable-model-invocation: true\n"
		}
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: demo\n"+extra+"---\n"+name+"\n")
		testkit.Write(t, filepath.Join(dir, "resource.txt"), name)
		rows = append(rows, map[string]any{"name": name, "agents": []string{}})
	}
	raw, err := json.Marshal(map[string]any{"skills": rows})
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, x.Manifest, string(raw))
	for i, name := range names {
		if err := cli.SetAgents(name, agents[i]); err != nil {
			t.Fatal(err)
		}
	}
	cursor := filepath.Join(l.Home, ".cursor/skills/beta")
	if _, err := os.Lstat(cursor); os.IsNotExist(err) {
		if err = os.Symlink(filepath.Join(filepath.Dir(x.First), "beta"), cursor); err != nil {
			t.Fatal(err)
		}
	}
	keep := magpieRead(t, filepath.Join(cursor, "SKILL.md"))
	var inventory map[string]json.RawMessage
	if err = json.Unmarshal([]byte(magpieRead(t, x.Manifest)), &inventory); err != nil {
		t.Fatal(err)
	}
	var skills []json.RawMessage
	if err = json.Unmarshal(inventory["skills"], &skills); err != nil {
		t.Fatal(err)
	}
	skills = append(skills, json.RawMessage(`{"name":"ghost-skill","agents":["codex"]}`))
	inventory["skills"], err = json.Marshal(skills)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, x.Manifest, string(raw))
	original := magpieAgents(t, x.Manifest)
	old := `{"schemaVersion":1,"records":[{"id":"old1","recordedAt":"2026-12-20T01:00:00Z","action":"check-run","outcome":"complete","checkRunScope":{"checkableCount":1,"succeededCount":1,"failedCount":0,"skippedCount":0}},{"id":"old2","recordedAt":"2026-12-20T01:00:00Z","action":"check-run","outcome":"complete","checkRunScope":{"checkableCount":1,"succeededCount":1,"failedCount":0,"skippedCount":0}}]}`
	testkit.Write(t, history, old)
	wrapper := filepath.Join(l.Home, "bin/handoff")
	t.Setenv("KITMESH_MAGPIE_CLI", wrapper)
	t.Setenv("TEST_MAGPIE_BIN", exe)
	testkit.Script(t, wrapper, `if [ -f "$HOME/block" ] && [ "$4" = beta ]; then set -- library skill agents beta-missing "$5"; fi
exec "$TEST_MAGPIE_BIN" "$@"`)
	a, _, v := magpieWindow(l)
	clickAll(t, v, "查看接管范围", "beta · Claude Code")
	magpieText(t, v, "保留分发", "cursor", "claude", "备份位置", "仅手动")
	if official {
		magpieText(t, v, "首次按需搜索", filepath.Join(l.Home, ".gemini/GEMINI.md"))
	}
	clickAll(t, v, "一键接管")
	magpieText(t, v, "成功 4 · 未完成 1", "ghost-skill", "找不到原文件", "重新预览")
	b := a.Model().Magpie
	snapshot := func(stage string) {
		t.Helper()
		if out := os.Getenv("KITMESH_TEST_UNDO_EVIDENCE"); out != "" {
			for _, path := range []string{x.Journal, x.Manifest, reg, history} {
				testkit.Write(t, filepath.Join(out, string(b.BatchID), stage, filepath.Base(path)), magpieRead(t, path))
			}
		}
	}
	snapshot("01-partial")
	if !reflect.DeepEqual(magpieAgents(t, x.Manifest), map[string][]string{"ghost-skill": {"codex"}, "beta": {"claude", "cursor"}}) {
		t.Fatal("未选和缺原件的分发范围变化")
	}
	if magpieRead(t, filepath.Join(l.Home, ".claude/skills/beta/SKILL.md")) != keep {
		t.Fatal("未选 Claude Code 的内容变化")
	}
	for i, name := range names {
		if magpieRead(t, filepath.Join(b.BackupDirectory, name, "resource.txt")) != name {
			t.Fatal(name)
		}
		for _, host := range agents[i] {
			if name == "beta" && host != "codex" {
				continue
			}
			dir := map[string]string{"claude": ".claude/skills", "codex": ".codex/skills", "pi": ".pi/agent/skills", "agy": ".gemini/config/skills"}[host]
			if magpieRead(t, filepath.Join(l.Home, dir, name, "resource.txt")) != name {
				t.Fatal(host, name)
			}
			magpieRead(t, filepath.Join(l.Home, dir, name, ".kitmesh-managed.json"))
		}
	}
	clickAll(t, v, "返回技能列表", "查看接管结果", "操作记录")
	magpieText(t, v, "一键接管 · Magpie", "成功 4 · 未完成 1", b.BackupDirectory)
	h := a.Model().Activity
	if len(h.Items) != 3 || h.Items[1].ID != "old2" || h.Items[2].ID != "old1" || h.Detail().Outcome != "partial" {
		t.Fatal(h)
	}
	block := filepath.Join(l.Home, "block")
	testkit.Write(t, block, "blocked")
	clickAll(t, v, "完成", "查看接管结果", "整批撤销")
	magpieText(t, v, "撤销待继续", "beta · 尚未恢复", "alpha · 已恢复", "恢复原分发受阻")
	snapshot("02-blocked")
	before := magpieRead(t, x.Journal)
	v.Close()
	a, _, v = magpieWindow(l)
	defer v.Close()
	clickAll(t, v, "查看接管结果")
	magpieText(t, v, "继续撤销", "恢复原分发受阻", "alpha · 已恢复")
	if v.HasExactText("继续接管") || v.HasExactText("一键接管") || v.HasExactText("整批撤销") || magpieRead(t, x.Journal) != before || len(a.Model().Records.Managed) != 1 {
		t.Fatal(a.Model().Magpie)
	}
	clickAll(t, v, "操作记录")
	if len(a.Model().Activity.Items) != 3 || a.Model().Activity.Detail().Takeover.IsUndo {
		t.Fatal("受阻时出现虚假成功")
	}
	if err = os.Remove(block); err != nil {
		t.Fatal(err)
	}
	clickAll(t, v, "完成", "查看接管结果", "继续撤销")
	magpieText(t, v, "已恢复原分发", "beta · 已恢复")
	snapshot("03-undone")
	clickAll(t, v, "操作记录")
	h = a.Model().Activity
	if len(h.Items) != 4 || !h.Detail().Takeover.IsUndo || h.Detail().Takeover.BackupPath != b.BackupDirectory || h.Detail().Outcome != "success" || a.Model().Magpie.BatchID != b.BatchID || len(a.Model().Records.Claims)+len(a.Model().Records.Managed) != 0 || magpieRead(t, filepath.Join(cursor, "SKILL.md")) != keep {
		t.Fatal(h, a.Model().Magpie)
	}
	if !reflect.DeepEqual(magpieAgents(t, x.Manifest), original) {
		t.Fatal("撤销没有恢复交接前的实际名单")
	}
	t.Logf("#229 S14 %s/%s official=%v batch=%s partial=4/1 blocked=beta restored=4 registrations=0 undoSuccess=1", runtime.GOOS, runtime.GOARCH, official, b.BatchID)
}

func magpieAgents(t *testing.T, path string) map[string][]string {
	t.Helper()
	var inv struct {
		Skills []struct {
			Name   string
			Agents []string
		}
	}
	if err := json.Unmarshal([]byte(magpieRead(t, path)), &inv); err != nil {
		t.Fatal(err)
	}
	agents := map[string][]string{}
	for _, row := range inv.Skills {
		slices.Sort(row.Agents)
		agents[row.Name] = row.Agents
	}
	return agents
}
