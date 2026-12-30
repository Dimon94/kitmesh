//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestBatch4FailureCardLayeredAndSingleScroll860x594(t *testing.T) {
	t.Run("单宿主停用撤回中断_失败置顶_风险与阶段一致_无下次扫描_860x594单层滚动且按钮可达", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		policyDir := filepath.Join(l.Home, ".codex", "skills", "beta", "agents")
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 594)
		defer v.Close()

		// 触发单宿主停用预览，随后锁 agents 目录导致撤回阶段中断
		clickAll(t, v, "beta · Codex")
		if err := os.Chmod(policyDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(policyDir, 0o755) })
		clickAll(t, v, "确认停用")
		_ = os.Chmod(policyDir, 0o755)

		texts := v.Texts()
		joined := strings.Join(texts, "\n")

		// 1. 风险框不再写「下次扫描」，且撤回中断不误写「保存中断」
		for _, forbid := range []string{"下次扫描", "保存中断导致"} {
			if strings.Contains(joined, forbid) {
				t.Fatalf("撤回中断不应出现 %q：%s", forbid, joined)
			}
		}
		if !strings.Contains(joined, "后续执行更新或再次确认改档") {
			t.Fatalf("风险框缺少「后续执行更新或再次确认改档」：%s", joined)
		}

		// 2. 失败项置顶（排在已撤回与保留之前）
		idxFailed := strings.Index(joined, "失败（1）")
		idxRemoved := strings.Index(joined, "已撤回（1）")
		idxPreserved := strings.Index(joined, "保留（")
		if idxFailed < 0 || idxRemoved < 0 || idxPreserved < 0 {
			t.Fatalf("缺少状态分组（failed=%d removed=%d preserved=%d）：%s", idxFailed, idxRemoved, idxPreserved, joined)
		}
		if !(idxFailed < idxRemoved && idxFailed < idxPreserved) {
			t.Fatalf("失败项应置顶于已撤回/保留之前（failed=%d removed=%d preserved=%d）", idxFailed, idxRemoved, idxPreserved)
		}

		// 3. 分层卡片提供「复制详情」，点击后剪贴板含对象、状态、原因与路径
		clickAll(t, v, "复制详情")
		clip := v.Clipboard()
		for _, want := range []string{"Codex · 入口", "失败", "路径："} {
			if !strings.Contains(clip, want) {
				t.Fatalf("复制详情缺少 %q：clip=%q", want, clip)
			}
		}

		// 4. 860x594 下「关闭」与「重新检查」均可通过焦点/Tab 到达
		for _, btnLabel := range []string{"关闭", "重新检查"} {
			if err := v.Focus(btnLabel); err != nil {
				t.Fatalf("860x594 下 %q 无法聚焦：%v", btnLabel, err)
			}
			v.Frame()
		}

		// 5. 核对磁盘与登记事实：管理记录仍保留 Codex Indexed（未停用）
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return cl.Host == p.Codex && cl.Level == p.Indexed
		}) {
			t.Fatalf("撤回中断后登记应仍保持按需：%+v", recs.Claims)
		}
	})

	t.Run("解除双风险文案包含更新改档重建与仍可能触发移除", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		orig := p.CanonicalPath(filepath.Join(l.Home, "kit", "alpha"))
		rep := &app.ExposureOutcomeReport{
			Origin: "alpha:release",
			Exit: &app.ExitReport{
				Disclosure:                     app.ExitDisclosure{Action: app.ExitRelease, Original: orig, Hosts: []p.Host{p.Codex}},
				Stage:                          app.ExitWithdraw,
				MayRecreate:                    true,
				RemovalAuthorizationMayPersist: true,
				Items: []app.ExitItem{
					{Status: app.ExitFailed, Kind: app.ExitEntry, Host: p.Codex, Dir: orig, Path: filepath.Join(l.Home, ".codex/skills/alpha"), Reason: "无法处理此位置。"},
				},
			},
		}
		v := ui.NewTester(func() { renderExitReport(a, rep, func() {}) }, 860, 594)
		defer v.Close()
		joined := strings.Join(v.Texts(), "\n")
		for _, want := range []string{"后续执行更新或再次确认改档", "仍可能触发移除"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("双风险文案缺少 %q：%s", want, joined)
			}
		}
		if strings.Contains(joined, "下次扫描") {
			t.Fatalf("双风险文案不应出现「下次扫描」：%s", joined)
		}
	})
}

