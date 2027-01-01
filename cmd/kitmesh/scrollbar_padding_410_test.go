//go:build !windows

package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

// 按正文定位最近的滚动区，避免把外层列表的留白算进来。未裁剪宽度也能发现行尾越界。
func assertScrollGutter(t *testing.T, v *ui.Tester, prefix string, inset float32) {
	t.Helper()
	nodes := map[uint64]ui.AccessInfo{}
	for _, n := range v.AccessAll() {
		nodes[n.ID] = n
		if !strings.HasPrefix(n.Name, prefix) {
			continue
		}
		for parent := nodes[n.ParentID]; parent.ID != 0; parent = nodes[parent.ParentID] {
			if parent.Role != ui.RoleScroll {
				continue
			}
			view, row := parent.UnclippedBounds, n.UnclippedBounds
			if gap := view.X + view.W - (row.X + row.W) - inset; gap != 16 {
				t.Errorf("滚动区右侧留白为 %g 点，期望 16 点", gap)
			}
			return
		}
	}
	t.Fatalf("找不到 %q 所在的滚动区", prefix)
}

func TestScrollbarPadding410(t *testing.T) {
	path := "/skills/" + strings.Repeat("long-path/", 40) + "alpha"
	for _, tc := range []struct {
		name, prefix string
		exit         app.ExitDisclosure
	}{
		{"解除管理", path, app.ExitDisclosure{Action: app.ExitRelease, Original: p.CanonicalPath(path)}},
		{"停用", "仍由 KitMesh 管理", app.ExitDisclosure{Action: app.ExitStopHost, Hosts: []p.Host{p.Codex}}},
		{"被拦", "已保留原管理记录", app.ExitDisclosure{Action: app.ExitRelease, Items: []app.ExitItem{{Status: app.ExitFailed, Path: path}}}},
		{"失联", "仅存一条原目录记录", app.ExitDisclosure{Action: app.ExitRelease, RecordOnly: true, Original: p.CanonicalPath(path)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := app.Open(testkit.New(t))
			c := &app.ExposureConfirm{ID: 1, SkillName: "alpha", Exit: &tc.exit}
			v := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, c) }, 860, 594)
			defer v.Close()
			assertScrollGutter(t, v, tc.prefix, 0)
		})
	}

	longHome := func(t *testing.T) p.Locations {
		l := testkit.New(t)
		l.Home = filepath.Join(l.Home, strings.Repeat("long-path-", 12))
		return l
	}
	for _, tc := range []struct {
		name, prefix, button string
		shared               bool
	}{
		{"个人改档", "本次影响", "确认更改", false},
		{"共享入口", "安装位置　", "确认（仅改专属）", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := longHome(t)
			testkit.SourceHosts(t, l, "codex")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			if tc.shared {
				shareEntry(t, l, filepath.Join(l.Home, "alpha"), "alpha")
				a.Rescan()
			}
			v := openDisclosure(t, l, a, 594).Tester
			clickAll(t, v, "alpha 档位 按需搜索", "仅手动")
			assertScrollGutter(t, v, tc.prefix, 0)
			assertInViewport(t, v, tc.button, 0, 594)
		})
	}
	t.Run("接管", func(t *testing.T) {
		l := longHome(t)
		sourceHostsWithGitCmd(t, l, "codex", "claude")
		seedUsageAlpha(t, l)
		v := openDisclosure(t, l, app.Open(l), 594).Tester
		clickAll(t, v, "交给 KitMesh 接管", "Codex")
		assertScrollGutter(t, v, "原件　", 0)
		assertInViewport(t, v, "确认接管并启用", 0, 594)
	})
	t.Run("批量确认", func(t *testing.T) {
		l := longHome(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		v := openDisclosure(t, l, a, 594).Tester
		clickAll(t, v, "批量调整")
		setBatchHostDefaultToDisabled(t, v, "Codex")
		clickAll(t, v, "预览本次批量调整", "展开全部路径详情")
		assertScrollGutter(t, v, "Codex　"+l.Home, 0)
		assertInViewport(t, v, "确认停用（2 个技能，2 处改动）", 0, 594)
	})

	t.Run("Magpie范围", func(t *testing.T) {
		a := app.Open(testkit.New(t))
		r := &app.MagpieReview{}
		r.BackupDirectory = path
		v := ui.NewTester(func() { setTheme(); magpieScope(a, r, false) }, 860, 594)
		defer v.Close()
		assertScrollGutter(t, v, "备份位置　"+path, 15) // 内层卡片有 14 点内边距和 1 点边框。
	})
	t.Run("Magpie恢复", func(t *testing.T) {
		a := app.Open(testkit.New(t))
		b := app.MagpieProgress{}
		b.BackupDirectory, b.Status = path, p.BatchInterrupted
		v := ui.NewTester(func() { setTheme(); magpieResults(a, b) }, 860, 594)
		defer v.Close()
		assertScrollGutter(t, v, "备份位置　"+path, 0)
	})
}
