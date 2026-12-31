//go:build !windows

package app_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type indexActionFixture struct {
	loc                     p.Locations
	helper, calls, failure  string
	claude, codex, registry string
}

func newIndexActionFixture(t *testing.T) indexActionFixture {
	t.Helper()
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	toolDir := t.TempDir()
	real := testkit.SkillSearch(t, toolDir)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f := indexActionFixture{
		loc: l, helper: filepath.Join(filepath.Dir(exe), "kitmesh-skill-search"),
		calls: filepath.Join(toolDir, "calls"), failure: filepath.Join(toolDir, "failure"),
		claude: filepath.Join(l.Home, ".claude/skills/kitmesh-skill-index"),
		codex:  filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index"), registry: filepath.Join(support(l), "registry.json"),
	}
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$PWD\" >> '%s'\nif [ -f '%s' ]; then /bin/cat '%s' >&2; exit 23; fi\nexec '%s' \"$@\"\n",
		f.calls, f.failure, f.failure, real)
	file, err := os.OpenFile(f.helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(f.helper) })
	_, err = file.WriteString(script)
	closeErr := file.Close()
	if err = errors.Join(err, closeErr); err != nil {
		t.Fatal(err)
	}
	testkit.WarmSkillSearch(t, f.helper)
	// 预热也会记入调用。清掉后，用例仍从零次查询开始计数。
	if err = os.Remove(f.calls); err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, "claude", "codex", "antigravity")
	return f
}

func (f indexActionFixture) assertCalls(t *testing.T, want ...string) {
	t.Helper()
	data, err := os.ReadFile(f.calls)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var expected string
	if len(want) > 0 {
		expected = strings.Join(want, "\n") + "\n"
	}
	if string(data) != expected {
		t.Fatalf("查询实际调用 %q，预期 %q", data, expected)
	}
}

func (f indexActionFixture) install(t *testing.T, slugs []string, hosts ...p.Host) {
	t.Helper()
	levels := map[p.Host]p.ExposureLevel{}
	for _, host := range hosts {
		levels[host] = p.Indexed
	}
	var items []p.Registration
	for _, slug := range slugs {
		dir := filepath.Join(f.loc.Home, "originals", slug)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+strings.ReplaceAll(slug, "\t", "-")+"\ndescription: 共同关键词\n---\n原件正文。\n")
		o, err := discovery.OriginalAt(p.CanonicalPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, p.Registration{Original: o, Install: &p.FirstInstall{
			Root: o.Path, ID: p.SkillID{Source: p.SourceKey(o.Path)}, Slug: slug, Targets: levels,
		}})
	}
	r := registry.New(f.loc)
	records, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	proj := projection.New(f.loc, f.helper)
	plan, err := proj.PreviewInstallation(items, app.Open(f.loc).Model().Catalog, records)
	if err != nil || len(plan.Skipped) != 0 || len(plan.Targets) != len(items)*len(hosts) {
		t.Fatalf("安装预览：%+v %v", plan, err)
	}
	records, err = r.Commit(registry.RegisterOriginals(items))
	if err != nil {
		t.Fatal(err)
	}
	for _, readback := range proj.Install(plan, records) {
		if readback.Entry != p.Verified || (!strings.ContainsRune(readback.Target.Path, '\t') && readback.Index != p.Verified) {
			t.Fatalf("安装失败：%+v", readback)
		}
	}
}

func confirmIndexAction(t *testing.T, a *app.App, v *app.IndexActionPreview) *app.IndexActionResult {
	t.Helper()
	if v == nil || v.ID == 0 {
		t.Fatalf("索引确认不可用：%+v", v)
	}
	if err := a.ConfirmIndexAction(v.ID); err != nil {
		t.Fatalf("确认索引失败：%v，结果 %+v", err, a.Model().IndexActionResult)
	}
	result := a.Model().IndexActionResult
	if a.Model().IndexActionPreview != nil || result == nil || result.Saving || result.Verifying || result.Err != nil {
		t.Fatalf("确认没有发布终态：%+v", result)
	}
	return result
}

