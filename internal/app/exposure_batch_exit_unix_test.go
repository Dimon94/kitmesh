//go:build !windows

package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestBatch3SharedIndexExitDisclosesFinalGuidance(t *testing.T) {
	for _, third := range []bool{false, true} {
		name := "最后消费者"
		if third {
			name = "保留未选消费者"
		}
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
			levels := map[p.Host]p.ExposureLevel{
				p.Codex: p.Indexed, p.Claude: p.Indexed, p.Pi: p.Indexed, p.Antigravity: p.Indexed,
			}
			if third {
				batch1InstallPersonal(t, l, "three", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
			}
			_, one, originalOne := batch1InstallPersonal(t, l, "one", levels)
			a, two, originalTwo := batch1InstallPersonal(t, l, "two", levels)
			items := []p.Selection{batch2Selection(t, a, one.ID, originalOne.Path, p.Codex, p.Disabled)}
			for _, host := range []p.Host{p.Antigravity, p.Pi, p.Claude, p.Codex} {
				items = append(items, batch2Selection(t, a, two.ID, originalTwo.Path, host, p.Disabled))
			}
			for _, host := range []p.Host{p.Antigravity, p.Pi, p.Claude} {
				items = append(items, batch2Selection(t, a, one.ID, originalOne.Path, host, p.Disabled))
			}
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			beforeRule := readFile(t, rule)
			plan := a.PreviewExposurePlan("both", items)
			if plan.Err != nil || plan.ID == 0 || len(plan.Impact.Targets) != len(items) || len(plan.FirstGuidance) != 0 {
				t.Fatalf("批量停用预览不完整：%+v", plan)
			}
			if third && len(plan.ExitGuidance) != 0 || !third &&
				(len(plan.ExitGuidance) != 1 || plan.ExitGuidance[0].RulePath != rule || plan.ExitGuidance[0].Claim.ID != two.ID) {
				t.Fatalf("撤回指引披露不符：%+v", plan.ExitGuidance)
			}
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			for _, c := range a.Model().Records.Claims {
				if (c.ID == one.ID || c.ID == two.ID) && c.Level != p.Disabled {
					t.Fatalf("已选主张仍启用：%+v", c)
				}
			}
			if third {
				if !bytes.Equal(beforeRule, readFile(t, rule)) ||
					!slices.ContainsFunc(a.Model().Records.Claims, func(c p.Claim) bool {
						return c.Level == p.Indexed && c.Host == p.Antigravity
					}) {
					t.Fatal("未选消费者或共用指引被改动")
				}
			} else if _, err := os.Stat(rule); !os.IsNotExist(err) {
				t.Fatalf("最后消费者撤回后仍有指引：%v", err)
			}
			for _, root := range []string{".codex/skills", ".claude/skills", ".pi/agent/skills", ".gemini/config/skills"} {
				path := filepath.Join(l.Home, root, "kitmesh-skill-index", "catalog.tsv")
				data := string(readFile(t, path))
				if strings.Contains(data, "/one/") || strings.Contains(data, "/two/") ||
					third && root == ".gemini/config/skills" && !strings.Contains(data, "/three/") {
					t.Fatalf("索引与所选范围不符：%s %q", path, data)
				}
			}
		})
	}
}

func TestBatch3SharedIndexExitRejectsExternalRegistryBytes(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	levels := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	_, one, left := batch1InstallPersonal(t, l, "one", levels)
	a, two, right := batch1InstallPersonal(t, l, "two", levels)
	plan := a.PreviewExposurePlan("both", []p.Selection{
		batch2Selection(t, a, one.ID, left.Path, p.Codex, p.Disabled),
		batch2Selection(t, a, two.ID, right.Path, p.Codex, p.Disabled),
	})
	if plan.Err != nil || plan.ID == 0 {
		t.Fatalf("批量停用预览失败：%+v", plan)
	}
	root := filepath.Join(l.Home, ".codex", "skills")
	table := filepath.Join(root, "kitmesh-skill-index", "catalog.tsv")
	beforeTable := readFile(t, table)
	reg := filepath.Join(support(l), "registry.json")
	beforeReg := string(readFile(t, reg))
	edited := `{"externalExtension":{"keep":true},` + strings.TrimPrefix(beforeReg, "{")
	testkit.Write(t, reg, edited)
	if err := a.ConfirmExposurePlan(plan.ID); err == nil {
		t.Fatal("登记在确认后被外部编辑，批次仍执行")
	}
	if !bytes.Equal(beforeTable, readFile(t, table)) || string(readFile(t, reg)) != edited {
		t.Fatal("拒绝时改动了索引或外部登记")
	}
	for _, target := range plan.Impact.Targets {
		readFile(t, filepath.Join(target.Path, "SKILL.md"))
	}
}

