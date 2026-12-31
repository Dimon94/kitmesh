//go:build !windows

package main

import (
	"bytes"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestBatchS6SealReviewP2SharedConfirmAndKnownBlockedCounting(t *testing.T) {
	mustRead := func(t *testing.T, path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("单项与共享确认展示IndexIssue与RuleIssue且全被拒时禁止确认", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			shared bool
			kind   string
		}{
			{"single_index_blocked", false, "index_blocked"},
			{"shared_index_blocked", true, "index_blocked"},
			{"shared_rule_claim_saved", true, "rule_claim_saved"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "codex", "antigravity", "pi")
				if tc.kind == "index_blocked" {
					installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
					a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
					if tc.shared {
						shared := filepath.Join(l.Home, ".agents/skills/beta")
						if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(filepath.Join(l.Home, "kit/beta"), shared); err != nil {
							t.Fatal(err)
						}
					}
					table := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
					edited := bytes.Replace(mustRead(t, table), []byte("beta 技能"), []byte("changed"), 1)
					testkit.Write(t, table, string(edited))
					a.Rescan()

					state := newWindowState(a)
					v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
					defer v.Close()
					clickAll(t, v, "beta 档位 按需搜索", "常驻自动")

					c := a.Model().ExposurePreview
					if c == nil || len(c.Impact.Targets) != 1 || c.Impact.Targets[0].Work.IndexIssue == nil {
						t.Fatalf("应存在 IndexIssue：%+v", c)
					}
					iss := c.Impact.Targets[0].Work.IndexIssue
					shown := strings.Join(v.Texts(), " ")
					if !strings.Contains(shown, iss.Path) || !strings.Contains(shown, iss.Reason) {
						t.Fatalf("%s 漏掉 IndexIssue（path=%q reason=%q）：%v", tc.name, iss.Path, iss.Reason, v.Texts())
					}
					btn := "确认更改"
					if tc.shared {
						btn = "确认（仅改专属）"
					}
					if _, ok := v.AccessNamed(btn); ok {
						t.Fatalf("%s 全为已知拒绝目标时不应允许确认：%v", tc.name, v.Texts())
					}
					return
				}

				installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
				a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
				shared := filepath.Join(l.Home, ".agents/skills/beta")
				if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(l.Home, "kit/beta"), shared); err != nil {
					t.Fatal(err)
				}
				rule := filepath.Join(l.Home, ".gemini/GEMINI.md")
				testkit.Write(t, rule, "<!-- kitmesh:skill-discovery:broken -->\n")
				a.Rescan()

				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()
				clickAll(t, v, "展开 beta", "beta · Antigravity 档位 常驻自动", "按需搜索")

				c := a.Model().ExposurePreview
				if c == nil || len(c.Impact.Targets) != 1 || c.Impact.Targets[0].Work.RuleIssue == nil {
					t.Fatalf("应存在 RuleIssue：%+v", c)
				}
				iss := c.Impact.Targets[0].Work.RuleIssue
				shown := strings.Join(v.Texts(), " ")
				for _, want := range []string{iss.Path, iss.Reason, "确认后会保存登记，但处理冲突前不会生效"} {
					if !strings.Contains(shown, want) {
						t.Fatalf("共享确认缺少 %q：%v", want, v.Texts())
					}
				}
				// 确认后登记保存为按需，但未生效。
				clickAll(t, v, "确认（仅改专属）")
				recs, err := registry.New(l).Load()
				if err != nil {
					t.Fatal(err)
				}
				if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
					return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Host == p.Antigravity && cl.Level == p.Indexed
				}) {
					t.Fatalf("确认后应保存按需登记：%+v", recs.Claims)
				}
				if !strings.Contains(strings.Join(v.Texts(), " "), "已登记、未生效") {
					t.Fatalf("确认后应显示已登记、未生效：%v", v.Texts())
				}
			})
		}
	})

	t.Run("批量确认计数_全拒不可确认_部分被拒只计可执行并真点确认核对磁盘登记", func(t *testing.T) {
		for _, mode := range []string{"all_blocked", "partial_blocked", "claim_saved_unverified"} {
			t.Run(mode, func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "codex", "antigravity")
				if mode == "claim_saved_unverified" {
					installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
					a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
					testkit.Write(t, filepath.Join(l.Home, ".gemini/GEMINI.md"), "<!-- kitmesh:skill-discovery:broken -->\n")
					a.Rescan()

					state := newWindowState(a)
					v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
					defer v.Close()
					clickAll(t, v, "批量调整", "alpha", "Antigravity", "预览本次批量调整")
					shown := strings.Join(v.Texts(), " ")
					for _, want := range []string{"将执行 1 个技能，1 处改动", "确认后会保存登记，但处理冲突前不会生效"} {
						if !strings.Contains(shown, want) {
							t.Fatalf("登记已保存但未生效目标预览缺少 %q：%v", want, v.Texts())
						}
					}
					clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
					recs, err := registry.New(l).Load()
					if err != nil {
						t.Fatal(err)
					}
					if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
						return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Host == p.Antigravity && cl.Level == p.Indexed
					}) {
						t.Fatalf("应保存 beta 按需登记：%+v", recs.Claims)
					}
					// P3：完整失败详情只显示一次；关闭结果栏后仍能从技能行看到完整详情。
					rep := a.Model().ExposureReport
					if rep == nil || len(rep.Outcomes) != 1 {
						t.Fatalf("缺少批结果：%+v", rep)
					}
					reason := rep.Outcomes[0].Readback.Issues[0].Reason
					after := strings.Join(v.Texts(), " ")
					if got := strings.Count(after, reason); got != 1 {
						t.Fatalf("批量结果栏开启时完整失败详情应只出现 1 次，实际=%d", got)
					}
					clickAll(t, v, "关闭")
					afterClose := strings.Join(v.Texts(), " ")
					if got := strings.Count(afterClose, reason); got != 1 {
						t.Fatalf("关闭批量结果栏后技能行应展示完整失败详情，实际=%d：%v", got, v.Texts())
					}
					return
				}

				installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				table := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
				edited := bytes.Replace(mustRead(t, table), []byte("beta 技能"), []byte("changed"), 1)
				testkit.Write(t, table, string(edited))
				a.Rescan()
				tableBefore := mustRead(t, table)

				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()

				clickAll(t, v, "批量调整")
				if mode == "all_blocked" {
					clickAll(t, v, "alpha")
				}
				clickAll(t, v, "Codex", "Codex 默认目标")
				v.Key(0, ui.KeyDown) // Indexed -> Direct
				v.Key(0, ui.KeyEnter)
				v.Frame()
				clickAll(t, v, "预览本次批量调整")
				shown := strings.Join(v.Texts(), " ")

				if mode == "all_blocked" {
					if !strings.Contains(shown, "将执行 0 个技能，0 处改动") || !strings.Contains(shown, "需先处理") {
						t.Fatalf("全部被拒应计 0 处并归入需先处理：%v", v.Texts())
					}
					if _, ok := v.AccessNamed("确认批量调整（1 个技能，1 处改动）"); ok {
						t.Fatalf("全部被拒不应出现可执行确认按钮")
					}
					if _, ok := v.AccessNamed("确认批量调整（0 个技能，0 处改动）"); ok {
						t.Fatalf("0 处可执行时不应允许确认")
					}
					if !bytes.Equal(mustRead(t, table), tableBefore) {
						t.Fatal("全部被拒预览期间不应改写索引表")
					}
					return
				}

				// partial_blocked：alpha 可执行（1 个技能，1 处改动），beta 归入需先处理。
				for _, want := range []string{"将执行 1 个技能，1 处改动", "需先处理"} {
					if !strings.Contains(shown, want) {
						t.Fatalf("部分被拒预览缺少 %q：%v", want, v.Texts())
					}
				}
				if _, ok := v.AccessNamed("确认批量调整（2 个技能，2 处改动）"); ok {
					t.Fatalf("被拒目标不应计入确认按钮处数")
				}
				clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
				recs, err := registry.New(l).Load()
				if err != nil {
					t.Fatal(err)
				}
				if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
					return strings.HasSuffix(string(cl.ID.Source), "/alpha") && cl.Host == p.Codex && cl.Level == p.Direct
				}) {
					t.Fatalf("alpha 应已改为常驻自动：%+v", recs.Claims)
				}
				if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
					return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Host == p.Codex && cl.Level == p.Indexed
				}) {
					t.Fatalf("被拒的 beta 登记应仍保持按需：%+v", recs.Claims)
				}
				// P3：部分失败时失败原因只显示一次；开始新批选后技能行仍保留旧失败详情。
				rep := a.Model().ExposureReport
				if rep == nil || len(rep.Outcomes) != 2 {
					t.Fatalf("批结果异常：%+v", rep)
				}
				var betaErr string
				for _, o := range rep.Outcomes {
					if o.Name == "beta" && len(o.Readback.Issues) > 0 {
						betaErr = o.Readback.Issues[0].Reason
					}
				}
				if betaErr == "" {
					t.Fatal("缺少 beta 失败详情")
				}
				if got := strings.Count(strings.Join(v.Texts(), " "), betaErr); got != 1 {
					t.Fatalf("批量结果栏开启时 beta 失败详情应只出现 1 次，实际=%d", got)
				}
				clickAll(t, v, "批量调整", "取消批选")
				if !strings.Contains(strings.Join(v.Texts(), " "), betaErr) {
					t.Fatalf("开始新批选并退出后仍应能从技能行看到旧失败完整详情：%v", v.Texts())
				}
			})
		}
	})

	t.Run("冲突只列真正有冲突的AI_Unchanged不混入冲突范围", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "pi")
		levels := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed}
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", levels)
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", levels)
		for _, name := range []string{"alpha", "beta"} {
			testkit.Write(t, filepath.Join(l.Home, ".codex/skills", name, "foreign"), "user")
		}
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()
		clickAll(t, v, "批量调整", "Codex", "Pi", "预览本次批量调整")
		shown := strings.Join(v.Texts(), " ")
		for _, forbid := range []string{"Codex 和 Pi 均不改动", "Codex、Pi 均不改动", "在 Codex 和 Pi 上保持原样"} {
			if strings.Contains(shown, forbid) {
				t.Fatalf("Unchanged 宿主 Pi 不得混入冲突范围（%q）：%v", forbid, v.Texts())
			}
		}
		for _, want := range []string{"已跳过 alpha · 本次选中的 Codex 均不改动", "已跳过 beta · 本次选中的 Codex 均不改动", "无需变化", "Pi"} {
			if !strings.Contains(shown, want) {
				t.Fatalf("缺少 %q：%v", want, v.Texts())
			}
		}
	})

	t.Run("停用目标带规则冲突实测_批内预检未通过不保存登记", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "antigravity")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		rule := filepath.Join(l.Home, ".gemini/GEMINI.md")
		testkit.Write(t, rule, "<!-- kitmesh:skill-discovery:broken -->\n")
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 批内同时停用 Antigravity 的最后两项按需技能（GEMINI.md 标记损坏）：
		clickAll(t, v, "批量调整", "Antigravity", "Antigravity 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")
		c := a.Model().ExposurePreview
		shown := strings.Join(v.Texts(), " ")
		if !strings.Contains(shown, "将执行 1 个技能，1 处改动") || !strings.Contains(shown, "需先处理") {
			t.Fatalf("停用目标带规则冲突时应将预检未通过项归入需先处理且仅计 1 处可执行：%v", v.Texts())
		}
		clickAll(t, v, "确认停用（1 个技能，1 处改动）")
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/alpha") && cl.Host == p.Antigravity && cl.Level == p.Disabled
		}) {
			t.Fatalf("可执行停用项 alpha 应变为停用：%+v", recs.Claims)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Host == p.Antigravity && cl.Level == p.Indexed
		}) {
			t.Fatalf("冲突停用项 beta 登记应保持按需未保存：%+v", recs.Claims)
		}
		_ = c
	})

	t.Run("停用保留共用指引的RuleIssue不标冲突也不禁止确认", func(t *testing.T) {
		kept := p.InstallTarget{
			Claim:    p.Claim{Host: p.Antigravity, Level: p.Disabled},
			RulePath: "/tmp/synth/.gemini/GEMINI.md",
		}
		kept.Work.RuleIssue = &p.Issue{Path: "/tmp/synth/.gemini/GEMINI.md", Reason: "其他按需技能仍在使用此指引。"}
		if classifyTargetConflict(kept) != targetExecutable {
			t.Fatalf("停用保留共用指引不应被判为冲突：%v", classifyTargetConflict(kept))
		}
		v := ui.NewTester(func() { renderTargetIssues(kept) }, 640, 120)
		defer v.Close()
		shown := strings.Join(v.Texts(), " ")
		if !strings.Contains(shown, "保留共用指引") || !strings.Contains(shown, "其他按需技能仍在使用此指引") {
			t.Fatalf("应按保留项显示共用指引：%v", v.Texts())
		}
	})
}

