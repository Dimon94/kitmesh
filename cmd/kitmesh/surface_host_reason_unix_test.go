//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

// surfaceWindow 从主窗口经「更多」→「使用位置」打开使用检查，只读默认画面，不展开技术详情。
type surfaceWindow struct {
	t    *testing.T
	a    *app.App
	view *ui.Tester
}

func openSurfaceWindow(t *testing.T, a *app.App, l p.Locations) surfaceWindow {
	v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
	t.Cleanup(v.Close)
	return surfaceWindow{t, a, v}
}

func (w surfaceWindow) click(labels ...string) {
	w.t.Helper()
	for _, label := range labels {
		if err := w.view.Click(label); err != nil {
			w.t.Fatal(err, w.view.Texts())
		}
		w.view.Advance(time.Second)
	}
}

func (w surfaceWindow) open(name string) {
	w.t.Helper()
	if _, ok := w.view.AccessNamed("更多 " + name); !ok {
		w.click("展开 " + name)
	}
	w.click("更多 "+name, "使用位置")
}

// pick 按下拉顺序 Claude Code、Codex、Antigravity、Pi 切换宿主。
func (w surfaceWindow) pick(host p.Host) {
	w.t.Helper()
	order := []p.Host{p.Claude, p.Codex, p.Antigravity, p.Pi}
	from := slices.Index(order, w.a.Model().Inspection.Report.Scope.Host)
	to := slices.Index(order, host)
	if from == to {
		return
	}
	w.click("选择 AI 宿主")
	key := ui.KeyDown
	if to < from {
		key = ui.KeyUp
	}
	for range max(to-from, from-to) {
		w.view.Key(0, key)
	}
	w.view.Key(0, ui.KeyEnter)
	w.view.Advance(time.Second)
	if got := w.a.Model().Inspection.Report.Scope.Host; got != host {
		w.t.Fatalf("宿主切换失败 %s", got)
	}
}

// panel 返回使用检查弹窗的默认画面，并确认技术详情仍折叠。
func (w surfaceWindow) panel() string {
	w.t.Helper()
	_, panel, ok := strings.Cut(strings.Join(w.view.Texts(), "\n"), "使用检查")
	if !ok || !strings.Contains(panel, "查看技术详情") || strings.Contains(panel, "收起技术详情") {
		w.t.Fatal("使用检查未在默认画面打开", panel)
	}
	return panel
}

func (w surfaceWindow) count(text string) int {
	n := 0
	for _, s := range w.view.Texts() {
		if s == text {
			n++
		}
	}
	return n
}

