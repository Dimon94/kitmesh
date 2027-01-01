//go:build !windows

package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	"github.com/egoist/mygo/ui"
)

func setupBatchS6Fixture(t *testing.T) (p.Locations, *app.App) {
	t.Helper()
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi", "claude", "antigravity")
	kit := filepath.Join(l.Home, "kit")
	for _, name := range []string{"alpha", "beta", "gamma"} {
		testkit.Write(t, filepath.Join(kit, name, "SKILL.md"), "---\nname: "+name+"\ndescription: kit 技能 "+name+"\n---\n# "+name+"\n")
	}
	other := filepath.Join(l.Home, "other")
	for _, name := range []string{"delta", "epsilon"} {
		testkit.Write(t, filepath.Join(other, name, "SKILL.md"), "---\nname: "+name+"\ndescription: other 技能 "+name+"\n---\n# "+name+"\n")
	}
	a := app.Open(l)
	for _, dir := range []string{kit, other} {
		a.PreviewSource(dir)
		var ids []p.SkillID
		for _, c := range a.Model().Preview.Candidates {
			ids = append(ids, c.ID)
		}
		a.SelectInstall(ids, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Indexed})
		a.ConfirmInstall(a.Model().Preview.Review.ID)
		a.CancelPreview()
	}
	return l, a
}

func assertNoHorizontalOverflow(t *testing.T, v *ui.Tester, width float32, labels ...string) {
	t.Helper()
	for _, label := range labels {
		info, ok := v.AccessNamed(label)
		if !ok {
			for _, node := range v.AccessAll() {
				if node.Name == label || strings.Contains(node.Name, label) {
					info, ok = node, true
					break
				}
			}
		}
		if !ok || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
			t.Fatalf("未找到或尺寸无效 %q：%+v", label, info.Bounds)
		}
		if info.Bounds.X < 0 || info.Bounds.X+info.Bounds.W > width+1 {
			t.Fatalf("窄窗(%.0f)下控件 %q 横向溢出：bounds=%+v", width, label, info.Bounds)
		}
	}
}

func TestBatchS6SelectorFilterHiddenUncheckedHostsOverrideAndCancelZeroWrite(t *testing.T) {
	l, a := setupBatchS6Fixture(t)
	before := treeDigests(t, l.Home, l.ConfigDir)

	state := newWindowState(a)
	state.query.Set("kit")
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 1. 进入批选：筛选后仅 kit 下 3 项可见，另有 2 项在搜索筛选外不参与。
	clickAll(t, v, "批量调整")
	for _, want := range []string{
		"批量调整 · 已选 3 项（只改当前可见的已管理技能）",
		"当前可见的已管理技能（已选 3 / 3 · 另有 2 项在搜索筛选外，不参与）",
		"alpha", "beta", "gamma",
	} {
		if !has(want) {
			t.Fatalf("批选界面缺少 %q：%v", want, v.Texts())
		}
	}
	for _, hidden := range []string{"delta", "epsilon"} {
		if has(hidden) {
			t.Fatalf("搜索筛选外的隐藏技能 %q 不得进入批选列表：%v", hidden, v.Texts())
		}
	}

	// 2. 仅勾选 Codex（默认按需）与 Pi（默认停用），Claude Code 和 Antigravity 保持未选不动。
	clickAll(t, v, "Codex", "Pi")
	assertButtonStates(t, v, "预览本次批量调整", false, false)
	v.SetDark(true)
	v.Advance(time.Second)
	assertButtonStates(t, v, "预览本次批量调整", true, false)
	v.SetDark(false)
	v.Advance(time.Second)
	clickAll(t, v, "Pi 默认目标")
	v.Key(0, ui.KeyEnd)
	v.Key(0, ui.KeyEnter)
	v.Frame()

	// 3. 单项覆盖 gamma 的 Pi 为仅手动。
	clickAll(t, v, "单独覆盖 gamma", "gamma · Pi 覆盖用法")
	v.Key(0, ui.KeyUp)
	v.Key(0, ui.KeyEnter)
	v.Frame()
	if !has("单独覆盖") || !has("Pi 单独改为 仅手动") {
		t.Fatalf("gamma 单独覆盖状态未生效：%v", v.Texts())
	}

	// 4. 预览本次批量调整：验证隐藏项未进入、未选 AI 未产生目标、gamma 覆盖生效、首次预览无失效提示、05 删减文案不存在。
	clickAll(t, v, "预览本次批量调整")
	c := a.Model().ExposurePreview
	if c == nil || !isBatchPreview(c) {
		t.Fatalf("未进入批量确认预览：%+v", c)
	}
	if len(c.Items) != 6 {
		t.Fatalf("3 个可见技能 × 2 个已选 AI 应产生 6 条选择，实际 %d：%+v", len(c.Items), c.Items)
	}
	var gammaPi p.ExposureLevel
	for _, item := range c.Items {
		if item.Host == p.Claude || item.Host == p.Antigravity {
			t.Fatalf("未选 AI %s 不得产生目标：%+v", item.Host, item)
		}
		base := filepath.Base(string(item.Original.Path))
		if base == "delta" || base == "epsilon" {
			t.Fatalf("筛选外隐藏技能 %s 不得进入批选目标：%+v", base, item)
		}
		if base == "gamma" && item.Host == p.Pi {
			gammaPi = item.Level
		}
	}
	if gammaPi != p.ManualOnly {
		t.Fatalf("gamma · Pi 覆盖未传入预览：got=%s want=%s", gammaPi, p.ManualOnly)
	}

	joined := strings.Join(v.Texts(), " ")
	for _, want := range []string{
		"核对本次批量调整 · 将执行 3 个技能，6 处改动",
		"启用与改档 · 4 处改动",
		"停用撤回 · 2 处改动",
		"索引与范围",
		"遇到新冲突",
		"展开全部路径详情",
		"确认批量调整（3 个技能，6 处改动）",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("05 确认缺少 %q：%v", want, v.Texts())
		}
	}
	for _, forbid := range []string{"上次确认已失效", "上次确认已作废", "确认一次即生效", "每次确认只执行一次", "保留内容", "下一步"} {
		if strings.Contains(joined, forbid) {
			t.Fatalf("首次 05 确认不得包含 %q：%v", forbid, v.Texts())
		}
	}

	// 5. 取消预览 -> 恢复默认 -> 取消批选，全程零写入。
	clickAll(t, v, "取消")
	if a.Model().ExposurePreview != nil {
		t.Fatalf("取消后应清空批量预览：%+v", a.Model().ExposurePreview)
	}
	clickAll(t, v, "恢复默认 gamma")
	if v.HasExactText("单独覆盖") || has("Pi 单独改为 仅手动") {
		t.Fatalf("恢复默认后不应残留单独覆盖状态：%v", v.Texts())
	}
	clickAll(t, v, "取消批选")
	assertSameDigests(t, "S6 批选预览与取消零写入", before, treeDigests(t, l.Home, l.ConfigDir))
}

