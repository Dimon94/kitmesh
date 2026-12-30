//go:build !windows

package main

import (
	"errors"
	"fmt"
	"image/color"
	"math"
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

func assertInViewport(t *testing.T, v *ui.Tester, name string, top, bottom float32) ui.AccessInfo {
	t.Helper()
	info, ok := v.AccessNamed(name)
	if !ok {
		// 退化按精确文本或子串查找文本节点坐标。
		for _, node := range v.AccessAll() {
			if node.Name == name || strings.Contains(node.Name, name) {
				info, ok = node, true
				break
			}
		}
	}
	if !ok {
		t.Fatalf("未找到控件 %q：%v", name, v.Texts())
	}
	if info.Bounds.H <= 0 || info.Bounds.W <= 0 {
		t.Fatalf("控件 %q 尺寸无效：%+v", name, info.Bounds)
	}
	if info.Bounds.Y < top || info.Bounds.Y+info.Bounds.H > bottom {
		t.Fatalf("控件 %q 超出 860×640 视口 [%.0f, %.0f]：bounds=%+v", name, top, bottom, info.Bounds)
	}
	return info
}

func sampleButtonColors(t *testing.T, v *ui.Tester, label string) (bg, fg color.RGBA) {
	t.Helper()
	b, ok := v.AccessByRole(ui.RoleButton, label)
	if !ok {
		b, ok = v.AccessNamed(label)
	}
	if !ok || b.Bounds.W <= 0 || b.Bounds.H <= 0 {
		t.Fatalf("未找到按钮 %q：%+v", label, b)
	}
	img := v.Image()
	bgX := int(b.Bounds.X + 4)
	bgY := int(b.Bounds.Y + b.Bounds.H - 4)
	bg = img.RGBAAt(bgX, bgY)

	// 在按钮内部文字区域扫描与背景对比度最高的实际渲染像素作为文字色。
	x0 := int(b.Bounds.X + 6)
	x1 := int(b.Bounds.X + b.Bounds.W - 6)
	y0 := int(b.Bounds.Y + 4)
	y1 := int(b.Bounds.Y + b.Bounds.H - 4)
	fg = bg
	bestRatio := 1.0
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			px := img.RGBAAt(x, y)
			if r := wcagContrast(bg, px); r > bestRatio {
				bestRatio = r
				fg = px
			}
		}
	}
	return bg, fg
}

func nearColor(a, b color.RGBA, tol int) bool {
	diff := func(x, y uint8) int {
		d := int(x) - int(y)
		if d < 0 {
			return -d
		}
		return d
	}
	return diff(a.R, b.R) <= tol && diff(a.G, b.G) <= tol && diff(a.B, b.B) <= tol
}