func TestBatch4BatchZeroSucceededAndPartialClaimSaved(t *testing.T) {
	t.Run("批量0成功且已存登记与部分文件已更新_不写部分完成也不写未作改动", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		betaEntryDir := filepath.Join(l.Home, ".codex", "skills", "beta")
		policyDir := filepath.Join(betaEntryDir, "agents")

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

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
		_ = os.Chmod(policyDir, 0o755)

		joined := strings.Join(v.Texts(), "\n")
		for _, forbid := range []string{"批量调整部分完成", "未作任何改动"} {
			if strings.Contains(joined, forbid) {
				t.Fatalf("批量 0 成功不应出现 %q：%s", forbid, joined)
			}
		}
		for _, want := range []string{
			"批量调整未生效（1 个技能，1 处改动）",
			"成功 0 处 · 失败 1 处",
			"登记已保存",
			"部分文件已更新",
			"已登记、未生效",
			"详情见上方结果栏",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("批量 0 成功缺少 %q：%s", want, joined)
			}
		}

		// 复制详情包含完整路径与已完成/未执行
		clickAll(t, v, "复制详情")
		clip := v.Clipboard()
		for _, want := range []string{
			"beta · Codex",
			"已登记、未生效",
			filepath.Join(betaEntryDir, "SKILL.md"),
			filepath.Join(policyDir, "openai.yaml"),
			filepath.Join(betaEntryDir, ".kitmesh-managed.json"),
		} {
			if !strings.Contains(clip, want) {
				t.Fatalf("批量失败复制详情缺少 %q：clip=%q", want, clip)
			}
		}

		// 核对登记事实：beta 确已保存为常驻自动
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Host == p.Codex && cl.Level == p.Direct
		}) {
			t.Fatalf("登记事实不符：beta 应已保存为常驻：%+v", recs.Claims)
		}
	})

	t.Run("批量0成功且均未存登记_不显示登记已保存且卡片不写已登记", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		indexDir := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index")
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
		_ = os.Chmod(indexDir, 0o755)

		joined := strings.Join(v.Texts(), "\n")
		if !strings.Contains(joined, "批量调整未生效（1 个技能，1 处改动）") {
			t.Fatalf("未存登记的 0 成功缺少「批量调整未生效」：%s", joined)
		}
		for _, forbid := range []string{"批量调整部分完成", "登记已保存", "已登记、未生效"} {
			if strings.Contains(joined, forbid) {
				t.Fatalf("未存登记的 0 成功不应出现 %q：%s", forbid, joined)
			}
		}

		// 核对登记事实：beta 仍保持按需搜索
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Host == p.Codex && cl.Level == p.Indexed
		}) {
			t.Fatalf("索引撤回失败后 beta 登记应仍保持按需：%+v", recs.Claims)
		}
	})
}

func TestBatch4SignalWarningRemovedDismissAndConsecutiveBatches(t *testing.T) {
	assertNoBatchSignalWarning := func(t *testing.T, v *ui.Tester) {
		t.Helper()
		for _, read := range v.Untracked() {
			if strings.Contains(read, "exposure_batch.go:80") || strings.Contains(read, "exposure_batch.go:81") {
				t.Fatalf("仍存在 exposure_batch.go:80-81 绑定外信号读取：%v", v.Untracked())
			}
		}
	}

	t.Run("关闭结果栏无信号告警且不留旧结果不留空白", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		policyDir := filepath.Join(l.Home, ".codex", "skills", "beta", "agents")
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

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
		_ = os.Chmod(policyDir, 0o755)

		assertNoBatchSignalWarning(t, v)

		alphaBefore, ok := v.AccessNamed("alpha\u3000alpha 技能")
		if !ok {
			t.Fatalf("未找到 alpha 行：%v", v.Texts())
		}
		clickAll(t, v, "关闭")
		joined := strings.Join(v.Texts(), "\n")
		if strings.Contains(joined, "批量调整未生效") || strings.Contains(joined, "详情见上方结果栏") {
			t.Fatalf("关闭结果栏后仍残留旧结果：%s", joined)
		}
		if !strings.Contains(joined, "已登记、未生效") {
			t.Fatalf("关闭结果栏后行内未恢复失败卡片：%s", joined)
		}
		alphaAfter, ok := v.AccessNamed("alpha\u3000alpha 技能")
		if !ok {
			t.Fatalf("关闭后未找到 alpha 行：%v", v.Texts())
		}
		if alphaAfter.Bounds.Y >= alphaBefore.Bounds.Y {
			t.Fatalf("关闭结果栏后未收起（留白）：beforeY=%.1f afterY=%.1f", alphaBefore.Bounds.Y, alphaAfter.Bounds.Y)
		}
	})

	t.Run("连续两批且第二批部分失败无信号告警且不留旧结果", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整", "确认批量调整（2 个技能，2 处改动）")
		assertNoBatchSignalWarning(t, v)
		if !strings.Contains(strings.Join(v.Texts(), "\n"), "批量调整已完成：2 个技能，2 处改动 全部生效。") {
			t.Fatalf("第一批未显示成功：%v", v.Texts())
		}

		betaEntryDir := filepath.Join(l.Home, ".codex", "skills", "beta")
		clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
		if err := os.Chmod(betaEntryDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(betaEntryDir, 0o755) })
		clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
		_ = os.Chmod(betaEntryDir, 0o755)

		assertNoBatchSignalWarning(t, v)
		joined := strings.Join(v.Texts(), "\n")
		if strings.Contains(joined, "全部生效") {
			t.Fatalf("第二批部分失败后仍残留第一批旧结果：%s", joined)
		}
		for _, want := range []string{"批量调整部分完成（2 个技能，2 处改动）", "成功 1 处", "失败 1 处"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("第二批部分失败缺少 %q：%s", want, joined)
			}
		}
	})
}
