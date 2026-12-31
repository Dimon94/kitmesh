//go:build !windows

package app_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type scopedIndexFixture struct {
	app                      *app.App
	loc                      p.Locations
	one, two                 p.Skill
	oneOriginal, twoOriginal p.Original
	table, rule              string
}

func newScopedIndexFixture(t *testing.T) scopedIndexFixture {
	t.Helper()
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "antigravity", "codex")
	levels := map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed, p.Codex: p.Direct}
	_, one, o := batch1InstallPersonal(t, l, "one", levels)
	a, two, q := batch1InstallPersonal(t, l, "two", levels)
	return scopedIndexFixture{a, l, one, two, o, q,
		filepath.Join(l.Home, ".gemini", "config", "skills", "kitmesh-skill-index", "catalog.tsv"),
		filepath.Join(l.Home, ".gemini", "GEMINI.md")}
}

func (f scopedIndexFixture) choose(t *testing.T, oneHost p.Host, oneLevel, twoLevel p.ExposureLevel) []p.Selection {
	t.Helper()
	return []p.Selection{
		batch2Selection(t, f.app, f.one.ID, f.oneOriginal.Path, oneHost, oneLevel),
		batch2Selection(t, f.app, f.two.ID, f.twoOriginal.Path, p.Antigravity, twoLevel),
	}
}

