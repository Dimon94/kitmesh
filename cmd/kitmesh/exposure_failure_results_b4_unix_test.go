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
	"time"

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

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 594)
		defer v.Close()

		clickAll(t, v, "beta · Codex")
		unlock := lockExitBody(t, filepath.Join(l.Home, ".codex/skills/beta"))
		clickAll(t, v, "确认停用")
		unlock()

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
		// 2. 退出报告按宿主列出保留行，技能列表另有一条未登记的共享读者提示。
		for _, item := range sharedPreserved {
			row := "保留\n" + item.Host.DisplayName() + " · 入口\n" + shared + "\n"
			if strings.Count(joined, row) != 1 {
				t.Fatalf("退出报告应只列一条 %s 的共享入口保留行：%s", item.Host, joined)
			}
		}
		if strings.Count(joined, "Antigravity 未登记，但仍可通过共享入口 "+shared) != 1 || strings.Count(joined, shared) != len(sharedPreserved)+1 {
			t.Fatalf("除退出报告外应只有 Antigravity 的未登记提示包含共享路径：%s", joined)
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
		if !strings.Contains(cardSaved.chips, "入口 失败 · 索引 未核对") {
			t.Error(cardSaved.chips)
		}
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

func TestBatch4Ba1bc46RealBackendRework(t *testing.T) {
	t.Run("真实同批登记被外部修改_后续宿主显示登记状态未知且不计入已保存", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		alphaDir := filepath.Join(l.Home, "kit", "alpha")
		betaDir := filepath.Join(l.Home, "kit", "beta")
		installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{
			p.Codex:  p.Indexed,
			p.Claude: p.Indexed,
		})
		a := installSingleSkill(t, l, betaDir, "beta", map[p.Host]p.ExposureLevel{
			p.Codex:  p.Indexed,
			p.Claude: p.Indexed,
		})
		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整")
		clickAll(t, v, "beta")
		clickAll(t, v, "Codex", "Claude Code")
		clickAll(t, v, "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "Claude Code 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")
		rawReg, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(regPath, append(rawReg, ' '), 0o600); err != nil {
			t.Fatal(err)
		}
		clickAll(t, v, "确认批量调整（1 个技能，2 处改动）")

		rep := a.Model().ExposureReport
		if rep == nil || len(rep.Outcomes) != 2 {
			t.Fatalf("缺少逐宿主结果：%+v", rep)
		}
		for _, o := range rep.Outcomes {
			if !o.Readback.RegistryUnknown || o.ClaimSaved {
				t.Fatalf("宿主 %s 应为 RegistryUnknown=true 且 ClaimSaved=false：%+v", o.Host, o)
			}
		}
		joined := strings.Join(v.Texts(), "\n")
		for _, want := range []string{"批量调整未生效", "成功 0 处 · 失败 2 处", "登记状态未知 2 处", "登记状态未知", regPath} {
			if !strings.Contains(joined, want) {
				t.Fatalf("外部修改登记后的批量结果缺少 %q：%s", want, joined)
			}
		}
		if strings.Contains(joined, "登记已保存") {
			t.Fatalf("登记状态未知不得计入「登记已保存」：%s", joined)
		}
	})

	t.Run("真实同批_已确认保存宿主仍算成功而后续未知宿主按未知分列", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		alphaDir := filepath.Join(l.Home, "kit", "alpha")
		a := installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{
			p.Codex:  p.Indexed,
			p.Claude: p.Indexed,
		})
		state := newWindowState(a)
		state.batch.lastReport.Set("batch-exposure:1")
		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		rep := &app.ExposureOutcomeReport{
			Origin: "batch-exposure:1",
			Outcomes: []app.ExposureTargetOutcome{
				{ID: a.Model().Records.Managed[0].ID, Dir: p.CanonicalPath(alphaDir), Name: "alpha", Host: p.Codex, Level: p.Direct, ClaimSaved: true},
				{
					ID:   a.Model().Records.Managed[0].ID,
					Dir:  p.CanonicalPath(alphaDir),
					Name: "alpha",
					Host: p.Claude,
					Level: p.Direct,
					Err:  errors.New("登记已在外部更改"),
					Readback: p.Readback{
						RegistryUnknown: true,
						Issues:          []p.Issue{{Path: regPath, Reason: "登记已在外部更改，无法确认后续宿主是否已保存。"}},
					},
				},
			},
		}
		v := ui.NewTester(func() {
			setTheme()
			ui.Column().Children(func() {
				// 直接渲染批后结果栏核对「已保存/成功」与「未知」并存时的标题、徽标和卡片
				state.batch.dismissedReport.Set(nil)
				batchOutcomeBannerForReport(a, state, rep)
			})
		}, 860, 640)
		defer v.Close()
		joined := strings.Join(v.Texts(), "\n")
		for _, want := range []string{"批量调整部分完成", "成功 1 处", "失败 1 处", "登记状态未知 1 处", "alpha · Claude Code", regPath} {
			if !strings.Contains(joined, want) {
				t.Fatalf("部分成功+登记未知结果缺少 %q：%s", want, joined)
			}
		}
		if strings.Contains(joined, "登记已保存") {
			t.Fatalf("未知宿主不得计入「登记已保存」：%s", joined)
		}
	})

	t.Run("真实接管登记提交失败_显示登记状态未知卡片并保留迁移前原件位置", func(t *testing.T) {
		l := testkit.New(t)
		repo := filepath.Join(l.Home, "kit")
		skillDir := filepath.Join(repo, "skills", "release-notes")
		testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: release-notes\ndescription: 生成发布说明\n---\n# release-notes\n")
		testkit.Repository(t, repo, "https://github.com/demo/kit.git")
		sourceHostsWithGitCmd(t, l, "antigravity", "codex")
		testkit.Write(t, filepath.Join(l.Home, ".gemini", "GEMINI.md"), "# 个人规则\n保持简洁。\n")
		if err := os.MkdirAll(filepath.Join(l.Home, ".codex", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(skillDir, filepath.Join(l.Home, ".codex", "skills", "release-notes")); err != nil {
			t.Fatal(err)
		}
		regDir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
		regPath := filepath.Join(regDir, "registry.json")
		testkit.Write(t, regPath, `{"schemaVersion":2,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[]}`)
		beforeReg, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}

		a := app.Open(l)
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "交给 KitMesh 接管", "Antigravity")
		preview := a.Model().ExposurePreview
		if preview == nil || preview.MigrationPath == "" {
			t.Fatalf("接管预览缺少 MigrationPath：%+v", preview)
		}
		if err := os.WriteFile(regPath, append(beforeReg, ' '), 0o600); err != nil {
			t.Fatal(err)
		}
		clickAll(t, v, "确认接管并启用")

		rep := a.Model().ExposureReport
		if rep == nil || len(rep.Outcomes) != 1 {
			t.Fatalf("缺少接管失败报告：%+v", rep)
		}
		o := rep.Outcomes[0]
		if !o.Readback.RegistryUnknown || o.MigrationPath == "" {
			t.Fatalf("接管失败应返回 RegistryUnknown 且保留 MigrationPath：%+v", o)
		}
		joined := strings.Join(v.Texts(), "\n")
		for _, want := range []string{"登记状态未知", regPath, o.MigrationPath} {
			if !strings.Contains(joined, want) {
				t.Fatalf("接管失败界面缺少 %q：%s", want, joined)
			}
		}
		clickAll(t, v, "复制详情")
		clip := v.Clipboard()
		for _, want := range []string{"登记状态未知", "路径：" + regPath, "路径：" + o.MigrationPath} {
			if !strings.Contains(clip, want) {
				t.Fatalf("接管失败复制内容缺少 %q：clip=%q", want, clip)
			}
		}
	})

	t.Run("真实连续两批不同原因失败_两条UnlistedErr各显示一次且都能单独复制", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		alphaDir := filepath.Join(l.Home, "kit", "alpha")
		betaDir := filepath.Join(l.Home, "kit", "beta")
		installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		installSingleSkill(t, l, betaDir, "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		posts := make(chan func(), 16)
		a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
		defer a.TerminateInFlight()
		next := func() func() {
			select {
			case fn := <-posts:
				return fn
			case <-time.After(5 * time.Second):
				t.Fatal("后台回调超时")
				return nil
			}
		}
		next()()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		// 第一轮：点击真实控件发起 alpha 改档预览，破坏 registry.json 后确认
		clickAll(t, v, "alpha 档位 常驻自动", "仅手动")
		testkit.Write(t, regPath, "broken")
		clickAll(t, v, "确认更改")
		first := next()

		// 第二轮：点击真实控件发起 beta 改档预览，写入过高版本 registry.json 后确认
		clickAll(t, v, "beta 档位 常驻自动", "仅手动")
		testkit.Write(t, regPath, `{"schemaVersion":99}`)
		clickAll(t, v, "确认更改")
		second := next()

		// 依次投递两轮结果到主线程
		first()
		second()
		v.Frame()
		// 若旧预览弹窗仍停留在前层，先点「取消」关闭弹窗再核对结果页
		if _, ok := v.AccessNamed("取消"); ok {
			clickAll(t, v, "取消")
		}

		rep := a.Model().ExposureReport
		if rep == nil || rep.UnlistedErr == nil {
			t.Fatalf("缺少多条 UnlistedErr：%+v", rep)
		}
		items := unlistedFailures(rep.UnlistedErr)
		if len(items) != 2 {
			t.Fatalf("预期 2 条不同 UnlistedErr，实际=%d：%+v", len(items), items)
		}
		joined := strings.Join(v.Texts(), "\n")
		for i, item := range items {
			if got := strings.Count(joined, item.reason); got != 1 {
				t.Fatalf("第 %d 条 UnlistedErr 应只显示 1 次（实际 %d 次）：reason=%q\n%s", i+1, got, item.reason, joined)
			}
		}
		clickAll(t, v, "复制未列项详情 1")
		clip1 := v.Clipboard()
		for _, want := range []string{"登记已损坏，请修复文件后重新扫描。", regPath, "原文：jsontext: invalid character 'b' at start of value"} {
			if !strings.Contains(clip1, want) {
				t.Fatalf("第一条复制缺少 %q：clip=%q", want, clip1)
			}
		}
		clickAll(t, v, "复制未列项详情 2")
		clip2 := v.Clipboard()
		for _, want := range []string{"登记版本过高，请升级 KitMesh 后重新扫描。", regPath} {
			if !strings.Contains(clip2, want) {
				t.Fatalf("第二条复制缺少 %q：clip=%q", want, clip2)
			}
		}
	})

	t.Run("项目设置结果按RegistryUnknown分流_未知不写死未保存_确未保存保留原句", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi")
		a := app.Open(l)
		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		cfgPath := filepath.Join(l.Home, "Atlas", ".pi", "settings.json")

		renderCase := func(unknown bool) (string, string) {
			out := app.ExposureTargetOutcome{
				Name:              "lint",
				Host:              p.Pi,
				Level:             p.Disabled,
				AppliedProject:    true,
				RegistryPending:   true,
				Unverified:        true,
				ProjectConfigPath: cfgPath,
				RegistryPath:      regPath,
				Err:               errors.New("无法保存登记"),
				Readback:          p.Readback{RegistryUnknown: unknown},
			}
			rep := &app.ExposureOutcomeReport{Origin: "proj:lint", Outcomes: []app.ExposureTargetOutcome{out}}
			vBanner := ui.NewTester(func() {
				setTheme()
				renderUnverifiedReportBannerForReport(a, nil, rep)
			}, 860, 640)
			defer vBanner.Close()
			rowItem := targetOutcome{
				exposureTarget:    exposureTarget{name: "lint", host: p.Pi, level: p.Disabled},
				unverified:        true,
				appliedProject:    true,
				registryPending:   true,
				registryUnknown:   unknown,
				projectConfigPath: cfgPath,
				registryPath:      regPath,
				err:               "无法保存登记",
			}
			vRow := ui.NewTester(func() {
				setTheme()
				renderOutcomeList(a, []targetOutcome{rowItem}, false)
			}, 860, 640)
			defer vRow.Close()
			return strings.Join(vBanner.Texts(), "\n"), strings.Join(vRow.Texts(), "\n")
		}

		// 1. RegistryUnknown=true：不得写死「个人记录未保存」「未写入本次例外」
		bannerUnknown, rowUnknown := renderCase(true)
		for _, want := range []string{"个人记录状态未知", "登记状态未知，请重新读取后核对"} {
			if !strings.Contains(bannerUnknown, want) {
				t.Fatalf("RegistryUnknown 时项目横幅缺少 %q：%s", want, bannerUnknown)
			}
		}
		for _, forbid := range []string{"个人记录未保存", "未写入本次例外"} {
			if strings.Contains(bannerUnknown, forbid) || strings.Contains(rowUnknown, forbid) {
				t.Fatalf("RegistryUnknown 时不得写死 %q：banner=%s row=%s", forbid, bannerUnknown, rowUnknown)
			}
		}
		if !strings.Contains(rowUnknown, "个人记录状态未知，请重新读取后核对") {
			t.Fatalf("RegistryUnknown 时项目行内结果缺少未知提示：%s", rowUnknown)
		}

		// 2. RegistryUnknown=false：保留原说法「个人记录未保存」「未写入本次例外」
		bannerUnsaved, rowUnsaved := renderCase(false)
		for _, want := range []string{"个人记录未保存", "未写入本次例外"} {
			if !strings.Contains(bannerUnsaved, want) {
				t.Fatalf("确未保存时项目横幅应保留 %q：%s", want, bannerUnsaved)
			}
		}
		if !strings.Contains(rowUnsaved, "个人记录未保存") {
			t.Fatalf("确未保存时项目行内结果应保留「个人记录未保存」：%s", rowUnsaved)
		}
	})
}

