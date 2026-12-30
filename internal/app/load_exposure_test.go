package app_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestLoadExposureS25UsesVerifiedPublication(t *testing.T) {
	for _, failure := range []bool{false, true} {
		name := "发布成功"
		if failure {
			name = "发布失败后重选"
		}
		t.Run(name, func(t *testing.T) {
			l, a, skill, original, table := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
			a = app.Open(l)
			history := loadreport.NewHistory(l)
			initial := readUsageHistory(t, history)
			if len(initial) != 1 || len(initial[0].Skills) != 1 || initial[0].Skills[0].Level != p.Indexed || initial[0].IndexTokens == 0 {
				t.Fatalf("缺少按需起点：%+v", initial)
			}
			historyPath := usageHistoryPath(l)
			if err := os.Remove(historyPath); err != nil {
				t.Fatal(err)
			}
			initial[0].At = time.Now().Add(-time.Hour)
			if err := history.Append(initial); err != nil {
				t.Fatal(err)
			}
			at := initial[0].At.Add(time.Minute).UTC().Format(time.RFC3339)
			testkit.Write(t, filepath.Join(l.Home, ".codex", "sessions", "s25.jsonl"),
				fmt.Sprintf("{\"type\":\"session_meta\",\"timestamp\":%q}\n", at))
			a.RefreshLoadReport()
			initialBytes := readFile(t, historyPath)
			item := batch2Selection(t, a, skill.ID, original.Path, p.Codex, p.Direct)
			plan := planScopedIndex(t, a, []p.Selection{item}, 1)
			dir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
			if failure {
				if os.Geteuid() == 0 || runtime.GOOS == "windows" {
					t.Skip("需要可限制的文件权限")
				}
				chmodPath(t, dir, 0500)
				t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
			}
			if err := a.ConfirmExposurePlan(plan.ID); (err != nil) != failure {
				t.Fatalf("发布结果不符：%v", err)
			}
			if failure {
				exposureClaim(t, a, item, p.Direct)
				a.RefreshLoadReport()
				if !bytes.Equal(initialBytes, readFile(t, historyPath)) {
					t.Error("仅登记的新档位进入了历史")
				}
				chmodPath(t, dir, 0755)
				retry := planScopedIndex(t, a, []p.Selection{item}, 1)
				if err := a.ConfirmExposurePlan(retry.ID); err != nil {
					t.Fatal(err)
				}
			}
			rows := readUsageHistory(t, history)
			if len(rows) != 2 || len(rows[1].Skills) != 1 || rows[1].Skills[0].Level != p.Direct || rows[1].IndexTokens != 0 {
				t.Fatalf("确认后应直接发布已核实的常驻用法：%+v", rows)
			}
			r := openedLoad(t, a)
			var historicalActual int
			for _, day := range r.Days {
				historicalActual += day.Actual
			}
			if historicalActual != initial[0].IndexTokens || len(r.Hosts) != 1 || r.Hosts[0].Actual != initial[0].Skills[0].Tokens ||
				r.Hosts[0].Startups != (p.Count{Known: true, Value: 1}) {
				t.Fatalf("旧启动与当前档位混算：%+v", r)
			}
			before := readFile(t, historyPath)
			a.RefreshLoadReport()
			a.RefreshLoadReport()
			if !bytes.Equal(before, readFile(t, historyPath)) {
				t.Fatal("重复刷新追加或改写了已核实用法")
			}
		})
	}
}

func TestLoadExposureS25PreservesHistoryWhenEntryCannotBeVerified(t *testing.T) {
	for _, change := range []string{"正文漂移", "入口缺失", "入口不可读"} {
		t.Run(change, func(t *testing.T) {
			l, _, skill, original, table := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
			a := app.Open(l)
			item := batch2Selection(t, a, skill.ID, original.Path, p.Codex, p.Direct)
			plan := planScopedIndex(t, a, []p.Selection{item}, 1)
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
			body := filepath.Join(dir, "SKILL.md")
			a.RefreshLoadReport()
			before := readFile(t, usageHistoryPath(l))
			exposureClaim(t, a, item, p.Direct)
			switch change {
			case "正文漂移":
				testkit.Write(t, body, strings.Replace(string(readFile(t, body)), "---\nname:", "---\ndisable-model-invocation: true\nname:", 1))
			case "入口缺失":
				if err := os.Rename(dir, filepath.Join(l.Home, "held")); err != nil {
					t.Fatal(err)
				}
			case "入口不可读":
				if os.Geteuid() == 0 || runtime.GOOS == "windows" {
					t.Skip("需要可限制的文件权限")
				}
				chmodPath(t, body, 0)
				t.Cleanup(func() { _ = os.Chmod(body, 0644) })
			}
			reg := registry.New(l)
			if _, err := reg.Load(); err != nil {
				t.Fatal(err)
			}
			if _, err := reg.Commit(registry.SetExposure([]p.Claim{{ID: item.ID, Host: item.Host, Level: p.ManualOnly}})); err != nil {
				t.Fatal(err)
			}
			a.Rescan()
			a.RefreshLoadReport()
			if !bytes.Equal(before, readFile(t, usageHistoryPath(l))) {
				t.Fatal("实物未经核实却写入了新档位")
			}
		})
	}
}