func srgbLinear(v uint8) float64 {
	c := float64(v) / 255.0
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func wcagContrast(a, b color.RGBA) float64 {
	la := 0.2126*srgbLinear(a.R) + 0.7152*srgbLinear(a.G) + 0.0722*srgbLinear(a.B)
	lb := 0.2126*srgbLinear(b.R) + 0.7152*srgbLinear(b.G) + 0.0722*srgbLinear(b.B)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func assertButtonStates(t *testing.T, v *ui.Tester, label string, dark, destructive bool) {
	t.Helper()
	checkSample := func(state string, bg, fg color.RGBA, checkFixedBg bool) {
		t.Helper()
		if destructive {
			if !(int(bg.R) > int(bg.G)+40 && int(bg.R) > int(bg.B)+40 && bg.R >= 140) {
				t.Fatalf("%s[%s] 应为红底，实际像素=%+v", label, state, bg)
			}
		} else if checkFixedBg {
			want := color.RGBA{R: 0x16, G: 0x16, B: 0x16, A: 255}
			if dark {
				want = color.RGBA{R: 0xe5, G: 0xe5, B: 0xe7, A: 255}
			}
			if !nearColor(bg, want, 3) {
				t.Fatalf("%s[%s] 主按钮底色应固定为 %+v（不得退回主题 Accent 或后台灰），实际=%+v", label, state, want, bg)
			}
		}
		if ratio := wcagContrast(bg, fg); ratio < 4.5 {
			t.Fatalf("%s[%s] 实际渲染文字对比度 %.2f:1 低于 4.5:1（bg=%+v fg=%+v）", label, state, ratio, bg, fg)
		}
	}

	// 1. 常态（激活窗口，实际渲染背景与文字像素）。
	bg, fg := sampleButtonColors(t, v, label)
	checkSample("常态", bg, fg, true)

	// 2. 真实悬停态（v.Hover 触发后取实际渲染背景与文字像素）。
	if err := v.Hover(label); err != nil {
		t.Fatalf("触发 %q 悬停失败：%v", label, err)
	}
	v.Frame()
	hBg, hFg := sampleButtonColors(t, v, label)
	checkSample("真实悬停", hBg, hFg, false)
	v.MoveTo(ui.Point{X: 0, Y: 0})
	v.Frame()

	// 3. 真实后台/非激活窗口态（v.SetWindowActive(false) 后不得褪色且对比度仍 >= 4.5:1）。
	v.SetWindowActive(false)
	v.Frame()
	iBg, iFg := sampleButtonColors(t, v, label)
	checkSample("后台非激活窗口", iBg, iFg, true)
	v.SetWindowActive(true)
	v.Frame()
}

func TestBatch3UI06PreviewViewportScopeCountAndButtonColors(t *testing.T) {
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run(mode, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "pi", "antigravity")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{
				p.Codex: p.Indexed, p.Pi: p.Indexed, p.Antigravity: p.Indexed,
			})
			shared := filepath.Join(l.Home, ".agents/skills/alpha")
			if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(l.Home, "alpha"), shared); err != nil {
				t.Fatal(err)
			}
			a.Rescan()

			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			if dark {
				v.SetDark(true)
			}
			v.Advance(time.Second)

			// 1. 06 解除确认：首屏同时看到标题、徽标、取消（默认焦点）和红底确认按钮。
			clickAll(t, v, "更多 alpha", "解除管理")
			assertInViewport(t, v, "解除 alpha 的管理", 52, 640)
			assertInViewport(t, v, "解除管理", 52, 640)
			assertInViewport(t, v, "取消", 52, 640)
			assertInViewport(t, v, "确认解除管理", 52, 640)
			if !v.Focused("取消") {
				t.Fatalf("解除确认应默认聚焦取消")
			}
			assertButtonStates(t, v, "确认解除管理", dark, true)
			clickAll(t, v, "取消")

			// 2. 06 单停与全停确认：首屏可见、主按钮高对比底色、影响范围按宿主统计待撤项数。
			clickAll(t, v, "alpha · Codex")
			assertInViewport(t, v, "停用 alpha 在 Codex 上的入口", 52, 640)
			assertInViewport(t, v, "单个停用", 52, 640)
			assertInViewport(t, v, "取消", 52, 640)
			assertInViewport(t, v, "确认停用", 52, 640)
			assertButtonStates(t, v, "确认停用", dark, false)
			joined := strings.Join(v.Texts(), " ")
			if !strings.Contains(joined, "Codex 撤 ") {
				t.Fatalf("单停影响范围应按宿主写出待撤条数：%v", v.Texts())
			}
			clickAll(t, v, "取消")

			// 移除 Pi 入口使 Pi 仅有待撤索引（或全移除验证无待撤项时不误报撤 1 项）。
			clickAll(t, v, "更多 alpha", "全部停用")
			assertInViewport(t, v, "停用 alpha 在全部 AI 上的入口", 52, 640)
			assertInViewport(t, v, "全部停用", 52, 640)
			assertInViewport(t, v, "确认停用", 52, 640)
			joined = strings.Join(v.Texts(), " ")
			for _, want := range []string{"Codex 撤 ", "Pi 撤 ", "Antigravity 撤 "} {
				if !strings.Contains(joined, want) {
					t.Fatalf("全停影响范围缺少 %q：%v", want, v.Texts())
				}
			}
			clickAll(t, v, "取消")
		})
	}

	t.Run("无待撤项宿主不得写成撤1项", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "pi")
		a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
		orig := p.CanonicalPath(filepath.Join(l.Home, "alpha"))
		skillID := a.Model().Records.Managed[0].ID
		c := &app.ExposureConfirm{
			ID:        31,
			Origin:    "alpha:stop-all",
			SkillName: "alpha",
			Exit: &app.ExitDisclosure{
				Action:   app.ExitStopAll,
				ID:       skillID,
				Original: orig,
				Hosts:    []p.Host{p.Codex, p.Pi},
				Items: []app.ExitItem{
					{Status: app.ExitNotRun, Kind: app.ExitEntry, Host: p.Codex, Path: filepath.Join(l.Home, ".codex/skills/alpha")},
					{Status: app.ExitMissing, Kind: app.ExitEntry, Host: p.Pi, Path: filepath.Join(l.Home, ".pi/agent/skills/alpha")},
					{Status: app.ExitPreserved, Kind: app.ExitRegistry, Path: filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json")},
				},
			},
		}
		v := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, c) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, "Codex 撤 1 项") {
			t.Fatalf("Codex 应显示撤 1 项：%v", v.Texts())
		}
		if strings.Contains(joined, "Pi 撤 1 项") {
			t.Fatalf("无待撤项的 Pi 不得写成撤 1 项：%v", v.Texts())
		}
	})
}

