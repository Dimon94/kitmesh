//go:build !windows

package main

import (
	"image"
	"image/color"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func entryState(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	state := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			switch {
			case d.Type()&os.ModeSymlink != 0:
				state[path], err = os.Readlink(path)
			case d.IsDir():
				state[path] = "directory"
			default:
				var b []byte
				b, err = os.ReadFile(path)
				state[path] = string(b)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func scanEntries(w disclosureWindow, restricted string) {
	w.t.Helper()
	state := func() map[string]string {
		return entryState(w.t, w.l.Home, filepath.Join(w.l.ConfigDir, "com.dimon.kitmesh", "registry.json"))
	}
	before := state()
	if restricted != "" {
		if err := os.Chmod(restricted, 0); err != nil {
			w.t.Fatal(err)
		}
	}
	w.a.Rescan()
	w.Advance(time.Second)
	if restricted != "" {
		if err := os.Chmod(restricted, 0644); err != nil {
			w.t.Fatal(err)
		}
	}
	assertSameDigests(w.t, "重新扫描和显示提示", before, state())
}

func chipPixels(w disclosureWindow, label string, inset int) []color.RGBA {
	w.t.Helper()
	b, ok := w.AccessNamed(label)
	if !ok || b.Bounds.W != 30 || b.Bounds.H != 30 {
		w.t.Fatalf("找不到宿主芯片 %s %+v", label, b)
	}
	img := w.Image()
	box := image.Rect(int(b.Bounds.X), int(b.Bounds.Y), int(b.Bounds.X)+30, int(b.Bounds.Y)+30).Inset(inset)
	var pixels []color.RGBA
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			pixels = append(pixels, img.RGBAAt(x, y))
		}
	}
	return pixels
}

func TestEntryDiscrepancyRescan(t *testing.T) {
	for _, tc := range []struct{ kind, badge, next string }{
		{"missing", "入口缺失", "核对目录"}, {"link", "链接失效", "修复链接"}, {"parent", "链接失效", "修复链接"}, {"permission", "读不到", "权限"}, {"body", "内容不符", "核对实际内容"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			w := openDisclosure(t, l, a, 640)
			w.SetReduceMotion(true)
			w.Advance(time.Second)
			normal := w.shown()
			enabled := chipPixels(w, "alpha · Codex", 0)
			// 目录警告条会把芯片移到亚像素坐标。分别核对图标内的蓝色和外圈的红色。
			blue := func(c color.RGBA) bool { return int(c.B)-int(c.R) > 50 }
			red := func(c color.RGBA) bool { return int(c.R)-int(c.G) > 80 }
			if !slices.ContainsFunc(chipPixels(w, "alpha · Codex", 7), blue) || slices.ContainsFunc(enabled, red) {
				t.Fatal("正常启用应为彩色图标且没有红点")
			}
			entry := filepath.Join(w.skills(), "alpha")
			moved := filepath.Join(l.Home, "moved")
			path := entry
			restricted := ""
			var restore func() error
			switch tc.kind {
			case "missing", "link", "parent":
				if tc.kind == "parent" {
					path = w.skills()
				}
				if err := os.Rename(path, moved); err != nil {
					t.Fatal(err)
				}
				if tc.kind != "missing" {
					if err := os.Symlink(filepath.Join(l.Home, "absent"), path); err != nil {
						t.Fatal(err)
					}
				}
				restore = func() error {
					if tc.kind != "missing" {
						if err := os.Remove(path); err != nil {
							return err
						}
					}
					return os.Rename(moved, path)
				}
			case "permission":
				path = filepath.Join(entry, "SKILL.md")
				restricted = path
			case "body":
				body := filepath.Join(entry, "SKILL.md")
				data, err := os.ReadFile(body)
				if err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, body, string(data)+"changed")
				restore = func() error { return os.WriteFile(body, data, 0644) }
			}
			scanEntries(w, restricted)
			if _, ok := w.AccessNamed("alpha 档位 常驻自动"); !ok {
				t.Fatal(w.Texts())
			}
			if !slices.Contains(w.Texts(), tc.badge) || !slices.ContainsFunc(w.Texts(), func(s string) bool {
				return strings.Contains(s, "Codex") && strings.Contains(s, path) && strings.Contains(s, tc.next)
			}) {
				t.Fatalf("移走或损坏入口后重扫应显示 %s 和具体路径：%v", tc.badge, w.Texts())
			}
			if !slices.ContainsFunc(chipPixels(w, "alpha · Codex", 7), blue) || !slices.ContainsFunc(chipPixels(w, "alpha · Codex", 0), red) {
				t.Fatal("异常应标记边框并保留启用图标")
			}
			if tc.kind == "missing" {
				clickAll(t, w.Tester, "使用位置　alpha · Codex")
				if a.Model().Inspection.Report.Scope.Host != p.Codex {
					t.Fatal("使用位置未选中 Codex")
				}
				clickAll(t, w.Tester, "关闭")
			}
			if restore != nil {
				if err := restore(); err != nil {
					t.Fatal(err)
				}
			}
			scanEntries(w, "")
			if w.shown() != normal || !slices.Equal(enabled, chipPixels(w, "alpha · Codex", 0)) {
				t.Fatalf("恢复后的行与正常启用不一致：%v", w.Texts())
			}
		})
	}
}