func TestLoadExposureS26ReleaseLastPublishesEmptyUsage(t *testing.T) {
	l, _, sk, _, _ := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
	a := app.Open(l)
	history := loadreport.NewHistory(l)
	initial := readUsageHistory(t, history)
	if len(initial) != 1 || initial[0].IndexTokens == 0 {
		t.Fatalf("缺少末项退出前用法：%+v", initial)
	}
	registryPath := filepath.Join(support(l), "registry.json")
	raw := readFile(t, registryPath)
	before := readFile(t, usageHistoryPath(l))
	testkit.Write(t, registryPath, "{\"schemaVersion\":99}\n")
	restricted := app.Open(l)
	restricted.RefreshLoadReport()
	if restricted.Model().Blocked == nil || !bytes.Equal(before, readFile(t, usageHistoryPath(l))) {
		t.Fatal("登记受限时改写了旧用法")
	}
	testkit.Write(t, registryPath, string(raw))
	a = app.Open(l)
	plan := a.PreviewExit("S26", sk.ID, app.ExitRelease, "")
	if plan.ID == 0 || plan.Err != nil {
		t.Fatalf("解除预览失败：%+v", plan)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	rows := readUsageHistory(t, history)
	if len(rows) != 2 || rows[1].Host != p.Codex || len(rows[1].Skills) != 0 || rows[1].IndexTokens != 0 {
		t.Fatalf("最后一项解除后没有写入真实空用法：%+v", rows)
	}
	a.RefreshLoadReport()
	if got := readUsageHistory(t, history); len(got) != 2 {
		t.Fatalf("重复刷新追加了空用法：%+v", got)
	}
}

func usageHistoryPath(l p.Locations) string {
	return filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
}

func readUsageHistory(t *testing.T, history *loadreport.History) []p.LoadSnapshot {
	t.Helper()
	rows, err := history.Load()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestLoadExposureS25SameHostPartialPublication(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("需要可限制的文件权限")
	}
	for _, state := range []string{"旧档完整", "发布到一半", "登记按需但旧常驻完整"} {
		t.Run(state, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			_, alpha, ao := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.ManualOnly})
			betaOld, betaNew := p.Indexed, p.Direct
			if state == "登记按需但旧常驻完整" {
				betaOld, betaNew = p.Direct, p.Indexed
			}
			_, beta, bo := batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Codex: betaOld})
			a := app.Open(l)
			history := loadreport.NewHistory(l)
			count := len(readUsageHistory(t, history))
			before := readFile(t, usageHistoryPath(l))
			items := []p.Selection{
				batch2Selection(t, a, alpha.ID, ao.Path, p.Codex, p.Direct),
				batch2Selection(t, a, beta.ID, bo.Path, p.Codex, betaNew),
			}
			betaEntry := filepath.Join(l.Home, ".codex", "skills", "beta")
			index := filepath.Join(filepath.Dir(betaEntry), "kitmesh-skill-index")
			table := filepath.Join(index, "catalog.tsv")
			oldBody := readFile(t, filepath.Join(betaEntry, "SKILL.md"))
			oldMarker := readFile(t, filepath.Join(betaEntry, ".kitmesh-managed.json"))
			var oldTable []byte
			if betaOld == p.Indexed {
				oldTable = readFile(t, table)
			}
			plan := planScopedIndex(t, a, items, 2)
			noWrite := betaEntry
			if state == "旧档完整" {
				noWrite = index
			}
			chmodPath(t, noWrite, 0500)
			t.Cleanup(func() { _ = os.Chmod(noWrite, 0755) })
			err := a.ConfirmExposurePlan(plan.ID)
			if err == nil {
				t.Fatal("应拒绝 beta 改档")
			}
			outcomes := a.Model().ExposureReport.Outcomes
			if len(outcomes) != 2 || outcomes[0].Name != "alpha" || outcomes[0].Err != nil || outcomes[1].Name != "beta" || outcomes[1].Err == nil {
				t.Fatalf("该用例需要 alpha 成功、beta 失败：%+v", outcomes)
			}
			if !bytes.Equal(oldBody, readFile(t, filepath.Join(betaEntry, "SKILL.md"))) ||
				!bytes.Equal(oldMarker, readFile(t, filepath.Join(betaEntry, ".kitmesh-managed.json"))) {
				t.Fatal("beta 的旧入口应保留")
			}
			if state != "发布到一半" {
				if betaOld == p.Indexed && !bytes.Equal(oldTable, readFile(t, table)) {
					t.Fatal("beta 的旧索引行应保留")
				}
				if betaOld == p.Direct {
					exposureClaim(t, a, items[1], p.Indexed)
				}
				rows := readUsageHistory(t, history)
				latest := rows[len(rows)-1]
				if len(rows) != count+1 || len(latest.Skills) != 2 || latest.Skills[0].Name != "alpha" || latest.Skills[0].Level != p.Direct ||
					latest.Skills[1].Name != "beta" || latest.Skills[1].Level != betaOld || (latest.IndexTokens > 0) != (betaOld == p.Indexed) {
					t.Fatalf("应同时记录 alpha 常驻和 beta 的实物档位：%+v", rows)
				}
				return
			}
			if !bytes.Equal(before, readFile(t, usageHistoryPath(l))) {
				t.Fatal("beta 的旧档不完整，不能追加整宿主用法")
			}
			a.RefreshLoadReport()
			if !bytes.Equal(before, readFile(t, usageHistoryPath(l))) {
				t.Fatal("手动刷新不能把无索引行的旧入口当成已核实")
			}
			chmodPath(t, noWrite, 0755)
			retry := planScopedIndex(t, a, items[1:], 1)
			if err := a.ConfirmExposurePlan(retry.ID); err != nil {
				t.Fatal(err)
			}
			rows := readUsageHistory(t, history)
			latest := rows[len(rows)-1]
			if len(rows) != count+1 || len(latest.Skills) != 2 || latest.Skills[0].Level != p.Direct || latest.Skills[1].Level != p.Direct || latest.IndexTokens != 0 {
				t.Fatalf("恢复后应记录两项常驻：%+v", rows)
			}
			after := readFile(t, usageHistoryPath(l))
			a.RefreshLoadReport()
			if !bytes.Equal(after, readFile(t, usageHistoryPath(l))) {
				t.Fatal("恢复后的重复刷新追加了记录")
			}
		})
	}
}