func TestS6IndexScope(t *testing.T) {
	t.Run("末行前保护用户查询文件", func(t *testing.T) {
		f := newScopedIndexFixture(t)
		plan := planScopedIndex(t, f.app, f.choose(t, p.Antigravity, p.Disabled, p.Direct), 2)
		search := filepath.Join(filepath.Dir(f.table), "search")
		testkit.Write(t, search, "用户文件")
		if err := f.app.ConfirmExposurePlan(plan.ID); err == nil || !strings.Contains(err.Error(), search) {
			t.Errorf("未报告实际占位：%v", err)
		}
		if data, err := os.ReadFile(search); err != nil || string(data) != "用户文件" {
			t.Fatalf("普通查询文件受损：%q %v", data, err)
		}
		if _, err := os.Stat(f.rule); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("单项重选保留手工索引行", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		_, one, o := batch1InstallPersonal(t, l, "one", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Direct})
		a, two, q := batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		table := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")
		custom := bytes.Replace(readFile(t, table), []byte("说明 one"), []byte("CUSTOM ONE"), 1)
		testkit.Write(t, table, string(custom))
		items := []p.Selection{
			batch2Selection(t, a, one.ID, o.Path, p.Claude, p.Disabled),
			batch2Selection(t, a, two.ID, q.Path, p.Codex, p.Indexed),
		}
		initial := planScopedIndex(t, a, items, 2)
		if err := os.Chmod(filepath.Dir(table), 0500); err != nil {
			t.Fatal(err)
		}
		first := a.ConfirmExposurePlan(initial.ID)
		if err := os.Chmod(filepath.Dir(table), 0755); err != nil {
			t.Fatal(err)
		}
		if first == nil || !bytes.Equal(readFile(t, table), custom) {
			t.Fatalf("初次失败或原表对照不符：%v", first)
		}
		retry := planScopedIndex(t, a, items[1:], 1)
		if err := a.ConfirmExposurePlan(retry.ID); err != nil {
			t.Fatal(err)
		}
		got := readFile(t, table)
		if !bytes.HasPrefix(got, custom) || !bytes.Contains(got, []byte("/two/SKILL.md")) {
			t.Fatalf("只补缺项却改动了旧行：%s", got)
		}
	})

	t.Run("缺行的未选技能仍保留指引", func(t *testing.T) {
		f := newScopedIndexFixture(t)
		lines := bytes.SplitAfter(readFile(t, f.table), []byte{10})
		testkit.Write(t, f.table, string(bytes.Join(lines[:2], nil)))
		before := readFile(t, f.rule)
		items := []p.Selection{
			batch2Selection(t, f.app, f.one.ID, f.oneOriginal.Path, p.Antigravity, p.Direct),
			batch2Selection(t, f.app, f.two.ID, f.twoOriginal.Path, p.Codex, p.Indexed),
		}
		plan := planScopedIndex(t, f.app, items, 2)
		if err := f.app.ConfirmExposurePlan(plan.ID); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(readFile(t, f.rule), before) || !bytes.Equal(readFile(t, f.table), lines[0]) {
			t.Fatal("未选技能的指引或索引目录受损")
		}
	})

	t.Run("撤回失败保持按需并重选补完", func(t *testing.T) {
		f := newScopedIndexFixture(t)
		items := f.choose(t, p.Codex, p.Disabled, p.Direct)
		before := readFile(t, f.table)
		initial := planScopedIndex(t, f.app, items, 2)
		if err := os.Chmod(filepath.Dir(f.table), 0500); err != nil {
			t.Fatal(err)
		}
		first := f.app.ConfirmExposurePlan(initial.ID)
		if err := os.Chmod(filepath.Dir(f.table), 0755); err != nil {
			t.Fatal(err)
		}
		if first == nil || !bytes.Equal(before, readFile(t, f.table)) {
			t.Fatalf("初次失败或原表对照不符：%v", first)
		}
		exposureClaim(t, f.app, items[1], p.Indexed)
		retry := planScopedIndex(t, f.app, items, 1)
		if err := f.app.ConfirmExposurePlan(retry.ID); err != nil {
			t.Fatal(err)
		}
		want := bytes.SplitAfter(before, []byte{10})
		if got := readFile(t, f.table); !bytes.Equal(got, bytes.Join(want[:2], nil)) {
			t.Fatalf("未精确撤回已选旧行：%s", got)
		}
	})

	t.Run("停用原件正文变化使整份确认失效", func(t *testing.T) {
		f := newScopedIndexFixture(t)
		items := []p.Selection{
			batch2Selection(t, f.app, f.one.ID, f.oneOriginal.Path, p.Antigravity, p.Disabled),
			batch2Selection(t, f.app, f.two.ID, f.twoOriginal.Path, p.Codex, p.Indexed),
		}
		plan := planScopedIndex(t, f.app, items, 2)
		before, table := batch1RegistryBytes(t, f.loc), readFile(t, f.table)
		source := filepath.Join(string(f.oneOriginal.Path), "SKILL.md")
		testkit.Write(t, source, string(readFile(t, source))+"\n手改原件\n")
		if err := f.app.ConfirmExposurePlan(plan.ID); err == nil || !bytes.Equal(before, batch1RegistryBytes(t, f.loc)) ||
			!bytes.Equal(table, readFile(t, f.table)) {
			t.Fatalf("过期凭据执行了停用或改档：%v", err)
		}
	})

	t.Run("混合档位披露末位指引", func(t *testing.T) {
		f := newScopedIndexFixture(t)
		plan := planScopedIndex(t, f.app, f.choose(t, p.Antigravity, p.Disabled, p.Direct), 2)
		if len(plan.ExitGuidance) != 1 || plan.ExitGuidance[0].RulePath != f.rule || plan.ExitGuidance[0].Claim.ID != f.two.ID {
			t.Fatalf("未披露最后撤回指引的改档项：%+v", plan.ExitGuidance)
		}
		if err := f.app.ConfirmExposurePlan(plan.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(f.rule); !os.IsNotExist(err) {
			t.Fatalf("待撤指引仍在：%v", err)
		}
	})
}

func TestLoadExposureS25SessionFIFODoesNotBlockPublishing(t *testing.T) {
	for _, confirmation := range []bool{false, true} {
		t.Run(fmt.Sprintf("confirmation=%t", confirmation), func(t *testing.T) {
			l, _, sk, orig, _ := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
			posted := make(chan func(), 8)
			post := func(f func()) { posted <- f }
			publish := func() {
				t.Helper()
				select {
				case f := <-posted:
					f()
				case <-time.After(3 * time.Second):
					t.Fatal("会话管道阻止了列表或确认结果的发布")
				}
			}
			var a *app.App
			if confirmation {
				a = app.OpenWithPost(l, post)
				publish()
			}
			dir := filepath.Join(l.Home, ".codex", "sessions")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(filepath.Join(dir, "blocked.jsonl"), 0600); err != nil {
				t.Fatal(err)
			}
			if confirmation {
				plan := planScopedIndex(t, a, []p.Selection{batch2Selection(t, a, sk.ID, orig.Path, p.Codex, p.Direct)}, 1)
				if err := a.ConfirmExposurePlan(plan.ID); err != nil {
					t.Fatal(err)
				}
			} else {
				a = app.OpenWithPost(l, post)
			}
			publish()
			if !a.Model().Loaded || confirmation && (a.Model().ExposureReport == nil || a.Model().ExposureReport.Err != nil) {
				t.Fatalf("会话管道影响了技能列表或确认结果：%+v", a.Model().ExposureReport)
			}
			if confirmation {
				rows := readUsageHistory(t, loadreport.NewHistory(l))
				if len(rows) != 2 || rows[1].Skills[0].Level != p.Direct {
					t.Fatalf("确认发布前应完成快照写入：%+v", rows)
				}
			}
			done := make(chan struct{})
			go func() { a.TerminateInFlight(); close(done) }()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("会话管道阻止了退出")
			}
		})
	}
}