func TestIndexActionsThresholdAndSingleHostSwitch(t *testing.T) {
	f := newIndexActionFixture(t)
	var slugs []string
	for i := range 50 {
		slugs = append(slugs, fmt.Sprintf("entry-%02d", i))
	}
	f.install(t, slugs, p.Claude, p.Codex)
	a := app.Open(f.loc)
	checkThreshold := func(rows int, suggest bool) {
		t.Helper()
		a.InspectSurface(p.SurfaceScope{Host: p.Claude})
		health := a.Model().Inspection.Report.Indexes
		if len(health) != 1 || health[0].Actual != p.StaticIndex || !health[0].Rows.Known || health[0].Rows.Value != rows || health[0].SuggestCLI != suggest {
			t.Fatalf("静态 %d 行的建议与模式不符：%+v", rows, health)
		}
	}
	checkThreshold(50, false)
	f.install(t, []string{"entry-50"}, p.Claude)
	a.Rescan()
	checkThreshold(51, true)
	other := string(readFile(t, filepath.Join(f.codex, "catalog.tsv")))
	before := disk(t, f.loc)
	preview := a.PreviewIndexMode(p.Claude, p.CLIIndex)
	if preview == nil || preview.Host != p.Claude || preview.IndexPath != f.claude || preview.CurrentMode != p.StaticIndex || preview.TargetMode != p.CLIIndex ||
		preview.WillMigrateRegistry || !reflect.DeepEqual(before, disk(t, f.loc)) {
		t.Fatalf("预览范围或只读合同不符：%+v", preview)
	}
	result := confirmIndexAction(t, a, preview)
	if !result.ModeSaved || !result.WriteSucceeded || result.QueryResult.Outcome != p.Verified ||
		result.QueryMessage() != "已查到预期技能，正文可用" || result.Health.Actual != p.CLIIndex || result.Health.Rows.Value != 51 {
		t.Fatalf("CLI 切换结果：%+v", result)
	}
	if err := a.ConfirmIndexAction(preview.ID); err != nil {
		t.Fatal(err)
	}
	f.assertCalls(t, f.claude)
	cmd := exec.Command(f.helper, "共同关键词")
	cmd.Dir = f.claude
	output, err := cmd.Output()
	lines := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	var expected []string
	for _, slug := range slugs[:5] {
		expected = append(expected, filepath.Join(filepath.Dir(f.claude), slug, "SKILL.md"))
	}
	if err != nil || !slices.Equal(lines, expected) {
		t.Fatalf("实际 Top-5 为 %q，预期 %q，错误 %v", lines, expected, err)
	}
	a.WindowOpened()
	a.Rescan()
	a.InspectSurface(p.SurfaceScope{})
	a = app.Open(f.loc)
	f.assertCalls(t, f.claude, f.claude)
	if got := a.Model().Records.IndexModes[p.Claude]; got != string(p.CLIIndex) {
		t.Fatalf("重开后的偏好为 %q", got)
	}
	result = confirmIndexAction(t, a, a.PreviewIndexMode(p.Claude, p.StaticIndex))
	if !result.ModeSaved || !result.WriteSucceeded || result.QueryResult.Outcome != p.NotApplicable ||
		result.Health.Actual != p.StaticIndex || result.Health.Rows.Value != 51 || other != string(readFile(t, filepath.Join(f.codex, "catalog.tsv"))) {
		t.Fatalf("切回静态结果或其他宿主状态不符：%+v", result)
	}
	if err := a.RecheckIndexQuery(p.Claude); err != nil || a.Model().IndexActionResult.QueryResult.Outcome != p.NotApplicable {
		t.Fatalf("静态核对不应执行查询：%v %+v", err, a.Model().IndexActionResult)
	}
	f.assertCalls(t, f.claude, f.claude)
}

func TestIndexActionPreviewInvalidatedByInspection(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude", "codex")
	testkit.Write(t, filepath.Join(l.Home, ".codex/skills/sample/SKILL.md"), skill("sample"))
	a := app.Open(l)
	claude, codex := p.SurfaceScope{Host: p.Claude}, p.SurfaceScope{Host: p.Codex}
	for _, tc := range []struct {
		name   string
		change func()
	}{
		{"切换宿主", func() { a.InspectSurface(codex) }},
		{"切到技能", func() { a.InspectSkill(a.Model().Catalog.Unattributed[0], claude) }},
		{"关闭核对", a.CloseInspection},
		{"重新扫描", a.Rescan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.InspectSurface(claude)
			v := a.PreviewIndexMode(p.Claude, p.CLIIndex)
			if v == nil || v.ID == 0 {
				t.Fatalf("未取得确认凭据：%+v", v)
			}
			before := disk(t, l)
			tc.change()
			err := a.ConfirmIndexAction(v.ID)
			if err != nil || a.Model().IndexActionPreview != nil || a.Model().IndexActionResult != nil || !reflect.DeepEqual(before, disk(t, l)) {
				t.Fatalf("旧预览仍可确认：%v %+v %+v", err, a.Model().IndexActionPreview, a.Model().IndexActionResult)
			}
		})
	}
}