func TestBatchS6SealReviewP3RowShowsCompactFailureWhileBannerOpen(t *testing.T) {
	mustRead := func(t *testing.T, path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("已登记未生效时结果栏开启行内仍显已登记未生效_关栏恢复完整详情", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "antigravity")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
		testkit.Write(t, filepath.Join(l.Home, ".gemini/GEMINI.md"), "<!-- kitmesh:skill-discovery:broken -->\n")
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "alpha", "Antigravity", "预览本次批量调整", "确认批量调整（1 个技能，1 处改动）")
		rep := a.Model().ExposureReport
		if rep == nil || len(rep.Outcomes) != 1 || !rep.Outcomes[0].ClaimSaved {
			t.Fatalf("应为 ClaimSaved 失败：%+v", rep)
		}
		reason := rep.Outcomes[0].Readback.Issues[0].Reason
		joined := strings.Join(v.Texts(), " ")
		if got := strings.Count(joined, reason); got != 1 {
			t.Fatalf("完整详情应只显示 1 次，实际=%d", got)
		}
		if !strings.Contains(joined, "已登记、未生效") || !strings.Contains(joined, "详情见上方结果栏") {
			t.Fatalf("结果栏打开时失败技能行应保留简短状态「已登记、未生效」：%v", v.Texts())
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Host == p.Antigravity && cl.Level == p.Indexed
		}) {
			t.Fatalf("登记应已保存为按需：%+v", recs.Claims)
		}
		clickAll(t, v, "关闭")
		if got := strings.Count(strings.Join(v.Texts(), " "), reason); got != 1 {
			t.Fatalf("关闭结果栏后技能行应恢复完整详情，实际=%d：%v", got, v.Texts())
		}
	})

	t.Run("其他失败时结果栏开启行内仍显未完成_关栏恢复完整详情", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		table := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
		indexDir := filepath.Dir(table)
		tableBefore := mustRead(t, table)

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
			t.Fatalf("应为非 ClaimSaved 失败：%+v", rep)
		}
		reason := rep.Outcomes[0].Readback.Issues[0].Reason
		joined := strings.Join(v.Texts(), " ")
		if got := strings.Count(joined, reason); got != 1 {
			t.Fatalf("完整详情应只显示 1 次，实际=%d", got)
		}
		if !strings.Contains(joined, "未完成") || !strings.Contains(joined, "详情见上方结果栏") {
			t.Fatalf("结果栏打开时其他失败技能行应保留简短状态「未完成」：%v", v.Texts())
		}
		if !bytes.Equal(mustRead(t, table), tableBefore) {
			t.Fatal("撤回索引失败不应改写索引表")
		}
		clickAll(t, v, "关闭")
		if got := strings.Count(strings.Join(v.Texts(), " "), reason); got != 1 {
			t.Fatalf("关闭结果栏后技能行应恢复完整详情，实际=%d：%v", got, v.Texts())
		}
	})
}