func TestLoadExposureS25SameLevelIndexRepairKeepsHistoryUntilVerified(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("需要可限制的文件权限")
	}
	l, _, sk, orig, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.ManualOnly)
	a := app.Open(l)
	history := loadreport.NewHistory(l)
	previous := readUsageHistory(t, history)
	if len(previous) != 1 || len(previous[0].Skills) != 1 || previous[0].Skills[0].Level != p.ManualOnly {
		t.Fatalf("缺少原仅手动用法：%+v", previous)
	}
	historyPath := usageHistoryPath(l)
	oldHistory := readFile(t, historyPath)
	rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	const userRule = "个人指引\n"
	testkit.Write(t, rule, userRule)
	chmodPath(t, rule, 0444)
	t.Cleanup(func() { chmodPath(t, rule, 0644) })

	item := batch2Selection(t, a, sk.ID, orig.Path, p.Antigravity, p.Indexed)
	plan := planScopedIndex(t, a, []p.Selection{item}, 1)
	if err := a.ConfirmExposurePlan(plan.ID); err == nil || !strings.Contains(err.Error(), rule) {
		t.Fatalf("首次改档应在写指引时中断：%v", err)
	}
	exposureClaim(t, a, item, p.Indexed)
	if !bytes.Equal(oldHistory, readFile(t, historyPath)) {
		t.Fatal("首次改档为未核实的档位写入了历史")
	}

	registryBytes := batch1RegistryBytes(t, l)
	if err := os.Remove(table); err != nil {
		t.Fatal(err)
	}
	repair := planScopedIndex(t, a, []p.Selection{item}, 1)
	target := repair.Impact.Targets[0]
	if !target.Work.AddIndexRow || !target.Work.AppendRule || len(target.Work.EntryFiles) != 0 {
		t.Fatalf("重选同档应只补索引行和指引：%+v", target.Work)
	}
	view := a.Model().Load
	if err := a.ConfirmExposurePlan(repair.ID); err == nil || !strings.Contains(err.Error(), rule) {
		t.Fatalf("同档修复应在写指引时中断：%v", err)
	}
	report := a.Model().ExposureReport
	if report == nil || len(report.Outcomes) != 1 || report.Outcomes[0].Readback.Index != p.VerificationFailed ||
		!bytes.Contains(readFile(t, table), []byte(filepath.Join(target.Path, "SKILL.md"))) ||
		!bytes.Equal(registryBytes, batch1RegistryBytes(t, l)) || string(readFile(t, rule)) != userRule {
		t.Fatalf("同档修复未到达已写索引行但指引仍缺失的阶段：%+v", report)
	}
	if a.Model().Load != view || !bytes.Equal(oldHistory, readFile(t, historyPath)) {
		t.Fatal("不完整的同档修复改动了原用法")
	}
	a.RecheckExposure()
	if !bytes.Equal(oldHistory, readFile(t, historyPath)) {
		t.Fatal("重查把未核实的宿主用法写入历史")
	}

	chmodPath(t, rule, 0644)
	health := projection.New(l, "").SyncIndex(p.Antigravity, a.Model().Records)
	if health.State != p.IndexHealthy || len(health.Issues) != 0 {
		t.Fatalf("补齐指引失败：%+v", health)
	}
	a.RecheckExposure()
	rows := readUsageHistory(t, history)
	if len(rows) != 2 || !rows[0].At.Equal(previous[0].At) || rows[0].Host != previous[0].Host ||
		rows[0].IndexTokens != previous[0].IndexTokens || !slices.Equal(rows[0].Skills, previous[0].Skills) ||
		rows[1].Host != p.Antigravity || rows[1].IndexTokens == 0 || len(rows[1].Skills) != 1 ||
		rows[1].Skills[0].Level != p.Indexed {
		t.Fatalf("恢复后的刷新应保留旧记录并追加核实的按需用法：%+v", rows)
	}
}

