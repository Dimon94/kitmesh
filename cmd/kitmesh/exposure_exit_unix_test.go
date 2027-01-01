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

	clickAll(t, v, "更多 alpha", "移除")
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

func TestRemoveWhileBusy(t *testing.T) {
	l := testkit.New(t)
	sourceHostsWithGitCmd(t, l, "codex")
	installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	a, v, next := usageB5AsyncWindow(t, l)
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{p.CanonicalPath(filepath.Join(l.Home, "alpha"))}})
	v.Frame()
	clickAll(t, v, "更多 alpha")
	if item, ok := v.AccessNamed("移除"); !ok || !item.Disabled || !a.Model().Updates.Busy() {
		t.Fatalf("更新占用操作槽时必须显示并禁用移除：%+v %v", item, v.Texts())
	}
	_ = v.Click("移除")
	v.Frame()
	if a.Model().ExposurePreview != nil {
		t.Fatal("更新中触发了移除")
	}
	next()
}

func TestRemoveModalAndReadback(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("登记保存失败=%v", fail), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			check := func(open bool) {
				t.Helper()
				if canOpenLoadReport(a, state) == open || (state.modals.Peek() != 0) != open {
					t.Fatalf("移除层打开=%v，模态计数=%d", open, state.modals.Peek())
				}
				if open {
					openLoadReport(a, state)
					if state.loadReport.Peek() {
						t.Fatal("少加载报表叠加")
					}
				}
			}
			check(false)
			clickAll(t, v, "更多 alpha", "移除")
			check(true)
			clickAll(t, v, "取消")
			check(false)
			clickAll(t, v, "更多 alpha", "移除")
			dir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
			if fail {
				if err := os.Chmod(dir, 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(dir, 0700)
			}
			clickAll(t, v, "确认解除管理")
			check(true)
			for _, want := range []string{"已撤回", "Codex · 入口", "Codex · 索引", "catalog.tsv", "保留", filepath.Join(l.Home, "alpha"), "registry.json"} {
				if !v.HasText(want) {
					t.Fatalf("读回缺少 %s：%v", want, v.Texts())
				}
			}
			if fail {
				if !v.HasText("权限") || !v.HasText("未完成") || len(a.Model().Records.Managed) != 1 {
					t.Fatal(v.Texts())
				}
				clickAll(t, v, "关闭")
			} else {
				if len(a.Model().Records.Managed) != 0 {
					t.Fatal(v.Texts())
				}
				clickAll(t, v, "知道了")
			}
			check(false)
		})
	}
}