func TestBatchS6SealReviewP3BannerCountsMatchConfirmedPlan(t *testing.T) {
	mustRead := func(t *testing.T, path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("部分预先阻断且其余全部成功", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		table := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
		testkit.Write(t, table, string(bytes.Replace(mustRead(t, table), []byte("beta 技能"), []byte("changed"), 1)))
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整", "确认批量调整（1 个技能，1 处改动）")

		shown := strings.Join(v.Texts(), " ")
		for _, want := range []string{"1 个技能，1 处改动", "成功 1 处", "另有 1 处需先处理，未改动", table} {
			if !strings.Contains(shown, want) {
				t.Fatalf("部分预先阻断且其余全部成功结果缺少 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"2 个技能，2 处改动", "失败 1 处", "全部生效"} {
			if strings.Contains(shown, forbid) {
				t.Fatalf("部分预先阻断且其余全部成功结果不应出现 %q：%v", forbid, v.Texts())
			}
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/alpha") && cl.Level == p.Direct
		}) ||
			!slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
				return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Level == p.Indexed
			}) {
			t.Fatalf("磁盘登记不符：%+v", recs.Claims)
		}
	})

	t.Run("部分预先阻断且其余有失败", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		table := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
		testkit.Write(t, table, string(bytes.Replace(mustRead(t, table), []byte("beta 技能"), []byte("changed"), 1)))
		a.Rescan()
		alphaEntryDir := filepath.Join(l.Home, ".codex/skills/alpha")

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Codex", "Codex 默认目标")
		v.Key(0, ui.KeyDown) // Indexed -> Direct
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")
		if err := os.Chmod(alphaEntryDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(alphaEntryDir, 0o755) })
		clickAll(t, v, "确认批量调整（1 个技能，1 处改动）")
		if err := os.Chmod(alphaEntryDir, 0o755); err != nil {
			t.Fatal(err)
		}

		shown := strings.Join(v.Texts(), " ")
		for _, want := range []string{"1 个技能，1 处改动", "成功 0 处 · 失败 1 处", "另有 1 处需先处理，未改动", alphaEntryDir, table} {
			if !strings.Contains(shown, want) {
				t.Fatalf("部分预先阻断且其余有失败结果缺少 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"2 个技能，2 处改动", "全部生效"} {
			if strings.Contains(shown, forbid) {
				t.Fatalf("部分预先阻断且其余有失败结果不应出现 %q：%v", forbid, v.Texts())
			}
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/alpha") && cl.Level == p.Direct
		}) ||
			!slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
				return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Level == p.Indexed
			}) {
			t.Fatalf("磁盘登记不符：%+v", recs.Claims)
		}
	})

	t.Run("没有预先阻断", func(t *testing.T) {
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

		shown := strings.Join(v.Texts(), " ")
		if !strings.Contains(shown, "批量调整已完成：2 个技能，2 处改动 全部生效。") {
			t.Fatalf("无预先阻断全部成功文案不符：%v", v.Texts())
		}
		if strings.Contains(shown, "需先处理") {
			t.Fatalf("无预先阻断不应出现需先处理：%v", v.Texts())
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"/alpha", "/beta"} {
			if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool { return strings.HasSuffix(string(cl.ID.Source), suffix) && cl.Level == p.Direct }) {
				t.Fatalf("%s 登记未更新为常驻：%+v", suffix, recs.Claims)
			}
		}
	})
}