func TestEntryDiscrepancyTakeover(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(l.Home, "kit", "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 合成技能\n---\n# alpha\n")
	testkit.Repository(t, filepath.Dir(dir), "https://example.invalid/demo/kit.git")
	sourceHostsWithGitCmd(t, l, "codex", "claude")
	old := filepath.Join(l.Home, ".claude", "skills", "alias")
	if err := os.MkdirAll(filepath.Dir(old), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, old); err != nil {
		t.Fatal(err)
	}
	before := entryState(t, dir, old)
	w := openDisclosure(t, l, app.Open(l), 850)
	clickAll(t, w.Tester, "交给 KitMesh 接管", "Codex", "确认接管并启用")
	assertSameDigests(t, "接管保留旧链接和原件", before, entryState(t, dir, old))
	if !slices.ContainsFunc(w.Texts(), func(s string) bool {
		return strings.Contains(s, "Codex 已改为按需搜索") && strings.Contains(s, "Claude Code") && strings.Contains(s, old)
	}) {
		t.Fatal(w.Texts())
	}
	check := func(w disclosureWindow) {
		if !slices.Contains(w.Texts(), "仍有旧入口") || !slices.ContainsFunc(w.Texts(), func(s string) bool {
			return strings.Contains(s, "Claude Code") && strings.Contains(s, old) && strings.Contains(s, "移走")
		}) {
			t.Fatal(w.Texts())
		}
	}
	check(w)
	scanEntries(w, "")
	check(w)
	state := entryState(t, dir, old, filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json"))
	reopened := openDisclosure(t, l, app.Open(l), 640)
	check(reopened)
	assertSameDigests(t, "重开", state, entryState(t, dir, old, filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")))
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	scanEntries(reopened, "")
	if strings.Contains(reopened.shown(), old) || slices.Contains(reopened.Texts(), "仍有旧入口") {
		t.Fatal(reopened.Texts())
	}
}

func TestEntryDiscrepancyShared(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	dir := filepath.Join(l.Home, "kit", "alpha")
	a := installSingleSkill(t, l, dir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Direct})
	w := openDisclosure(t, l, a, 850)
	clickAll(t, w.Tester, "更多 alpha", "全部停用", "确认停用")
	off := openDisclosure(t, l, app.Open(l), 640)
	normal := off.shown()
	icon := chipPixels(off, "alpha · Pi", 0)
	shareEntry(t, l, dir, "alpha")
	path := filepath.Join(l.Home, ".agents", "skills", "alpha")
	scanEntries(off, "")
	if _, ok := off.AccessNamed("alpha 档位 停用"); !ok || !slices.Contains(off.Texts(), "共享入口仍可读") {
		t.Fatal(off.Texts())
	}
	for _, host := range []string{"Codex", "Pi"} {
		if !slices.ContainsFunc(off.Texts(), func(s string) bool {
			return strings.Contains(s, host) && strings.Contains(s, path) && strings.Contains(s, "移走")
		}) {
			t.Fatal(off.Texts())
		}
	}
	if slices.Equal(icon, chipPixels(off, "alpha · Pi", 0)) {
		t.Fatal("缺少共享入口标记")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	scanEntries(off, "")
	if off.shown() != normal || !slices.Equal(icon, chipPixels(off, "alpha · Pi", 0)) {
		t.Fatal(off.Texts())
	}
}

func TestEntryDiscrepancyIndex(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		t.Run(string(mode), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			useCodexIndex(t, l, mode)
			a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			w := openDisclosure(t, l, a, 640)
			table := w.table(mode)
			data, err := os.ReadFile(table)
			if err != nil {
				t.Fatal(err)
			}
			empty := "[]"
			if mode == p.StaticIndex {
				empty = strings.Split(string(data), "\n")[0] + "\n"
			}
			testkit.Write(t, table, empty)
			scanEntries(w, "")
			if !slices.Contains(w.Texts(), "索引缺行") || !strings.Contains(w.shown(), table) || !strings.Contains(w.shown(), "Codex") {
				t.Fatal(w.Texts())
			}
			clickAll(t, w.Tester, "去修复索引")
			if !slices.Contains(w.Texts(), "技能索引") {
				t.Fatal(w.Texts())
			}
			clickAll(t, w.Tester, "完成")
			if got, err := os.ReadFile(table); err != nil || string(got) != empty {
				t.Fatal("打开面板不应修复", err)
			}
			testkit.Write(t, table, string(data))
			scanEntries(w, "")
			if slices.Contains(w.Texts(), "索引缺行") {
				t.Fatal(w.Texts())
			}
		})
	}
}

func TestEntryDiscrepancySharedTakeover(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(l.Home, "kit", "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 合成技能\n---\n# alpha\n")
	testkit.Repository(t, filepath.Dir(dir), "https://example.invalid/demo/kit.git")
	sourceHostsWithGitCmd(t, l, "codex", "claude", "pi")
	shareEntry(t, l, dir, "alpha")
	path := filepath.Join(l.Home, ".agents", "skills", "alpha")
	before := entryState(t, dir, path)
	w := openDisclosure(t, l, app.Open(l), 850)
	clickAll(t, w.Tester, "交给 KitMesh 接管", "Claude Code", "确认接管并启用")
	assertSameDigests(t, "接管保留共享入口和原件", before, entryState(t, dir, path))
	for _, host := range []string{"Codex", "Pi", "Antigravity"} {
		if !slices.ContainsFunc(w.Texts(), func(s string) bool {
			return strings.Contains(s, "Claude Code 已改为按需搜索") && strings.Contains(s, host) && strings.Contains(s, path) && strings.Contains(s, "共享入口")
		}) {
			t.Fatalf("接管结果未披露 %s 的共享入口：%v", host, w.Texts())
		}
	}
	scanEntries(w, "")
	if strings.Contains(w.shown(), "档位已停用") {
		t.Fatal(w.Texts())
	}
	for _, host := range []string{"Codex", "Pi", "Antigravity"} {
		if !slices.ContainsFunc(w.Texts(), func(s string) bool {
			return strings.Contains(s, host) && strings.Contains(s, "未登记") && strings.Contains(s, path) && strings.Contains(s, "移走")
		}) {
			t.Fatalf("列表未披露 %s 的未登记共享入口：%v", host, w.Texts())
		}
	}
}