func TestBatch3UI07BlockedDedupEligibleColorAndRecordOnlyOutcome(t *testing.T) {
	l := testkit.New(t)
	repo := filepath.Join(l.Home, "kit")
	ghostDir := filepath.Join(repo, "skills", "ghost")
	keepDir := filepath.Join(repo, "skills", "keep")
	testkit.Write(t, filepath.Join(ghostDir, "SKILL.md"), "---\nname: ghost\ndescription: 失联项\n---\n# ghost\n")
	testkit.Write(t, filepath.Join(keepDir, "SKILL.md"), "---\nname: keep\ndescription: 保留项\n---\n# keep\n")
	testkit.SourceHosts(t, l, "codex", "pi")

	a := app.Open(l)
	a.PreviewSource(repo)
	var ids []p.SkillID
	for _, c := range a.Model().Preview.Candidates {
		ids = append(ids, c.ID)
	}
	a.SelectInstall(ids, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()

	// 先把 keep 的 Pi 改为仅手动（保留 Codex 按需索引以复现索引残留），再全停 ghost 产生两条旧停用结果。
	clickAll(t, v, "展开 keep", "keep · Pi 档位 按需搜索", "仅手动", "确认更改")
	clickAll(t, v, "更多 ghost", "全部停用", "确认停用")

	// 删除 ghost 原件并在 Codex 索引追加 1 条残留。
	if err := os.RemoveAll(ghostDir); err != nil {
		t.Fatal(err)
	}
	codexIndex := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
	origIdx, err := os.ReadFile(codexIndex)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, codexIndex, string(origIdx)+"ghost\t失联项\t"+filepath.Join(ghostDir, "SKILL.md")+"\n")
	a.Rescan()
	v.Frame()

	// 1. 07 阻断去重：同一索引残留只列 1 条且保留宿主名。
	clickAll(t, v, "解除管理")
	joined := strings.Join(v.Texts(), " ")
	if !strings.Contains(joined, "阻断原因 1") || strings.Contains(joined, "阻断原因 2") {
		t.Fatalf("同一索引残留不应重复列出两条阻断原因：%v", v.Texts())
	}
	if !strings.Contains(joined, "Codex · 索引") {
		t.Fatalf("去重后应保留带宿主的阻断原因：%v", v.Texts())
	}
	assertInViewport(t, v, "无法仅移除失联技能 ghost 的记录", 52, 640)
	assertInViewport(t, v, "关闭", 52, 640)
	clickAll(t, v, "关闭")

	// 清理残留 -> 合格态 -> 红底确认按钮 & 首屏可见 -> 确认后清除 ghost 旧停用结果、显示仅移除登记结果、保留 keep 结果。
	testkit.Write(t, codexIndex, string(origIdx))
	a.Rescan()
	v.Frame()

	clickAll(t, v, "解除管理")
	assertInViewport(t, v, "解除失联技能 ghost 的管理", 52, 640)
	assertInViewport(t, v, "确认仅移除记录", 52, 640)
	assertButtonStates(t, v, "确认仅移除记录", false, true)
	v.SetDark(true)
	v.Advance(time.Second)
	assertButtonStates(t, v, "确认仅移除记录", true, true)
	v.SetDark(false)
	v.Advance(time.Second)

	clickAll(t, v, "确认仅移除记录")
	joined = strings.Join(v.Texts(), " ")
	if strings.Contains(joined, "ghost · Codex 已停用") || strings.Contains(joined, "ghost · Pi 已停用") {
		t.Fatalf("仅移除登记成功后不应残留 ghost 的旧停用结果：%v", v.Texts())
	}
	if _, ok := v.AccessNamed("使用位置　ghost · Codex"); ok {
		t.Fatalf("仅移除登记成功后不应残留 ghost 的旧使用位置按钮")
	}
	if !strings.Contains(joined, "ghost 已仅移除管理记录") {
		t.Fatalf("仅移除登记成功后应明确显示本次结果：%v", v.Texts())
	}
	if !strings.Contains(joined, "keep · Pi 已改为仅手动") {
		t.Fatalf("移除 ghost 不得影响其他技能 keep 的结果：%v", v.Texts())
	}

	// 补充去重边界：不同原因不合并，c.Err 额外信息仍显示。
	t.Run("不同原因不合并且保留c.Err额外信息", func(t *testing.T) {
		c := &app.ExposureConfirm{
			ID:        0,
			Origin:    "ghost:release",
			SkillName: "ghost",
			Err:       errors.Join(fmt.Errorf("%s：索引仍有条目。", codexIndex), errors.New("存在额外全局阻断信息。")),
			Exit: &app.ExitDisclosure{
				Action:   app.ExitRelease,
				Original: p.CanonicalPath(ghostDir),
				Items: []app.ExitItem{
					{Status: app.ExitMissing, Kind: app.ExitOriginal, Path: ghostDir},
					{Status: app.ExitFailed, Kind: app.ExitIndex, Host: p.Codex, Path: codexIndex, Reason: "索引仍有条目。"},
					{Status: app.ExitFailed, Kind: app.ExitEntry, Host: p.Pi, Path: filepath.Join(l.Home, ".pi/agent/skills/ghost"), Reason: "仍有宿主入口。"},
				},
			},
		}
		v2 := ui.NewTester(func() { setTheme(); renderExitPreview(a, nil, c) }, 860, 640)
		defer v2.Close()
		text := strings.Join(v2.Texts(), " ")
		for _, want := range []string{"阻断原因 1", "阻断原因 2", "阻断原因 3", "Codex · 索引", "Pi · 入口", "存在额外全局阻断信息。"} {
			if !strings.Contains(text, want) {
				t.Fatalf("阻断去重边界缺少 %q：%v", want, v2.Texts())
			}
		}
		if strings.Contains(text, "阻断原因 4") {
			t.Fatalf("重复项未去重：%v", v2.Texts())
		}
	})
}

