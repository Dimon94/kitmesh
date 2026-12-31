//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestUsageB5BatchLoading(t *testing.T) {
	l, _ := setupBatchS6Fixture(t)
	posted := make(chan func(), 8)
	a := app.OpenWithPost(l, func(f func()) { posted <- f })
	defer a.TerminateInFlight()
	state := newWindowState(a)
	v := ui.NewTester(func() { batchEntryBar(a, state) }, 860, 640)
	defer v.Close()
	if _, ok := v.AccessNamed("批量调整"); ok || a.Model().Loaded {
		t.Fatal("首次加载不应显示批量调整")
	}
	for !a.Model().Loaded {
		(<-posted)()
	}
	v.Frame()
	before, ok := v.AccessNamed("批量调整")
	if !ok || before.Disabled {
		t.Fatal(v.Texts())
	}
	a.Rescan()
	v.Frame()
	during, ok := v.AccessNamed("批量调整")
	if !a.Model().Loading || !ok || !during.Disabled || during.Bounds != before.Bounds {
		t.Errorf("刷新应原位禁用批量调整，刷新前 %v，刷新中 %v", before.Bounds, during.Bounds)
	}
	for a.Model().Loading {
		(<-posted)()
	}
}

func TestUsageB5Feedback(t *testing.T) {
	for _, scenario := range []string{"改档和全停", "解除管理", "目录受限", "使用检查"} {
		t.Run(scenario, func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			sourceHostsWithGitCmd(t, l, "codex", "claude")
			var a *app.App
			if scenario == "解除管理" {
				dir := filepath.Join(l.Home, "alpha")
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n")
				testkit.Repository(t, dir, "https://github.com/demo/alpha.git")
				seed := filepath.Join(l.Home, ".claude", "skills", "alpha-seed")
				if err := os.MkdirAll(filepath.Dir(seed), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(dir, seed); err != nil {
					t.Fatal(err)
				}
				a = app.Open(l)
			} else {
				a = installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			}
			project := filepath.Join(l.Home, "Atlas")
			if scenario == "使用检查" {
				testkit.Write(t, filepath.Join(project, ".claude/skills/demo/SKILL.md"), "---\nname: demo\ndescription: 示例\n---\n")
				testkit.Repository(t, project, "")
				if err := a.AddProject(project); err != nil {
					t.Fatal(err)
				}
				a.SelectScope(app.Personal)
				a.Search("alph")
			}
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			require := func(parts ...string) {
				t.Helper()
				for _, part := range parts {
					if !strings.Contains(strings.Join(v.Texts(), " "), part) {
						t.Fatalf("缺少 %q：%v", part, v.Texts())
					}
				}
			}
			switch scenario {
			case "改档和全停":
				clickAll(t, v, "alpha 档位 常驻自动", "仅手动", "确认更改")
				require("当前用法已按实际入口更新。", "之前启动的会话和近 30 天历史仍按原用法计算；重复刷新不多计。", "新会话调用尚未验证")
				clickAll(t, v, "更多 alpha", "全部停用", "确认停用")
				require("仍保留在列表中；以后可直接从这里恢复用法。")
				if _, ok := v.AccessNamed("使用位置　alpha · Codex"); !ok {
					t.Fatal(v.Texts())
				}
			case "解除管理":
				clickAll(t, v, "交给 KitMesh 接管", "Codex", "确认接管并启用", "更多 alpha", "解除管理", "确认解除管理")
				require("已解除 alpha 的管理 · 原文件已保留在 "+filepath.Join(l.Home, "alpha"), "这是最后一个已管理技能，已清空当前用法；之后的启动不再按旧用法计算。", "之前的启动和近 30 天历史仍按当时用法计算，不会被清除。")
				clickAll(t, v, "知道了")
				if v.HasText("已解除 alpha") || len(a.Model().Records.Managed) != 0 {
					t.Fatal(v.Texts())
				}
				clickAll(t, v, "交给 KitMesh 接管", "Codex", "确认接管并启用")
				if len(a.Model().Records.Managed) != 1 {
					t.Fatal(v.Texts())
				}
			case "目录受限":
				dir := filepath.Join(l.Home, ".codex", "skills")
				if err := os.Chmod(dir, 0); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(dir, 0755)
				a.Rescan()
				v.Frame()
				const title = "目录暂时无法读取 · 已保留原有当前用法，不会清零"
				require(title, dir+"　"+a.Model().Issues[0].Detail(), "恢复目录读取权限后，点右侧「重新检查」刷新当前状态。")
				if err := os.Chmod(dir, 0755); err != nil {
					t.Fatal(err)
				}
				clickAll(t, v, "重新检查")
				m := a.Model()
				if v.HasExactText(title) || m.Outcome != p.Complete || len(m.Issues) != 0 || len(m.Records.Managed) != 1 {
					t.Fatal(v.Texts(), m.Issues)
				}
			case "使用检查":
				clickAll(t, v, "展开 alpha", "alpha · Codex 档位 常驻自动", "仅手动", "确认更改", "使用位置　alpha · Codex")
				require("使用检查", "仅个人范围")
				if a.Model().Inspection.Report.Scope != (p.SurfaceScope{Host: p.Codex}) {
					t.Fatal(v.Texts())
				}
				choose := func(label string, key ui.Key) {
					t.Helper()
					clickAll(t, v, label)
					v.Key(0, key)
					v.Key(0, ui.KeyEnter)
					v.Advance(time.Second)
				}
				choose("选择 AI 宿主", ui.KeyHome)
				if a.Model().Inspection.Report.Scope.Host != p.Claude {
					t.Fatal(v.Texts())
				}
				choose("选择 AI 宿主", ui.KeyDown)
				choose("选择检查范围", ui.KeyDown)
				inspection := a.Model().Inspection
				if string(inspection.Report.Scope.Workspace) != project || inspection.Report.Scope.Host != p.Codex {
					t.Fatal(v.Texts())
				}
				choose("选择检查范围", ui.KeyHome)
				inspection = a.Model().Inspection
				clickAll(t, v, "复制命令")
				if inspection.Report.Scope.Workspace != "" || v.Clipboard() != "$alpha" || v.Clipboard() != inspection.Detail.Command {
					t.Fatal(v.Clipboard(), v.Texts())
				}
				clickAll(t, v, "关闭")
				if _, ok := v.AccessNamed("收起 alpha"); !ok || a.Model().Query != "alph" || a.Model().Inspection != nil {
					t.Fatal(v.Texts())
				}
			}
		})
	}
}
