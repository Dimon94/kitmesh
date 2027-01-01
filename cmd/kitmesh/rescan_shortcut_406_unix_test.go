//go:build unix

package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func drainRescanPosts(t *testing.T, a *app.App, posts <-chan func(), v *ui.Tester) int {
	t.Helper()
	count := 0
	for a.Model().Loading {
		select {
		case fn := <-posts:
			count++
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("等待重新扫描结果超时")
		}
	}
	v.Frame()
	return count
}

func clickMenuByLabel(t *testing.T, v *ui.Tester, label string) {
	t.Helper()
	for _, top := range mygo.App.Menu().Items() {
		for _, item := range top.Submenu {
			if item.Label == label {
				item.Click(item, nil)
				v.Frame()
				return
			}
		}
	}
	t.Fatalf("未找到菜单项 %q", label)
}

func TestCmdRRescanInExposureDialog(t *testing.T) {
	for _, name := range []string{"alpha", "lint"} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "pi")
			setup := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
			if name == "lint" {
				root := filepath.Join(l.Home, "project")
				testkit.Write(t, filepath.Join(root, ".agents/skills/lint/SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
				if err := setup.AddProject(root); err != nil {
					t.Fatal(err)
				}
			}
			posts := make(chan func(), 16)
			a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
			defer a.TerminateInFlight()
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			drainRescanPosts(t, a, posts, v)
			if name == "lint" {
				a.SelectScope(app.Projects)
				v.Frame()
			}

			before := treeDigests(t, l.Home, l.ConfigDir)
			clickAll(t, v, name+" 档位 常驻自动", "仅手动")
			if name == "lint" {
				for a.Model().ExposurePreview != nil && a.Model().ExposurePreview.Reading {
					select {
					case fn := <-posts:
						fn()
					case <-time.After(5 * time.Second):
						t.Fatal("等待项目改档预览读取超时")
					}
				}
				v.Frame()
			}
			if a.Model().ExposurePreview == nil || !v.HasExactText("更改档位") || !v.HasExactText("确认更改") {
				t.Fatal("改档弹窗未打开", v.Texts())
			}
			if state.modals.Peek() == 0 {
				t.Fatalf("改档弹窗打开时模态计数=%d", state.modals.Peek())
			}

			v.Key(ui.Cmd, ui.KeyR)
			v.Frame()
			if !a.Model().Loading {
				t.Fatal("改档弹窗打开时按 ⌘R 未触发重新扫描", v.Texts())
			}
			if a.Model().ExposurePreview != nil || v.HasExactText("更改档位") {
				t.Fatal("按 ⌘R 后改档弹窗未关闭", v.Texts())
			}
			if got := drainRescanPosts(t, a, posts, v); got != 1 {
				t.Fatalf("按一次 ⌘R 触发了 %d 次扫描投递，期望 1", got)
			}
			if state.modals.Peek() != 0 {
				t.Fatalf("重扫后模态计数未归零=%d", state.modals.Peek())
			}
			assertSameDigests(t, name, before, treeDigests(t, l.Home, l.ConfigDir))
		})
	}
}

func TestCmdRRescanWithoutModalRunsOnce(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "pi")
	installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
	posts := make(chan func(), 16)
	a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
	defer a.TerminateInFlight()
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	drainRescanPosts(t, a, posts, v)

	v.Key(ui.Cmd, ui.KeyR)
	v.Frame()
	if !a.Model().Loading {
		t.Fatal("无弹窗时按 ⌘R 未触发重新扫描")
	}
	if got := drainRescanPosts(t, a, posts, v); got != 1 {
		t.Fatalf("无弹窗时按一次 ⌘R 触发了 %d 次扫描投递，期望 1", got)
	}
	select {
	case fn := <-posts:
		fn()
		t.Fatal("无弹窗按一次 ⌘R 后存在多余的扫描投递")
	default:
	}
}