func TestIndexActionConfirmationUsesOriginalTarget(t *testing.T) {
	for _, fromModel := range []bool{false, true} {
		t.Run(fmt.Sprintf("model=%v", fromModel), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "claude", "codex")
			a := app.Open(l)
			v := a.PreviewIndexMode(p.Claude, p.CLIIndex)
			if v == nil || v.ID == 0 {
				t.Fatalf("未取得确认凭据：%+v", v)
			}
			if fromModel {
				v = a.Model().IndexActionPreview
			}
			v.Host, v.TargetMode, v.Operation = p.Codex, p.StaticIndex, p.RepairIndex
			if err := a.ConfirmIndexAction(v.ID); err != nil {
				t.Fatal(err)
			}
			r := a.Model().IndexActionResult
			modes := app.Open(l).Model().Records.IndexModes
			if r == nil || r.Host != p.Claude || r.Operation != p.SelectIndexMode || !r.ModeSaved ||
				modes[p.Claude] != string(p.CLIIndex) || modes[p.Codex] != "" {
				t.Fatalf("公开预览改变了确认凭据或目标：%+v，磁盘偏好 %v", r, modes)
			}
		})
	}
}

func TestIndexActionsQueryFailureAndExplicitRecheck(t *testing.T) {
	f := newIndexActionFixture(t)
	f.install(t, []string{"alpha"}, p.Claude)
	const stderr = "  查询中止\n第二行原文\n"
	testkit.Write(t, f.failure, stderr)
	posted := make(chan func(), 4)
	a := app.OpenWithPost(f.loc, func(fn func()) { posted <- fn })
	defer a.TerminateInFlight()
	next := func() {
		t.Helper()
		select {
		case publish := <-posted:
			publish()
		case <-time.After(10 * time.Second):
			t.Fatal("索引状态未发布")
		}
	}
	next()
	v := a.PreviewIndexMode(p.Claude, p.CLIIndex)
	if v == nil || v.ID == 0 {
		t.Fatalf("切换预览不可用：%+v", v)
	}
	if err := a.ConfirmIndexAction(v.ID); err != nil || a.Model().IndexActionResult == nil || !a.Model().IndexActionResult.Saving {
		t.Fatalf("确认未发布保存中状态：%v %+v", err, a.Model().IndexActionResult)
	}
	next()
	if r := a.Model().IndexActionResult; r.Saving || !r.Verifying || !r.WriteSucceeded {
		t.Fatalf("查询阶段应保留写入结果：%+v", r)
	}
	next()
	r := a.Model().IndexActionResult
	if r.Verifying || !r.ModeSaved || !r.WriteSucceeded || r.Err != nil || r.Health.Actual != p.CLIIndex || r.QueryMessage() != "已写入、查询未通过" ||
		r.QueryResult.Outcome != p.IndexQueryExit || r.QueryResult.ExitCode != 23 || r.QueryResult.Issue.Path != f.claude ||
		r.QueryResult.Issue.Reason == "" || r.QueryResult.Issue.RawErr != stderr || r.QueryResult.Next == "" ||
		app.Open(f.loc).Model().Records.IndexModes[p.Claude] != string(p.CLIIndex) {
		t.Errorf("查询失败与已保存模式未分列：摘要 %q，结果 %+v", r.QueryMessage(), r)
	}
	f.assertCalls(t, f.claude)
	beforeRecheck := disk(t, f.loc)
	if err := a.RecheckIndexQuery(p.Claude); err != nil {
		t.Fatal(err)
	}
	next()
	failed := a.Model().IndexActionResult
	if failed.WriteSucceeded || failed.ModeSaved || failed.QueryMessage() != "查询未通过" || failed.QueryResult != r.QueryResult ||
		!reflect.DeepEqual(beforeRecheck, disk(t, f.loc)) {
		t.Errorf("手动查询失败状态不符：摘要 %q，结果 %+v", failed.QueryMessage(), failed)
	}
	if err := os.Remove(f.failure); err != nil {
		t.Fatal(err)
	}
	a.InspectSurface(p.SurfaceScope{Host: p.Claude})
	next()
	before := disk(t, f.loc)
	if err := a.RecheckIndexQuery(p.Claude); err != nil || !a.Model().IndexActionResult.Verifying {
		t.Fatalf("手动核对未进入加载：%v %+v", err, a.Model().IndexActionResult)
	}
	next()
	r = a.Model().IndexActionResult
	if r.Verifying || r.WriteSucceeded || r.ModeSaved || r.QueryResult.Outcome != p.Verified || r.Health.State != p.IndexHealthy ||
		!reflect.DeepEqual(before, disk(t, f.loc)) {
		t.Fatalf("手动查询未只读核实：%+v", r)
	}
	f.assertCalls(t, f.claude, f.claude, f.claude)
}