func TestBatchS6SealReviewP2ExitIssueDisclosureAndRecovery(t *testing.T) {
	mustRead := func(t *testing.T, path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("GEMINI损坏_部分被拦显具体路径与原因_其余照常停用_修好重选完成且清旧提示", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "antigravity")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})

		rulePath := filepath.Join(l.Home, ".gemini/GEMINI.md")
		validRule := mustRead(t, rulePath)
		testkit.Write(t, rulePath, "<!-- kitmesh:skill-discovery:broken -->\n")
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Antigravity", "Antigravity 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		c := a.Model().ExposurePreview
		var exitIss *p.Issue
		for _, target := range c.Impact.Targets {
			if target.Work.ExitIssue != nil {
				exitIss = target.Work.ExitIssue
			}
		}
		if exitIss == nil || exitIss.Path != rulePath {
			t.Fatalf("应由后端通过 ExitIssue 指出 %s：%+v", rulePath, c.Impact.Targets)
		}
		previewText := strings.Join(v.Texts(), " ")
		for _, want := range []string{"将执行 1 个技能，1 处改动", "需先处理", exitIss.Path, exitIss.Reason} {
			if !strings.Contains(previewText, want) {
				t.Fatalf("确认前缺少 %q：%v", want, v.Texts())
			}
		}
		if strings.Contains(previewText, "停用撤回预检未通过") {
			t.Fatalf("不应保留笼统兜底提示：%v", v.Texts())
		}
		if got := strings.Count(previewText, exitIss.Reason); got != 1 {
			t.Fatalf("同一 ExitIssue 应只出现 1 次，实际=%d", got)
		}

		// 确认：alpha 正常停用，beta 保持按需；结果栏另写「另有 1 处需先处理，未改动」并含一致路径与原因。
		clickAll(t, v, "确认停用（1 个技能，1 处改动）")
		afterText := strings.Join(v.Texts(), " ")
		for _, want := range []string{"1 个技能，1 处改动", "成功 1 处", "另有 1 处需先处理，未改动", exitIss.Path, exitIss.Reason} {
			if !strings.Contains(afterText, want) {
				t.Fatalf("结果栏缺少 %q：%v", want, v.Texts())
			}
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/alpha") && cl.Level == p.Disabled
		}) ||
			!slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
				return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Level == p.Indexed
			}) {
			t.Fatalf("部分被拦后登记不符：%+v", recs.Claims)
		}

		// 按提示恢复 GEMINI.md 后重选，完成 beta 停用，旧提示消失。
		testkit.Write(t, rulePath, string(validRule))
		a.Rescan()
		clickAll(t, v, "批量调整", "alpha", "Antigravity", "Antigravity 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整", "确认停用")
		doneText := strings.Join(v.Texts(), " ")
		if !strings.Contains(doneText, "已停用") {
			t.Fatalf("修好文件后重选未完成停用：%v", v.Texts())
		}
		if strings.Contains(doneText, exitIss.Reason) || strings.Contains(doneText, "需先处理") {
			t.Fatalf("补完停用后旧提示未清除：%v", v.Texts())
		}
		recs, err = registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Level == p.Disabled
		}) {
			t.Fatalf("修好后重选 beta 未变为停用：%+v", recs.Claims)
		}
	})

	t.Run("catalog损坏_全部被拦无确认按钮且磁盘登记零写", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "antigravity")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})

		tablePath := filepath.Join(l.Home, ".gemini/config/skills/kitmesh-skill-index/catalog.tsv")
		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		testkit.Write(t, tablePath, "corrupt-header-without-tabs\n")
		a.Rescan()
		tableBefore := mustRead(t, tablePath)
		regBefore := mustRead(t, regPath)

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Antigravity", "Antigravity 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		c := a.Model().ExposurePreview
		if c == nil || len(c.Impact.Targets) == 0 {
			t.Fatalf("缺少停用预览目标：%+v", c)
		}
		var iss *p.Issue
		for _, target := range c.Impact.Targets {
			if target.Work.ExitIssue != nil {
				iss = target.Work.ExitIssue
				break
			}
		}
		if iss == nil || iss.Path != tablePath {
			t.Fatalf("catalog.tsv 损坏应通过 ExitIssue 指出 %s：%+v", tablePath, c.Impact.Targets)
		}
		shown := strings.Join(v.Texts(), " ")
		for _, want := range []string{"将执行 0 个技能，0 处改动", "需先处理", tablePath, iss.Reason} {
			if !strings.Contains(shown, want) {
				t.Fatalf("全部被拦预览缺少 %q：%v", want, v.Texts())
			}
		}
		for _, btn := range []string{"确认停用（2 个技能，2 处改动）", "确认停用（1 个技能，1 处改动）", "确认停用（0 个技能，0 处改动）", "确认批量调整（2 个技能，2 处改动）", "确认批量调整（1 个技能，1 处改动）", "确认批量调整（0 个技能，0 处改动）"} {
			if _, ok := v.AccessNamed(btn); ok {
				t.Fatalf("全部被拦不应出现确认按钮 %q", btn)
			}
		}
		if !bytes.Equal(mustRead(t, tablePath), tableBefore) || !bytes.Equal(mustRead(t, regPath), regBefore) {
			t.Fatal("全部被拦期间不应改写磁盘或登记")
		}
	})

	t.Run("预览后修好文件或换成另一处损坏_旧确认作废且零写", func(t *testing.T) {
		for _, mutation := range []string{"修好文件", "换另一处损坏"} {
			t.Run(mutation, func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "antigravity")
				installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
				a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})

				rulePath := filepath.Join(l.Home, ".gemini/GEMINI.md")
				tablePath := filepath.Join(l.Home, ".gemini/config/skills/kitmesh-skill-index/catalog.tsv")
				regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
				validRule := mustRead(t, rulePath)
				testkit.Write(t, rulePath, "<!-- kitmesh:skill-discovery:broken -->\n")
				a.Rescan()

				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()

				clickAll(t, v, "批量调整", "Antigravity", "Antigravity 默认目标")
				v.Key(0, ui.KeyEnd) // Disabled
				v.Key(0, ui.KeyEnter)
				v.Frame()
				clickAll(t, v, "预览本次批量调整")

				regBefore := mustRead(t, regPath)
				alphaEntry := filepath.Join(l.Home, ".gemini/config/skills/alpha/SKILL.md")
				alphaBefore := mustRead(t, alphaEntry)

				if mutation == "修好文件" {
					testkit.Write(t, rulePath, string(validRule))
				} else {
					testkit.Write(t, tablePath, "corrupt-header-without-tabs\n")
				}

				clickAll(t, v, "确认停用（1 个技能，1 处改动）")
				if c := a.Model().ExposurePreview; c == nil || !c.Stale {
					t.Fatalf("%s 后旧确认应作废：%+v", mutation, c)
				}
				if !strings.Contains(strings.Join(v.Texts(), " "), "上次确认已失效") {
					t.Fatalf("%s 后界面未显示失效提示：%v", mutation, v.Texts())
				}
				if !bytes.Equal(mustRead(t, regPath), regBefore) || !bytes.Equal(mustRead(t, alphaEntry), alphaBefore) {
					t.Fatalf("%s 后旧确认作废不应写入磁盘或登记", mutation)
				}
			})
		}
	})

	t.Run("索引目录0000权限_显实际路径与恢复权限提示_恢复权限重选停用成功", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "antigravity")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})

		indexDir := filepath.Join(l.Home, ".gemini/config/skills/kitmesh-skill-index")
		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		alphaEntry := filepath.Join(l.Home, ".gemini/config/skills/alpha/SKILL.md")
		betaEntry := filepath.Join(l.Home, ".gemini/config/skills/beta/SKILL.md")
		regBefore := mustRead(t, regPath)
		alphaBefore := mustRead(t, alphaEntry)
		betaBefore := mustRead(t, betaEntry)

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		if err := os.Chmod(indexDir, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(indexDir, 0o755) })

		clickAll(t, v, "批量调整", "Antigravity", "Antigravity 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		c := a.Model().ExposurePreview
		var iss *p.Issue
		for _, target := range c.Impact.Targets {
			if target.Work.ExitIssue != nil {
				iss = target.Work.ExitIssue
				break
			}
		}
		if iss == nil || !strings.HasPrefix(iss.Path, indexDir) {
			t.Fatalf("索引目录 0000 权限应通过 ExitIssue 指出 %s 下的位置：%+v", indexDir, c.Impact.Targets)
		}
		shown := strings.Join(v.Texts(), " ")
		for _, want := range []string{"将执行 0 个技能，0 处改动", "需先处理", iss.Path, "权限"} {
			if !strings.Contains(shown, want) {
				t.Fatalf("索引目录无权限预览缺少 %q：%v", want, v.Texts())
			}
		}
		if strings.Contains(shown, "恢复受管索引标记") {
			t.Fatalf("权限错误不应出现「恢复受管索引标记」：%v", v.Texts())
		}
		for _, btn := range []string{"确认停用（2 个技能，2 处改动）", "确认停用（1 个技能，1 处改动）", "确认停用（0 个技能，0 处改动）", "确认批量调整（2 个技能，2 处改动）", "确认批量调整（1 个技能，1 处改动）", "确认批量调整（0 个技能，0 处改动）"} {
			if _, ok := v.AccessNamed(btn); ok {
				t.Fatalf("全部因权限被拦不应出现确认按钮 %q", btn)
			}
		}
		if !bytes.Equal(mustRead(t, regPath), regBefore) || !bytes.Equal(mustRead(t, alphaEntry), alphaBefore) || !bytes.Equal(mustRead(t, betaEntry), betaBefore) {
			t.Fatal("权限被拦期间不应改写登记或入口")
		}

		// 只恢复权限后重选：停用成功，旧提示消失。
		if err := os.Chmod(indexDir, 0o755); err != nil {
			t.Fatal(err)
		}
		clickAll(t, v, "取消", "取消批选")
		clickAll(t, v, "批量调整", "Antigravity", "Antigravity 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整", "确认停用（2 个技能，2 处改动）")
		done := strings.Join(v.Texts(), " ")
		if !strings.Contains(done, "批量调整已完成：2 个技能，2 处改动 全部生效。") {
			t.Fatalf("恢复权限后重选停用未成功：%v", v.Texts())
		}
		if strings.Contains(done, iss.Reason) || strings.Contains(done, "需先处理") {
			t.Fatalf("停用成功后仍残留旧权限提示：%v", v.Texts())
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		for _, suffix := range []string{"/alpha", "/beta"} {
			if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
				return strings.HasSuffix(string(cl.ID.Source), suffix) && cl.Level == p.Disabled
			}) {
				t.Fatalf("恢复权限重选后 %s 未变为停用：%+v", suffix, recs.Claims)
			}
		}
	})
}

