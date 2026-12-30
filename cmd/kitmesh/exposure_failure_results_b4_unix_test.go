//go:build !windows

package main

import (
	"errors"
	"fmt"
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

func TestBatch4Step2BackendFieldsAndNoDuplicate(t *testing.T) {
	t.Run("真实退出_专属入口撤回失败且双宿主共用另一入口均保留_计数列表与复制一致", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "pi")
		alphaDir := filepath.Join(l.Home, "kit", "alpha")
		a := installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Direct})

		// 创建由 Codex 和 Pi 共同读取的共享入口 ~/.agents/skills/alpha
		shared := filepath.Join(l.Home, ".agents", "skills", "alpha")
		if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(alphaDir, shared); err != nil {
			t.Fatal(err)
		}
		a.Rescan()

		piEntryDir := filepath.Join(l.Home, ".pi", "agent", "skills", "alpha")
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "更多 alpha", "全部停用")
		if err := os.Chmod(piEntryDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(piEntryDir, 0o755) })
		clickAll(t, v, "确认停用")
		_ = os.Chmod(piEntryDir, 0o755)

		rep := a.Model().ExposureReport
		if rep == nil || rep.Exit == nil {
			t.Fatalf("缺少退出报告：%+v", rep)
		}
		var failedItems, sharedPreserved []app.ExitItem
		totalPreserved := 0
		for _, item := range rep.Exit.Items {
			if item.Status == app.ExitFailed {
				failedItems = append(failedItems, item)
			}
			if item.Status == app.ExitPreserved {
				totalPreserved++
				if item.Path == shared {
					sharedPreserved = append(sharedPreserved, item)
				}
			}
		}
		if len(failedItems) != 1 || failedItems[0].Host != p.Pi {
			t.Fatalf("预期仅 Pi 专属入口失败 1 项：%+v", failedItems)
		}
		if failedItems[0].FailedPath == "" || !strings.HasPrefix(failedItems[0].FailedPath, piEntryDir) {
			t.Fatalf("失败项缺少具体 FailedPath：%+v", failedItems[0])
		}
		hasCodex, hasPi := false, false
		for _, item := range sharedPreserved {
			if item.Host == p.Codex {
				hasCodex = true
			}
			if item.Host == p.Pi {
				hasPi = true
			}
		}
		if len(sharedPreserved) < 2 || !hasCodex || !hasPi {
			t.Fatalf("共用入口至少应包含 Codex 与 Pi 各自一条保留，实际=%d：%+v", len(sharedPreserved), sharedPreserved)
		}

		joined := strings.Join(v.Texts(), "\n")
		// 1. 失败计数为 1，保留计数与条目数一致，具体失败文件与原文显示，且无顶部重复 rep.Err
		if !strings.Contains(joined, "失败 1") || !strings.Contains(joined, "失败（1）") {
			t.Fatalf("摘要或分组失败计数应为 1：%s", joined)
		}
		wantPreservedSummary := fmt.Sprintf("保留 %d", totalPreserved)
		wantPreservedGroup := fmt.Sprintf("保留（%d）", totalPreserved)
		if !strings.Contains(joined, wantPreservedSummary) || !strings.Contains(joined, wantPreservedGroup) {
			t.Fatalf("摘要或分组保留计数应为 %d：%s", totalPreserved, joined)
		}
		if got := strings.Count(joined, failedItems[0].Reason); got != 1 {
			t.Fatalf("同一失败原因应只完整显示 1 次（不再重复顶部 rep.Err），实际=%d：%s", got, joined)
		}
		if !strings.Contains(joined, failedItems[0].FailedPath) {
			t.Fatalf("未展示具体失败文件路径 %q：%s", failedItems[0].FailedPath, joined)
		}
		if failedItems[0].RawErr != "" && !strings.Contains(joined, failedItems[0].RawErr) {
			t.Fatalf("未展示系统原文 %q：%s", failedItems[0].RawErr, joined)
		}
		// 2. 共用入口的每个宿主各显示一行「保留」
		if got := strings.Count(joined, shared); got != len(sharedPreserved) {
			t.Fatalf("共用入口应按宿主各显示一行保留（预期 %d 次，实际 %d 次）：%s", len(sharedPreserved), got, joined)
		}
		// 3. 复制详情包含对象、状态、原因、路径与原文
		clickAll(t, v, "复制详情")
		clip := v.Clipboard()
		for _, want := range []string{"Pi · 入口", "失败", failedItems[0].Reason, "路径：" + failedItems[0].FailedPath} {
			if !strings.Contains(clip, want) {
				t.Fatalf("复制详情缺少 %q：clip=%q", want, clip)
			}
		}
		if failedItems[0].RawErr != "" && !strings.Contains(clip, "原文："+failedItems[0].RawErr) {
			t.Fatalf("复制详情缺少原文：clip=%q", clip)
		}
	})

	t.Run("同一入口两条失败均成卡_无对应项UnlistedErr单独显示且不重复repErr", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		orig := p.CanonicalPath(filepath.Join(l.Home, "kit", "alpha"))
		entryDir := filepath.Join(l.Home, ".codex", "skills", "alpha")
		file1 := filepath.Join(entryDir, "agents", "openai.yaml")
		file2 := filepath.Join(entryDir, ".kitmesh-managed.json")
		rep := &app.ExposureOutcomeReport{
			Origin:      "alpha:stop-host",
			Err:         errors.New("这份顶层汇总 Err 不应再渲染"),
			UnlistedErr: errors.New("撤回未完成。请重新检查后选择。"),
			Exit: &app.ExitReport{
				Disclosure: app.ExitDisclosure{Action: app.ExitStopHost, Original: orig, Hosts: []p.Host{p.Codex}},
				Stage:      app.ExitWithdraw,
				Items: []app.ExitItem{
					{Status: app.ExitFailed, Kind: app.ExitEntry, Host: p.Codex, Dir: orig, Path: entryDir, FailedPath: file1, Reason: "第一处文件撤回失败。", RawErr: "remove openai.yaml: permission denied"},
					{Status: app.ExitFailed, Kind: app.ExitEntry, Host: p.Codex, Dir: orig, Path: entryDir, FailedPath: file2, Reason: "第二处归属标记撤回失败。", RawErr: "remove marker: permission denied"},
				},
			},
		}
		v := ui.NewTester(func() { renderExitReport(a, rep, func() {}) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), "\n")
		for _, want := range []string{
			"失败（2）",
			file1, "第一处文件撤回失败。", "remove openai.yaml: permission denied",
			file2, "第二处归属标记撤回失败。", "remove marker: permission denied",
			"撤回未完成。请重新检查后选择。",
		} {
			if !strings.Contains(joined, want) {
				t.Fatalf("同一入口双失败或 UnlistedErr 缺少 %q：%s", want, joined)
			}
		}
		if strings.Contains(joined, "这份顶层汇总 Err 不应再渲染") {
			t.Fatalf("不应再显示顶层 rep.Err：%s", joined)
		}
	})

	t.Run("登记状态未知优先判定_批量部分已存与未知分列且退出风险不误写写入失败", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		orig := p.CanonicalPath(filepath.Join(l.Home, "kit", "alpha"))

		// 1. 退出报告 RegistryUnknown=true：不得写「写入失败，仍保留原启用设置」
		exitRep := &app.ExposureOutcomeReport{
			Origin: "alpha:stop-all",
			Exit: &app.ExitReport{
				Disclosure:      app.ExitDisclosure{Action: app.ExitStopAll, Original: orig, Hosts: []p.Host{p.Codex}},
				Stage:           app.ExitCommit,
				RegistryUnknown: true,
				MayRecreate:     true,
				Items: []app.ExitItem{
					{Status: app.ExitFailed, Kind: app.ExitRegistry, Path: filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json"), Reason: "登记保存结果未确认。"},
				},
			},
		}
		vExit := ui.NewTester(func() { renderExitReport(a, exitRep, func() {}) }, 860, 640)
		defer vExit.Close()
		exitJoined := strings.Join(vExit.Texts(), "\n")
		if !strings.Contains(exitJoined, "登记状态未知") {
			t.Fatalf("RegistryUnknown 时缺少「登记状态未知」：%s", exitJoined)
		}
		if strings.Contains(exitJoined, "仍保留原启用设置") {
			t.Fatalf("RegistryUnknown 时不应断言「仍保留原启用设置」：%s", exitJoined)
		}

		// 2. 批量 0 成功：1 项已保存登记 + 1 项登记状态未知（未知不计入已保存）
		oSaved := app.ExposureTargetOutcome{
			ID:         p.SkillID{Source: "/tmp/alpha"},
			Dir:        "/tmp/alpha",
			Name:       "alpha",
			Host:       p.Codex,
			Level:      p.Direct,
			ClaimSaved: true,
			Err:        errors.New("publish failed"),
			Readback: p.Readback{
				Entry:  p.VerificationFailed,
				Issues: []p.Issue{{Path: "/tmp/alpha/SKILL.md", Reason: "无法撤回文件。请核对权限后重新选择。", RawErr: "permission denied", HostReadUnconfirmed: true}},
			},
		}
		oUnknown := app.ExposureTargetOutcome{
			ID:         p.SkillID{Source: "/tmp/beta"},
			Dir:        "/tmp/beta",
			Name:       "beta",
			Host:       p.Codex,
			Level:      p.Direct,
			ClaimSaved: true, // RegistryUnknown 优先，不得计入已保存
			Err:        errors.New("durability unconfirmed"),
			Readback: p.Readback{
				RegistryUnknown: true,
				Issues:          []p.Issue{{Path: "/tmp/registry.json", Reason: "登记持久化未确认。请重新读取后核对。"}},
			},
		}
		cardSaved := failureCardFromOutcome(oSaved, "c1", nil)
		cardUnknown := failureCardFromOutcome(oUnknown, "c2", nil)
		if cardSaved.statusLabel != "已登记、未生效" || len(cardSaved.rawErrors) != 1 || cardSaved.rawErrors[0] != "permission denied" {
			t.Fatalf("Saved 卡片字段异常：%+v", cardSaved)
		}
		if strings.Contains(cardSaved.reason, "宿主实际读取档位未确认") {
			t.Fatalf("有状态行的卡片 Reason 不应重复「宿主实际读取档位未确认」：%q", cardSaved.reason)
		}
		if cardUnknown.statusLabel != "登记状态未知" {
			t.Fatalf("RegistryUnknown 应优先于 ClaimSaved 显示「登记状态未知」：%+v", cardUnknown)
		}

		// 3. 验证纯文本详情（阻断列表/复制原值）保留 RawErr 含末尾空白，不截断
		rawWithSpace := "open /tmp/x: permission denied \t"
		cardCopy := buildFailureCopyText(failureCardData{
			subject:     "alpha · Codex",
			statusLabel: "已登记、未生效",
			reason:      "无法撤回文件。",
			paths:       []string{"/tmp/x"},
			rawErrors:   []string{rawWithSpace},
		})
		if !strings.Contains(cardCopy, "原文："+rawWithSpace) {
			t.Fatalf("复制详情丢失 RawErr 末尾空白：%q", cardCopy)
		}
		blocked := exitBlockedReasons(&app.ExposureConfirm{
			Exit: &app.ExitDisclosure{
				Items: []app.ExitItem{{
					Status:     app.ExitFailed,
					Kind:       app.ExitEntry,
					Host:       p.Codex,
					Path:       "/tmp/entry",
					FailedPath: "/tmp/entry/agents/openai.yaml",
					Reason:     "无法核实入口。",
					RawErr:     rawWithSpace,
				}},
			},
		})
		if len(blocked) != 1 || !strings.Contains(blocked[0], "/tmp/entry/agents/openai.yaml") || !strings.Contains(blocked[0], rawWithSpace) {
			t.Fatalf("退出阻断原因未保留 FailedPath 或 RawErr：%q", blocked)
		}
	})

	t.Run("真实登记保存权限不足_卡片路径行与复制内容均含完整registry路径", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		regDir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
		regPath := filepath.Join(regDir, "registry.json")

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "更多 alpha", "全部停用")
		if err := os.Chmod(regDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(regDir, 0o755) })
		clickAll(t, v, "确认停用")
		_ = os.Chmod(regDir, 0o755)

		joined := strings.Join(v.Texts(), "\n")
		for _, want := range []string{"路径", regPath, "原文"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("登记保存失败卡片缺少 %q：%s", want, joined)
			}
		}
		clickAll(t, v, "复制详情")
		clip := v.Clipboard()
		if !strings.Contains(clip, "路径："+regPath) || !strings.Contains(clip, "原文：") {
			t.Fatalf("登记保存失败复制详情缺少完整 registry 路径或原文：clip=%q", clip)
		}
	})

	t.Run("多条UnlistedErr逐条显示不合并不拆中文且每条可复制", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		orig := p.CanonicalPath(filepath.Join(l.Home, "kit", "alpha"))
		err1 := errors.New("第一条未列项错误。请检查索引目录。")
		err2 := errors.New("第二条未列项错误：permission denied \t")
		rep := &app.ExposureOutcomeReport{
			Origin:      "alpha:stop-host",
			UnlistedErr: errors.Join(err1, err2, err1),
			Exit: &app.ExitReport{
				Disclosure: app.ExitDisclosure{Action: app.ExitStopHost, Original: orig, Hosts: []p.Host{p.Codex}},
				Stage:      app.ExitWithdraw,
			},
		}
		v := ui.NewTester(func() { setTheme(); renderExitReport(a, rep, func() {}) }, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), "\n")
		if got := strings.Count(joined, err1.Error()); got != 1 {
			t.Fatalf("相同 UnlistedErr 应只显示 1 次，实际=%d：%s", got, joined)
		}
		if got := strings.Count(joined, err2.Error()); got != 1 {
			t.Fatalf("不同 UnlistedErr 不得合并，应显示 1 次，实际=%d：%s", got, joined)
		}
		clickAll(t, v, "复制未列项详情 1")
		if v.Clipboard() != err1.Error() {
			t.Fatalf("第一条 UnlistedErr 复制不原样：got=%q want=%q", v.Clipboard(), err1.Error())
		}
		clickAll(t, v, "复制未列项详情 2")
		if v.Clipboard() != err2.Error() {
			t.Fatalf("第二条 UnlistedErr 复制丢失末尾空白或不原样：got=%q want=%q", v.Clipboard(), err2.Error())
		}
	})

	t.Run("接管登记提交失败_显示登记状态未知卡片并保留迁移前原件路径", func(t *testing.T) {
		preOrig := p.CanonicalPath("/tmp/legacy/skills/alpha")
		regPath := "/tmp/config/com.dimon.kitmesh/registry.json"
		out := app.ExposureTargetOutcome{
			ID:         p.SkillID{Source: p.SourceKey(preOrig)},
			Dir:        preOrig,
			Name:       "alpha",
			Host:       p.Codex,
			Level:      p.Direct,
			ClaimSaved: false,
			Err:        errors.New("无法保存登记。请重新读取后核对。"),
			Readback: p.Readback{
				RegistryUnknown: true,
				Issues: []p.Issue{
					{Path: regPath, Reason: "无法确认登记保存状态。请重新读取后核对。", RawErr: "fsync: input/output error"},
					{Path: string(preOrig), Reason: "原件仍保留在迁移前位置。"},
				},
			},
		}
		v := ui.NewTester(func() {
			setTheme()
			renderFailureCard(failureCardFromOutcome(out, "copy-takeover-unknown", nil))
		}, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), "\n")
		for _, want := range []string{"登记状态未知", regPath, string(preOrig), "fsync: input/output error"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("接管登记状态未知卡片缺少 %q：%s", want, joined)
			}
		}
		clickAll(t, v, "复制详情")
		clip := v.Clipboard()
		for _, want := range []string{"登记状态未知", "路径：" + regPath, "路径：" + string(preOrig), "原文：fsync: input/output error"} {
			if !strings.Contains(clip, want) {
				t.Fatalf("接管登记状态未知复制内容缺少 %q：clip=%q", want, clip)
			}
		}
	})
}
