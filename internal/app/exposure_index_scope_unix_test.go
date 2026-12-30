//go:build !windows

package app_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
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