func TestIndexActionsRepairAndSkippedPath(t *testing.T) {
	f := newIndexActionFixture(t)
	f.install(t, []string{"alpha", "bad\tpath"}, p.Claude)
	a := app.Open(f.loc)
	v := a.PreviewIndexMode(p.Claude, p.CLIIndex)
	invalid := filepath.Join(filepath.Dir(f.claude), "bad\tpath", "SKILL.md")
	checkSkip := func(skips []p.Skip) {
		t.Helper()
		if len(skips) != 1 || skips[0].Host != p.Claude || skips[0].Path != invalid || !strings.Contains(skips[0].Reason, "制表符") {
			t.Fatalf("无效路径应单列：%+v", skips)
		}
	}
	if v == nil {
		t.Fatal("切换预览缺失")
	}
	checkSkip(v.Skipped)
	r := confirmIndexAction(t, a, v)
	checkSkip(r.Skipped)
	if !r.WriteSucceeded || r.QueryResult.Outcome != p.Verified || r.Health.Rows != (p.Count{Value: 1, Known: true}) {
		t.Fatalf("有效条目应可写并通过真查询：%+v", r)
	}
	link, table := filepath.Join(f.claude, "search"), filepath.Join(f.claude, "index.json")
	registered := string(readFile(t, f.registry))
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	a.InspectSurface(p.SurfaceScope{Host: p.Claude})
	if a.Model().Inspection.Report.Indexes[0].Command != p.VerificationFailed {
		t.Fatal("缺少 search 应显示盘面故障")
	}
	f.assertCalls(t, f.claude)
	r = confirmIndexAction(t, a, a.PreviewIndexRepair(p.Claude))
	checkSkip(r.Skipped)
	if target, err := os.Readlink(link); target != f.helper || err != nil || r.ModeSaved || !r.WriteSucceeded || r.QueryResult.Outcome != p.Verified {
		t.Fatalf("修复搜索入口失败：%q %v %+v", target, err, r)
	}
	if a.Model().Inspection.Report.Indexes[0].Command != p.Verified || registered != string(readFile(t, f.registry)) {
		t.Fatal("修复应刷新所选宿主健康并保留登记")
	}
	checkProtection := func(path, reason, raw string) {
		t.Helper()
		before := disk(t, f.loc)
		v := a.PreviewIndexRepair(p.Claude)
		if v == nil || v.ID == 0 {
			t.Fatalf("未取得索引修复预览：%+v", v)
		}
		err := a.ConfirmIndexAction(v.ID)
		r := a.Model().IndexActionResult
		if err == nil || r == nil || r.ModeSaved || r.WriteSucceeded || r.QueryResult.Outcome != p.Unchecked ||
			r.Health.Selected != p.CLIIndex || r.RegistryUnknown || !slices.ContainsFunc(r.Issues, func(issue p.Issue) bool {
			return issue.Path == path && strings.Contains(issue.Reason, reason) && issue.RawErr == raw
		}) || !reflect.DeepEqual(before, disk(t, f.loc)) {
			t.Fatalf("保护失败或诊断有误：%v %+v", err, r)
		}
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, link, "外部占位")
	checkProtection(link, "请移走占位", "")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.helper, link); err != nil {
		t.Fatal(err)
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(readFile(t, table), &rows); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(filepath.Dir(f.claude), "foreign", "SKILL.md")
	rows = append(rows, json.RawMessage(fmt.Sprintf(`{"name":"外来","description":"原文","skill_md_path":%q}`, foreign)))
	writeJSON(t, table, rows)
	checkProtection(table, foreign, string(readFile(t, table)))
	f.assertCalls(t, f.claude, f.claude)
}