func TestBatchS6TransitionNoOverlapAndPunctuation(t *testing.T) {
	regionDiffPixels := func(a, b *image.RGBA, yMin, yMax int) int {
		bounds := a.Bounds()
		if yMax > bounds.Max.Y {
			yMax = bounds.Max.Y
		}
		diff := 0
		for y := yMin; y < yMax; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
					diff++
				}
			}
		}
		return diff
	}

	for _, dark := range []bool{false, true} {
		theme := "light"
		if dark {
			theme = "dark"
		}
		for _, partial := range []bool{false, true} {
			outcome := "success"
			if partial {
				outcome = "partial"
			}
			t.Run(theme+"_"+outcome+"_提交结束逐帧无旧确认叠字", func(t *testing.T) {
				l := testkit.New(t)
				testkit.SourceHosts(t, l, "codex")
				installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
				a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
				alphaEntryDir := filepath.Join(l.Home, ".codex/skills/alpha")

				state := newWindowState(a)
				v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
				defer v.Close()
				if dark {
					v.SetDark(true)
					v.Frame()
				}

				clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
				v.Advance(500 * time.Millisecond)

				if partial {
					if err := os.Chmod(alphaEntryDir, 0o500); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(alphaEntryDir, 0o755) })
				}
				if err := v.Click("确认批量调整（2 个技能，2 处改动）"); err != nil {
					t.Fatal(err)
				}
				if partial {
					if err := os.Chmod(alphaEntryDir, 0o755); err != nil {
						t.Fatal(err)
					}
				}

				// 捕获提交完成后的中间帧（16ms、32ms、64ms）并与稳定帧（500ms）比对。
				var midFrames []*image.RGBA
				for _, dt := range []time.Duration{16 * time.Millisecond, 16 * time.Millisecond, 32 * time.Millisecond} {
					v.Advance(dt)
					if strings.Contains(strings.Join(v.Texts(), " "), "核对本次批量调整") {
						t.Fatalf("%s/%s 中间帧同时出现旧确认标题与结果：%v", theme, outcome, v.Texts())
					}
					src := v.Image()
					cp := image.NewRGBA(src.Bounds())
					draw.Draw(cp, cp.Bounds(), src, src.Bounds().Min, draw.Src)
					midFrames = append(midFrames, cp)
				}
				v.Advance(500 * time.Millisecond)
				settled := v.Image()
				bannerRole := ui.RoleStatus
				bannerLabel := "批量调整已完成：2 个技能，2 处改动 全部生效。"
				if partial {
					bannerRole = ui.RoleAlert
					bannerLabel = "批量调整部分完成（2 个技能，2 处改动）"
				}
				banner, ok := v.AccessByRole(bannerRole, bannerLabel)
				if !ok {
					t.Fatalf("%s/%s 缺少结果栏标题 %q：%v", theme, outcome, bannerLabel, v.Texts())
				}
				// 检查结果栏文字区域在 16ms/32ms/64ms 中间帧与稳定帧逐像素一致，确保无旧确认面板淡出叠字。
				yMin := max(0, int(banner.Bounds.Y)-4)
				yMax := int(banner.Bounds.Y+banner.Bounds.H) + 4
				for i, mid := range midFrames {
					if diff := regionDiffPixels(mid, settled, yMin, yMax); diff > 0 {
						t.Fatalf("%s/%s 第 %d 个中间帧在结果栏区域(%d..%d)存在旧面板退出叠影（差异像素=%d）", theme, outcome, i+1, yMin, yMax, diff)
					}
				}
			})
		}
	}

	t.Run("跳过提示不出现重复句号", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		testkit.Write(t, filepath.Join(l.Home, ".codex/skills/alpha/foreign"), "user")
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()
		clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
		joined := strings.Join(v.Texts(), " ")
		if strings.Contains(joined, "。。") {
			t.Fatalf("跳过提示出现重复句号：%v", v.Texts())
		}
	})
}