func TestBatch3StopPreflightDisclosesIssueAndPreservesFailedTarget(t *testing.T) {
	for _, tc := range []struct {
		name, want string
	}{
		{"rule", "标记或指引冲突"},
		{"table", "无效或重复的行"},
		{"marker", "无法核实该索引的宿主及归属"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScopedIndexFixture(t)
			bad, badBytes := stopPreflightDamage(f, tc.name)
			testkit.Write(t, bad, badBytes)
			f.app.Rescan()
			stops := f.choose(t, p.Antigravity, p.Disabled, p.Disabled)
			change := batch2Selection(t, f.app, f.one.ID, f.oneOriginal.Path, p.Codex, p.ManualOnly)
			plan := planScopedIndex(t, f.app, append(stops, change), 3)
			first, second, other := plan.Impact.Targets[0], plan.Impact.Targets[1], plan.Impact.Targets[2]
			want := second.Work.ExitIssue
			if want == nil || want.Path != bad || !strings.Contains(want.Reason, tc.want) ||
				!strings.Contains(want.Reason, "请") || other.Work.ExitIssue != nil {
				t.Fatalf("预检未披露具体文件、原因和处理提示：%+v %+v", want, other.Work.ExitIssue)
			}
			if tc.name == "rule" {
				if first.Work.ExitIssue != nil {
					t.Fatalf("保留指引的停用目标也被拒：%+v", first.Work.ExitIssue)
				}
			} else if first.Work.ExitIssue == nil || *first.Work.ExitIssue != *want {
				t.Fatalf("受同一索引冲突影响的目标未披露同一问题：%+v", first.Work.ExitIssue)
			}
			body := filepath.Join(second.Path, "SKILL.md")
			policy := filepath.Join(second.Path, "agents", "openai.yaml")
			marker := filepath.Join(second.Path, ".kitmesh-managed.json")
			before := snapshotStopFiles(t, bad, body, policy, marker)
			if tc.name != "rule" {
				for path, data := range snapshotStopFiles(t, f.table, f.rule, filepath.Join(first.Path, "SKILL.md")) {
					before[path] = data
				}
			}
			if err := f.app.ConfirmExposurePlan(plan.ID); err == nil ||
				!strings.Contains(err.Error(), bad) || !strings.Contains(err.Error(), want.Reason) {
				t.Errorf("确认未返回预览所示问题：%v", err)
			}
			report := f.app.Model().ExposureReport
			if report == nil || !slices.ContainsFunc(report.Outcomes, func(out app.ExposureTargetOutcome) bool {
				return out.ID == f.two.ID && out.Host == p.Antigravity &&
					out.Readback.Entry == p.VerificationFailed && slices.Equal(out.Readback.Issues, []p.Issue{*want})
			}) {
				t.Fatalf("停用回执的路径或原因与预检不一致：%+v", report)
			}
			reopened := app.Open(f.loc)
			exposureClaim(t, reopened, stops[1], p.Indexed)
			exposureClaim(t, reopened, change, p.ManualOnly)
			if tc.name == "rule" {
				exposureClaim(t, reopened, stops[0], p.Disabled)
				if _, err := os.Stat(first.Path); !os.IsNotExist(err) {
					t.Errorf("正常停用的入口仍在：%v", err)
				}
				if got := readFile(t, f.table); bytes.Contains(got, []byte("/one/SKILL.md")) ||
					!bytes.Contains(got, []byte("/two/SKILL.md")) {
					t.Errorf("拒绝目标的行未保留：%s", got)
				}
			} else {
				exposureClaim(t, reopened, stops[0], p.Indexed)
			}
			assertStopFiles(t, before)
		})
	}
}

