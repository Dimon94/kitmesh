//go:build !windows

package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func installSingleSkill(t *testing.T, l p.Locations, dir, name string, levels map[p.Host]p.ExposureLevel) *app.App {
	t.Helper()
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: "+name+" 技能\n---\n# "+name+"\n")
	a := app.Open(l)
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, levels)
	if a.Model().Preview.Review == nil {
		t.Fatalf("安装 %s 预览失败：%+v", name, a.Model().Preview)
	}
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()
	return a
}

func TestBatchS6EndToEndStaleSkipManualEditBothIndexModes(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		t.Run(string(mode), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude", "pi")
			if mode == p.CLIIndex {
				exe, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				helper := filepath.Join(filepath.Dir(exe), "kitmesh-skill-search")
				if f, err := os.OpenFile(helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755); err == nil {
					_ = f.Close()
					t.Cleanup(func() { _ = os.Remove(helper) })
				} else if !os.IsExist(err) {
					t.Fatal(err)
				}
				r := registry.New(l)
				if _, err := r.Load(); err != nil {
					t.Fatal(err)
				}
				if _, err := r.Commit(registry.SetIndexMode(p.Codex, mode)); err != nil {
					t.Fatal(err)
				}
			}

			// alpha、beta、gamma 在 kit 下可见；hidden 在 other 下被搜索 "kit" 隐藏。
			installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			installSingleSkill(t, l, filepath.Join(l.Home, "other", "hidden"), "hidden", map[p.Host]p.ExposureLevel{p.Codex: p.ManualOnly})
			a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "gamma"), "gamma", map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Direct, p.Pi: p.Direct})

			codexDir := filepath.Join(l.Home, ".codex", "skills")
			betaBody := filepath.Join(codexDir, "beta", "SKILL.md")
			piBody := filepath.Join(l.Home, ".pi", "agent", "skills", "gamma", "SKILL.md")
			hiddenBody := filepath.Join(codexDir, "hidden", "SKILL.md")
			gammaClaudeBody := filepath.Join(l.Home, ".claude", "skills", "gamma", "SKILL.md")
			regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
			indexName := "catalog.tsv"
			if mode == p.CLIIndex {
				indexName = "index.json"
			}
			tablePath := filepath.Join(codexDir, "kitmesh-skill-index", indexName)

			mustRead := func(path string) []byte {
				t.Helper()
				b, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(path, err)
				}
				return b
			}
			preservedTable := mustRead(tablePath)
			piBefore := mustRead(piBody)
			hiddenBefore := mustRead(hiddenBody)
			gammaClaudeBefore := mustRead(gammaClaudeBody)
			regBefore := mustRead(regPath)

			state := newWindowState(a)
			state.query.Set("kit")
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

			// 1. 批选：勾选 Codex（默认按需）与 Claude Code（默认停用），Pi 未选；覆盖 beta Codex -> 常驻自动。
			clickAll(t, v, "批量调整")
			if !has("另有 1 项在搜索筛选外，不参与") {
				t.Fatalf("未标明筛选外隐藏项数：%v", v.Texts())
			}
			clickAll(t, v, "Codex", "Claude Code")
			clickAll(t, v, "Claude Code 默认目标")
			v.Key(0, ui.KeyEnd)
			v.Key(0, ui.KeyEnter)
			v.Frame()
			clickAll(t, v, "单独覆盖 beta", "beta · Codex 覆盖用法")
			v.Key(0, ui.KeyDown) // Indexed -> Direct
			v.Key(0, ui.KeyEnter)
			v.Frame()

			// 2. 取消零写。
			clickAll(t, v, "预览本次批量调整")
			if has("上次确认已失效") {
				t.Fatalf("首次预览不应显示失效提示：%v", v.Texts())
			}
			clickAll(t, v, "取消")
			if !bytes.Equal(regBefore, mustRead(regPath)) || !bytes.Equal(preservedTable, mustRead(tablePath)) {
				t.Fatal("取消批选预览改动了登记或索引")
			}

			// 3. 预览后手改 beta 正文 -> 提交旧确认 -> 零写且显示「上次确认已失效」。
			clickAll(t, v, "预览本次批量调整")
			c := a.Model().ExposurePreview
			if c == nil || c.ID == 0 {
				t.Fatalf("预览无效：%+v", c)
			}
			editedBeta := append(mustRead(betaBody), []byte("\n手改正文\n")...)
			testkit.Write(t, betaBody, string(editedBeta))

			// 点击确认按钮（动态文案含数量）。
			var confirmLabel string
			for _, node := range v.AccessAll() {
				if strings.HasPrefix(node.Name, "确认批量调整（") {
					confirmLabel = node.Name
					break
				}
			}
			if confirmLabel == "" {
				t.Fatalf("未找到确认批量调整按钮：%v", v.Texts())
			}
			clickAll(t, v, confirmLabel)
			if !has("上次确认已失效") {
				t.Fatalf("手改 beta 后提交旧确认应显示「上次确认已失效」：%v", v.Texts())
			}
			if !bytes.Equal(regBefore, mustRead(regPath)) || !bytes.Equal(preservedTable, mustRead(tablePath)) || !bytes.Equal(gammaClaudeBefore, mustRead(gammaClaudeBody)) {
				t.Fatal("旧确认失效后不应写入登记、索引或入口")
			}

			// 4. 点「重新检查」：自动跳过 beta，写明原因、位置及选中的 Codex 和 Claude Code 均不改，并展示保留索引行。
			clickAll(t, v, "重新检查")
			rechecked := a.Model().ExposurePreview
			if rechecked == nil || rechecked.ID == 0 || rechecked.Stale {
				t.Fatalf("重新检查后应得到有效新预览：%+v", rechecked)
			}
			joined := strings.Join(v.Texts(), " ")
			for _, want := range []string{
				"已跳过 beta · 本次选中的",
				"Codex",
				"Claude Code",
				betaBody,
				tablePath,
				"保留 alpha、beta",
			} {
				if !strings.Contains(joined, want) {
					t.Fatalf("重选预览缺少 %q：%v", want, v.Texts())
				}
			}

			// 5. 确认执行一次；再次提交同一确认 ID 不重放。
			confirmID := rechecked.ID
			confirmLabel = ""
			for _, node := range v.AccessAll() {
				if strings.HasPrefix(node.Name, "确认批量调整（") {
					confirmLabel = node.Name
					break
				}
			}
			if confirmLabel == "" {
				t.Fatalf("重选后未找到确认批量调整按钮：%v", v.Texts())
			}
			wantCount := batchCountText(summarizeBatchConfirm(a.Model(), rechecked).skillCount, summarizeBatchConfirm(a.Model(), rechecked).changeCount)
			clickAll(t, v, confirmLabel)

			if !has("批量调整已完成：" + wantCount + " 全部生效。") {
				t.Fatalf("结果条数量或状态与确认页不一致（期望 %q）：%v", wantCount, v.Texts())
			}
			regAfter := mustRead(regPath)
			repAfter := a.Model().ExposureReport
			if err := a.ConfirmExposurePlan(confirmID); err != nil || !bytes.Equal(regAfter, mustRead(regPath)) || a.Model().ExposureReport != repAfter {
				t.Fatalf("重复确认同一 ID 不应重放：err=%v", err)
			}

			// 核对磁盘：两种索引均保留 alpha、beta 行并新增 gamma；隐藏项、未选 Pi、手改 beta 正文逐字节不变；gamma Claude 已撤回。
			tableAfter := mustRead(tablePath)
			for _, wantPath := range []string{
				filepath.Join(codexDir, "alpha", "SKILL.md"),
				filepath.Join(codexDir, "beta", "SKILL.md"),
				filepath.Join(codexDir, "gamma", "SKILL.md"),
			} {
				if !bytes.Contains(tableAfter, []byte(wantPath)) {
					t.Fatalf("%s 索引缺少 %s：\n%s", mode, wantPath, string(tableAfter))
				}
			}
			if !bytes.Equal(editedBeta, mustRead(betaBody)) {
				t.Fatal("手改 beta 正文被覆盖")
			}
			if !bytes.Equal(piBefore, mustRead(piBody)) {
				t.Fatal("未选 Pi 入口被改动")
			}
			if !bytes.Equal(hiddenBefore, mustRead(hiddenBody)) {
				t.Fatal("隐藏项 hidden 被改动")
			}
			if _, err := os.Stat(gammaClaudeBody); !os.IsNotExist(err) {
				t.Fatalf("gamma 的 Claude 入口应已停用撤回：%v", err)
			}
		})
	}
}

