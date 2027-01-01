//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestIndexRepairGuidance(t *testing.T) {
	for _, scenario := range []string{"工具缺失", "工具不可执行", "链接指错", "目录只读"} {
		t.Run(scenario, func(t *testing.T) {
			f := newIndexUIFixture(t)
			f.install(t, []string{"alpha"}, p.Claude)
			a := app.Open(f.loc)
			v, open := openSkillIndexDialog(t, a, f.loc)
			clickAll(t, v, "Claude Code 使用 CLI Top-5", "确认切至 CLI Top-5", "完成")
			link := filepath.Join(f.claude, "search")
			var err error
			switch scenario {
			case "工具缺失":
				err = os.Remove(f.helper)
			case "工具不可执行":
				err = os.Chmod(f.helper, 0644)
			default:
				if err = os.Remove(link); err != nil {
					t.Fatal(err)
				}
				if scenario == "链接指错" {
					err = os.Symlink(filepath.Join(f.loc.Home, "other"), link)
				} else {
					err = os.Chmod(f.claude, 0555)
					t.Cleanup(func() { _ = os.Chmod(f.claude, 0755) })
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			open()
			text := strings.Join(v.Texts(), " ")
			if strings.HasPrefix(scenario, "工具") {
				_, button := v.AccessNamed("Claude Code 修复索引")
				if button || strings.Contains(text, "可修复") || strings.Contains(text, "修复索引") || !strings.Contains(text, "重新安装 KitMesh") {
					t.Errorf("工具不可用时只能建议重装：%s", text)
				}
				f.assertCalls(t, f.claude)
				return
			}
			if scenario == "链接指错" && (!strings.Contains(text, "点「修复索引」") || strings.Contains(text, "移走占位")) {
				t.Errorf("指错的链接可直接修复：%s", text)
			}
			clickAll(t, v, "Claude Code 修复索引", "确认修复索引")
			text = strings.Join(v.Texts(), " ")
			r := a.Model().IndexActionResult
			if scenario == "目录只读" {
				if r == nil || r.Err == nil || !strings.Contains(text, "恢复 "+f.claude+" 的写入权限") || strings.Contains(text, "移走占位") {
					t.Fatalf("应指出缺写权限的目录：%s", text)
				}
				return
			}
			if target, err := os.Readlink(link); err != nil || target != f.helper || r == nil || !r.WriteSucceeded || r.QueryResult.Outcome != p.Verified || !strings.Contains(text, "实际查询通过") {
				t.Fatalf("修复后查询未通过：%s", text)
			}
			f.assertCalls(t, f.claude, f.claude)
		})
	}
}

func TestExitIndexGuidance(t *testing.T) {
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitStopAll, app.ExitRelease} {
		for _, shared := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/共用=%t", action, shared), func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "codex")
				levels := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
				if shared {
					installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", levels)
				}
				a := installAlpha(t, l, levels)
				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()
				confirm := "确认停用"
				switch action {
				case app.ExitStopHost:
					clickAll(t, v, "alpha · Codex")
				case app.ExitStopAll:
					clickAll(t, v, "更多 alpha", "全部停用")
				case app.ExitRelease:
					clickAll(t, v, "更多 alpha", "移除")
					confirm = "确认解除管理"
				}
				table := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
				before, err := os.ReadFile(table)
				if err != nil {
					t.Fatal(err)
				}
				text := strings.Join(v.Texts(), " ")
				if !strings.Contains(text, "只删本技能的行") || !strings.Contains(text, table) || strings.Contains(text, "Codex 撤 2 项") || strings.Contains(text, "将要撤") || strings.Contains(text, "待删除索引文件") {
					t.Errorf("应只列索引行：%s", text)
				}
				if !shared && action == app.ExitRelease && (strings.Contains(text, "清零") || !strings.Contains(text, "新启动") || !strings.Contains(text, "之前的启动和近 30 天历史仍按当时用法计算，不会被清除")) {
					t.Errorf("解除前未区分新启动和历史：%s", text)
				}
				clickAll(t, v, confirm)
				after, err := os.ReadFile(table)
				if err != nil || !strings.Contains(string(before), "/alpha/SKILL.md") || strings.Contains(string(after), "/alpha/SKILL.md") || strings.Contains(string(after), "/beta/SKILL.md") != shared {
					t.Fatalf("索引行变化不符：%s -> %s %v", before, after, err)
				}
				if r := a.Model().ExposureReport; r == nil || r.Exit == nil || r.Exit.Stage != app.ExitComplete || r.Err != nil {
					t.Fatalf("退出未完成：%+v", r)
				}
				if !shared && action == app.ExitRelease && !v.HasText("之前的启动和近 30 天历史仍按当时用法计算，不会被清除。") {
					t.Error(v.Texts())
				}
			})
		}
	}
}

func TestStoppedAllOriginalGuidance(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	clickAll(t, v, "更多 alpha", "全部停用", "确认停用")
	if !v.HasText("以后可直接从这里恢复用法") {
		t.Fatal(v.Texts())
	}
	if err := os.Rename(filepath.Join(l.Home, "alpha"), filepath.Join(l.Home, "moved")); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	v.Frame()
	text := strings.Join(v.Texts(), " ")
	if !strings.Contains(text, "原文件失联") || !strings.Contains(text, "先恢复原文件") || strings.Contains(text, "可直接从这里恢复用法") {
		t.Fatal(text)
	}
}

func TestBatchSameLevelGuidance(t *testing.T) {
	l, a := setupBatchS6Fixture(t)
	for _, path := range []string{".codex/skills/alpha", ".pi/agent/skills/alpha", ".pi/agent/skills/kitmesh-skill-index"} {
		if err := os.RemoveAll(filepath.Join(l.Home, path)); err != nil {
			t.Fatal(err)
		}
	}
	a.Rescan()
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	clickAll(t, v, "批量调整", "Codex", "Pi", "Codex 默认目标")
	v.Key(0, ui.KeyDown)
	v.Key(0, ui.KeyEnter)
	v.Frame()
	clickAll(t, v, "预览本次批量调整")
	text := strings.Join(v.Texts(), " ")
	for _, want := range []string{"档位不变（按需搜索），补齐入口和索引", "档位不变（常驻自动），补齐入口"} {
		if !strings.Contains(text, want) {
			t.Errorf("缺少 %s：%s", want, text)
		}
	}
	if strings.Contains(text, "按需搜索 → 按需搜索") || strings.Contains(text, "常驻自动 → 常驻自动") || strings.Contains(text, "常驻自动），补齐入口和索引") {
		t.Error(text)
	}
}

func TestMissingProjectCommandGuidance(t *testing.T) {
	w, l := (projectStop{host: p.Pi, linked: true}).open(t)
	w.expect([]string{"复制命令", "/skill:alpha"}, []string{"命令格式"})
	codex := filepath.Join(l.Home, "Atlas/.codex/skills/alpha")
	if err := os.MkdirAll(filepath.Dir(codex), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(l.Home, "Atlas/source/alpha"), codex); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(l.Home, "Atlas/.pi/skills/alpha")); err != nil {
		t.Fatal(err)
	}
	w.click("重查")
	w.expect([]string{"尚未安装到 Pi", "未安装（当前范围无入口）"}, []string{"复制命令", "命令格式", "再按此格式输入"})
}