func readOnlyDir(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

const (
	reopenInList = "可关闭弹窗回主列表开启该 AI"
	noClaudeApp  = "未检测到该宿主程序"
	rescanFirst  = "「重新扫描」"
)

// Claude Code 未登记、程序未装、只有空目录；Codex 已安装，按用例决定其个人目录是否可写。
func TestSurfaceHostReasonDefaultViewS2(t *testing.T) {
	for _, codexBroken := range []bool{true, false} {
		t.Run(map[bool]string{true: "Codex不可写", false: "Codex正常"}[codexBroken], func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			claude, codex := filepath.Join(l.Home, ".claude/skills"), filepath.Join(l.Home, ".codex/skills")
			if err := os.MkdirAll(claude, 0o755); err != nil {
				t.Fatal(err)
			}
			if codexBroken {
				readOnlyDir(t, codex)
			}
			a.Rescan()
			w := openSurfaceWindow(t, a, l)
			before := treeDigests(t, l.Home, l.ConfigDir)
			w.open("alpha")
			checkCodex := func() {
				t.Helper()
				w.pick(p.Codex)
				panel := w.panel()
				if codexBroken {
					// 未核实路径与受限路径相同时，只保留受限原因。
					if !strings.Contains(panel, "此目录无法写入") || w.count(codex) != 1 || strings.Contains(panel, "入口未核实") {
						t.Errorf("Codex 应在默认画面只显示一次自己的原因和路径 %d\n%s", w.count(codex), panel)
					}
					if !strings.Contains(panel, "受限") {
						t.Error("Codex 状态未写受限", panel)
					}
					// 受限路径已并入原因卡片，下方没有入口卡片，提示不能再让用户检查下方入口。
					if strings.Contains(panel, "检查下方入口") || !strings.Contains(panel, "请先按下方提示处理，再点「重查」。") {
						t.Errorf("Codex 提示应与画面一致\n%s", panel)
					}
				} else if strings.Contains(panel, "无法写入") {
					t.Error("Codex 正常时不应显示受限", panel)
				}
			}

			w.pick(p.Claude)
			panel := w.panel()
			if !strings.Contains(panel, noClaudeApp) || w.count(claude) != 1 || strings.Contains(panel, codex) {
				t.Errorf("Claude Code 应直接显示自己的原因和路径\n%s", panel)
			}
			if strings.Contains(panel, reopenInList) || strings.Contains(panel, "尚未安装到") || !strings.Contains(panel, "受限") {
				t.Errorf("无入口受限的标题和状态应按受限写\n%s", panel)
			}
			checkCodex()
			assertSameDigests(t, "检查", before, treeDigests(t, l.Home, l.ConfigDir))

			// 恢复程序后重查：受限原因消失，主列表未更新时先提示重新扫描。
			testkit.SourceHosts(t, l, "codex", "claude")
			before = treeDigests(t, l.Home, l.ConfigDir)
			w.pick(p.Claude)
			w.click("重查")
			panel = w.panel()
			if strings.Contains(panel, noClaudeApp) || w.count(claude) != 0 {
				t.Errorf("恢复程序后仍显示受限原因\n%s", panel)
			}
			if !strings.Contains(panel, rescanFirst) || strings.Contains(panel, reopenInList) || strings.Contains(panel, "⌘R") {
				t.Errorf("主列表未更新时应先提示菜单「重新扫描」\n%s", panel)
			}
			checkCodex()
			assertSameDigests(t, "重查", before, treeDigests(t, l.Home, l.ConfigDir))

			w.click("关闭")
			rescanFromMenu(w.view)
			w.view.Advance(time.Second)
			if !slices.Contains(a.Model().InstalledHosts, p.Claude) {
				t.Fatal("重新扫描后主列表应包含 Claude Code")
			}
			w.open("alpha")
			w.pick(p.Claude)
			if panel = w.panel(); !strings.Contains(panel, reopenInList) || strings.Contains(panel, rescanFirst) {
				t.Errorf("主列表已有 Claude Code 时应恢复原文案\n%s", panel)
			}
			checkCodex()
			assertSameDigests(t, "重新扫描", before, treeDigests(t, l.Home, l.ConfigDir))
		})
	}
}

// 共享目录 .agents/skills 的问题只给读取它的宿主；技能自身目录的问题给所有宿主。
func TestSurfaceSharedAndSkillReasonDefaultViewS2(t *testing.T) {
	t.Run("共享目录", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
		root := filepath.Join(l.Home, ".agents/skills")
		testkit.Write(t, filepath.Join(root, "sample/SKILL.md"), "---\nname: sample\ndescription: 示例\n---\n")
		testkit.Write(t, filepath.Join(root, ".git"), "gitdir: missing\n")
		a := app.Open(l)
		w := openSurfaceWindow(t, a, l)
		w.open("sample")
		for _, host := range []p.Host{p.Codex, p.Pi, p.Antigravity, p.Claude} {
			w.pick(host)
			if got, want := w.count(root) == 1, host != p.Claude; got != want {
				t.Errorf("%s 共享目录问题应为 %v\n%s", host, want, w.panel())
			}
		}
	})
	t.Run("技能目录", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
		dir := filepath.Join(l.Home, ".codex/skills/sample")
		file := filepath.Join(dir, "data.txt")
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: sample\ndescription: 示例\n---\n")
		testkit.Write(t, file, "正文")
		if err := os.Chmod(file, 0); err != nil {
			t.Fatal(err)
		}
		a := app.Open(l)
		w := openSurfaceWindow(t, a, l)
		w.open("sample")
		for _, host := range []p.Host{p.Codex, p.Claude, p.Pi, p.Antigravity} {
			w.pick(host)
			if w.count(file) != 1 {
				t.Errorf("%s 缺少技能自身的问题\n%s", host, w.panel())
			}
		}
	})
}