func TestBatchS6UnchangedReasonAndMixedDisabledBatch(t *testing.T) {
	mustRead := func(t *testing.T, path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	t.Run("同批含未启用_真实停用_手改冲突三类核对数量与文案", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "gamma"), "gamma", map[p.Host]p.ExposureLevel{p.Claude: p.Direct})

		// 手改 gamma 的 Claude Code 入口，制造冲突；alpha 未在 Claude Code 启用；beta 真实停用。
		gammaEntry := filepath.Join(l.Home, ".claude/skills/gamma/SKILL.md")
		testkit.Write(t, gammaEntry, "---\nname: gamma\ndescription: gamma 技能\n---\n# gamma\n手动修改\n")
		gammaBefore := mustRead(t, gammaEntry)
		alphaCodex := filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md")
		alphaBefore := mustRead(t, alphaCodex)
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Claude Code", "Claude Code 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		shown := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"核对本次批量调整 · 将执行 1 个技能，1 处改动，跳过 1 个技能",
			"无需变化",
			"alpha（Claude Code）：该宿主尚未启用此技能，无需停用。",
			"已跳过 gamma · 本次选中的 Claude Code 均不改动",
			"beta · Claude Code",
		} {
			if !strings.Contains(shown, want) {
				t.Fatalf("三类混合批选预览缺少 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"已符合所选档位", "已跳过 alpha", "。。"} {
			if strings.Contains(shown, forbid) {
				t.Fatalf("三类混合批选预览不应出现 %q：%v", forbid, v.Texts())
			}
		}

		clickAll(t, v, "确认停用（1 个技能，1 处改动）")
		done := strings.Join(v.Texts(), " ")
		if !strings.Contains(done, "批量调整已完成：1 个技能，1 处改动 全部生效。") {
			t.Fatalf("确认后结果数量不符：%v", v.Texts())
		}
		if !bytes.Equal(mustRead(t, gammaEntry), gammaBefore) || !bytes.Equal(mustRead(t, alphaCodex), alphaBefore) {
			t.Fatal("手改冲突项 gamma 或未启用项 alpha 被改动")
		}
		recs, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(recs.Claims, func(cl p.Claim) bool {
			return strings.HasSuffix(string(cl.ID.Source), "/beta") && cl.Host == p.Claude && cl.Level == p.Disabled
		}) {
			t.Fatalf("beta 未变为停用：%+v", recs.Claims)
		}
	})

	t.Run("全批都未启用时无确认按钮且零写", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		regBefore := mustRead(t, regPath)

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Claude Code", "Claude Code 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		shown := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"核对本次批量调整 · 将执行 0 个技能，0 处改动",
			"无需变化",
			"该宿主尚未启用此技能，无需停用。",
		} {
			if !strings.Contains(shown, want) {
				t.Fatalf("全批未启用预览缺少 %q：%v", want, v.Texts())
			}
		}
		for _, forbid := range []string{"已跳过", "跳过 1 个技能", "跳过 2 个技能", "已符合所选档位", "。。"} {
			if strings.Contains(shown, forbid) {
				t.Fatalf("全批未启用预览不应出现 %q：%v", forbid, v.Texts())
			}
		}
		for _, btn := range []string{"确认停用（2 个技能，2 处改动）", "确认停用（1 个技能，1 处改动）", "确认停用（0 个技能，0 处改动）", "确认批量调整（2 个技能，2 处改动）", "确认批量调整（1 个技能，1 处改动）", "确认批量调整（0 个技能，0 处改动）"} {
			if _, ok := v.AccessNamed(btn); ok {
				t.Fatalf("全批未启用不应出现确认按钮 %q", btn)
			}
		}
		if !bytes.Equal(mustRead(t, regPath), regBefore) {
			t.Fatal("全批未启用期间不应改写登记")
		}
	})
}