func TestBatch3StopPreflightChangesInvalidateConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, pre, post string
	}{
		{"故障已修复", "rule", ""},
		{"确认前损坏", "", "table"},
		{"出错文件变化", "table", "marker"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newScopedIndexFixture(t)
			prePath, preBad := stopPreflightDamage(f, tc.pre)
			var initial []byte
			if tc.pre != "" {
				initial = readFile(t, prePath)
				testkit.Write(t, prePath, preBad)
				f.app.Rescan()
			}
			plan := planScopedIndex(t, f.app, f.choose(t, p.Antigravity, p.Disabled, p.Disabled), 2)
			if tc.pre != "" {
				testkit.Write(t, prePath, string(initial))
			}
			verifyStaleStopPreflight(t, f, plan, tc.post)
		})
	}
}

func verifyStaleStopPreflight(t *testing.T, f scopedIndexFixture, plan *app.ExposureConfirm, post string) {
	t.Helper()
	postPath, bad := stopPreflightDamage(f, post)
	if post != "" {
		testkit.Write(t, postPath, bad)
	}
	files := []string{f.table, f.rule, filepath.Join(filepath.Dir(f.table), ".kitmesh-managed.json")}
	for _, target := range plan.Impact.Targets {
		for _, leaf := range []string{"SKILL.md", ".kitmesh-managed.json", "agents/openai.yaml"} {
			files = append(files, filepath.Join(target.Path, leaf))
		}
	}
	raw, before := batch1RegistryBytes(t, f.loc), snapshotStopFiles(t, files...)
	err := f.app.ConfirmExposurePlan(plan.ID)
	fresh := f.app.Model().ExposurePreview
	if err == nil || fresh == nil || !fresh.Stale || fresh.ID != 0 || !strings.Contains(err.Error(), "未改动文件") {
		t.Errorf("预检变化未作废旧确认：%v", err)
	}
	if fresh != nil {
		for _, target := range fresh.Impact.Targets {
			got := target.Work.ExitIssue
			if post == "" && got != nil || post != "" && (got == nil || got.Path != postPath) {
				t.Errorf("作废后的披露未反映当前文件：%+v", got)
			}
		}
	}
	if !bytes.Equal(raw, batch1RegistryBytes(t, f.loc)) {
		t.Fatal("旧确认改写了登记")
	}
	assertStopFiles(t, before)
}

func stopPreflightDamage(f scopedIndexFixture, kind string) (string, string) {
	switch kind {
	case "rule":
		return f.rule, "<!-- kitmesh:skill-discovery:broken -->\n"
	case "table":
		return f.table, "broken\n"
	case "marker":
		return filepath.Join(filepath.Dir(f.table), ".kitmesh-managed.json"), "broken"
	default:
		return "", ""
	}
}

func snapshotStopFiles(t *testing.T, paths ...string) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte, len(paths))
	for _, path := range paths {
		out[path] = readFile(t, path)
	}
	return out
}

func assertStopFiles(t *testing.T, before map[string][]byte) {
	t.Helper()
	for path, data := range before {
		if !bytes.Equal(data, readFile(t, path)) {
			t.Errorf("拒绝后文件变化：%s", path)
		}
	}
}