func TestLoadExposureS25MissingIndexRowBlocksHostSnapshot(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	_, beta, bo := batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	batch1InstallPersonal(t, l, "keeper", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	a, _, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	before := readFile(t, usageHistoryPath(l))
	plan := planScopedIndex(t, a, []p.Selection{batch2Selection(t, a, beta.ID, bo.Path, p.Codex, p.Direct)}, 1)
	target := plan.Impact.Targets[0]
	oldBody := readFile(t, filepath.Join(target.Path, "SKILL.md"))
	oldPolicy := readFile(t, filepath.Join(target.Path, "agents", "openai.yaml"))
	oldMarker := readFile(t, filepath.Join(target.Path, ".kitmesh-managed.json"))
	batch := projection.NewExitBatch(a.Model().Records, nil)
	batch.WatchIndex(plan.Impact.Targets)
	result := projection.New(l, "").WithdrawIndexChange(context.Background(), target, &batch)
	if result.Index != p.Verified || len(result.Issues) != 0 {
		t.Fatalf("没有到达撤回索引尚未提交的阶段：%+v", result)
	}
	table := readFile(t, filepath.Join(target.IndexPath, "catalog.tsv"))
	if bytes.Contains(table, []byte(target.Path)) || !bytes.Contains(table, []byte("keeper")) ||
		!bytes.Equal(oldBody, readFile(t, filepath.Join(target.Path, "SKILL.md"))) ||
		!bytes.Equal(oldPolicy, readFile(t, filepath.Join(target.Path, "agents", "openai.yaml"))) ||
		!bytes.Equal(oldMarker, readFile(t, filepath.Join(target.Path, ".kitmesh-managed.json"))) {
		t.Fatal("反例需要 beta 的旧入口完整、仅索引行缺失，且其他索引行仍可读")
	}
	a.RefreshLoadReport()
	if !bytes.Equal(before, readFile(t, usageHistoryPath(l))) {
		t.Fatal("beta 缺索引行时写入了 alpha 的常驻用法")
	}
}

func TestLoadExposureS25LateRefreshDoesNotReplaceCurrentReport(t *testing.T) {
	l, _, _, _, _ := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
	at := time.Now().Add(-time.Hour)
	history := loadreport.NewHistory(l)
	if err := history.Append([]p.LoadSnapshot{{At: at, Host: p.Codex, Skills: []p.SkillUsage{{Name: "one", Level: p.Indexed, Tokens: 3}}, IndexTokens: 21}}); err != nil {
		t.Fatal(err)
	}
	posted := make(chan func(), 4)
	a := app.OpenWithPost(l, func(f func()) { posted <- f })
	defer a.TerminateInFlight()
	wait := func() func() {
		t.Helper()
		select {
		case f := <-posted:
			return f
		case <-time.After(5 * time.Second):
			t.Fatal("用法刷新未投递后台读回")
			return nil
		}
	}
	wait()()
	a.RefreshLoadReport()
	old := wait()
	stamp := at.Add(time.Minute).UTC().Format(time.RFC3339)
	testkit.Write(t, filepath.Join(l.Home, ".codex", "sessions", "new.jsonl"),
		fmt.Sprintf("{\"type\":\"session_meta\",\"timestamp\":%q}\n", stamp))
	a.RefreshLoadReport()
	wait()()
	current := a.Model().Load
	if current == nil || len(current.Report.Hosts) != 1 || current.Report.Hosts[0].Startups != (p.Count{Known: true, Value: 1}) {
		t.Fatalf("最新后台刷新没读到新增启动：%+v", current)
	}
	old()
	if a.Model().Load != current {
		t.Fatalf("迟到刷新覆盖当前用法：%+v", a.Model().Load)
	}
}

func TestLoadExposureS25UnavailableRegistryPreservesHistory(t *testing.T) {
	for _, state := range []string{"missing", "unreadable", "corrupt", "futureVersion", "blockedMissing"} {
		t.Run(state, func(t *testing.T) {
			l, _, _, _, _ := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
			a := app.Open(l)
			path := filepath.Join(support(l), "registry.json")
			history := usageHistoryPath(l)
			before := readFile(t, history)
			info, err := os.Stat(history)
			if err != nil {
				t.Fatal(err)
			}
			switch state {
			case "missing", "blockedMissing":
				if state == "blockedMissing" {
					testkit.Write(t, path, "{}bad")
					a = app.Open(l)
					if a.Model().Blocked == nil {
						t.Fatal("合成登记应受限")
					}
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if os.Geteuid() == 0 || runtime.GOOS == "windows" {
					t.Skip("需要可限制的文件权限")
				}
				chmodPath(t, path, 0)
				t.Cleanup(func() { _ = os.Chmod(path, 0600) })
				if _, err := os.ReadFile(path); !os.IsPermission(err) {
					t.Fatalf("合成登记应不可读：%v", err)
				}
			case "corrupt":
				testkit.Write(t, path, "{}bad")
			case "futureVersion":
				testkit.Write(t, path, "{\"schemaVersion\":99}")
			}
			assertUntouched := func() {
				t.Helper()
				after, err := os.Stat(history)
				if err != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) ||
					!bytes.Equal(before, readFile(t, history)) {
					t.Fatalf("登记无法核实时应零写入，保留原历史：%v", err)
				}
			}
			a.RefreshLoadReport()
			assertUntouched()
			app.Open(l)
			assertUntouched()
		})
	}
	fresh := testkit.New(t)
	app.Open(fresh).RefreshLoadReport()
	if _, err := os.Stat(usageHistoryPath(fresh)); !os.IsNotExist(err) {
		t.Fatalf("首次使用应等到登记就绪才写用法：%v", err)
	}
}

func TestLoadExposureS25RecoveryRescanRefreshesHistory(t *testing.T) {
	l, _, _, _, _ := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
	path := filepath.Join(support(l), "registry.json")
	raw := readFile(t, path)
	testkit.Write(t, path, "{}bad")
	a := app.Open(l)
	if a.Model().Blocked == nil {
		t.Fatal("合成登记应受限")
	}
	testkit.Write(t, path, string(raw))
	a.RefreshLoadReport()
	if _, err := os.Stat(usageHistoryPath(l)); !os.IsNotExist(err) || a.Model().Blocked == nil {
		t.Fatalf("手动刷新绕过了窗口的受限状态：%v", err)
	}
	a.Rescan()
	rows := readUsageHistory(t, loadreport.NewHistory(l))
	if a.Model().Blocked != nil || len(rows) != 1 || len(rows[0].Skills) != 1 || rows[0].Skills[0].Level != p.Indexed {
		t.Fatalf("解除登记限制的重扫没有刷新已核实使用情况：%+v", rows)
	}
}

func TestLoadExposureS25LegacyConfirmationRefreshesHistory(t *testing.T) {
	l, _, sk, orig, _ := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
	a := app.Open(l)
	sel := batch2Selection(t, a, sk.ID, orig.Path, p.Codex, p.Direct)
	review, err := a.PreviewExposure([]p.Selection{sel})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmExposure(review); err != nil {
		t.Fatal(err)
	}
	rows := readUsageHistory(t, loadreport.NewHistory(l))
	if len(rows) != 2 || len(rows[1].Skills) != 1 || rows[1].Skills[0].Level != p.Direct {
		t.Fatalf("旧确认入口没有发布常驻历史：%+v", rows)
	}
}

func TestLoadExposureS25RejectsOrphanRuleAndAllowsSharedRule(t *testing.T) {
	for _, level := range []p.ExposureLevel{p.Direct, p.ManualOnly, p.Disabled} {
		for _, shared := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/shared=%t", level, shared), func(t *testing.T) {
				l, _, sk, orig, _ := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Indexed)
				if shared {
					batch1InstallPersonal(t, l, "keeper", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
				}
				a := app.Open(l)
				rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
				oldRule := readFile(t, rule)
				plan := planScopedIndex(t, a, []p.Selection{batch2Selection(t, a, sk.ID, orig.Path, p.Antigravity, level)}, 1)
				if err := a.ConfirmExposurePlan(plan.ID); err != nil {
					t.Fatal(err)
				}
				history := usageHistoryPath(l)
				if err := os.Remove(history); err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, rule, string(oldRule))
				a.RefreshLoadReport()
				rows := readUsageHistory(t, loadreport.NewHistory(l))
				if !shared && len(rows) != 0 || shared && (len(rows) != 1 || len(rows[0].Skills) != 2 || rows[0].IndexTokens == 0) {
					t.Fatalf("用法未区分孤立与共享指引：%+v", rows)
				}
			})
		}
	}
}