func TestBatch4ReviewFE4Counterexamples(t *testing.T) {
	t.Run("FE1_两条同reason不同原文的登记读取失败均保留原文且分别可复制", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		alphaDir := filepath.Join(l.Home, "kit", "alpha")
		betaDir := filepath.Join(l.Home, "kit", "beta")
		installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		installSingleSkill(t, l, betaDir, "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		posts := make(chan func(), 16)
		a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
		defer a.TerminateInFlight()
		next := func() func() {
			select {
			case fn := <-posts:
				return fn
			case <-time.After(5 * time.Second):
				t.Fatal("后台回调超时")
				return nil
			}
		}
		next()()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		clickAll(t, v, "alpha 档位 常驻自动", "仅手动")
		testkit.Write(t, regPath, "broken")
		clickAll(t, v, "确认更改")
		first := next()

		clickAll(t, v, "beta 档位 常驻自动", "仅手动")
		testkit.Write(t, regPath, "{")
		clickAll(t, v, "确认更改")
		second := next()

		first()
		second()
		v.Frame()
		if _, ok := v.AccessNamed("取消"); ok {
			clickAll(t, v, "取消")
		}

		rep := a.Model().ExposureReport
		if rep == nil || rep.UnlistedErr == nil {
			t.Fatalf("缺少 UnlistedErr：%+v", rep)
		}
		items := unlistedFailures(rep.UnlistedErr)
		if len(items) != 2 {
			t.Fatalf("不同原文的两条登记读取失败不得合并，实际=%d：%+v", len(items), items)
		}
		joined := strings.Join(v.Texts(), "\n")
		for _, item := range items {
			if item.rawErr == "" || !strings.Contains(joined, item.rawErr) {
				t.Fatalf("界面缺少系统原文 %q：%s", item.rawErr, joined)
			}
		}
		clickAll(t, v, "复制未列项详情 1")
		if !strings.Contains(v.Clipboard(), items[0].rawErr) {
			t.Fatalf("第一条复制缺少原文 %q：clip=%q", items[0].rawErr, v.Clipboard())
		}
		clickAll(t, v, "复制未列项详情 2")
		if !strings.Contains(v.Clipboard(), items[1].rawErr) {
			t.Fatalf("第二条复制缺少原文 %q：clip=%q", items[1].rawErr, v.Clipboard())
		}
	})

	t.Run("FE2_关闭全停结果后仅失败宿主挂错_已撤回宿主不挂他人错误", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{
			p.Codex:  p.Indexed,
			p.Claude: p.Direct,
		})
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 594)
		defer v.Close()

		clickAll(t, v, "更多 alpha", "全部停用")
		unlock := lockExitBody(t, filepath.Join(l.Home, ".codex/skills/alpha"))
		clickAll(t, v, "确认停用")
		unlock()

		if err := v.Focus("关闭"); err != nil {
			t.Fatal(err)
		}
		v.Key(0, ui.KeyEnter)
		v.Advance(time.Second)

		joined := strings.Join(v.Texts(), " ")
		if got := strings.Count(joined, "operation not permitted"); got != 1 {
			t.Fatalf("关闭全停结果后错误不应挂到已撤回宿主，operation not permitted 应只出现 1 次，实际=%d：%s", got, joined)
		}
		if !strings.Contains(joined, "alpha · Claude Code 专属入口已撤回，登记未保存，仍按原用法登记。") {
			t.Fatalf("撤回阶段中断且登记未保存时，已撤回的 Claude Code 应说明专属入口已撤回且登记未保存：%s", joined)
		}
	})

	t.Run("FE3_接管登记外部修改在界面与剪贴板均只完整出现一次", func(t *testing.T) {
		l := testkit.New(t)
		repo := filepath.Join(l.Home, "kit")
		skillDir := filepath.Join(repo, "skills", "release-notes")
		testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: release-notes\ndescription: 生成发布说明\n---\n# release-notes\n")
		testkit.Repository(t, repo, "https://github.com/demo/kit.git")
		sourceHostsWithGitCmd(t, l, "antigravity", "codex")
		testkit.Write(t, filepath.Join(l.Home, ".gemini", "GEMINI.md"), "# 个人规则\n保持简洁。\n")
		if err := os.MkdirAll(filepath.Join(l.Home, ".codex", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(skillDir, filepath.Join(l.Home, ".codex", "skills", "release-notes")); err != nil {
			t.Fatal(err)
		}
		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		testkit.Write(t, regPath, `{"schemaVersion":2,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[]}`)
		beforeReg, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}

		a := app.Open(l)
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "交给 KitMesh 接管", "Antigravity")
		if err := os.WriteFile(regPath, append(beforeReg, ' '), 0o600); err != nil {
			t.Fatal(err)
		}
		clickAll(t, v, "确认接管并启用")

		joined := strings.Join(v.Texts(), "\n")
		clickAll(t, v, "复制详情")
		clip := v.Clipboard()
		for name, text := range map[string]string{"界面": joined, "剪贴板": clip} {
			if got := strings.Count(text, "已在外部更改"); got != 1 {
				t.Fatalf("接管失败 %s 中「已在外部更改」应只出现 1 次，实际=%d：%s", name, got, text)
			}
		}
	})

	t.Run("FE3_FE4_项目设置登记外部修改不重复且不误提示解除目录限制", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi")
		proj := filepath.Join(l.Home, "Atlas")
		skillDir := filepath.Join(proj, ".agents", "skills", "lint")
		testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")

		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		testkit.Write(t, regPath, `{"schemaVersion":2,"projectScanRoots":[{"canonicalPath":"`+proj+`","asFoundPath":"`+proj+`"}],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[]}`)
		beforeReg, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}

		a := app.Open(l)
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "lint 档位 常驻自动", "仅手动")
		testkit.Write(t, regPath, string(beforeReg)+" ")
		clickAll(t, v, "确认更改")

		joined := strings.Join(v.Texts(), " ")
		if strings.Contains(joined, "解除记录目录限制") {
			t.Fatalf("登记被外部修改时不得提示解除目录限制：%s", joined)
		}
		if !strings.Contains(joined, "请重新读取登记后核对当前设置") {
			t.Fatalf("登记被外部修改时应提示重新读取后核对：%s", joined)
		}
		if got := strings.Count(joined, "已在外部更改"); got != 1 {
			t.Fatalf("项目设置失败原因应只出现 1 次，实际=%d：%s", got, joined)
		}
	})

	t.Run("FE5_批量部分成功且有文件已改写时副标题写明部分文件已更新", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown)
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")
		dir := filepath.Join(l.Home, ".codex", "skills", "beta", "agents")
		if err := os.Chmod(dir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
		_ = os.Chmod(dir, 0o755)

		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, "部分文件已更新") {
			t.Fatalf("批量部分成功且有 EntryCompleted 时副标题应写明「部分文件已更新」：%s", joined)
		}
	})

	t.Run("FE6", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		policyDir := filepath.Join(l.Home, ".codex", "skills", "beta", "agents")
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 594)
		defer v.Close()

		clickAll(t, v, "beta · Codex")
		if err := os.Chmod(policyDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(policyDir, 0o755) })
		clickAll(t, v, "确认停用")
		_ = os.Chmod(policyDir, 0o755)

		for _, btn := range []string{"关闭", "重新检查"} {
			r, ok := v.Find(btn)
			if !ok {
				t.Fatalf("未找到按钮 %q", btn)
			}
			if r.Y < 0 || r.Y+r.H > 594 {
				t.Fatalf("860x594 下按钮 %q 不在首屏可见区域内：rect=%+v", btn, r)
			}
		}
		if err := v.Click("关闭"); err != nil {
			t.Fatalf("首屏直接点击「关闭」失败：%v", err)
		}
		// 再开一次核对首屏直接点击「重新检查」
		state2 := newWindowState(a)
		v2 := ui.NewTester(func() { mainWindow(a, l, state2) }, 860, 594)
		defer v2.Close()
		if err := v2.Click("重新检查"); err != nil {
			t.Fatalf("首屏直接点击「重新检查」失败：%v", err)
		}
	})

	t.Run("FED_有成功目标同时带UnlistedErr时不得显示全部生效", func(t *testing.T) {
		a := app.Open(testkit.New(t))
		rep := &app.ExposureOutcomeReport{
			Origin:      "batch-exposure:1",
			UnlistedErr: errors.New("未完成"),
			Outcomes:    []app.ExposureTargetOutcome{{Host: p.Codex, Name: "one", Level: p.Direct, ClaimSaved: true}},
		}
		v := ui.NewTester(func() {
			setTheme()
			batchOutcomeBannerForReport(a, newWindowState(a), rep)
		}, 860, 594)
		defer v.Close()
		joined := strings.Join(v.Texts(), " ")
		if strings.Contains(joined, "全部生效") {
			t.Fatalf("带 UnlistedErr 时不得显示「全部生效」：%s", joined)
		}
		if !strings.Contains(joined, "批量调整未完全确认") || !strings.Contains(joined, "未完成") {
			t.Fatalf("应提示未完全确认并展示 UnlistedErr：%s", joined)
		}
	})
}