func TestRecheckExposureRefreshesRecoveredPersonalUsage(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("需要可限制的文件权限")
	}
	t.Run("改档", func(t *testing.T) {
		l, _, sk, orig, _ := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.ManualOnly)
		a := app.Open(l)
		h := loadreport.NewHistory(l)
		historyPath := usageHistoryPath(l)
		old := readFile(t, historyPath)
		rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
		testkit.Write(t, rule, "个人指引\n")
		item := batch2Selection(t, a, sk.ID, orig.Path, p.Antigravity, p.Indexed)
		plan := planScopedIndex(t, a, []p.Selection{item}, 1)
		chmodPath(t, rule, 0444)
		t.Cleanup(func() { chmodPath(t, rule, 0644) })
		if err := a.ConfirmExposurePlan(plan.ID); err == nil || !strings.Contains(err.Error(), rule) {
			t.Fatalf("未到达指引发布失败：%v", err)
		}
		exposureClaim(t, a, item, p.Indexed)
		if !bytes.Equal(old, readFile(t, historyPath)) {
			t.Fatal("未完整生效的档位进入了历史")
		}
		chmodPath(t, rule, 0644)
		if got := projection.New(l, "").SyncIndex(p.Antigravity, a.Model().Records); got.State != p.IndexHealthy || len(got.Issues) != 0 {
			t.Fatalf("补齐指引失败：%+v", got)
		}
		a.RecheckExposure()
		rows := readUsageHistory(t, h)
		if !a.Model().ExposureReport.Rechecked || len(rows) != 2 || len(rows[1].Skills) != 1 ||
			rows[1].Skills[0].Level != p.Indexed || rows[1].IndexTokens == 0 {
			t.Fatalf("重查没有追加已核实的按需用法：%+v", rows)
		}
		after := readFile(t, historyPath)
		a.RecheckExposure()
		if !bytes.Equal(after, readFile(t, historyPath)) {
			t.Fatal("重复重查写入了重复用法")
		}
	})
	checkStop := func(t *testing.T, partial bool) {
		l, _, sk, _, table := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
		t.Setenv("HOME", l.Home)
		posted := make(chan func(), 8)
		a := app.OpenWithPost(l, func(f func()) { posted <- f })
		defer a.TerminateInFlight()
		publish := func() {
			t.Helper()
			select {
			case f := <-posted:
				f()
			case <-time.After(5 * time.Second):
				t.Fatal("未收到后台结果")
			}
		}
		publish()
		historyPath := usageHistoryPath(l)
		plan := a.PreviewExit("one", sk.ID, app.ExitStopHost, p.Codex)
		if plan.ID == 0 || plan.Err != nil || len(plan.Impact.Targets) != 1 {
			t.Fatalf("停用预览失败：%+v", plan)
		}
		entry := plan.Impact.Targets[0].Path
		agents := filepath.Join(entry, "agents")
		body, marker := filepath.Join(entry, "SKILL.md"), filepath.Join(entry, ".kitmesh-managed.json")
		policy, registry := filepath.Join(agents, "openai.yaml"), filepath.Join(support(l), "registry.json")
		before := snapshotStopFiles(t, historyPath, table, body, policy, marker, registry)
		var restoreAccess func()
		if partial {
			restoreAccess = lockExitSkillBody(t, entry)
		} else {
			chmodPath(t, agents, 0555)
			restoreAccess = func() { chmodPath(t, agents, 0755) }
			t.Cleanup(restoreAccess)
		}
		if err := a.ConfirmExposurePlan(plan.ID); err != nil {
			t.Fatal(err)
		}
		publish()
		if report := a.Model().ExposureReport; report == nil || report.Err == nil || !strings.Contains(report.Err.Error(), entry) {
			t.Fatalf("未到达入口撤回失败：%+v", report)
		}
		restoreAccess()
		projector := projection.New(l, "")
		if partial {
			assertStopFiles(t, map[string][]byte{
				historyPath: before[historyPath], body: before[body], marker: before[marker], registry: before[registry],
			})
			assertExitPathMissing(t, policy)
			data, err := os.ReadFile(table)
			if err != nil && !os.IsNotExist(err) || bytes.Contains(data, []byte(body)) {
				t.Fatalf("部分撤回后索引仍指向旧入口：%q %v", data, err)
			}
			testkit.Write(t, policy, string(before[policy]))
			if got := projector.SyncIndex(p.Codex, a.Model().Records); got.State != p.IndexHealthy || len(got.Issues) != 0 {
				t.Fatalf("恢复策略后应能补回原索引：%+v", got)
			}
		} else {
			assertStopFiles(t, before)
			if got := projector.InspectIndex(p.Codex, p.StaticIndex); got.State != p.IndexHealthy || len(got.Issues) != 0 {
				t.Fatalf("权限失败后原索引不健康：%+v", got)
			}
		}
		testkit.Write(t, filepath.Join(l.Home, ".codex", "sessions", "recovered.jsonl"),
			fmt.Sprintf("{\"type\":\"session_meta\",\"timestamp\":%q}\n", time.Now().UTC().Format(time.RFC3339Nano)))
		prior := a.Model().Load
		a.RecheckExposure()
		if m := a.Model(); !m.ExposureReport.Rechecked || m.Load != prior || m.ExposurePreview != nil {
			t.Fatal("重新检查应先发布只读结果，再发布后台会话统计")
		}
		publish()
		report := openedLoad(t, a)
		if !a.Model().ExposureReport.Rechecked || len(report.Hosts) != 1 || report.Hosts[0].Startups != (p.Count{Known: true, Value: 1}) ||
			!bytes.Equal(before[historyPath], readFile(t, historyPath)) {
			t.Fatalf("重查没有按恢复的旧档刷新统计并保留历史：%+v", report)
		}
		a.RecheckExposure()
		publish()
		if !bytes.Equal(before[historyPath], readFile(t, historyPath)) {
			t.Fatal("重复重查追加了用法")
		}
	}
	t.Run("停用", func(t *testing.T) { checkStop(t, false) })
	t.Run("部分停用后恢复索引", func(t *testing.T) { checkStop(t, true) })
}