func TestBatchS6EndToEndSameBatchAlphaStopAndGammaChange(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "gamma"), "gamma", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 同批：Codex 默认按需（gamma 改档），alpha 单独覆盖停用。
	clickAll(t, v, "批量调整", "Codex", "单独覆盖 alpha", "alpha · Codex 覆盖用法")
	v.Key(0, ui.KeyEnd) // Disabled
	v.Key(0, ui.KeyEnter)
	v.Frame()
	clickAll(t, v, "预览本次批量调整")
	for _, want := range []string{
		"核对本次批量调整 · 将执行 2 个技能，2 处改动",
		"启用与改档 · 1 处改动",
		"停用撤回 · 1 处改动",
		"确认批量调整（2 个技能，2 处改动）",
	} {
		if !has(want) {
			t.Fatalf("同批启停确认缺少 %q：%v", want, v.Texts())
		}
	}
	clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
	if !has("批量调整已完成：2 个技能，2 处改动 全部生效。") {
		t.Fatalf("同批启停结果条不符：%v", v.Texts())
	}

	// 核对磁盘与登记。
	if _, err := os.Stat(filepath.Join(l.Home, ".codex/skills/alpha")); !os.IsNotExist(err) {
		t.Fatalf("alpha 应已停用撤回：%v", err)
	}
	tableBytes, err := os.ReadFile(filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(tableBytes, []byte("alpha/SKILL.md")) || !bytes.Contains(tableBytes, []byte("gamma/SKILL.md")) {
		t.Fatalf("索引未同时反映 alpha 撤回与 gamma 新增：%s", string(tableBytes))
	}
	recs, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	levels := map[string]p.ExposureLevel{}
	for _, cl := range recs.Claims {
		if cl.Host == p.Codex {
			levels[filepath.Base(string(cl.ID.Source))] = cl.Level
		}
	}
	if levels["alpha"] != p.Disabled || levels["gamma"] != p.Indexed {
		t.Fatalf("同批启停登记不符：%+v", levels)
	}
}