func TestIndexActionsS16MigrationCancelAndRegistryFailure(t *testing.T) {
	f := newIndexActionFixture(t)
	for _, version := range []int{1, 2} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			l := testkit.New(t)
			path := filepath.Join(support(l), "registry.json")
			writeJSON(t, path, registration(version))
			original := string(readFile(t, path))
			a := app.Open(l)
			before := disk(t, l)
			v := a.PreviewIndexMode(p.Claude, p.CLIIndex)
			if v == nil || v.ID == 0 || !v.WillMigrateRegistry || v.MigrationPath == "" || !reflect.DeepEqual(before, disk(t, l)) {
				t.Fatalf("迁移预览未只读披露留存：%+v", v)
			}
			a.CancelIndexAction()
			if err := a.ConfirmIndexAction(v.ID); err != nil || a.Model().IndexActionPreview != nil || !reflect.DeepEqual(before, disk(t, l)) {
				t.Fatalf("取消的确认产生副作用：%v", err)
			}
			v = a.PreviewIndexMode(p.Claude, p.CLIIndex)
			external := original + "\n"
			testkit.Write(t, path, external)
			before = disk(t, l)
			var commit *registry.CommitError
			err := a.ConfirmIndexAction(v.ID)
			r := a.Model().IndexActionResult
			if !errors.As(err, &commit) || commit.Reason != registry.ExternallyModified || r == nil || !r.RegistryUnknown ||
				r.RegistryReason != registry.ExternallyModified || r.ModeSaved || r.WriteSucceeded || !reflect.DeepEqual(before, disk(t, l)) {
				t.Fatalf("外部修改后应拒绝迁移并保留外部字节：%v %+v", err, r)
			}
			a.Rescan()
			v = a.PreviewIndexMode(p.Claude, p.CLIIndex)
			r = confirmIndexAction(t, a, v)
			if !r.ModeSaved || !r.WriteSucceeded || r.QueryResult.Outcome != p.NotApplicable || r.Health.State != p.IndexNotGenerated {
				t.Fatalf("零条按需应保存偏好并跳过查询：%+v", r)
			}
			a = app.Open(l)
			m := a.Model()
			if m.Records.SchemaVersion != 3 || m.Records.IndexModes[p.Claude] != string(p.CLIIndex) || a.PreviewIndexRepair(p.Claude).WillMigrateRegistry {
				t.Fatalf("升级和偏好未持久化：%+v", m.Records)
			}
			if err := a.RecheckIndexQuery(p.Claude); err != nil || a.Model().IndexActionResult.QueryResult.Outcome != p.NotApplicable ||
				!strings.Contains(a.Model().IndexActionResult.QueryResult.Issue.Reason, "零条按需技能") {
				t.Fatalf("零条 CLI 显式核对应返回无需查询：%v %+v", err, a.Model().IndexActionResult)
			}
			confirmIndexAction(t, a, a.PreviewIndexMode(p.Claude, p.StaticIndex))
			backups, err := filepath.Glob(filepath.Join(support(l), "registry.v*.pre-migration-*.json"))
			if err != nil || !slices.Equal(backups, []string{v.MigrationPath}) || string(readFile(t, v.MigrationPath)) != external {
				t.Fatalf("迁移应只保留确认前一份原件：%v %v", backups, err)
			}
		})
	}
	f.install(t, []string{"alpha"}, p.Claude)
	a := app.Open(f.loc)
	v := a.PreviewIndexMode(p.Claude, p.CLIIndex)
	if err := os.Remove(f.registry); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.loc.ConfigDir, "missing"), f.registry); err != nil {
		t.Fatal(err)
	}
	before := disk(t, f.loc)
	err := a.ConfirmIndexAction(v.ID)
	var commit *registry.CommitError
	r := a.Model().IndexActionResult
	if !errors.As(err, &commit) || commit.Reason != registry.CurrentUnverified || r == nil || !r.RegistryUnknown ||
		r.RegistryReason != registry.CurrentUnverified || r.WriteSucceeded || r.ModeSaved || len(r.Issues) != 1 ||
		r.Issues[0].Path != f.registry || r.Issues[0].RawErr == "" || !reflect.DeepEqual(before, disk(t, f.loc)) {
		t.Fatalf("不明登记应保留错误原文并停止索引写入：%v %+v", err, r)
	}
	a.Rescan()
	v = a.PreviewIndexRepair(p.Claude)
	if v == nil || v.ID != 0 || !v.RegistryUnknown || len(v.Issues) != 1 || v.Issues[0].Path != f.registry || !reflect.DeepEqual(before, disk(t, f.loc)) {
		t.Fatalf("受限登记应阻断修复预览并保持零写入：%+v", v)
	}
	f.assertCalls(t)
}