func TestLoadExposureS25PublishesSkillsAndConfirmationBeforeStartupCounts(t *testing.T) {
	l, _, sk, orig, _ := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
	now := time.Now().Add(-time.Hour)
	history := loadreport.NewHistory(l)
	if err := history.Append([]p.LoadSnapshot{{At: now, Host: p.Codex,
		Skills: []p.SkillUsage{{Name: "one", Level: p.Indexed, Tokens: 3}}, IndexTokens: 21}}); err != nil {
		t.Fatal(err)
	}
	session := func(name string) {
		t.Helper()
		testkit.Write(t, filepath.Join(l.Home, ".codex", "sessions", name+".jsonl"),
			fmt.Sprintf("{\"type\":\"session_meta\",\"timestamp\":%q}\n", now.Add(time.Minute).UTC().Format(time.RFC3339)))
	}
	session("one")
	posted := make(chan func(), 8)
	a := app.OpenWithPost(l, func(f func()) { posted <- f })
	defer a.TerminateInFlight()
	publish := func() {
		t.Helper()
		select {
		case f := <-posted:
			f()
		case <-time.After(3 * time.Second):
			t.Fatal("未收到列表、确认或会话统计")
		}
	}
	count := func() int {
		t.Helper()
		r := openedLoad(t, a)
		if len(r.Hosts) != 1 || !r.Hosts[0].Startups.Known {
			t.Fatalf("缺少宿主启动统计：%+v", r)
		}
		return r.Hosts[0].Startups.Value
	}
	publish()
	if count() != 0 || len(a.Model().Records.Claims) != 1 {
		t.Fatal("首次发布应先提供技能列表")
	}
	publish()
	if count() != 1 {
		t.Fatal("首次会话统计未发布")
	}
	session("two")
	plan := planScopedIndex(t, a, []p.Selection{batch2Selection(t, a, sk.ID, orig.Path, p.Codex, p.Direct)}, 1)
	if err := a.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	publish()
	rows := readUsageHistory(t, history)
	if count() != 1 || len(rows) != 2 || rows[1].Skills[0].Level != p.Direct ||
		a.Model().ExposureReport == nil || a.Model().ExposureReport.Err != nil {
		t.Fatalf("确认应先发布结果与快照，并沿用已读启动次数：%+v", rows)
	}
	publish()
	if count() != 2 {
		t.Fatal("确认后的会话统计未发布")
	}
}
