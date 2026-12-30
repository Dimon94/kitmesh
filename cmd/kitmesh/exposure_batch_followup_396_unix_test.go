//go:build !windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestFollowup396Item1FailureDetailPunctuation(t *testing.T) {
	triggerPublishFail := func(t *testing.T, mode string) []string {
		t.Helper()
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		betaEntryDir := filepath.Join(l.Home, ".codex", "skills", "beta")
		policyDir := filepath.Join(betaEntryDir, "agents")
		if mode == "shared" {
			shared := filepath.Join(l.Home, ".agents", "skills", "beta")
			if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(l.Home, "kit", "beta"), shared); err != nil {
				t.Fatal(err)
			}
			a.Rescan()
		}

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		lockAndRestore := func() {
			if err := os.Chmod(policyDir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(policyDir, 0o755) })
		}

		switch mode {
		case "single":
			clickAll(t, v, "beta 档位 按需搜索", "常驻自动")
			lockAndRestore()
			clickAll(t, v, "确认更改")
		case "shared":
			clickAll(t, v, "beta 档位 按需搜索", "常驻自动")
			lockAndRestore()
			clickAll(t, v, "确认（仅改专属）")
		case "batch":
			clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
			v.Key(0, ui.KeyDown) // Indexed -> Direct
			v.Key(0, ui.KeyEnter)
			v.Frame()
			clickAll(t, v, "预览本次批量调整")
			lockAndRestore()
			clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
		default:
			t.Fatalf("unknown mode %q", mode)
		}
		_ = os.Chmod(policyDir, 0o755)
		texts := v.Texts()
		if mode == "batch" {
			var bannerDetail string
			for _, txt := range texts {
				if strings.Contains(txt, "已登记、未生效") && strings.Contains(txt, "已完成：") {
					bannerDetail = txt
					break
				}
			}
			clickAll(t, v, "关闭")
			var rowDetail string
			for _, txt := range v.Texts() {
				if strings.Contains(txt, "已登记、未生效") && strings.Contains(txt, "已完成：") {
					rowDetail = txt
					break
				}
			}
			if bannerDetail == "" || rowDetail != bannerDetail {
				t.Fatalf("batch 关闭结果栏后技能行详情与结果栏不一致：\nbanner=%q\nrow=%q", bannerDetail, rowDetail)
			}
		}
		return texts
	}

	for _, mode := range []string{"single", "shared", "batch"} {
		t.Run(mode, func(t *testing.T) {
			texts := triggerPublishFail(t, mode)
			var detail string
			for _, txt := range texts {
				if strings.Contains(txt, "已登记、未生效") && strings.Contains(txt, "已完成：") {
					detail = txt
					break
				}
			}
			if detail == "" {
				t.Fatalf("%s 未渲染含「已完成：」的失败详情：%v", mode, texts)
			}
			t.Logf("%s full detail: %s", mode, detail)
			for _, bad := range []string{"。；", "；；", "。。", "denied宿主实际读取档位未确认"} {
				if strings.Contains(detail, bad) {
					t.Fatalf("%s 失败详情出现非法标点拼接或粘连 %q：%q", mode, bad, detail)
				}
			}
			for _, want := range []string{
				"宿主实际读取：未确认",
				"（宿主实际读取档位未确认）",
				"；已完成：",
				"；未执行：",
				"请核对权限后重新选择。",
			} {
				if !strings.Contains(detail, want) {
					t.Fatalf("%s 失败详情缺少 %q：%q", mode, want, detail)
				}
			}
		})
	}

	t.Run("非ClaimSaved失败段之间不出现句号分号或粘连", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		indexDir := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index")
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 预览通过后锁定索引目录，使撤回索引阶段失败（!ClaimSaved）。
		clickAll(t, v, "beta 档位 按需搜索", "常驻自动")
		if err := os.Chmod(indexDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(indexDir, 0o755) })
		clickAll(t, v, "确认更改")
		_ = os.Chmod(indexDir, 0o755)

		var detail string
		for _, txt := range v.Texts() {
			if strings.Contains(txt, "未能更改档位") {
				detail = txt
				break
			}
		}
		if detail == "" {
			t.Fatalf("未渲染「未能更改档位」失败详情：%v", v.Texts())
		}
		for _, bad := range []string{"。；", "；；", "。。"} {
			if strings.Contains(detail, bad) {
				t.Fatalf("非ClaimSaved失败详情出现非法标点拼接 %q：%q", bad, detail)
			}
		}
	})
}