func TestBatch4ReviewFR4ExitRowOutcomesMatrixAndRepros(t *testing.T) {
	t.Run("表驱动_退出行内结果按事实优先级覆盖单停全停与解除中断", func(t *testing.T) {
		orig := p.CanonicalPath("/tmp/kit/alpha")
		id := p.SkillID{Source: "/tmp/kit", RelativeDir: "alpha"}
		cases := []struct {
			name            string
			action          app.ExitAction
			stage           app.ExitStage
			regUnknown      bool
			sharedReadable  bool
			itemStatus      app.ExitStatus
			wantErr         bool
			wantSharedFlag  bool
			wantSummarySub  string
			forbidDisabled  bool
		}{
			// 单停
			{"单停_失败_撤回阶段", app.ExitStopHost, app.ExitWithdraw, false, false, app.ExitFailed, true, false, "", true},
			{"单停_未执行_撤回阶段", app.ExitStopHost, app.ExitWithdraw, false, false, app.ExitNotRun, false, false, "未执行。", true},
			{"单停_已撤回_登记未保存", app.ExitStopHost, app.ExitCommit, false, false, app.ExitRemoved, false, false, "专属入口已撤回，登记未保存，仍按原用法登记。", true},
			{"单停_已撤回_登记未知", app.ExitStopHost, app.ExitCommit, true, false, app.ExitRemoved, false, false, "专属入口已撤回，登记状态未知。", true},
			{"单停_已撤回_登记已保存_共享可读", app.ExitStopHost, app.ExitComplete, false, true, app.ExitRemoved, false, true, "", true},
			{"单停_已撤回_登记已保存_无共享", app.ExitStopHost, app.ExitComplete, false, false, app.ExitRemoved, false, false, "", false},
			{"单停_原本缺失_登记已保存_无共享", app.ExitStopHost, app.ExitComplete, false, false, app.ExitMissing, false, false, "", false},
			{"单停_仅共享保留_登记已保存_共享可读", app.ExitStopHost, app.ExitComplete, false, true, app.ExitPreserved, false, true, "", true},
			{"单停_仅共享保留_登记未保存", app.ExitStopHost, app.ExitCommit, false, true, app.ExitPreserved, false, false, "共享入口已保留，登记未保存，仍按原用法登记。", true},
			// 全停
			{"全停_失败_读回阶段", app.ExitStopAll, app.ExitReadback, false, false, app.ExitFailed, true, false, "", true},
			{"全停_未执行_撤回阶段", app.ExitStopAll, app.ExitWithdraw, false, true, app.ExitNotRun, false, false, "未执行。", true},
			{"全停_原本缺失_登记未知", app.ExitStopAll, app.ExitCommit, true, false, app.ExitMissing, false, false, "入口原本已缺失，登记状态未知。", true},
			{"全停_原本缺失_登记未保存", app.ExitStopAll, app.ExitCommit, false, false, app.ExitMissing, false, false, "入口原本已缺失，登记未保存，仍按原用法登记。", true},
			{"全停_已撤回_读回中断但登记已保存_共享可读", app.ExitStopAll, app.ExitReadback, false, true, app.ExitRemoved, false, true, "", true},
			{"全停_已撤回_读回中断但登记已保存_无共享", app.ExitStopAll, app.ExitReadback, false, false, app.ExitRemoved, false, false, "", false},
			// 解除管理中断（不得写已停用）
			{"解除中断_失败_撤回阶段", app.ExitRelease, app.ExitWithdraw, false, false, app.ExitFailed, true, false, "", true},
			{"解除中断_未执行_撤回阶段", app.ExitRelease, app.ExitWithdraw, false, false, app.ExitNotRun, false, false, "未执行。", true},
			{"解除中断_已撤回_登记未保存", app.ExitRelease, app.ExitCommit, false, false, app.ExitRemoved, false, false, "专属入口已撤回，登记未保存，仍按原用法登记。", true},
			{"解除中断_已撤回_登记未知", app.ExitRelease, app.ExitCommit, true, false, app.ExitRemoved, false, false, "专属入口已撤回，登记状态未知。", true},
			{"解除中断_已撤回_读回中断登记已保存_无共享", app.ExitRelease, app.ExitReadback, false, false, app.ExitRemoved, false, false, "专属入口已撤回。", true},
			{"解除中断_已撤回_读回中断登记已保存_共享可读", app.ExitRelease, app.ExitReadback, false, true, app.ExitRemoved, false, false, "专属入口已撤回（共享入口仍可读）。", true},
			{"解除中断_仅共享保留_读回中断登记已保存", app.ExitRelease, app.ExitReadback, false, true, app.ExitPreserved, false, false, "共享入口已保留（共享入口仍可读）。", true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				rep := &app.ExposureOutcomeReport{
					Origin: "alpha:exit",
					Outcomes: []app.ExposureTargetOutcome{
						{Host: p.Codex, SharedReadable: tc.sharedReadable},
					},
					Exit: &app.ExitReport{
						Disclosure:      app.ExitDisclosure{Action: tc.action, ID: id, Original: orig, Hosts: []p.Host{p.Codex}},
						Stage:           tc.stage,
						RegistryUnknown: tc.regUnknown,
						Items: []app.ExitItem{
							{Host: p.Codex, Kind: app.ExitEntry, Status: tc.itemStatus, Path: "/tmp/.codex/skills/alpha", Reason: "原因"},
						},
					},
				}
				clearHosts, entries := exitRowOutcomes(rep, "alpha")
				if !slices.Contains(clearHosts, p.Codex) {
					t.Fatalf("clearHosts 缺少 Codex：%v", clearHosts)
				}
				if len(entries) != 1 {
					t.Fatalf("预期 1 条结果，实际=%d：%+v", len(entries), entries)
				}
				got := entries[0]
				if (got.err != "") != tc.wantErr {
					t.Fatalf("err 状态不符：got=%q wantErr=%v", got.err, tc.wantErr)
				}
				if got.sharedReadable != tc.wantSharedFlag {
					t.Fatalf("sharedReadable 不符：got=%v want=%v", got.sharedReadable, tc.wantSharedFlag)
				}
				if tc.wantSummarySub != "" && !strings.Contains(got.exitSummary, tc.wantSummarySub) {
					t.Fatalf("exitSummary 缺少 %q：got=%q", tc.wantSummarySub, got.exitSummary)
				}
				if tc.forbidDisabled && got.err == "" && !got.sharedReadable && got.exitSummary == "" {
					t.Fatalf("该组合不得落入「已停用」分支：%+v", got)
				}
			})
		}

		// 验证无宿主登记失败在技能下只出现 1 次，且不干扰范围外宿主
		repHostless := &app.ExposureOutcomeReport{
			Origin: "alpha:stop-all",
			Exit: &app.ExitReport{
				Disclosure: app.ExitDisclosure{Action: app.ExitStopAll, ID: id, Original: orig, Hosts: []p.Host{p.Codex, p.Pi}},
				Stage:      app.ExitCommit,
				Items: []app.ExitItem{
					{Host: p.Codex, Kind: app.ExitEntry, Status: app.ExitRemoved, Path: "/tmp/.codex/skills/alpha"},
					{Host: p.Pi, Kind: app.ExitEntry, Status: app.ExitRemoved, Path: "/tmp/.pi/agent/skills/alpha"},
					{Host: "", Kind: app.ExitRegistry, Status: app.ExitFailed, Path: "/tmp/registry.json", Reason: "无法保存登记。"},
				},
			},
		}
		clearHosts, entries := exitRowOutcomes(repHostless, "alpha")
		if slices.Contains(clearHosts, p.Claude) {
			t.Fatalf("范围外宿主 Claude 不应被清理：%v", clearHosts)
		}
		hostlessCount := 0
		for _, entry := range entries {
			if entry.host == "" && entry.err != "" {
				hostlessCount++
			}
		}
		if hostlessCount != 1 {
			t.Fatalf("无宿主登记失败应只出现 1 次，实际=%d：%+v", hostlessCount, entries)
		}
	})

	t.Run("FR1_TestRShared_共享入口仍可读时全停单停失败未执行解除均不显示已停用", func(t *testing.T) {
		for _, mode := range []string{"all", "one", "fail", "notrun", "release"} {
			t.Run(mode, func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "codex", "pi")
				alphaDir := filepath.Join(l.Home, "kit", "alpha")
				a := installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Direct})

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
				switch mode {
				case "one":
					clickAll(t, v, "alpha · Codex")
				case "release":
					clickAll(t, v, "更多 alpha", "移除")
				default:
					clickAll(t, v, "更多 alpha", "全部停用")
				}
				var unlock func()
				switch mode {
				case "fail", "release":
					unlock = lockExitBody(t, piEntryDir)
				case "notrun":
					agents := filepath.Join(l.Home, ".codex", "skills", "alpha", "agents")
					if err := os.Chmod(agents, 0o500); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(agents, 0o755) })
				}
				if mode == "release" {
					clickAll(t, v, "确认解除管理")
				} else {
					clickAll(t, v, "确认停用")
				}
				if unlock != nil {
					unlock()
					_, codexErr := os.Lstat(filepath.Join(l.Home, ".codex/skills/alpha"))
					_, piErr := os.Stat(filepath.Join(piEntryDir, "SKILL.md"))
					if !errors.Is(codexErr, os.ErrNotExist) || piErr != nil {
						t.Fatalf("应已撤回 Codex 入口并保留 Pi 正文：Codex=%v，Pi=%v", codexErr, piErr)
					}
				}
				if _, ok := v.Find("关闭"); ok {
					if err := v.Focus("关闭"); err != nil {
						t.Fatal(err)
					}
					v.Key(0, ui.KeyEnter)
					v.Advance(time.Second)
				}
				joined := strings.Join(v.Texts(), " ")
				if strings.Contains(joined, "Codex 已停用。") || strings.Contains(joined, "Pi 已停用。") {
					t.Fatalf("mode=%s 共享入口仍可读时不得显示已停用：%s", mode, joined)
				}
			})
		}
	})

	t.Run("FR2_TestRCommit_登记未保存关闭结果后不显示已停用且保留无宿主登记失败卡", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		regDir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")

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

		if err := v.Focus("关闭"); err != nil {
			t.Fatal(err)
		}
		v.Key(0, ui.KeyEnter)
		v.Advance(time.Second)

		joined := strings.Join(v.Texts(), " ")
		if strings.Contains(joined, "已停用。") {
			t.Fatalf("登记未保存时关闭结果后不得显示「已停用。」：%s", joined)
		}
		for _, want := range []string{"登记未保存，仍按原用法登记。", "管理记录"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("登记未保存时关闭结果后缺少 %q：%s", want, joined)
			}
		}
	})

	t.Run("FR3_TestRStale_入口原本缺失时全停清掉旧改档结果并显示已停用", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 760)
		defer v.Close()

		clickAll(t, v, "alpha 档位 常驻自动", "仅手动", "确认更改")
		if _, ok := v.Find("关闭"); ok {
			clickAll(t, v, "关闭")
		}
		dir := filepath.Join(l.Home, ".codex", "skills", "alpha")
		if err := os.Rename(dir, filepath.Join(l.Home, "moved")); err != nil {
			t.Fatal(err)
		}
		a.Rescan()
		v.Advance(time.Second)
		clickAll(t, v, "更多 alpha", "全部停用", "确认停用")

		joined := strings.Join(v.Texts(), " ")
		if strings.Contains(joined, "已改为仅手动") {
			t.Fatalf("全停后不得残留旧结果「已改为仅手动」：%s", joined)
		}
		if !strings.Contains(joined, "alpha · Codex 已停用。") {
			t.Fatalf("原本缺失且登记已保存应显示「alpha · Codex 已停用。」：%s", joined)
		}
	})

	t.Run("FR4_TestRProjectRead_项目改档读不到登记时提示重新读取核对而非解除目录限制", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi")
		proj := filepath.Join(l.Home, "Atlas")
		skillDir := filepath.Join(proj, ".agents", "skills", "lint")
		testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")

		regDir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
		regPath := filepath.Join(regDir, "registry.json")
		testkit.Write(t, regPath, `{"schemaVersion":2,"projectScanRoots":[{"canonicalPath":"`+proj+`","asFoundPath":"`+proj+`"}],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[]}`)

		a := app.Open(l)
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "lint 档位 常驻自动", "仅手动")
		cfg := filepath.Join(l.Home, ".pi", "agent", "kitmesh-project-skills.json")
		done := make(chan error, 1)
		go func() {
			end := time.Now().Add(time.Second)
			for time.Now().Before(end) {
				if _, err := os.Stat(cfg); err == nil {
					done <- os.Chmod(regPath, 0)
					return
				}
			}
			done <- os.ErrNotExist
		}()
		clickAll(t, v, "确认更改")
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(regPath, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := v.Find("关闭"); ok {
			clickAll(t, v, "关闭")
		}
		if _, ok := v.Find("修复后重新扫描"); ok {
			clickAll(t, v, "修复后重新扫描")
		}
		joined := strings.Join(v.Texts(), " ")
		if strings.Contains(joined, "解除记录目录限制") {
			t.Fatalf("登记文件不可读（RegistryUnknown）时不得提示解除目录限制：%s", joined)
		}
		if !strings.Contains(joined, "请重新读取登记后核对当前设置") {
			t.Fatalf("登记文件不可读时应提示重新读取核对：%s", joined)
		}
	})

	t.Run("FR5_TestIndexOnly_入口原本缺失仅撤回索引时不误报专属入口已撤回", func(t *testing.T) {
		// 1. 表驱动验证 ExitItem.Kind 组合事实文本
		orig := p.CanonicalPath("/tmp/kit/alpha")
		id := p.SkillID{Source: "/tmp/kit", RelativeDir: "alpha"}
		kindCases := []struct {
			name        string
			items       []app.ExitItem
			wantSub     string
			forbidSub   string
		}{
			{
				name: "入口缺失且仅撤回索引",
				items: []app.ExitItem{
					{Host: p.Codex, Kind: app.ExitEntry, Status: app.ExitMissing, Path: "/tmp/.codex/skills/alpha"},
					{Host: p.Codex, Kind: app.ExitIndex, Status: app.ExitRemoved, Path: "/tmp/.codex/skills-index.json"},
				},
				wantSub:   "入口原本已缺失，索引已撤回，登记未保存，仍按原用法登记。",
				forbidSub: "专属入口已撤回",
			},
			{
				name: "仅撤回索引无入口项",
				items: []app.ExitItem{
					{Host: p.Codex, Kind: app.ExitIndex, Status: app.ExitRemoved, Path: "/tmp/.codex/skills-index.json"},
				},
				wantSub:   "索引已撤回，登记未保存，仍按原用法登记。",
				forbidSub: "专属入口已撤回",
			},
			{
				name: "仅撤回个人指引无入口项",
				items: []app.ExitItem{
					{Host: p.Codex, Kind: app.ExitRule, Status: app.ExitRemoved, Path: "/tmp/.codex/AGENTS.md"},
				},
				wantSub:   "个人指引已撤回，登记未保存，仍按原用法登记。",
				forbidSub: "专属入口已撤回",
			},
			{
				name: "共享入口保留且撤回索引",
				items: []app.ExitItem{
					{Host: p.Codex, Kind: app.ExitEntry, Status: app.ExitPreserved, Path: "/tmp/.agents/skills/alpha"},
					{Host: p.Codex, Kind: app.ExitIndex, Status: app.ExitRemoved, Path: "/tmp/.codex/skills-index.json"},
				},
				wantSub:   "共享入口已保留，索引已撤回，登记未保存，仍按原用法登记。",
				forbidSub: "专属入口已撤回",
			},
		}
		for _, tc := range kindCases {
			t.Run(tc.name, func(t *testing.T) {
				rep := &app.ExposureOutcomeReport{
					Origin: "alpha:stop-all",
					Exit: &app.ExitReport{
						Disclosure: app.ExitDisclosure{Action: app.ExitStopAll, ID: id, Original: orig, Hosts: []p.Host{p.Codex}},
						Stage:      app.ExitCommit,
						Items:      tc.items,
					},
				}
				_, entries := exitRowOutcomes(rep, "alpha")
				if len(entries) != 1 {
					t.Fatalf("预期 1 条结果，实际=%d：%+v", len(entries), entries)
				}
				got := entries[0].exitSummary
				if !strings.Contains(got, tc.wantSub) {
					t.Fatalf("exitSummary 缺少 %q：got=%q", tc.wantSub, got)
				}
				if tc.forbidSub != "" && strings.Contains(got, tc.forbidSub) {
					t.Fatalf("exitSummary 不得包含 %q：got=%q", tc.forbidSub, got)
				}
			})
		}

		// 2. 真实后端流程：Codex 按需搜索，移走专属入口后保留索引，禁止登记目录写入，执行全停后关闭结果栏
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		alphaDir := filepath.Join(l.Home, "kit", "alpha")
		a := installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		entryDir := filepath.Join(l.Home, ".codex", "skills", "alpha")
		if err := os.Rename(entryDir, filepath.Join(l.Home, "moved-alpha")); err != nil {
			t.Fatal(err)
		}
		a.Rescan()
		v.Advance(time.Second)

		clickAll(t, v, "更多 alpha", "全部停用")
		regDir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
		if err := os.Chmod(regDir, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(regDir, 0o755)
		clickAll(t, v, "确认停用")
		if _, ok := v.Find("关闭"); ok {
			clickAll(t, v, "关闭")
		}
		joined := strings.Join(v.Texts(), " ")
		if strings.Contains(joined, "专属入口已撤回") {
			t.Fatalf("入口原本已缺失仅撤回索引时不得误报「专属入口已撤回」：%s", joined)
		}
		if !strings.Contains(joined, "入口原本已缺失") || !strings.Contains(joined, "索引已撤回") {
			t.Fatalf("行内应如实保留入口原本已缺失与索引已撤回事实：%s", joined)
		}
	})
}