func TestBatch3UI08RecheckedViewportButtonColorAndTabReachable(t *testing.T) {
	checkTabReachable := func(t *testing.T, v *ui.Tester, targets ...string) {
		t.Helper()
		found := map[string]bool{}
		for i := 0; i < 40 && len(found) < len(targets); i++ {
			v.Key(0, ui.KeyTab)
			v.Frame()
			for _, target := range targets {
				if v.Focused(target) {
					found[target] = true
				}
			}
		}
		for _, target := range targets {
			if !found[target] {
				t.Fatalf("重查后按 Tab 未能到达 %q", target)
			}
		}
	}

	// 1. 真实撤回中断与提交中断重查后，860×640 首屏可见 + 主按钮底色 + Tab 可达。
	for _, phase := range []app.ExitStage{app.ExitWithdraw, app.ExitCommit} {
		t.Run("real_"+string(phase), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "claude", "codex", "pi", "antigravity")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{
				p.Claude: p.Direct, p.Codex: p.Direct, p.Pi: p.Direct, p.Antigravity: p.Direct,
			})
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()

			clickAll(t, v, "更多 alpha", "全部停用")
			piEntry := filepath.Join(l.Home, ".pi/agent/skills/alpha")
			regDir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
			var restore func()
			if phase == app.ExitWithdraw {
				if err := os.Chmod(piEntry, 0o500); err != nil {
					t.Fatal(err)
				}
				restore = func() { _ = os.Chmod(piEntry, 0o755) }
			} else {
				if err := os.Chmod(regDir, 0o500); err != nil {
					t.Fatal(err)
				}
				restore = func() { _ = os.Chmod(regDir, 0o700) }
			}
			t.Cleanup(restore)

			clickAll(t, v, "确认停用")
			restore()

			assertInViewport(t, v, "关闭", 52, 640)
			assertInViewport(t, v, "重新检查", 52, 640)
			assertButtonStates(t, v, "重新检查", false, false)

			clickAll(t, v, "重新检查")
			assertInViewport(t, v, "关闭", 52, 640)
			assertInViewport(t, v, "重新检查", 52, 640)
			assertButtonStates(t, v, "重新检查", false, false)
			checkTabReachable(t, v, "关闭", "重新检查")
		})
	}

	// 2. 长摘要重查（8 行摘要）在 860×640 下浅深两色均保持按钮首屏可见与 Tab 可达。
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run("long_summary_"+mode, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "pi")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
			orig := p.CanonicalPath(filepath.Join(l.Home, "alpha"))
			skillID := a.Model().Records.Managed[0].ID
			rep := &app.ExposureOutcomeReport{
				Origin:    "alpha:stop-all",
				Rechecked: true,
				RecheckSummary: []string{
					"重新读取的登记与本次退出不一致。请检查登记后重新选择。",
					filepath.Join(l.Home, ".codex/skills/alpha") + "：重新核对时仍有宿主入口。请检查该位置。",
					filepath.Join(l.Home, ".codex/skills/.kitmesh-managed.json") + "：无法处理此位置，请检查权限后重查。",
					filepath.Join(l.Home, ".pi/agent/skills/alpha") + "：重新核对时仍有宿主入口。请检查该位置。",
					filepath.Join(l.Home, ".pi/agent/skills/kitmesh-skill-index/catalog.tsv") + "：索引缺少数据文件。请修复索引。",
					filepath.Join(l.Home, ".gemini/GEMINI.md") + "：个人指引受管段仍在。",
					filepath.Join(l.Home, ".agents/skills/alpha") + "：共享入口仍可读。",
					"上次确认已作废，需用户按最新状态重新选择。",
				},
				Err: errors.New("操作中断"),
				Exit: &app.ExitReport{
					Disclosure:  app.ExitDisclosure{Action: app.ExitStopAll, ID: skillID, Original: orig, Hosts: []p.Host{p.Codex, p.Pi}},
					Stage:       app.ExitCommit,
					MayRecreate: true,
					Items: []app.ExitItem{
						{Status: app.ExitRemoved, Kind: app.ExitEntry, Host: p.Codex, Dir: orig, Path: filepath.Join(l.Home, ".codex/skills/alpha")},
						{Status: app.ExitFailed, Kind: app.ExitRegistry, Path: filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json"), Reason: "登记未保存"},
					},
				},
			}
			v := ui.NewTester(func() { setTheme(); renderExitReport(a, rep, func() {}) }, 860, 640)
			defer v.Close()
			if dark {
				v.SetDark(true)
			}
			v.Advance(time.Second)
			assertInViewport(t, v, "关闭", 0, 640)
			assertInViewport(t, v, "重新检查", 0, 640)
			assertButtonStates(t, v, "重新检查", dark, false)
			checkTabReachable(t, v, "关闭", "重新检查")
		})
	}
}