func TestFollowup396Item2PreserveTrailingWhitespace(t *testing.T) {
	t.Run("joinSentences保留末尾空白且仍忽略纯空白段", func(t *testing.T) {
		rawPath := "/tmp/dir/foreign   "
		got := joinSentences("   ", rawPath, "请检查。")
		if !strings.Contains(got, rawPath) {
			t.Fatalf("joinSentences 丢失末尾空白：want contains %q, got %q", rawPath, got)
		}
	})

	t.Run("outcomeErrorDetails与uniqueNonEmpty保留路径和错误原文末尾空白", func(t *testing.T) {
		trailPath := "/tmp/skills/beta/note "
		trailErr := "permission denied  "
		o := app.ExposureTargetOutcome{
			Name:       "beta",
			Host:       p.Codex,
			Level:      p.Direct,
			ClaimSaved: true,
			Err:        errors.New(trailErr),
			Readback: p.Readback{
				Issues:         []p.Issue{{Path: trailPath, Reason: "写入失败 "}},
				EntryCompleted: []string{"/tmp/skills/beta/SKILL.md "},
				EntryPending:   []string{"/tmp/skills/beta/extra  "},
			},
		}
		details := outcomeErrorDetails(o)
		joined := strings.Join(details, "\n")
		if !strings.Contains(joined, trailPath+"：写入失败 ") {
			t.Fatalf("outcomeErrorDetails 丢失 Issue 末尾空白：%q", details)
		}
		if !strings.Contains(joined, trailErr) {
			t.Fatalf("outcomeErrorDetails 丢失 Err 末尾空白：%q", details)
		}
		full := claimSavedFailureDetail(o)
		if !strings.Contains(full, "/tmp/skills/beta/SKILL.md ") || !strings.Contains(full, "/tmp/skills/beta/extra  ") {
			t.Fatalf("uniqueNonEmpty 丢失已完成/未执行路径末尾空白：%q", full)
		}
	})

	t.Run("confirmErrLines与exitBlockedReasons保留错误和路径末尾空白", func(t *testing.T) {
		trailErr := "custom error tail  "
		c := &app.ExposureConfirm{
			Err: errors.New(trailErr),
		}
		lines := confirmErrLines(c)
		if len(lines) != 1 || lines[0] != trailErr {
			t.Fatalf("confirmErrLines 丢失末尾空白：got %q, want [%q]", lines, trailErr)
		}

		ec := &app.ExposureConfirm{
			Err: errors.New("extra blocked error  "),
			Exit: &app.ExitDisclosure{
				Items: []app.ExitItem{
					{
						Status: app.ExitFailed,
						Kind:   app.ExitEntry,
						Host:   p.Codex,
						Path:   "/tmp/codex/space ",
						Reason: "entry error ",
					},
				},
			},
		}
		reasons := exitBlockedReasons(ec)
		if len(reasons) != 2 {
			t.Fatalf("exitBlockedReasons 数量异常：%q", reasons)
		}
		if !strings.HasSuffix(reasons[0], "/tmp/codex/space ：entry error ") {
			t.Fatalf("exitBlockedReasons 丢失 ExitItem 末尾空白：%q", reasons[0])
		}
		if reasons[1] != "extra blocked error  " {
			t.Fatalf("exitBlockedReasons 丢失 c.Err 末尾空白：%q", reasons[1])
		}
	})

	t.Run("真实控件批量跳过保留含末尾空白的路径原文", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		// 在入口目录放入文件名带末尾空白的外部文件，触发真实跳过并带出含末尾空白的真实路径。
		foreign := filepath.Join(l.Home, ".codex", "skills", "beta", "foreign ")
		testkit.Write(t, foreign, "handwritten\n")
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
		c := a.Model().ExposurePreview
		if c == nil || len(c.Impact.Skipped) == 0 {
			t.Fatalf("预期 beta 被跳过：%+v", c)
		}
		shown := strings.Join(v.Texts(), "\n")
		if !strings.Contains(shown, foreign) {
			t.Fatalf("真实控件跳过提示丢失路径末尾空白：want %q in %q", foreign, shown)
		}
	})
}