func TestBatchS6EndToEndLateOccupantPartialFailureAndFillMissing(t *testing.T) {
	l, checkout := testkit.NewSource(t)
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	sourceHostsWithGitCmd(t, l, "claude", "codex")
	bin := filepath.Join(l.Home, "bin", "git")
	_ = os.Remove(bin)
	setupGit := fmt.Sprintf("#!/bin/sh\nexport GIT_ALLOW_PROTOCOL=file\nexec %q -c %q \"$@\"\n", gitBin, "url.file://"+string(checkout.Root)+".insteadOf=https://github.com/Demo/Repo.git")
	if err := os.WriteFile(bin, []byte(setupGit), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", os.Getenv("PATH")+":/usr/bin:/bin")

	a := app.Open(l)
	a.PreviewSource("Demo/Repo")
	var ids []p.SkillID
	for _, sk := range a.Model().Preview.Candidates {
		ids = append(ids, sk.ID)
	}
	a.SelectInstall(ids, map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 批量启用 Codex 按需。
	clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
	c := a.Model().ExposurePreview
	if c == nil || len(c.Impact.Targets) != 2 {
		t.Fatalf("应披露 2 个启用目标：%+v", c)
	}
	firstDir := c.Impact.Targets[0].Path
	secondBody := filepath.Join(c.Impact.Targets[1].Path, "SKILL.md")
	occupied := filepath.Join(firstDir, "SKILL.md")
	stamp := filepath.Join(l.Home, "late-occupant")
	regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
	script := fmt.Sprintf(`#!/bin/sh
if /usr/bin/grep -q '"exposureLevel":"indexed"' %q && [ ! -f %q ]; then
 /bin/mkdir -p %q
 echo 'post-commit occupant' > %q
 /usr/bin/touch %q
fi
exec %q -c %q "$@"
`, regPath, stamp, firstDir, occupied, stamp, gitBin, "url.file://"+string(checkout.Root)+".insteadOf=https://github.com/Demo/Repo.git")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
	if !has("批量调整部分完成（2 个技能，2 处改动）") || !has("成功 1 处") || !has("失败 1 处") {
		t.Fatalf("部分失败结果条应分列成功 1 处与失败 1 处，不能报成功：%v", v.Texts())
	}
	if !has(firstDir) {
		t.Fatalf("部分失败应指明外部占位位置 %s：%v", firstDir, v.Texts())
	}
	gotOcc, err := os.ReadFile(occupied)
	if err != nil || string(gotOcc) != "post-commit occupant\n" {
		t.Fatalf("外部占位被覆盖：got=%q err=%v", string(gotOcc), err)
	}
	secondBefore, err := os.Stat(secondBody)
	if err != nil {
		t.Fatal(err)
	}

	// 清理外部占位后重选：只补缺项（1 个技能，1 处改动），已完成项不重放。
	if err := os.RemoveAll(firstDir); err != nil {
		t.Fatal(err)
	}
	clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
	if !has("核对本次批量调整 · 将执行 1 个技能，1 处改动") {
		t.Fatalf("重选应只补缺项（1 个技能，1 处改动）：%v", v.Texts())
	}
	clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
	if !has("批量调整已完成：1 个技能，1 处改动 全部生效。") {
		t.Fatalf("补缺项完成后结果条不符：%v", v.Texts())
	}
	secondAfter, err := os.Stat(secondBody)
	if err != nil || !os.SameFile(secondBefore, secondAfter) || !secondBefore.ModTime().Equal(secondAfter.ModTime()) {
		t.Fatalf("补缺项重放了已完成目标：%v", err)
	}
}

func TestBatchS6EndToEndAsyncSubmitBlocksRepeatClick(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

	posted := make(chan func(), 16)
	a := app.OpenWithPost(l, func(fn func()) { posted <- fn })
	defer a.TerminateInFlight()
	(<-posted)()

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()

	clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
	confirmLabel := "确认批量调整（2 个技能，2 处改动）"
	if err := v.Click(confirmLabel); err != nil {
		t.Fatal(err, v.Texts())
	}
	v.Advance(uimotion.DelayShow + 20*time.Millisecond)

	if btn, ok := v.AccessNamed(confirmLabel); !ok || !btn.Disabled {
		t.Fatalf("提交期间确认按钮必须禁用防重复触发：ok=%v btn=%+v", ok, btn)
	}
	if !slices.Contains(v.Texts(), "正在处理批量调整…") {
		t.Fatalf("提交期间缺少界面加载反馈：%v", v.Texts())
	}

	// 投递主线程完成异步批处理。
	(<-posted)()
	v.Advance(time.Second)
	if rep := a.Model().ExposureReport; rep == nil || !isBatchOrigin(rep.Origin) || len(rep.Outcomes) != 2 || rep.Err != nil {
		t.Fatalf("异步批处理未正确收口：%+v", rep)
	}
}

func TestBatchS6EndToEndBackendFixes(t *testing.T) {
	t.Run("最后两项Antigravity按需一停一改常驻披露撤指引且无冲突文案", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "antigravity")
		rulePath := filepath.Join(l.Home, ".gemini", "GEMINI.md")
		userRule := "# 我的个人规则\n保留正文不变。\n"
		testkit.Write(t, rulePath, userRule)
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// Antigravity 默认改为常驻自动（beta 改常驻），alpha 单独覆盖停用。
		clickAll(t, v, "批量调整", "Antigravity", "Antigravity 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "单独覆盖 alpha", "alpha · Antigravity 覆盖用法")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		joined := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"将移除 Antigravity 的按需搜索 · 个人指引",
			"文件路径　" + rulePath,
			"只移除 KitMesh 写入的那一段，文件其他内容保留。",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("混合一停一改常驻确认页缺少 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"待添加个人指引", "保留个人规则", "首次为 Antigravity 启用按需搜索"} {
			if strings.Contains(joined, forbid) {
				t.Fatalf("混合一停一改常驻确认页出现冲突指引文案 %q：%v", forbid, v.Texts())
			}
		}

		clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
		afterRule, err := os.ReadFile(rulePath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(afterRule), "kitmesh-skill-index/SKILL.md") {
			t.Fatalf("确认后 Antigravity 指引段未移除：%s", string(afterRule))
		}
		if strings.TrimSpace(string(afterRule)) != strings.TrimSpace(userRule) {
			t.Fatalf("段外个人规则正文被改动：got=%q want=%q", string(afterRule), userRule)
		}
	})

	t.Run("停用项原件正文预览后变化使旧确认作废且零写", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		alphaDir := filepath.Join(l.Home, "kit", "alpha")
		installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		codexAlpha := filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md")
		regBefore, _ := os.ReadFile(regPath)
		alphaEntryBefore, _ := os.ReadFile(codexAlpha)

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 同批：beta 改按需，alpha 停用。
		clickAll(t, v, "批量调整", "Codex", "单独覆盖 alpha", "alpha · Codex 覆盖用法")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		// 预览后修改停用项 alpha 的原件正文 -> 点击确认必须整份作废、零写。
		testkit.Write(t, filepath.Join(alphaDir, "SKILL.md"), "---\nname: alpha\ndescription: alpha 技能\n---\n# alpha\n原件已修改\n")
		clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
		if c := a.Model().ExposurePreview; c == nil || !c.Stale {
			t.Fatalf("停用项原件正文变化后旧确认应作废：%+v", c)
		}
		if !strings.Contains(strings.Join(v.Texts(), " "), "上次确认已失效") {
			t.Fatalf("停用项原件变化后界面未显示失效提示：%v", v.Texts())
		}
		if got, _ := os.ReadFile(regPath); !bytes.Equal(got, regBefore) {
			t.Fatal("旧确认作废后不应改写登记")
		}
		if got, _ := os.ReadFile(codexAlpha); !bytes.Equal(got, alphaEntryBefore) {
			t.Fatal("旧确认作废后不应撤回 Codex 入口")
		}
	})

	t.Run("单项改档时未选的手写索引行逐字节不变", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		tablePath := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
		origTable, err := os.ReadFile(tablePath)
		if err != nil {
			t.Fatal(err)
		}
		custom := bytes.Replace(origTable, []byte("alpha 技能"), []byte("CUSTOM ALPHA 手写保留行"), 1)
		if bytes.Equal(custom, origTable) {
			t.Fatalf("未能构造手写索引行：%s", string(origTable))
		}
		testkit.Write(t, tablePath, string(custom))

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "beta 档位 常驻自动", "按需搜索")
		if !strings.Contains(strings.Join(v.Texts(), " "), tablePath+"：保留") {
			t.Fatalf("单项改档确认未展示 PreservedIndexRows：%v", v.Texts())
		}
		clickAll(t, v, "确认更改")
		afterTable, err := os.ReadFile(tablePath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(afterTable, custom) {
			t.Fatalf("单项改档覆盖了未选的手写索引行：\n%s", string(afterTable))
		}
		if !bytes.Contains(afterTable, []byte(filepath.Join(l.Home, ".codex/skills/beta/SKILL.md"))) {
			m := a.Model()
			t.Fatalf("单项改档未写入 beta 索引行：\n%s\npreview=%+v report=%+v texts=%v", string(afterTable), m.ExposurePreview, m.ExposureReport, v.Texts())
		}
	})
}