func TestBatchS6ConfirmSkippedAllHostsStaleCountsContrastNarrowAndInterrupt(t *testing.T) {
	l, a := setupBatchS6Fixture(t)
	m := a.Model()
	findSkill := func(name string) (p.SkillID, p.CanonicalPath) {
		for _, sk := range m.Catalog.Skills {
			if sk.Name == name && sk.Workspace == "" {
				return sk.ID, sk.Dir
			}
		}
		t.Fatalf("未找到技能 %s", name)
		return p.SkillID{}, ""
	}
	alphaID, alphaDir := findSkill("alpha")
	betaID, betaDir := findSkill("beta")
	gammaID, gammaDir := findSkill("gamma")

	makeConfirm := func(stale, saving bool) *app.ExposureConfirm {
		id := app.PreviewID(42)
		if stale {
			id = 0
		}
		return &app.ExposureConfirm{
			ID:     id,
			Kind:   app.ExposureChangeConfirm,
			Origin: batchOriginPrefix + "test",
			Stale:  stale,
			Saving: saving,
			StaleReason: func() string {
				if stale {
					return "beta 在本地被手动改过，上次确认已失效，本次重选自动跳过 beta。"
				}
				return ""
			}(),
			Items: []p.Selection{
				{ID: alphaID, Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: alphaDir}}, Host: p.Codex, Level: p.Indexed},
				{ID: alphaID, Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: alphaDir}}, Host: p.Pi, Level: p.Disabled},
				{ID: betaID, Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: betaDir}}, Host: p.Codex, Level: p.Indexed},
				{ID: betaID, Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: betaDir}}, Host: p.Pi, Level: p.Disabled},
				{ID: gammaID, Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: gammaDir}}, Host: p.Codex, Level: p.Indexed},
				{ID: gammaID, Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: gammaDir}}, Host: p.Pi, Level: p.ManualOnly},
			},
			Impact: p.Impact{
				Operation: p.PersonalLevel,
				Targets: []p.InstallTarget{
					{
						Path:     filepath.Join(l.Home, ".codex/skills/alpha"),
						Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: alphaDir}},
						Claim:    p.Claim{ID: alphaID, Host: p.Codex, Level: p.Indexed},
						Preserved: []p.Installation{
							{AsFound: filepath.Join(l.Home, ".pi/agent/skills/alpha"), Hosts: []p.Host{p.Pi}},
							{AsFound: filepath.Join(l.Home, ".claude/skills/alpha"), Hosts: []p.Host{p.Claude}},
						},
					},
					{Path: filepath.Join(l.Home, ".codex/skills/gamma"), Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: gammaDir}}, Claim: p.Claim{ID: gammaID, Host: p.Codex, Level: p.Indexed}},
					{Path: filepath.Join(l.Home, ".pi/agent/skills/gamma"), Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: gammaDir}}, Claim: p.Claim{ID: gammaID, Host: p.Pi, Level: p.ManualOnly}},
					{
						Path:     filepath.Join(l.Home, ".pi/agent/skills/alpha"),
						Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: alphaDir}},
						Claim:    p.Claim{ID: alphaID, Host: p.Pi, Level: p.Disabled},
						Preserved: []p.Installation{
							{AsFound: filepath.Join(l.Home, ".codex/skills/alpha"), Hosts: []p.Host{p.Codex}},
							{AsFound: filepath.Join(l.Home, ".claude/skills/alpha"), Hosts: []p.Host{p.Claude}},
						},
					},
				},
				Skipped: []p.Skip{
					{Location: p.Location{Dir: betaDir}, Host: p.Codex, Issue: p.Issue{Path: filepath.Join(l.Home, ".codex/skills/beta"), Reason: "检测到本地文件有手动修改"}},
				},
			},
		}
	}

	// 1. 跳过 beta 写全涉及的 Codex 和 Pi；数量一致（2 个技能，4 处改动）；浅深色对比度 >= 4.5:1；窄窗不溢出。
	for _, dark := range []bool{false, true} {
		mode := "light"
		if dark {
			mode = "dark"
		}
		t.Run("confirm_"+mode, func(t *testing.T) {
			c := makeConfirm(false, false)
			v := ui.NewTester(func() { setTheme(); renderBatchConfirm(a, newBatchState(), nil, c) }, 860, 640)
			defer v.Close()
			if dark {
				v.SetDark(true)
			}
			v.Advance(time.Second)

			joined := strings.Join(v.Texts(), " ")
			for _, want := range []string{
				"核对本次批量调整 · 将执行 2 个技能，4 处改动，跳过 1 个技能",
				"已跳过 beta · 本次选中的 Codex 和 Pi 均不改动",
				"启用与改档 · 3 处改动",
				"停用撤回 · 1 处改动",
				"确认批量调整（2 个技能，4 处改动）",
			} {
				if !strings.Contains(joined, want) {
					t.Fatalf("%s 缺少 %q：%v", mode, want, v.Texts())
				}
			}
			if strings.Contains(joined, "上次确认已失效") {
				t.Fatalf("非过期预览不应显示失效提示：%v", v.Texts())
			}
			assertButtonStates(t, v, "确认批量调整（2 个技能，4 处改动）", dark, false)

			// 展开路径详情：同一技能在 Pi 停用、在 Codex 改档时，已在 Targets 里的入口不得重复出现在「保留入口」。
			clickAll(t, v, "展开全部路径详情")
			expanded := strings.Join(v.Texts(), " ")
			if !strings.Contains(expanded, "保留入口　Claude Code　"+filepath.Join(l.Home, ".claude/skills/alpha")) {
				t.Fatalf("真正未动的 Claude 入口应显示在保留入口：%v", v.Texts())
			}
			for _, dup := range []string{
				"保留入口　Codex　" + filepath.Join(l.Home, ".codex/skills/alpha"),
				"保留入口　Pi　" + filepath.Join(l.Home, ".pi/agent/skills/alpha"),
			} {
				if strings.Contains(expanded, dup) {
					t.Fatalf("已在 Targets 里的入口不得重复显示为保留入口 %q：%v", dup, v.Texts())
				}
			}
			clickAll(t, v, "收起全部路径详情")

			// 窄窗 640×640 不溢出。
			v.Resize(640, 640)
			v.Frame()
			assertNoHorizontalOverflow(t, v, 640, "取消", "确认批量调整（2 个技能，4 处改动）", "展开全部路径详情")
			assertInViewport(t, v, "取消", 0, 640)
			assertInViewport(t, v, "确认批量调整（2 个技能，4 处改动）", 0, 640)
		})
	}

	// 2. 旧确认作废后显示「上次确认已失效」并禁用/隐藏确认，提供重新检查。
	t.Run("stale_shows_invalid_banner", func(t *testing.T) {
		c := makeConfirm(true, false)
		v := ui.NewTester(func() { setTheme(); renderBatchConfirm(a, newBatchState(), nil, c) }, 860, 640)
		defer v.Close()
		v.Advance(time.Second)
		joined := strings.Join(v.Texts(), " ")
		if strings.Count(joined, "上次确认") != 1 || !strings.Contains(joined, "上次确认已失效") || !strings.Contains(joined, "请点「重新检查」") {
			t.Fatalf("过期预览缺少失效提示：%v", v.Texts())
		}
		if _, ok := v.AccessNamed("确认批量调整（2 个技能，4 处改动）"); ok {
			t.Fatalf("过期预览不应显示可点击确认按钮：%v", v.Texts())
		}
		if btn, ok := v.AccessNamed("重新检查"); !ok || btn.Disabled {
			t.Fatalf("过期预览应提供可用的重新检查按钮：ok=%v btn=%+v", ok, btn)
		}
	})

	// 3. 加载反馈与过渡可中断：Saving 延迟显示转圈，中途退出批选不留销毁 Memo 错误。
	t.Run("loading_feedback_and_interruptible_transition", func(t *testing.T) {
		c := makeConfirm(false, true)
		v := ui.NewTester(func() { setTheme(); renderBatchConfirm(a, newBatchState(), nil, c) }, 860, 640)
		defer v.Close()
		v.Advance(uimotion.DelayShow + 20*time.Millisecond)
		if btn, ok := v.AccessNamed("确认批量调整（2 个技能，4 处改动）"); !ok || !btn.Disabled {
			t.Fatalf("保存中应禁用确认按钮：ok=%v btn=%+v", ok, btn)
		}
		if !slices.Contains(v.Texts(), "正在处理批量调整") && !v.Animating() {
			// Spinner 通过可访问名称暴露。
			if _, ok := v.AccessNamed("正在处理批量调整"); !ok {
				t.Fatalf("超过延迟阈值后应显示加载反馈：%v", v.Texts())
			}
		}

		// 在批选过渡动画中途立刻取消批选，应安全中断且无 disposed memo。
		state := newWindowState(a)
		v2 := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v2.Close()
		if err := v2.Click("批量调整"); err != nil {
			t.Fatal(err)
		}
		v2.Advance(10 * time.Millisecond)
		if err := v2.Click("取消批选"); err != nil {
			t.Fatal(err)
		}
		v2.Advance(time.Second)
		if state.batch.active.Peek() {
			t.Fatal("过渡中途取消批选未退出批选态")
		}
		if memos := v2.DisposedMemos(); len(memos) > 0 {
			t.Fatalf("过渡中断出现已销毁 Memo 读取：%v", memos)
		}
	})

	// 4. 混合批次与改档（按需改常驻/仅手动，Claim.Level 非 Disabled）在单项/共享/批量确认均披露 ExitGuidance 与 PreservedIndexRows，且无冲突指引文案。
	t.Run("non_disabled_exit_guidance_and_preserved_rows_all_paths", func(t *testing.T) {
		rulePath := filepath.Join(l.Home, ".gemini", "GEMINI.md")
		tablePath := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")
		c := makeConfirm(false, false)
		c.ExitGuidance = []p.InstallTarget{{
			Claim:    p.Claim{ID: alphaID, Host: p.Antigravity, Level: p.Direct},
			RulePath: rulePath,
		}}
		c.Impact.Targets[0].RulePath = rulePath
		c.Impact.Targets[0].Claim.Level = p.Direct
		c.Impact.Targets[0].Work.AppendRule = true
		c.Impact.PreservedIndexRows = []p.PreservedIndexRow{{
			Host:      p.Codex,
			TablePath: tablePath,
			SkillPath: filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md"),
			Name:      "alpha",
		}}

		check := func(name string, render func()) {
			t.Helper()
			v := ui.NewTester(render, 860, 640)
			defer v.Close()
			joined := strings.Join(v.Texts(), " ")
			for _, want := range []string{
				"将移除 Antigravity 的按需搜索 · 个人指引",
				"文件路径　" + rulePath,
				tablePath + "：保留 alpha",
			} {
				if !strings.Contains(joined, want) {
					t.Fatalf("%s 缺少 %q：%v", name, want, v.Texts())
				}
			}
			for _, forbid := range []string{"待添加个人指引", "保留个人规则"} {
				if strings.Contains(joined, forbid) {
					t.Fatalf("%s 存在冲突指引文案 %q：%v", name, forbid, v.Texts())
				}
			}
		}

		check("批量确认", func() { setTheme(); renderBatchConfirm(a, newBatchState(), nil, c) })
		check("共享确认", func() { setTheme(); renderExposureDetails(c) })
		check("单项确认", func() {
			setTheme()
			renderExitGuidance(c.ExitGuidance)
			renderPreservedIndexRows(c.Impact.PreservedIndexRows)
			installImpact(&app.InstallReview{Impact: c.Impact, Version: c.Version, MigrationPath: c.MigrationPath})
		})
	})
}