func TestRecheckExposureRetriesReadOnlyEntryWithoutRewritingHistory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("需要可限制的目录权限")
	}
	l, _, sk, orig, table := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
	t.Setenv("HOME", l.Home)
	_, other, otherOrig := batch1InstallPersonal(t, l, "other", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	a := app.Open(l)
	historyPath := usageHistoryPath(l)
	history := loadreport.NewHistory(l)
	oldRows := readUsageHistory(t, history)
	first := a.PreviewExit("one", sk.ID, app.ExitStopHost, p.Codex)
	if first.ID == 0 || first.Err != nil || len(first.Impact.Targets) != 1 {
		t.Fatalf("退出预览失败：%+v", first)
	}
	entry := first.Impact.Targets[0].Path
	before := snapshotStopFiles(t, historyPath, table, filepath.Join(entry, "agents", "openai.yaml"),
		filepath.Join(entry, "SKILL.md"), filepath.Join(entry, ".kitmesh-managed.json"), filepath.Join(support(l), "registry.json"))
	chmodPath(t, entry, 0500)
	t.Cleanup(func() { _ = os.Chmod(entry, 0755) })
	err := a.ConfirmExposurePlan(first.ID)
	chmodPath(t, entry, 0755)
	if err == nil || !strings.Contains(err.Error(), entry) || !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("入口只读应在写入前失败：%v", err)
	}
	assertStopFiles(t, before)
	if got := projection.New(l, "").InspectIndex(p.Codex, p.StaticIndex); got.State != p.IndexHealthy || got.Rows.Value != 2 {
		t.Errorf("权限失败后应直接读到健康且完整的原索引：%+v", got)
	}

	a.RecheckExposure()
	if m := a.Model(); m.ExposurePreview != nil || !m.ExposureReport.Rechecked {
		t.Fatalf("失败后重查应只刷新报告：%+v", m.ExposurePreview)
	}
	assertStopFiles(t, before)
	next := a.PreviewExit("one", sk.ID, app.ExitStopHost, p.Codex)
	if next.ID == first.ID {
		t.Fatal("重新选择应使用新确认")
	}
	confirmExitOwnership(t, a, next, app.ExitStopHost)
	assertExitPathMissing(t, entry)
	exposureClaim(t, a, batch2Selection(t, a, sk.ID, orig.Path, p.Codex, p.Disabled), p.Disabled)
	exposureClaim(t, a, batch2Selection(t, a, other.ID, otherOrig.Path, p.Codex, p.Indexed), p.Indexed)
	if got := projection.New(l, "").InspectIndex(p.Codex, p.StaticIndex); got.State != p.IndexHealthy || got.Rows != (p.Count{Known: true, Value: 1}) {
		t.Fatalf("退出后其他技能索引未恢复：%+v", got)
	}
	if !strings.Contains(string(readFile(t, table)), filepath.Join(filepath.Dir(entry), "other", "SKILL.md")) {
		t.Fatal("其他技能的索引行丢失")
	}
	rows := readUsageHistory(t, history)
	if len(rows) != len(oldRows)+1 || !reflect.DeepEqual(rows[:len(oldRows)], oldRows) {
		t.Fatalf("成功停用应保留既有历史并追加本次用法：%+v", rows)
	}
}