func TestBatchS6ClaimSavedAndIndexWithdrawalUI(t *testing.T) {
	mustRead := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	t.Run("批量按需改常驻发布失败显已登记未生效_重开App可见差异_重选补完", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		alphaEntry := filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md")
		betaEntryDir := filepath.Join(l.Home, ".codex/skills/beta")
		betaEntry := filepath.Join(betaEntryDir, "SKILL.md")
		tablePath := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
		alphaEntryBefore := mustRead(alphaEntry)

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 仅选 beta，批量改为 Codex 常驻自动。
		clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		if err := os.Chmod(betaEntryDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(betaEntryDir, 0o755) })
		clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
		if err := os.Chmod(betaEntryDir, 0o755); err != nil {
			t.Fatal(err)
		}

		rep := a.Model().ExposureReport
		if rep == nil || len(rep.Outcomes) != 1 || !rep.Outcomes[0].ClaimSaved || rep.Outcomes[0].Err == nil {
			t.Fatalf("应返回 ClaimSaved=true 且 Err!=nil：%+v", rep)
		}
		joined := strings.Join(v.Texts(), " ")
		for _, want := range []string{"批量调整未生效", "成功 0 处 · 失败 1 处", "已登记、未生效", "宿主实际读取：未确认", "入口 失败", betaEntryDir} {
			if !strings.Contains(joined, want) {
				t.Fatalf("发布失败结果缺少 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"全部生效", "旧用法仍有效", "原档位仍有效"} {
			if strings.Contains(joined, forbid) {
				t.Fatalf("ClaimSaved 失败不得出现 %q：%v", forbid, v.Texts())
			}
		}
		// 磁盘核对：未选项 alpha 字节不变，登记已写入 beta=Direct（不断言旧 beta 入口已回滚）。
		if !bytes.Equal(mustRead(alphaEntry), alphaEntryBefore) {
			t.Fatal("未选项 alpha 入口被改动")
		}
		tableAfterFail := mustRead(tablePath)
		if !bytes.Contains(tableAfterFail, []byte(alphaEntry)) || bytes.Contains(tableAfterFail, []byte(betaEntry)) {
			t.Fatalf("索引撤回结果异常：\n%s", string(tableAfterFail))
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(c p.Claim) bool {
			return strings.HasSuffix(string(c.ID.Source), "/beta") && c.Host == p.Codex && c.Level == p.Direct
		}) {
			t.Fatalf("登记未保持为常驻自动：%+v", recs.Claims)
		}

		// 重开 App：界面通过「使用位置 -> 查看技术详情」仍能看出差异与具体位置。
		reopened := app.Open(l)
		rState := newWindowState(reopened)
		rv := ui.NewTester(func() { mainWindow(reopened, l, rState) }, 860, 640)
		defer rv.Close()
		clickAll(t, rv, "更多 beta", "使用位置", "查看技术详情")
		rJoined := strings.Join(rv.Texts(), " ")
		for _, want := range []string{"常驻自动", "入口 未通过", betaEntryDir} {
			if !strings.Contains(rJoined, want) {
				t.Fatalf("重开 App 后「使用位置」未展示差异或位置 %q：%v", want, rv.Texts())
			}
		}
		clickAll(t, rv, "关闭")

		// 在重开的 App 里重选同一目标并确认：补完发布，alpha 仍逐字节不变。
		clickAll(t, rv, "批量调整", "alpha", "Codex", "Codex 默认目标")
		rv.Key(0, ui.KeyDown) // Indexed -> Direct
		rv.Key(0, ui.KeyEnter)
		rv.Frame()
		clickAll(t, rv, "预览本次批量调整", "确认批量调整（1 个技能，1 处改动）")
		if got := string(mustRead(betaEntry)); strings.Contains(got, "disable-model-invocation: true") {
			t.Fatalf("重选补完后 beta 入口仍残留按需隔离头：%s", got)
		}
		if _, err := os.Stat(filepath.Join(betaEntryDir, "agents", "openai.yaml")); !os.IsNotExist(err) {
			t.Fatalf("重选补完后 beta 仍残留按需隔离策略：%v", err)
		}
		if !bytes.Equal(mustRead(alphaEntry), alphaEntryBefore) || !bytes.Equal(mustRead(tablePath), tableAfterFail) {
			t.Fatal("重选补完改动了未选项 alpha 或索引表")
		}
	})

	t.Run("发布失败恢复权限后同窗重选补完_结果为成功且旧失败提示清除", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		alphaEntry := filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md")
		betaEntryDir := filepath.Join(l.Home, ".codex/skills/beta")
		betaEntry := filepath.Join(betaEntryDir, "SKILL.md")
		policyDir := filepath.Join(betaEntryDir, "agents")
		alphaEntryBefore := mustRead(alphaEntry)

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 1. 仅锁 agents 目录：正文先完成（EntryCompleted），策略删除与标记未执行（EntryPending）。
		clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")
		if err := os.Chmod(policyDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(policyDir, 0o755) })
		clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
		if err := os.Chmod(policyDir, 0o755); err != nil {
			t.Fatal(err)
		}

		failedTexts := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"已登记、未生效",
			"宿主实际读取：未确认",
			"已完成",
			betaEntry,
			"未执行",
			filepath.Join(policyDir, "openai.yaml"),
		} {
			if !strings.Contains(failedTexts, want) {
				t.Fatalf("发布中断未列出已完成/未执行或失败详情 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"移到所有 AI", "移走整个入口"} {
			if strings.Contains(failedTexts, forbid) {
				t.Fatalf("可补完的中断不应出现 %q：%v", forbid, v.Texts())
			}
		}

		// 2. 恢复权限后在同窗口重选同一目标补完：结果为成功，旧失败提示不再显示。
		clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整", "确认批量调整（1 个技能，1 处改动）")
		doneTexts := strings.Join(v.Texts(), " ")
		if !strings.Contains(doneTexts, "批量调整已完成：1 个技能，1 处改动 全部生效。") {
			t.Fatalf("重选补完后未显示成功结果：%v", v.Texts())
		}
		for _, forbid := range []string{"已登记、未生效", "批量调整部分完成", "未执行："} {
			if strings.Contains(doneTexts, forbid) {
				t.Fatalf("重选补完成功后仍残留旧失败提示 %q：%v", forbid, v.Texts())
			}
		}
		if !bytes.Equal(mustRead(alphaEntry), alphaEntryBefore) {
			t.Fatal("重选补完改动了未选项 alpha")
		}
	})

	t.Run("发布中断后混入手改文件或旧kitmesh-new拒绝补完并零写_移走后可补完", func(t *testing.T) {
		for _, kind := range []string{"手改文件", "旧kitmesh-new"} {
			t.Run(kind, func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "codex")
				installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

				betaEntryDir := filepath.Join(l.Home, ".codex/skills/beta")
				betaEntry := filepath.Join(betaEntryDir, "SKILL.md")
				policyDir := filepath.Join(betaEntryDir, "agents")
				regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")

				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()

				// 先制造真实发布中断（正文已写、策略未删）。
				clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
				v.Key(0, ui.KeyDown) // Indexed -> Direct
				v.Key(0, ui.KeyEnter)
				v.Frame()
				clickAll(t, v, "预览本次批量调整")
				if err := os.Chmod(policyDir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(policyDir, 0o755) })
				clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
				if err := os.Chmod(policyDir, 0o755); err != nil {
					t.Fatal(err)
				}

				blocker := filepath.Join(betaEntryDir, "user-note.txt")
				if kind == "旧kitmesh-new" {
					blocker = betaEntry + ".kitmesh-new"
				}
				testkit.Write(t, blocker, "用户或中断残留内容")
				blockerBefore := mustRead(blocker)
				bodyBefore := mustRead(betaEntry)
				regBefore := mustRead(regPath)

				// 混入不符文件后重选预览：必须拒绝、磁盘零写，界面显示完整路径与下一步且不计为成功。
				clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
				v.Key(0, ui.KeyDown) // Indexed -> Direct
				v.Key(0, ui.KeyEnter)
				v.Frame()
				clickAll(t, v, "预览本次批量调整")
				if c := a.Model().ExposurePreview; c != nil && c.ID != 0 {
					t.Fatalf("%s 存在时不应允许直接确认：%+v", kind, c)
				}
				joined := strings.Join(v.Texts(), " ")
				for _, want := range []string{"已跳过 beta", blocker, "请"} {
					if !strings.Contains(joined, want) {
						t.Fatalf("%s 拒绝补完未显示 %q：%v", kind, want, v.Texts())
					}
				}
				if strings.Contains(joined, "全部生效") {
					t.Fatalf("%s 拒绝补完不得报成功：%v", kind, v.Texts())
				}
				if !bytes.Equal(mustRead(blocker), blockerBefore) || !bytes.Equal(mustRead(betaEntry), bodyBefore) || !bytes.Equal(mustRead(regPath), regBefore) {
					t.Fatalf("%s 拒绝补完后不应改写磁盘或登记", kind)
				}
				clickAll(t, v, "取消", "取消批选")

				if kind == "旧kitmesh-new" {
					// 移走旧 .kitmesh-new 后重选可顺利补完。
					if err := os.Remove(blocker); err != nil {
						t.Fatal(err)
					}
					clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
					v.Key(0, ui.KeyDown) // Indexed -> Direct
					v.Key(0, ui.KeyEnter)
					v.Frame()
					clickAll(t, v, "预览本次批量调整", "确认批量调整（1 个技能，1 处改动）")
					if !strings.Contains(strings.Join(v.Texts(), " "), "批量调整已完成：1 个技能，1 处改动 全部生效。") {
						t.Fatalf("移走旧 .kitmesh-new 后重选补完未成功：%v", v.Texts())
					}
					if _, err := os.Stat(filepath.Join(policyDir, "openai.yaml")); !os.IsNotExist(err) {
						t.Fatalf("移走旧 .kitmesh-new 后补完未清除隔离策略：%v", err)
					}
				}
			})
		}
	})

	t.Run("单项与共享入口发布失败均一致显示已登记未生效", func(t *testing.T) {
		for _, shared := range []bool{false, true} {
			name := "单项"
			if shared {
				name = "共享"
			}
			t.Run(name, func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "codex", "pi")
				installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				if shared {
					sharedLink := filepath.Join(l.Home, ".agents/skills/beta")
					if err := os.MkdirAll(filepath.Dir(sharedLink), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(filepath.Join(l.Home, "kit", "beta"), sharedLink); err != nil {
						t.Fatal(err)
					}
					a.Rescan()
				}
				betaEntryDir := filepath.Join(l.Home, ".codex/skills/beta")

				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()

				clickAll(t, v, "beta 档位 按需搜索", "常驻自动")
				if err := os.Chmod(betaEntryDir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(betaEntryDir, 0o755) })
				confirmBtn := "确认更改"
				if shared {
					confirmBtn = "确认（仅改专属）"
				}
				clickAll(t, v, confirmBtn)
				if err := os.Chmod(betaEntryDir, 0o755); err != nil {
					t.Fatal(err)
				}
				// 单项弹窗确认失败后先关闭弹窗再看行内结果（共享为行内确认卡，无需关闭弹窗）。
				if !shared {
					if _, ok := v.AccessNamed("关闭"); ok {
						clickAll(t, v, "关闭")
					}
				}
				joined := strings.Join(v.Texts(), " ")
				for _, want := range []string{"已登记、未生效", "宿主实际读取：未确认", "入口 失败", betaEntryDir} {
					if !strings.Contains(joined, want) {
						t.Fatalf("%s发布失败未显示 %q：%v", name, want, v.Texts())
					}
				}
				for _, forbid := range []string{"已改为常驻自动", "旧用法仍有效", "原档位仍有效"} {
					if strings.Contains(joined, forbid) {
						t.Fatalf("%s发布失败不应出现 %q：%v", name, forbid, v.Texts())
					}
				}
			})
		}
	})

	t.Run("撤回索引失败保持按需登记且不报成功_重选可补完", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		alphaEntry := filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md")
		betaEntry := filepath.Join(l.Home, ".codex/skills/beta/SKILL.md")
		tablePath := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
		indexDir := filepath.Dir(tablePath)
		alphaEntryBefore := mustRead(alphaEntry)
		tableBefore := mustRead(tablePath)

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		if err := os.Chmod(indexDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(indexDir, 0o755) })
		clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
		if err := os.Chmod(indexDir, 0o755); err != nil {
			t.Fatal(err)
		}

		rep := a.Model().ExposureReport
		if rep == nil || len(rep.Outcomes) != 1 || rep.Outcomes[0].ClaimSaved || rep.Outcomes[0].Err == nil {
			t.Fatalf("撤回索引失败应为 ClaimSaved=false 且 Err!=nil：%+v", rep)
		}
		joined := strings.Join(v.Texts(), " ")
		for _, want := range []string{"批量调整未生效", "成功 0 处 · 失败 1 处"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("撤回索引失败缺少 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"全部生效", "已登记、未生效", "登记仍是旧档位"} {
			if strings.Contains(joined, forbid) {
				t.Fatalf("撤回索引失败不应出现 %q：%v", forbid, v.Texts())
			}
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(c p.Claim) bool {
			return strings.HasSuffix(string(c.ID.Source), "/beta") && c.Host == p.Codex && c.Level == p.Indexed
		}) {
			t.Fatalf("撤回索引失败后 beta 登记应仍为按需：%+v", recs.Claims)
		}
		if !bytes.Equal(mustRead(alphaEntry), alphaEntryBefore) || !bytes.Equal(mustRead(tablePath), tableBefore) {
			t.Fatal("撤回索引失败时改动了 alpha 入口或索引表")
		}

		// 重选同一目标并确认：成功撤行并改为常驻，alpha 不变。
		clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整", "确认批量调整（1 个技能，1 处改动）")
		recs, err = registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(c p.Claim) bool {
			return strings.HasSuffix(string(c.ID.Source), "/beta") && c.Host == p.Codex && c.Level == p.Direct
		}) {
			t.Fatalf("重选补完后 beta 登记应为常驻：%+v", recs.Claims)
		}
		if !bytes.Equal(mustRead(alphaEntry), alphaEntryBefore) {
			t.Fatal("重选补完后 alpha 入口被改动")
		}
		if got := mustRead(tablePath); !bytes.Contains(got, []byte(alphaEntry)) || bytes.Contains(got, []byte(betaEntry)) {
			t.Fatalf("重选补完后索引表异常：\n%s", string(got))
		}
	})

	t.Run("Issues与Err不同内容时单项共享批量均完整显示路径原因与下一步", func(t *testing.T) {
		mismatchPath := "/tmp/synth/.codex/skills/beta/SKILL.md"
		issueReason := "入口文件与预期内容不符"
		nextStep := "请先核对并处理不符文件后再重新选择"
		outcome := app.ExposureTargetOutcome{
			ID:         p.SkillID{Source: "/tmp/synth/kit/beta"},
			Dir:        "/tmp/synth/kit/beta",
			Name:       "beta",
			Host:       p.Codex,
			Level:      p.Direct,
			ClaimSaved: true,
			Readback: p.Readback{
				Entry: p.VerificationFailed,
				Index: p.Verified,
				Rule:  p.NotApplicable,
				Issues: []p.Issue{
					{Path: mismatchPath, Reason: issueReason},
				},
				EntryCompleted: []string{"/tmp/synth/.codex/skills/beta/SKILL.md"},
				EntryPending:   []string{"/tmp/synth/.codex/skills/beta/.kitmesh-managed.json"},
			},
			Err: errors.Join(errors.New(mismatchPath+"　"+issueReason), errors.New(nextStep)),
		}
		detail := claimSavedFailureDetail(outcome)
		for _, want := range []string{
			"已登记、未生效", "宿主实际读取：未确认", mismatchPath, issueReason, nextStep,
			"已完成：/tmp/synth/.codex/skills/beta/SKILL.md",
			"未执行：/tmp/synth/.codex/skills/beta/.kitmesh-managed.json",
		} {
			if !strings.Contains(detail, want) {
				t.Fatalf("claimSavedFailureDetail 缺少 %q：%s", want, detail)
			}
		}
		if strings.Count(detail, issueReason) != 1 {
			t.Fatalf("重复原因应只显示一次：%s", detail)
		}
		emptySteps := outcome
		emptySteps.Readback.EntryCompleted = nil
		emptySteps.Readback.EntryPending = nil
		emptyDetail := claimSavedFailureDetail(emptySteps)
		for _, forbid := range []string{"已完成：", "未执行："} {
			if strings.Contains(emptyDetail, forbid) {
				t.Fatalf("EntryCompleted/EntryPending 为空时不应显示 %q：%s", forbid, emptyDetail)
			}
		}

		// 验证单项/共享（renderOutcomeList）与批量（batchOutcomeBanner）三处实际渲染文本均完整无截断。
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		for _, shared := range []bool{false, true} {
			item := targetOutcome{
				exposureTarget: exposureTarget{id: outcome.ID, dir: outcome.Dir, host: outcome.Host, level: outcome.Level, name: outcome.Name},
				err:            outcome.Name + " · " + hostNames([]p.Host{outcome.Host}) + "：" + detail,
				sharedReadable: shared,
			}
			v := ui.NewTester(func() { renderOutcomeList(a, []targetOutcome{item}, true) }, 860, 240)
			joined := strings.Join(v.Texts(), " ")
			v.Close()
			for _, want := range []string{"已登记、未生效", "宿主实际读取：未确认", mismatchPath, issueReason, nextStep} {
				if !strings.Contains(joined, want) {
					t.Fatalf("renderOutcomeList(shared=%v) 缺少 %q：%s", shared, want, joined)
				}
			}
		}
		batchLine := outcome.Name + " · " + hostNames([]p.Host{outcome.Host}) + "：" + claimSavedFailureDetail(outcome)
		bv := ui.NewTester(func() {
			ui.Column().Style(card, s.Padding(12, 14), s.Gap(6), s.BreakAll(true)).Children(func() {
				ui.Text(batchLine).Role(ui.RoleAlert).Style(s.FontSize(12), s.TextColor(s.Palette.Danger), s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
			})
		}, 860, 240)
		bJoined := strings.Join(bv.Texts(), " ")
		bv.Close()
		for _, want := range []string{"已登记、未生效", "宿主实际读取：未确认", mismatchPath, issueReason, nextStep} {
			if !strings.Contains(bJoined, want) {
				t.Fatalf("批量结果渲染缺少 %q：%s", want, bJoined)
			}
		}
	})
}