func setBatchHostDefaultToDisabled(t *testing.T, v *ui.Tester, hostLabel string) {
	t.Helper()
	clickAll(t, v, hostLabel, hostLabel+" 默认目标")
	// 顺序：按需搜索 -> 常驻自动 -> 仅手动触发 -> 停用
	v.Key(0, ui.KeyDown)
	v.Key(0, ui.KeyDown)
	v.Key(0, ui.KeyDown)
	v.Key(0, ui.KeyEnter)
	v.Frame()
}

func setBatchOverrideToDirect(t *testing.T, v *ui.Tester, skillName, hostLabel string) {
	t.Helper()
	clickAll(t, v, "单独覆盖 "+skillName, skillName+" · "+hostLabel+" 覆盖用法")
	// 覆盖初始跟随默认（停用），向上两次到常驻自动：停用 -> 仅手动触发 -> 常驻自动
	v.Key(0, ui.KeyUp)
	v.Key(0, ui.KeyUp)
	v.Key(0, ui.KeyEnter)
	v.Frame()
}

func TestFollowup396Item3PureDisableBatchConfirmButton(t *testing.T) {
	t.Run("纯停用批次显示确认停用且使用普通主按钮非危险色", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整")
		setBatchHostDefaultToDisabled(t, v, "Codex")
		clickAll(t, v, "预览本次批量调整")
		wantBtn := "确认停用（2 个技能，2 处改动）"
		if _, ok := v.AccessNamed(wantBtn); !ok {
			t.Fatalf("纯停用批次未显示 %q：%v", wantBtn, v.Texts())
		}
		if _, ok := v.AccessNamed("确认批量调整（2 个技能，2 处改动）"); ok {
			t.Fatalf("纯停用批次不应显示「确认批量调整」：%v", v.Texts())
		}
		// 普通主按钮样式（非危险色）。
		assertButtonStates(t, v, wantBtn, false, false)

		clickAll(t, v, wantBtn)
		records, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		for _, cl := range records.Claims {
			if cl.Host == p.Codex && cl.Level != p.Disabled {
				t.Fatalf("纯停用确认后仍有未停用登记：%+v", cl)
			}
		}
	})

	t.Run("含至少一处改档时仍显示确认批量调整", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 默认停用，单独覆盖 beta 为常驻自动 -> 1 停用 + 1 改档。
		clickAll(t, v, "批量调整")
		setBatchHostDefaultToDisabled(t, v, "Codex")
		setBatchOverrideToDirect(t, v, "beta", "Codex")
		clickAll(t, v, "预览本次批量调整")

		wantBtn := "确认批量调整（2 个技能，2 处改动）"
		if _, ok := v.AccessNamed(wantBtn); !ok {
			t.Fatalf("含改档的混合批次未显示 %q：%v", wantBtn, v.Texts())
		}
		if _, ok := v.AccessNamed("确认停用（2 个技能，2 处改动）"); ok {
			t.Fatalf("含改档的混合批次不应显示「确认停用」：%v", v.Texts())
		}
	})

	t.Run("实际执行全为停用且含跳过和无需变化的改档项时仍显示确认停用且只计执行项", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "gamma"), "gamma", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		// 手改 beta 入口正文（保留 frontmatter 以便正常扫描），使其被跳过。
		betaEntry := filepath.Join(l.Home, ".codex", "skills", "beta", "SKILL.md")
		testkit.Write(t, betaEntry, "---\nname: beta\ndescription: beta 技能\n---\n# handwritten beta\n")
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 默认停用：
		// - alpha：实际执行停用（1 个技能，1 处改动）
		// - beta：覆盖为常驻自动，但因手改被跳过
		// - gamma：覆盖为常驻自动，但已是常驻自动 -> 无需变化
		clickAll(t, v, "批量调整")
		setBatchHostDefaultToDisabled(t, v, "Codex")
		setBatchOverrideToDirect(t, v, "beta", "Codex")
		setBatchOverrideToDirect(t, v, "gamma", "Codex")
		clickAll(t, v, "预览本次批量调整")

		c := a.Model().ExposurePreview
		if c == nil {
			t.Fatal("预期生成批量预览")
		}
		summary := summarizeBatchConfirm(a.Model(), c)
		if len(summary.disableTargets) != 1 || len(summary.enableTargets) != 0 || len(summary.skipped) == 0 || len(summary.unchanged) == 0 {
			t.Fatalf("测试前置条件不符：disable=%d enable=%d skipped=%d unchanged=%d",
				len(summary.disableTargets), len(summary.enableTargets), len(summary.skipped), len(summary.unchanged))
		}

		wantBtn := "确认停用（1 个技能，1 处改动）"
		if _, ok := v.AccessNamed(wantBtn); !ok {
			t.Fatalf("仅停用可执行但含跳过/无需变化改档项时未显示 %q：%v", wantBtn, v.Texts())
		}
		if _, ok := v.AccessNamed("确认批量调整（1 个技能，1 处改动）"); ok {
			t.Fatalf("不应显示「确认批量调整」：%v", v.Texts())
		}
		assertButtonStates(t, v, wantBtn, false, false)

		clickAll(t, v, wantBtn)
		records, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		byName := map[string]p.ExposureLevel{}
		m := a.Model()
		for _, cl := range records.Claims {
			if cl.Host == p.Codex {
				byName[exitSkillName(m, cl.ID, "", "")] = cl.Level
			}
		}
		if byName["alpha"] != p.Disabled {
			t.Fatalf("alpha 应已停用：%v", byName)
		}
		if byName["beta"] != p.Indexed {
			t.Fatalf("beta 被跳过不应改动：%v", byName)
		}
		if byName["gamma"] != p.Direct {
			t.Fatalf("gamma 无需变化不应改动：%v", byName)
		}
	})
}