// 已有入口仍受限、受限与同名冲突并存、项目范围未检测到程序。
func TestSurfaceBlockedCombinationsDefaultViewS2(t *testing.T) {
	t.Run("已有入口", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "claude", "codex")
		a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Claude: p.Direct, p.Codex: p.Direct})
		cmd := filepath.Join(l.Home, "bin/claude")
		if err := os.Chmod(cmd, 0o644); err != nil {
			t.Fatal(err)
		}
		a.Rescan()
		w := openSurfaceWindow(t, a, l)
		w.open("alpha")
		w.pick(p.Claude)
		panel := w.panel()
		if !strings.Contains(panel, "找到入口") || !strings.Contains(panel, "没有执行权限") || w.count(cmd) != 1 || !strings.Contains(panel, "受限") {
			t.Errorf("已有入口时应同时显示找到入口和受限原因\n%s", panel)
		}
		if strings.Contains(panel, "尚未安装") || strings.Contains(panel, reopenInList) {
			t.Errorf("已有入口不能说成没有入口\n%s", panel)
		}
	})
	t.Run("同名与项目范围", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		atlas := filepath.Join(l.Home, "Atlas")
		for _, slug := range []string{"release", "release-copy"} {
			testkit.Write(t, filepath.Join(atlas, ".claude/skills", slug, "SKILL.md"), "---\nname: release\ndescription: "+slug+"\n---\n")
		}
		a := app.Open(l)
		if err := a.AddProject(atlas); err != nil {
			t.Fatal(err)
		}
		a.SelectScope(app.Projects)
		state := newWindowState(a)
		state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(atlas)})
		view := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		t.Cleanup(view.Close)
		w := surfaceWindow{t, a, view}
		w.click("展开 release", "更多 release", "使用位置")
		w.pick(p.Claude)
		v := a.Model().Inspection
		if v.Detail.Blocked == nil || v.Detail.Blocked.Path != "" || len(v.Detail.Conflicts) == 0 {
			t.Fatalf("样本应同时受限和同名 %+v %d", v.Detail.Blocked, len(v.Detail.Conflicts))
		}
		panel := w.panel()
		if !strings.Contains(panel, "检测到同名入口") || !strings.Contains(panel, noClaudeApp) || w.count("待核对（同名入口），Claude Code 受限") != 1 {
			t.Errorf("受限与同名应同时显示\n%s", panel)
		}
		if !strings.Contains(panel, "请先按下方提示处理受限原因，再在技术详情中核对实际读取位置。") {
			t.Errorf("同名受限应先处理受限原因再核对位置\n%s", panel)
		}
		if w.count("复制路径") != 0 || strings.Contains(panel, filepath.Join(l.Home, ".claude")) {
			t.Errorf("项目范围不应出现空路径行或个人路径\n%s", panel)
		}
		w.click("查看技术详情")
		texts := view.Texts()
		i := slices.IndexFunc(texts, func(s string) bool { return strings.HasPrefix(s, noClaudeApp) })
		if i < 0 || texts[i+1] == "" || texts[i+1] == "复制路径" {
			t.Errorf("检查依据不应渲染空路径\n%s", strings.Join(texts, "\n"))
		}
	})
	t.Run("项目已有入口", func(t *testing.T) {
		w, _, _ := openAtlas(t, ".claude/skills/release")
		w.pick(p.Claude)
		panel := w.panel()
		if w.count("在 Claude Code 中找到入口") != 1 || w.count("已找到入口，Claude Code 受限") != 1 || !strings.Contains(panel, noClaudeApp) {
			t.Errorf("项目已有入口时应保留找到入口并写受限\n%s", panel)
		}
		if strings.Contains(panel, "新开会话核对") || !strings.Contains(panel, "请先按下方提示处理，再点「重查」。") {
			t.Errorf("已有入口受限时应先处理下方原因再重查\n%s", panel)
		}
	})
	t.Run("无入口未核实", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		dir := filepath.Join(l.Home, ".codex/skills/sample")
		file := filepath.Join(dir, "data.txt")
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: sample\ndescription: 示例\n---\n")
		testkit.Write(t, file, "正文")
		if err := os.Chmod(file, 0); err != nil {
			t.Fatal(err)
		}
		claude := filepath.Join(l.Home, ".claude/skills")
		if err := os.MkdirAll(claude, 0o755); err != nil {
			t.Fatal(err)
		}
		a := app.Open(l)
		w := openSurfaceWindow(t, a, l)
		w.open("sample")
		w.pick(p.Claude)
		panel := w.panel()
		if w.count("未知（部分路径未核实），Claude Code 受限") != 1 || w.count(claude) != 1 || w.count(file) != 1 {
			t.Errorf("无入口未核实时应写受限并分列两类问题\n%s", panel)
		}
		if !strings.Contains(panel, "请先按下方提示处理受限原因，再检查未核实的路径，然后点「重查」。") {
			t.Errorf("提示应同时点到受限原因和未核实路径\n%s", panel)
		}
	})
	// 项目范围：程序已装但主列表未重新扫描时，提示先重新扫描；扫描后恢复项目原文案。个人目录只读不限制项目。
	t.Run("项目未扫描到的AI", func(t *testing.T) {
		w, l, a := openAtlas(t, ".codex/skills/release")
		testkit.SourceHosts(t, l, "codex", "claude")
		claude := filepath.Join(l.Home, ".claude/skills")
		if err := os.MkdirAll(claude, 0o755); err != nil {
			t.Fatal(err)
		}
		readOnlyDir(t, claude)
		w.pick(p.Claude)
		w.click("重查")
		panel := w.panel()
		if a.Model().Inspection.Detail.Blocked != nil || strings.Contains(panel, "受限") {
			t.Errorf("项目范围不应把已安装的 AI 写成受限\n%s", panel)
		}
		if !strings.Contains(panel, rescanFirst) || strings.Contains(panel, "核对项目路径") {
			t.Errorf("主列表未列出时应先提示重新扫描\n%s", panel)
		}
		w.click("关闭")
		rescanFromMenu(w.view)
		w.view.Advance(time.Second)
		w.open("release")
		w.pick(p.Claude)
		if panel = w.panel(); !strings.Contains(panel, "核对项目路径") || strings.Contains(panel, rescanFirst) || strings.Contains(panel, "受限") {
			t.Errorf("主列表已有该 AI 时应保留项目原文案\n%s", panel)
		}
	})
}

// openAtlas 建只装 Codex 程序的项目 Atlas，在给定相对目录放一个 release 技能，按项目范围打开使用检查。
func openAtlas(t *testing.T, dir string) (surfaceWindow, p.Locations, *app.App) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	atlas := filepath.Join(l.Home, "Atlas")
	testkit.Write(t, filepath.Join(atlas, dir, "SKILL.md"), "---\nname: release\ndescription: 示例\n---\n")
	a := app.Open(l)
	if err := a.AddProject(atlas); err != nil {
		t.Fatal(err)
	}
	a.SelectScope(app.Projects)
	state := newWindowState(a)
	state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(atlas)})
	view := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	t.Cleanup(view.Close)
	w := surfaceWindow{t, a, view}
	w.click("展开 release", "更多 release", "使用位置")
	return w, l, a
}