func TestBatchS6FinalBackend1ad9cd6Integration(t *testing.T) {
	mustRead := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("拒绝时单项共享批量均完整显示路径原因与下一步且不重复", func(t *testing.T) {
		for _, mode := range []string{"single", "shared", "batch"} {
			t.Run(mode, func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "codex", "pi")
				installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				if mode == "shared" {
					sharedLink := filepath.Join(l.Home, ".agents/skills/beta")
					if err := os.MkdirAll(filepath.Dir(sharedLink), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(filepath.Join(l.Home, "kit", "beta"), sharedLink); err != nil {
						t.Fatal(err)
					}
					a.Rescan()
				}
				// 在 beta 入口内混入未知文件，使后端真实拒绝改档并给出路径、原因与下一步。
				blocker := filepath.Join(l.Home, ".codex/skills/beta/user-extra.txt")
				testkit.Write(t, blocker, "用户手动放入")

				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()

				if mode == "batch" {
					clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
					v.Key(0, ui.KeyDown) // Indexed -> Direct
					v.Key(0, ui.KeyEnter)
					v.Frame()
					clickAll(t, v, "预览本次批量调整")
				} else {
					clickAll(t, v, "beta 档位 按需搜索", "常驻自动")
				}

				c := a.Model().ExposurePreview
				if c == nil || c.ID != 0 || len(c.Impact.Skipped) == 0 {
					t.Fatalf("%s 应拒绝预览并给出 Skipped：%+v", mode, c)
				}
				sk := c.Impact.Skipped[0]
				joined := strings.Join(v.Texts(), " ")
				for _, want := range []string{sk.Path, sk.Reason} {
					if want != "" && !strings.Contains(joined, want) {
						t.Fatalf("%s 拒绝界面未完整显示 %q：%v", mode, want, v.Texts())
					}
				}
				if sk.Reason != "" && strings.Count(joined, sk.Reason) != 1 {
					t.Fatalf("%s 拒绝原因重复出现（count=%d）：%v", mode, strings.Count(joined, sk.Reason), v.Texts())
				}
			})
		}
	})

	t.Run("按提示移走入口重扫重选后成功_旧提示消失且移走文件与未选索引行不变", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		betaEntryDir := filepath.Join(l.Home, ".codex/skills/beta")
		tablePath := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
		// 破坏 beta 的托管标记使其无法自动补完，触发「移走整个入口」提示。
		markerPath := filepath.Join(betaEntryDir, ".kitmesh-managed.json")
		testkit.Write(t, markerPath, "{corrupt-marker")
		markerBytes := mustRead(markerPath)
		betaSkillBytes := mustRead(filepath.Join(betaEntryDir, "SKILL.md"))
		alphaRowPrefix := "alpha\talpha 技能\t" + filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md") + "\n"

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")
		refused := strings.Join(v.Texts(), " ")
		if !strings.Contains(refused, betaEntryDir) || !strings.Contains(refused, "移") {
			t.Fatalf("无法补完时未提示移走入口路径：%v", v.Texts())
		}
		clickAll(t, v, "取消", "取消批选")

		// 按提示把整个入口移到所有 AI 技能目录之外，重新扫描再重选。
		movedDir := filepath.Join(l.Home, "beta-moved-outside")
		if err := os.Rename(betaEntryDir, movedDir); err != nil {
			t.Fatal(err)
		}
		a.Rescan()
		v.Frame()

		clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整", "确认批量调整（1 个技能，1 处改动）")

		done := strings.Join(v.Texts(), " ")
		if !strings.Contains(done, "批量调整已完成：1 个技能，1 处改动 全部生效。") {
			t.Fatalf("移走重扫重选后未成功：%v", v.Texts())
		}
		if strings.Contains(done, "已跳过 beta") {
			t.Fatalf("成功后仍残留旧拒绝提示：%v", v.Texts())
		}
		if !bytes.Equal(mustRead(filepath.Join(movedDir, ".kitmesh-managed.json")), markerBytes) ||
			!bytes.Equal(mustRead(filepath.Join(movedDir, "SKILL.md")), betaSkillBytes) {
			t.Fatal("移走的入口文件字节发生变化")
		}
		if got := string(mustRead(tablePath)); !strings.Contains(got, alphaRowPrefix) || strings.Contains(got, filepath.Join(betaEntryDir, "SKILL.md")) {
			t.Fatalf("未选技能 alpha 索引行受损或 beta 行未撤回：\n%s", got)
		}
	})

	t.Run("两个被移走按需入口只选一个被拒_同时选上后恢复成功", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		alphaDir := filepath.Join(l.Home, ".codex/skills/alpha")
		betaDir := filepath.Join(l.Home, ".codex/skills/beta")
		alphaHeld := filepath.Join(l.Home, "alpha-held")
		betaHeld := filepath.Join(l.Home, "beta-held")
		alphaSkillBefore := mustRead(filepath.Join(alphaDir, "SKILL.md"))
		betaSkillBefore := mustRead(filepath.Join(betaDir, "SKILL.md"))
		if err := os.Rename(alphaDir, alphaHeld); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(betaDir, betaHeld); err != nil {
			t.Fatal(err)
		}
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 1. 只选 beta：必须拒绝并在界面提示另一技能 alpha 名称与入口路径。
		clickAll(t, v, "批量调整", "alpha", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")
		oneOnlyTexts := strings.Join(v.Texts(), " ")
		if !strings.Contains(oneOnlyTexts, "alpha") || !strings.Contains(oneOnlyTexts, filepath.Join(alphaDir, "SKILL.md")) {
			t.Fatalf("只选一个恢复时未提示另一技能名称与路径：%v", v.Texts())
		}
		// 确认会因索引冲突被拒绝或不可确认；不确认，返回把 alpha 也选上。
		clickAll(t, v, "取消", "alpha", "预览本次批量调整", "确认批量调整（2 个技能，2 处改动）")
		done := strings.Join(v.Texts(), " ")
		if !strings.Contains(done, "批量调整已完成：2 个技能，2 处改动 全部生效。") {
			t.Fatalf("两个入口一起恢复未成功：%v", v.Texts())
		}
		if !bytes.Equal(mustRead(filepath.Join(alphaHeld, "SKILL.md")), alphaSkillBefore) ||
			!bytes.Equal(mustRead(filepath.Join(betaHeld, "SKILL.md")), betaSkillBefore) {
			t.Fatal("移走保留的旧目录内容被改动")
		}
	})

	t.Run("两个AI同批其中一个索引有冲突时确认前可见冲突", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "antigravity", "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "one"), "one", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "two"), "two", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		agTable := filepath.Join(l.Home, ".gemini/config/skills/kitmesh-skill-index/catalog.tsv")
		codexTable := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
		oneDir := filepath.Join(l.Home, ".gemini/config/skills/one")
		twoDir := filepath.Join(l.Home, ".codex/skills/two")
		// 把 Codex 的 two 索引行混入 Antigravity 索引表，制造单宿主索引冲突。
		codexLines := strings.Split(strings.TrimSpace(string(mustRead(codexTable))), "\n")
		foreignRow := codexLines[len(codexLines)-1] + "\n"
		testkit.Write(t, agTable, string(mustRead(agTable))+foreignRow)
		if err := os.Rename(oneDir, filepath.Join(l.Home, "one-held")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(twoDir, filepath.Join(l.Home, "two-held")); err != nil {
			t.Fatal(err)
		}
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 同批选 Antigravity（改常驻）和 Codex（改常驻），仅预览不确认：确认前就能看到外来行冲突。
		clickAll(t, v, "批量调整", "Antigravity", "Antigravity 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		previewTexts := strings.Join(v.Texts(), " ")
		wantConflictPath := filepath.Join(twoDir, "SKILL.md")
		if !strings.Contains(previewTexts, wantConflictPath) {
			t.Fatalf("两个 AI 同批预览确认前未展示索引冲突路径 %q：%v", wantConflictPath, v.Texts())
		}
		clickAll(t, v, "取消", "取消批选")
	})
}