func TestFollowup396ReviewP3ErrorPreservationDedupAndPunctuation(t *testing.T) {
	t.Run("多行错误保留首尾换行且退出界面复制一致", func(t *testing.T) {
		raw := "\n \tdenied\t  \n"
		c := &app.ExposureConfirm{Err: errors.New(raw), Exit: &app.ExitDisclosure{Action: app.ExitRelease}}
		o := app.ExposureTargetOutcome{Err: c.Err}
		for k, got := range map[string]string{
			"single-batch": joinDetailSections(outcomeErrorDetails(o)...),
			"shared":       strings.Join(confirmErrLines(c), "\n"),
			"exit":         strings.Join(exitBlockedReasons(c), "\n"),
		} {
			if got != raw {
				t.Errorf("%s 丢失首尾换行或空白：want %q got %q", k, raw, got)
			}
		}
		a := app.Open(testkit.New(t))
		v := ui.NewTester(func() { renderExitPreview(a, nil, c) }, 860, 640)
		defer v.Close()
		for _, text := range v.Texts() {
			if strings.Contains(text, "denied") {
				if err := v.Click(text); err != nil {
					t.Fatal(err)
				}
				v.Key(ui.Cmd, ui.KeyA)
				v.Key(ui.Cmd, ui.KeyC)
				if v.Clipboard() != raw {
					t.Errorf("退出界面显示或复制丢失首尾换行：text=%q clipboard=%q", text, v.Clipboard())
				}
				return
			}
		}
		t.Fatalf("退出界面未找到错误文本：%v", v.Texts())
	})

	t.Run("精确去重不误删恢复提示与末尾空格不同的路径", func(t *testing.T) {
		iss := p.Issue{Path: "/tmp/a", Reason: "拒绝"}
		err := errors.New("/tmp/a：拒绝，下一步请恢复权限")
		o := app.ExposureTargetOutcome{Err: err, Readback: p.Readback{Issues: []p.Issue{iss}}}
		c := &app.ExposureConfirm{Err: err}
		c.Impact.Skipped = []p.Skip{{Issue: iss}}
		if details := outcomeErrorDetails(o); !strings.Contains(strings.Join(details, "\n"), "下一步请恢复权限") {
			t.Errorf("outcomeErrorDetails 误删恢复提示：%q", details)
		}
		if lines := confirmErrLines(c); len(lines) == 0 || !strings.Contains(strings.Join(lines, "\n"), "下一步请恢复权限") {
			t.Errorf("confirmErrLines 误删恢复提示：%q", lines)
		}
		c.Err = nil
		c.Exit = &app.ExitDisclosure{}
		for _, path := range []string{"/tmp/a", "/tmp/a "} {
			c.Exit.Items = append(c.Exit.Items, app.ExitItem{
				Status: app.ExitFailed,
				Kind:   app.ExitEntry,
				Host:   p.Codex,
				Path:   path,
				Reason: "拒绝",
			})
		}
		if rows := exitBlockedReasons(c); len(rows) != 2 {
			t.Errorf("exitBlockedReasons 误合并末尾空格不同的路径：%q", rows)
		}
	})

	t.Run("断句边界保留原文且不出现非法分号或新行开头分号", func(t *testing.T) {
		cases := []struct {
			reason string
			forbid []string
		}{
			{"denied.", []string{"denied.；"}},
			{"wait...", []string{"wait...；"}},
			{"reason:", []string{"reason:；"}},
			{"原因：", []string{"原因：；"}},
			{"失败。", []string{"。；", "。。"}},
			{"失败；", []string{"；；"}},
			{"失败\n", []string{"\n；"}},
			{"失败。\n", []string{"。；", "\n；"}},
			{"失败；\t", []string{"\t；", "；；"}},
		}
		for _, tc := range cases {
			o := app.ExposureTargetOutcome{
				Name:       "beta",
				Host:       p.Codex,
				Level:      p.Direct,
				ClaimSaved: true,
				Readback: p.Readback{
					Issues:       []p.Issue{{Path: "/tmp/demo", Reason: tc.reason}},
					EntryPending: []string{"p"},
				},
			}
			got := claimSavedFailureDetail(o)
			if !strings.Contains(got, tc.reason) {
				t.Errorf("reason=%q 原文被修改：%q", tc.reason, got)
			}
			if !strings.Contains(got, "未执行：p") {
				t.Errorf("reason=%q 缺少未执行段：%q", tc.reason, got)
			}
			for _, bad := range tc.forbid {
				if strings.Contains(got, bad) {
					t.Errorf("reason=%q 断句边界出现 %q：%q", tc.reason, bad, got)
				}
			}
		}
	})

	t.Run("路径含换行且登记目录不可写时不拆分路径也不重复错误副本", func(t *testing.T) {
		l := testkit.New(t)
		l.ConfigDir = filepath.Join(l.ConfigDir, "A\nB")
		testkit.SourceHosts(t, l, "codex")
		levels := map[p.Host]p.ExposureLevel{p.Codex: p.Direct}
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", levels)
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", levels)

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
		dir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
		_ = os.Chmod(dir, 0o755)

		found := 0
		for _, txt := range v.Texts() {
			if strings.Contains(txt, "registry.json") {
				found++
				if !strings.Contains(txt, dir) {
					t.Errorf("含换行的真实路径丢失：%q", txt)
				}
				if strings.Contains(txt, "A；B") {
					t.Errorf("含换行的路径被按行拆分并出现重复副本：%q", txt)
				}
			}
		}
		if found == 0 {
			t.Fatalf("未渲染 registry.json 失败详情：%v", v.Texts())
		}
	})
}