func TestBatchS6Review13Fixes(t *testing.T) {
	t.Run("路径末尾省略号与英文句点原文不截断且无重复句号", func(t *testing.T) {
		for _, raw := range []string{"open /tmp/name.", "waiting...", "Access denied."} {
			got := joinSentences(raw, "请重选。")
			if !strings.Contains(got, raw) || strings.Contains(got, "。。") {
				t.Fatalf("joinSentences(%q) 破坏原文或出现重复句号：%q", raw, got)
			}
		}
		if got := joinSentences("该宿主尚未启用此技能，无需停用。", "请重选。"); got != "该宿主尚未启用此技能，无需停用。请重选。" {
			t.Fatalf("中文句号结尾拼接异常：%q", got)
		}

		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		bad := filepath.Join(l.Home, ".codex/skills/alpha/foreign...")
		testkit.Write(t, bad, "keep")
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()
		clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
		shown := strings.Join(v.Texts(), " ")
		if !strings.Contains(shown, bad) {
			t.Fatalf("冲突文件名 %q 被截断：%v", bad, v.Texts())
		}
		if strings.Contains(shown, "。。") {
			t.Fatalf("跳过提示出现重复句号：%v", v.Texts())
		}
	})

	t.Run("单项改档确认弹窗提交后首帧与后续帧无旧弹窗叠字", func(t *testing.T) {
		for _, dark := range []bool{false, true} {
			theme := "light"
			if dark {
				theme = "dark"
			}
			for _, fail := range []bool{false, true} {
				kind := "success"
				if fail {
					kind = "failure"
				}
				t.Run(theme+"_"+kind, func(t *testing.T) {
					l := testkit.New(t)
					testkit.SourceHosts(t, l, "codex")
					installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
					a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
					betaDir := filepath.Join(l.Home, ".codex/skills/beta")

					state := newWindowState(a)
					v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
					defer v.Close()
					v.SetDark(dark)
					v.Advance(time.Second)

					clickAll(t, v, "beta 档位 按需搜索", "常驻自动")
					v.Advance(500 * time.Millisecond)

					if fail {
						if err := os.Chmod(betaDir, 0o500); err != nil {
							t.Fatal(err)
						}
						t.Cleanup(func() { _ = os.Chmod(betaDir, 0o755) })
					}
					if err := v.Click("确认更改"); err != nil {
						t.Fatal(err)
					}
					if fail {
						if err := os.Chmod(betaDir, 0o755); err != nil {
							t.Fatal(err)
						}
						// 失败分支弹窗切为错误视图，点击关闭回到行内结果后再检首帧无旧弹窗叠影。
						if _, ok := v.AccessNamed("关闭"); ok {
							if err := v.Click("关闭"); err != nil {
								t.Fatal(err)
							}
						}
					}

					var midFrames []*image.RGBA
					for _, dt := range []time.Duration{16 * time.Millisecond, 16 * time.Millisecond, 32 * time.Millisecond} {
						v.Advance(dt)
						src := v.Image()
						cp := image.NewRGBA(src.Bounds())
						copy(cp.Pix, src.Pix)
						midFrames = append(midFrames, cp)
					}
					v.Advance(time.Second)
					settled := v.Image()

					// 检查列表结果区域（y >= 120）在首帧与后续帧均与稳定帧一致，无旧弹窗淡出叠影。
					yOff := 860 * 4 * 120
					for i, mid := range midFrames {
						if !bytes.Equal(mid.Pix[yOff:], settled.Pix[yOff:]) {
							t.Fatalf("%s/%s 第 %d 个中间帧存在旧改档弹窗淡出叠影", theme, kind, i+1)
						}
					}
				})
			}
		}
	})

	t.Run("同一技能多AI不同无需变化原因按原因归属宿主", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
		levels := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed, p.Antigravity: p.Direct}
		installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", levels)
		a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", levels)
		testkit.Write(t, filepath.Join(l.Home, ".codex/skills/alpha/foreign"), "keep")
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 同批：Codex(按需->alpha冲突,beta不变), Pi(按需->不变), Antigravity(按需->实际执行2处), Claude Code(停用->未启用不变)。
		clickAll(t, v, "批量调整", "Codex", "Pi", "Antigravity", "Claude Code", "Claude Code 默认目标")
		v.Key(0, ui.KeyEnd) // Disabled
		v.Key(0, ui.KeyEnter)
		v.Frame()
		clickAll(t, v, "预览本次批量调整")

		shown := strings.Join(v.Texts(), " ")
		for _, want := range []string{
			"核对本次批量调整 · 将执行 2 个技能，2 处改动",
			"alpha（Pi）：登记和入口已符合所选档位，无需再次执行。",
			"alpha（Claude Code）：该宿主尚未启用此技能，无需停用。",
			"已跳过 alpha · 本次选中的 Codex 均不改动",
		} {
			if !strings.Contains(shown, want) {
				t.Fatalf("多 AI 不同无需变化原因归属不清，缺少 %q：%v", want, v.Texts())
			}
		}
		if strings.Contains(shown, "alpha（Pi · Claude Code）") || strings.Contains(shown, "alpha（Claude Code · Pi）") {
			t.Fatalf("不同无需变化原因不应合并成同一宿主组：%v", v.Texts())
		}

		clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
		if !strings.Contains(strings.Join(v.Texts(), " "), "批量调整已完成：2 个技能，2 处改动 全部生效。") {
			t.Fatalf("确认后结果计数异常：%v", v.Texts())
		}
	})
}
