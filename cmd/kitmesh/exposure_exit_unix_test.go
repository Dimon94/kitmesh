//go:build !windows

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestExitReleaseCompletedHandoff(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	id := a.Model().Records.Managed[0].ID
	original := filepath.Join(l.Home, "alpha")
	entry := filepath.Join(l.Home, ".codex", "skills", "alpha")
	reg := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
	raw := string(registryBytes(t, l))
	testkit.Write(t, reg, strings.Replace(raw, `"directorySlug":"alpha"`, fmt.Sprintf(`"directorySlug":"alpha","externalHandoff":{"host":"codex","entryPath":%q,"distributor":"magpie","entryID":"alpha","stoppedAt":"2026-09-01T01:02:03Z"}`, entry), 1))
	a.Rescan()
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 720)
	defer v.Close()

	clickAll(t, v, "更多 alpha", "解除管理")
	if btn, ok := v.AccessNamed("确认解除管理"); !ok || btn.Disabled {
		t.Fatalf("同路径受管投影应可解除：%v", v.Texts())
	}
	kept := filepath.Join(l.Home, "projection")
	if err := os.Rename(entry, kept); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, entry); err != nil {
		t.Fatal(err)
	}
	before := registryBytes(t, l)
	clickAll(t, v, "确认解除管理")
	if joined := strings.Join(v.Texts(), " "); !strings.Contains(joined, "Magpie 交接冲突") || !strings.Contains(joined, entry) {
		t.Fatalf("预览后重现的旧入口应使确认失效并披露路径：%v", v.Texts())
	}
	if target, err := os.Readlink(entry); err != nil || target != original || !bytes.Equal(before, registryBytes(t, l)) {
		t.Fatalf("旧入口重现后应保留链接和原登记：%q %v", target, err)
	}
	if err := os.Remove(entry); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(kept, entry); err != nil {
		t.Fatal(err)
	}
	clickAll(t, v, "重新检查", "确认解除管理")
	if report := a.Model().ExposureReport; report == nil || report.Exit == nil || report.Exit.Stage != app.ExitComplete || report.Err != nil {
		t.Fatalf("解除未完成：%+v", report)
	}
	if records := app.Open(l).Model().Records; slices.ContainsFunc(records.Managed, func(m p.ManagedSkill) bool { return m.ID == id }) ||
		slices.ContainsFunc(records.Claims, func(c p.Claim) bool { return c.ID == id }) {
		t.Fatalf("管理记录及其主张应一并解除：%+v", records)
	}
	if _, err := os.Stat(filepath.Join(original, "SKILL.md")); err != nil {
		t.Fatalf("解除应保留原件：%v", err)
	}
}
