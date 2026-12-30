package app_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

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