func TestCmdRRescanMatchesMenuAcrossModals(t *testing.T) {
	t.Run("skill index modal allows rescan like menu", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi")
		installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
		posts := make(chan func(), 16)
		a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
		defer a.TerminateInFlight()
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()
		drainRescanPosts(t, a, posts, v)

		clickMenuByLabel(t, v, "技能索引…")
		if a.Model().Inspection == nil {
			t.Fatal("技能索引弹窗未打开")
		}
		v.Key(ui.Cmd, ui.KeyR)
		v.Frame()
		if !a.Model().Loading {
			t.Fatal("技能索引弹窗打开时按 ⌘R 未触发重新扫描")
		}
		drainRescanPosts(t, a, posts, v)
	})

	t.Run("blocked modals ignore Cmd+R like menu", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			open func(t *testing.T, a *app.App, state *windowState, v *ui.Tester, posts <-chan func())
			kept func(a *app.App, state *windowState, v *ui.Tester) bool
		}{
			{
				name: "mapping",
				open: func(t *testing.T, _ *app.App, _ *windowState, v *ui.Tester, _ <-chan func()) {
					clickMenuByLabel(t, v, "来源映射…")
				},
				kept: func(_ *app.App, state *windowState, v *ui.Tester) bool {
					return state.modals.Peek() > 0 && v.HasExactText("来源映射")
				},
			},
			{
				name: "load-report",
				open: func(t *testing.T, a *app.App, state *windowState, v *ui.Tester, _ <-chan func()) {
					openLoadReport(a, state)
					v.Frame()
				},
				kept: func(_ *app.App, state *windowState, _ *ui.Tester) bool {
					return state.loadReport.Peek()
				},
			},
			{
				name: "reader",
				open: func(t *testing.T, a *app.App, _ *windowState, v *ui.Tester, posts <-chan func()) {
					m := a.Model()
					if len(m.Catalog.Unattributed) == 0 {
						t.Fatalf("未找到可阅读的本机技能：%+v", m.Catalog)
					}
					a.Read(m.Catalog.Unattributed[0].RowID, "")
					v.Frame()
					for a.Model().Reader != nil && a.Model().Reader.ReadingFile {
						select {
						case fn := <-posts:
							fn()
						case <-time.After(5 * time.Second):
							t.Fatal("等待只读阅读器读取超时")
						}
					}
					v.Frame()
				},
				kept: func(a *app.App, _ *windowState, _ *ui.Tester) bool {
					return a.Model().Reader != nil
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "pi")
				testkit.Write(t, filepath.Join(l.Home, ".agents/skills/local/SKILL.md"), "---\nname: local\ndescription: 本地技能\n---\n本地正文\n")
				installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
				posts := make(chan func(), 16)
				a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
				defer a.TerminateInFlight()
				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()
				drainRescanPosts(t, a, posts, v)

				tc.open(t, a, state, v, posts)
				if !tc.kept(a, state, v) {
					t.Fatalf("弹窗 %s 未打开", tc.name)
				}
				rescanFromMenu(v)
				if a.Model().Loading {
					t.Fatalf("弹窗 %s 打开时菜单不应触发重扫", tc.name)
				}
				v.Key(ui.Cmd, ui.KeyR)
				v.Frame()
				if a.Model().Loading {
					t.Fatalf("弹窗 %s 打开时按 ⌘R 不应触发重扫", tc.name)
				}
				if !tc.kept(a, state, v) {
					t.Fatalf("弹窗 %s 按 ⌘R 后状态被破坏", tc.name)
				}
			})
		}
	})
}

func TestCmdRRescanRespectsInFlightGuards(t *testing.T) {
	l := testkit.New(t)
	sourceHostsWithGitCmd(t, l, "codex")
	installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	posts := make(chan func(), 16)
	a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
	defer a.TerminateInFlight()
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	drainRescanPosts(t, a, posts, v)

	clickAll(t, v, "alpha 档位 常驻自动", "仅手动")
	preview := a.Model().ExposurePreview
	if preview == nil || !v.HasExactText("更改档位") {
		t.Fatal("改档弹窗未打开", v.Texts())
	}

	// 占用在途更新槽时，按 ⌘R 不得启动重扫，也不得关闭弹窗。
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{p.CanonicalPath(filepath.Join(l.Home, "alpha"))}})
	v.Frame()
	if !a.Model().Updates.Busy() {
		t.Fatal("未进入在途更新忙碌态")
	}

	v.Key(ui.Cmd, ui.KeyR)
	v.Frame()
	if a.Model().Loading {
		t.Fatal("在途更新槽被占用时按 ⌘R 错误触发了重扫")
	}
	if a.Model().ExposurePreview != preview || !v.HasExactText("更改档位") {
		t.Fatal("在途保护生效时改档弹窗不应被关闭", v.Texts())
	}

	(<-posts)()
	v.Frame()
}