func TestBatch3S7StopPreviewRegistryPreserved(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()

	for _, tc := range []struct {
		name  string
		steps []string
	}{
		{"单停", []string{"alpha · Codex"}},
		{"全停", []string{"更多 alpha", "全部停用"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { a.CancelPreview(); v.Frame() })
			clickAll(t, v, tc.steps...)
			texts := v.Texts()
			for i := 0; i+1 < len(texts); i++ {
				if texts[i] == "将要撤" && strings.HasPrefix(texts[i+1], "管理记录") {
					t.Fatalf("%s预览不得出现“将要撤 管理记录”：%v", tc.name, texts)
				}
			}
		})
	}
}

func TestBatch3BatchDisableExitGuidanceDisclosure(t *testing.T) {
	setupKit := func(t *testing.T, withThird bool) (p.Locations, *app.App, string, string) {
		t.Helper()
		l := testkit.New(t)
		sourceHostsWithGitCmd(t, l, "antigravity")
		rulePath := filepath.Join(l.Home, ".gemini", "GEMINI.md")
		userRule := "# 我的个人规则\n请保留段外内容。\n"
		testkit.Write(t, rulePath, userRule)

		repo := filepath.Join(l.Home, "kit")
		alphaDir := filepath.Join(repo, "skills", "alpha")
		betaDir := filepath.Join(repo, "skills", "beta")
		testkit.Write(t, filepath.Join(alphaDir, "SKILL.md"), "---\nname: alpha\ndescription: 技能一\n---\n# alpha\n")
		testkit.Write(t, filepath.Join(betaDir, "SKILL.md"), "---\nname: beta\ndescription: 技能二\n---\n# beta\n")
		testkit.Repository(t, repo, "https://github.com/demo/kit.git")

		seedDir := filepath.Join(l.Home, ".claude", "skills")
		if err := os.MkdirAll(seedDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(alphaDir, filepath.Join(seedDir, "alpha-seed")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(betaDir, filepath.Join(seedDir, "beta-seed")); err != nil {
			t.Fatal(err)
		}
		var gammaDir string
		if withThird {
			other := filepath.Join(l.Home, "other")
			gammaDir = filepath.Join(other, "skills", "gamma")
			testkit.Write(t, filepath.Join(gammaDir, "SKILL.md"), "---\nname: gamma\ndescription: 技能三\n---\n# gamma\n")
			testkit.Repository(t, other, "https://github.com/demo/other.git")
			if err := os.Symlink(gammaDir, filepath.Join(seedDir, "gamma-seed")); err != nil {
				t.Fatal(err)
			}
		}

		a := app.Open(l)
		for _, sk := range a.Model().Catalog.Skills {
			if sk.Dir != p.CanonicalPath(alphaDir) && sk.Dir != p.CanonicalPath(betaDir) && sk.Dir != p.CanonicalPath(gammaDir) {
				continue
			}
			c := a.PreviewTakeover(sk.Name, sk.RowID)
			if c.Err != nil || len(c.Candidates) == 0 {
				t.Fatalf("接管预览 %s 失败：%+v", sk.Name, c)
			}
			c = a.SelectTakeover(c.Candidates[0].Original.Path, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
			if c.ID == 0 {
				t.Fatalf("接管选择 %s 失败：%+v", sk.Name, c)
			}
			if err := a.ConfirmExposurePlan(c.ID); err != nil {
				t.Fatal(err)
			}
		}
		_ = os.RemoveAll(seedDir)
		a.Rescan()
		return l, a, rulePath, userRule
	}

	t.Run("批量停用最后两个按需技能时披露并移除独占指引", func(t *testing.T) {
		l, a, rulePath, userRule := setupKit(t, false)
		beforeRule, err := os.ReadFile(rulePath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(beforeRule), "kitmesh-skill-index/SKILL.md") {
			t.Fatalf("初始按需启用未写入指引：%s", string(beforeRule))
		}

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "kit · Antigravity")
		assertExitGuidanceOnly := func(stage string) {
			t.Helper()
			joined := strings.Join(v.Texts(), " ")
			for _, want := range []string{
				"将移除 Antigravity 的按需搜索 · 个人指引",
				"文件路径　" + rulePath,
				"只移除 KitMesh 写入的那一段，文件其他内容保留。",
			} {
				if !strings.Contains(joined, want) {
					t.Fatalf("%s缺少指引移除披露 %q：%v", stage, want, v.Texts())
				}
			}
			for _, forbid := range []string{"待添加个人指引", "保留个人规则"} {
				if strings.Contains(joined, forbid) {
					t.Fatalf("%s停用目标不得出现冲突文案 %q：%v", stage, forbid, v.Texts())
				}
			}
		}
		assertExitGuidanceOnly("首次批量停用预览")

		// 制造读者变化使确认过期，点重新检查后仍只显示「将移除」，不出现安装/保留指引冲突文案。
		lateReader := filepath.Join(l.Home, ".claude", "skills", "alpha")
		if err := os.MkdirAll(filepath.Dir(lateReader), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(l.Home, "kit", "skills", "alpha"), lateReader); err != nil {
			t.Fatal(err)
		}
		clickAll(t, v, "确认更改")
		if c := a.Model().ExposurePreview; c == nil || !c.Stale {
			t.Fatalf("读者变化后旧确认应过期：%+v", c)
		}
		_ = os.Remove(lateReader)
		clickAll(t, v, "重新检查")
		assertExitGuidanceOnly("过期重查后批量停用预览")

		clickAll(t, v, "确认更改")
		for _, claim := range a.Model().Records.Claims {
			if claim.Host == p.Antigravity && claim.Level != p.Disabled {
				t.Fatalf("批量停用后仍有未停用主张：%+v", a.Model().Records.Claims)
			}
		}
		afterRule, err := os.ReadFile(rulePath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(afterRule), "kitmesh-skill-index/SKILL.md") {
			t.Fatalf("批量停用后指引段未移除：%s", string(afterRule))
		}
		if strings.TrimSpace(string(afterRule)) != strings.TrimSpace(userRule) {
			t.Fatalf("段外个人规则内容被改动：got=%q want=%q", string(afterRule), userRule)
		}

		// 改回按需搜索时仍正常显示「待添加个人指引」，不显示「将移除」。
		clickAll(t, v, "kit · Antigravity")
		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, "待添加个人指引") {
			t.Fatalf("改按需预览应继续显示「待添加个人指引」：%v", v.Texts())
		}
		if strings.Contains(joined, "将移除 Antigravity 的按需搜索 · 个人指引") {
			t.Fatalf("改按需预览不得显示「将移除」：%v", v.Texts())
		}
		clickAll(t, v, "取消")
	})

	t.Run("仍有第三个未选按需技能时不披露移除且保留指引", func(t *testing.T) {
		l, a, rulePath, _ := setupKit(t, true)
		beforeRule, err := os.ReadFile(rulePath)
		if err != nil {
			t.Fatal(err)
		}

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "展开 demo", "kit · Antigravity")
		joined := strings.Join(v.Texts(), " ")
		for _, forbid := range []string{"将移除 Antigravity 的按需搜索 · 个人指引", "待添加个人指引", "保留个人规则"} {
			if strings.Contains(joined, forbid) {
				t.Fatalf("仍有未选第三个按需技能时不得出现 %q：%v", forbid, v.Texts())
			}
		}

		clickAll(t, v, "确认更改")
		afterRule, err := os.ReadFile(rulePath)
		if err != nil {
			t.Fatal(err)
		}
		if string(afterRule) != string(beforeRule) {
			t.Fatalf("存在其他按需技能时不应改动指引文件：got=%q want=%q", string(afterRule), string(beforeRule))
		}
	})
}