func TestBatch3StopPreflightIndexMarkerAccess(t *testing.T) {
	for _, where := range []string{"目录", "标记文件"} {
		t.Run(where, func(t *testing.T) {
			f := newScopedIndexFixture(t)
			indexDir := filepath.Dir(f.table)
			marker := filepath.Join(indexDir, ".kitmesh-managed.json")
			paths := []string{f.rule, f.table, marker}
			for _, slug := range []string{"one", "two"} {
				paths = append(paths, filepath.Join(filepath.Dir(indexDir), slug, "SKILL.md"))
			}
			raw, before := batch1RegistryBytes(t, f.loc), snapshotStopFiles(t, paths...)
			blockedPath := indexDir
			if where == "标记文件" {
				blockedPath = marker
			}
			restore := restrictStopAccess(t, blockedPath)
			_, readErr := os.ReadFile(marker)
			if !os.IsPermission(readErr) {
				t.Fatalf("夹具没有触发真正的访问错误：%v", readErr)
			}
			f.app.Rescan()
			items := f.choose(t, p.Antigravity, p.Disabled, p.Disabled)
			plan := planScopedIndex(t, f.app, items, 2)
			for _, target := range plan.Impact.Targets {
				assertStopAccessIssue(t, target.Work.ExitIssue, marker)
			}
			err := f.app.ConfirmExposurePlan(plan.ID)
			if err == nil || !strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), "permission denied") {
				t.Errorf("确认回执未保留原始访问错误：%v", err)
			}
			restore()
			if !bytes.Equal(raw, batch1RegistryBytes(t, f.loc)) {
				t.Fatal("因访问错误拒绝时改写了登记")
			}
			assertStopFiles(t, before)
			f.app.Rescan()
			retry := planScopedIndex(t, f.app, items, 2)
			if err := f.app.ConfirmExposurePlan(retry.ID); err != nil {
				t.Fatal(err)
			}
			reopened := app.Open(f.loc)
			for _, item := range items {
				exposureClaim(t, reopened, item, p.Disabled)
			}
		})
	}
}

func TestBatch3StopPreflightEntryFileAccess(t *testing.T) {
	for _, leaf := range []string{".kitmesh-managed.json", "SKILL.md", "agents/openai.yaml"} {
		t.Run(filepath.Base(leaf), func(t *testing.T) {
			f := newScopedIndexFixture(t)
			dir := filepath.Join(filepath.Dir(filepath.Dir(f.table)), "two")
			path := filepath.Join(dir, leaf)
			raw, before := batch1RegistryBytes(t, f.loc), snapshotStopFiles(t, path, f.table, f.rule)
			restore := restrictStopAccess(t, path)
			f.app.Rescan()
			items := f.choose(t, p.Antigravity, p.Indexed, p.Disabled)[1:]
			plan := f.app.PreviewExposurePlan("S6", items)
			if plan.ID != 0 || len(plan.Impact.Skipped) != 1 {
				t.Fatalf("不可读的入口应在停用预览时拒绝：%+v", plan)
			}
			assertStopAccessIssue(t, &plan.Impact.Skipped[0].Issue, path)
			restore()
			if !bytes.Equal(raw, batch1RegistryBytes(t, f.loc)) {
				t.Fatal("入口核对失败后改写了登记")
			}
			assertStopFiles(t, before)
			f.app.Rescan()
			retry := planScopedIndex(t, f.app, items, 1)
			if err := f.app.ConfirmExposurePlan(retry.ID); err != nil {
				t.Fatal(err)
			}
			exposureClaim(t, app.Open(f.loc), items[0], p.Disabled)
		})
	}
}

func restrictStopAccess(t *testing.T, path string) func() {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	restore := func() {
		t.Helper()
		if err := os.Chmod(path, info.Mode().Perm()); err != nil && !os.IsNotExist(err) {
			t.Errorf("恢复临时夹具权限失败：%v", err)
		}
	}
	t.Cleanup(restore)
	return restore
}

func assertStopAccessIssue(t *testing.T, issue *p.Issue, path string) {
	t.Helper()
	if issue == nil || issue.Path != path || !strings.Contains(issue.RawErr, path) || !strings.Contains(issue.RawErr, "permission denied") ||
		strings.Contains(issue.Reason, "permission denied") ||
		!strings.Contains(issue.Reason, "恢复访问权限后重新选择") {
		t.Errorf("访问错误未保留实际路径、原始错误和恢复方法：%+v", issue)
	}
}
