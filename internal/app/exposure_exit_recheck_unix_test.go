//go:build !windows

package app_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestExitRecheckIssuesNewConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		action     app.ExitAction
		host       p.Host
		recordOnly bool
		keepEdit   bool
	}{
		{name: "单停", action: app.ExitStopHost, host: p.Codex},
		{name: "全停", action: app.ExitStopAll},
		{name: "解除", action: app.ExitRelease},
		{name: "仅移除记录", action: app.ExitRelease, recordOnly: true},
		{name: "按修改后正文重新披露", action: app.ExitRelease, keepEdit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude")
			_, sk, original := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Direct})
			a := app.Open(l)
			registry := filepath.Join(support(l), "registry.json")
			history := usageHistoryPath(l)
			source := filepath.Join(string(original.Path), "SKILL.md")
			entry := filepath.Join(l.Home, ".codex", "skills", "alpha")
			watched := []string{registry, history}
			if tc.recordOnly {
				stop := a.PreviewExit("alpha", sk.ID, app.ExitStopAll, "")
				if stop.ID == 0 {
					t.Fatalf("全停准备失败：%+v", stop)
				}
				if err := a.ConfirmExposurePlan(stop.ID); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(string(original.Path)); err != nil {
					t.Fatal(err)
				}
			} else {
				watched = append(watched, source, filepath.Join(entry, "SKILL.md"),
					filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv"),
					filepath.Join(l.Home, ".claude", "skills", "alpha", "SKILL.md"))
			}
			first := a.PreviewExit("alpha", sk.ID, tc.action, tc.host)
			if first.ID == 0 || first.Err != nil || first.Exit == nil || first.Exit.RecordOnly != tc.recordOnly {
				t.Fatalf("退出预览不可确认：%+v", first)
			}
			if tc.recordOnly {
				residue := filepath.Join(entry, "SKILL.md")
				testkit.Write(t, residue, skill("alpha"))
				assertExitConfirmationStale(t, a, first.ID, append(watched, residue))
				if err := os.RemoveAll(entry); err != nil {
					t.Fatal(err)
				}
			} else {
				before := readFile(t, source)
				testkit.Write(t, source, string(before)+"\n正文已修改\n")
				assertExitConfirmationStale(t, a, first.ID, watched)
				if !tc.keepEdit {
					testkit.Write(t, source, string(before))
				}
			}
			before := snapshotStopFiles(t, watched...)
			a.RecheckExposure()
			assertStopFiles(t, before)
			next := a.Model().ExposurePreview
			if next == nil || next.ID == 0 || next.ID == first.ID || next.Err != nil || next.Stale ||
				next.Exit == nil || next.Exit.Action != tc.action || next.Exit.RecordOnly != tc.recordOnly ||
				tc.host != "" && (len(next.Exit.Hosts) != 1 || next.Exit.Hosts[0] != tc.host) {
				t.Fatalf("重查未核发正确的新确认：%+v", next)
			}
			if err := a.ConfirmExposurePlan(first.ID); err != nil || a.Model().ExposurePreview != next {
				t.Fatalf("旧编号仍可提交：%v", err)
			}
			assertStopFiles(t, before)
			if err := a.ConfirmExposurePlan(next.ID); err != nil {
				t.Fatal(err)
			}
			report := a.Model().ExposureReport
			if report == nil || report.Exit == nil || report.Exit.Stage != app.ExitComplete || report.Exit.Disclosure.Action != tc.action {
				t.Fatalf("使用新编号未完成退出：%+v", report)
			}
			if tc.recordOnly {
				if len(a.Model().Records.Managed) != 0 || len(a.Model().Records.Claims) != 0 ||
					len(a.Model().Records.Originals) != 0 {
					t.Fatalf("仅移除记录后仍有登记：%+v", a.Model().Records)
				}
				if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("仅移除记录后原件应仍失联：%v", err)
				}
			} else if !bytes.Equal(before[source], readFile(t, source)) {
				t.Fatal("确认后原件正文变化")
			}
			saved := readFile(t, registry)
			if err := a.ConfirmExposurePlan(next.ID); err != nil || a.Model().ExposureReport != report ||
				!bytes.Equal(saved, readFile(t, registry)) {
				t.Fatalf("新编号可重复提交：%v", err)
			}
		})
	}
}

func TestExitRecheckRespectsCurrentBlockersAndLaterDrift(t *testing.T) {
	for _, state := range []string{"索引仍损坏", "登记受限", "重查后正文再变"} {
		t.Run(state, func(t *testing.T) {
			l, _, sk, original, table := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
			a := app.Open(l)
			source := filepath.Join(string(original.Path), "SKILL.md")
			registry := filepath.Join(support(l), "registry.json")
			entry := filepath.Join(l.Home, ".codex", "skills", "one", "SKILL.md")
			paths := []string{source, registry, entry, table, usageHistoryPath(l)}
			first := a.PreviewExit("one", sk.ID, app.ExitStopAll, "")
			if first.ID == 0 {
				t.Fatalf("缺少初始确认：%+v", first)
			}
			if state == "索引仍损坏" {
				testkit.Write(t, table, "损坏索引")
			} else {
				testkit.Write(t, source, string(readFile(t, source))+"\n正文已修改\n")
			}
			assertExitConfirmationStale(t, a, first.ID, paths)
			if state == "登记受限" {
				testkit.Write(t, registry, "损坏登记")
			}
			before := snapshotStopFiles(t, paths...)
			a.RecheckExposure()
			assertStopFiles(t, before)
			next := a.Model().ExposurePreview
			if state != "重查后正文再变" {
				if next == nil || next.Err == nil || next.ID != 0 {
					t.Fatalf("仍有阻断时核发确认：%+v", next)
				}
				if err := a.ConfirmExposurePlan(first.ID); err != nil {
					t.Fatal(err)
				}
				assertStopFiles(t, before)
				return
			}
			if next == nil || next.ID == 0 || next.ID == first.ID {
				t.Fatalf("重查未核发新确认：%+v", next)
			}
			testkit.Write(t, source, string(before[source])+"\n正文再次修改\n")
			assertExitConfirmationStale(t, a, next.ID, paths)
		})
	}
}

func assertExitConfirmationStale(t *testing.T, a *app.App, id app.PreviewID, paths []string) {
	t.Helper()
	before := snapshotStopFiles(t, paths...)
	err := a.ConfirmExposurePlan(id)
	if preview := a.Model().ExposurePreview; err == nil || preview == nil || !preview.Stale || preview.ID != 0 {
		t.Fatalf("实物变化后退出确认未失效：%v，%+v", err, preview)
	}
	assertStopFiles(t, before)
}
