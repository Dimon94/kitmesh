//go:build !windows

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestBatchS6ReviewP1ScopeChangeInvalidatesPreview(t *testing.T) {
	for _, kind := range []string{"search", "scope", "filter", "rescan"} {
		t.Run(kind, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "pi")
			installSingleSkill(t, l, filepath.Join(l.Home, "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Indexed})
			a := installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.ManualOnly})
			regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
			regBefore, err := os.ReadFile(regPath)
			if err != nil {
				t.Fatal(err)
			}

			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()

			clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
			label := "确认批量调整（2 个技能，2 处改动）"
			if _, ok := v.AccessNamed(label); !ok {
				t.Fatalf("未进入 2 技能批确认：%v", v.Texts())
			}

			switch kind {
			case "search":
				clickAll(t, v, "搜索 2 个技能")
				v.Type("alpha")
				v.Advance(time.Second)
			case "scope":
				clickAll(t, v, "范围：个人", "全部项目 · 0 个技能")
				v.Advance(time.Second)
			case "filter":
				clickAll(t, v, "筛选", "状态", "按需搜索")
				v.Key(0, ui.KeyEscape)
				v.Advance(time.Second)
			case "rescan":
				if err := os.RemoveAll(filepath.Join(l.Home, "beta")); err != nil {
					t.Fatal(err)
				}
				a.Rescan()
				v.Advance(time.Second)
			}

			if _, ok := v.AccessNamed(label); ok {
				t.Fatalf("%s 改变可见范围后旧确认按钮 %q 仍可点击：%v", kind, label, v.Texts())
			}
			if c := a.Model().ExposurePreview; c != nil && c.ID != 0 {
				t.Fatalf("%s 改变可见范围后后端旧预览未撤销：%+v", kind, c)
			}
			if got, _ := os.ReadFile(regPath); !bytes.Equal(got, regBefore) {
				t.Fatalf("%s 改变可见范围后不应写登记", kind)
			}
		})
	}
}

func TestBatchS6ReviewP1SingleExitOwnershipCancelAndConfirm(t *testing.T) {
	for _, action := range []string{"cancel", "confirm"} {
		t.Run(action, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "pi")
			levels := map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Indexed}
			installSingleSkill(t, l, filepath.Join(l.Home, "alpha"), "alpha", levels)
			a := installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", levels)
			regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
			regBefore, _ := os.ReadFile(regPath)

			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()

			// 只留 alpha 单项停用 Codex。
			clickAll(t, v, "批量调整", "Codex", "beta", "Codex 默认目标")
			v.Key(0, ui.KeyEnd) // Disabled
			v.Key(0, ui.KeyEnter)
			v.Frame()
			clickAll(t, v, "预览本次批量调整")

			if action == "cancel" {
				// 取消批选或取消预览必须彻底撤销该确认，不得残留「确认停用」。
				if _, ok := v.AccessNamed("取消批选"); ok {
					clickAll(t, v, "取消批选")
				} else {
					clickAll(t, v, "取消")
				}
				if _, ok := v.AccessNamed("确认停用"); ok {
					t.Fatalf("取消批选后不应残留「确认停用」：%v", v.Texts())
				}
				if a.Model().ExposurePreview != nil {
					t.Fatalf("取消批选后旧退出预览未撤销：%+v", a.Model().ExposurePreview)
				}
				if got, _ := os.ReadFile(regPath); !bytes.Equal(got, regBefore) {
					t.Fatal("取消批选后不应写登记")
				}
				return
			}

			clickAll(t, v, "确认停用")
			if state.batch.active.Peek() {
				t.Fatalf("单项停用确认完成后批选模式未退出：%v", v.Texts())
			}
			recs, err := registry.New(l).Load()
			if err != nil {
				t.Fatal(err)
			}
			var alphaCodex p.ExposureLevel
			for _, cl := range recs.Claims {
				if filepath.Base(string(cl.ID.Source)) == "alpha" && cl.Host == p.Codex {
					alphaCodex = cl.Level
				}
			}
			if alphaCodex != p.Disabled {
				t.Fatalf("alpha · Codex 未落盘停用：got=%s", alphaCodex)
			}
			if _, err := os.Stat(filepath.Join(l.Home, ".codex/skills/alpha")); !os.IsNotExist(err) {
				t.Fatalf("alpha · Codex 磁盘入口仍在：%v", err)
			}
		})
	}
}

func TestBatchS6ReviewP2StaleSecondBatchClearsPreviousSuccess(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	levels := map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Indexed}
	installSingleSkill(t, l, filepath.Join(l.Home, "alpha"), "alpha", levels)
	a := installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", levels)

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// 第一批成功：显示「全部生效」。
	clickAll(t, v, "批量调整", "Codex", "预览本次批量调整", "确认批量调整（2 个技能，2 处改动）")
	if !has("全部生效") {
		t.Fatalf("第一批成功后未显示全部生效：%v", v.Texts())
	}

	// 开始第二批：旧批「全部生效」必须清掉；手改导致第二批失效和重查后也不能再显示第一批「全部生效」。
	clickAll(t, v, "批量调整", "Pi", "Pi 默认目标")
	v.Key(0, ui.KeyEnd)
	v.Key(0, ui.KeyEnter)
	v.Frame()
	if has("全部生效") {
		t.Fatalf("开启第二批时应清掉上一批「全部生效」：%v", v.Texts())
	}
	clickAll(t, v, "预览本次批量调整")
	piAlpha := filepath.Join(l.Home, ".pi/agent/skills/alpha/SKILL.md")
	testkit.Write(t, piAlpha, "edited\n")
	clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
	if has("全部生效") {
		t.Fatalf("第二批失效后不应仍显示上一批「全部生效」：%v", v.Texts())
	}
	clickAll(t, v, "重新检查")
	if has("全部生效") {
		t.Fatalf("第二批重新检查后不应仍显示上一批「全部生效」：%v", v.Texts())
	}
}

func TestBatchS6ReviewP2NoopHostNotCountedAsSkippedSkill(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	levels := map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Indexed}
	installSingleSkill(t, l, filepath.Join(l.Home, "alpha"), "alpha", levels)
	a := installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", levels)

	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	defer v.Close()
	has := func(sub string) bool { return strings.Contains(strings.Join(v.Texts(), " "), sub) }

	// Codex 从常驻改为按需，Pi 已是按需（无需变化）。
	clickAll(t, v, "批量调整", "Codex", "Pi", "预览本次批量调整")
	joined := strings.Join(v.Texts(), " ")
	if !strings.Contains(joined, "核对本次批量调整 · 将执行 2 个技能，2 处改动") {
		t.Fatalf("标题计数有误：%v", v.Texts())
	}
	for _, forbid := range []string{"跳过 2 个技能", "已跳过 alpha", "已跳过 beta", "请先检查改动再单独处理"} {
		if strings.Contains(joined, forbid) {
			t.Fatalf("仅部分 AI 已符合目标时不得写成整个技能跳过或要求检查改动（%q）：%v", forbid, v.Texts())
		}
	}
	if !has("无需变化") {
		t.Fatalf("已符合目标的 AI 应写明「无需变化」：%v", v.Texts())
	}

	clickAll(t, v, "确认批量调整（2 个技能，2 处改动）")
	recs, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, cl := range recs.Claims {
		if cl.Level != p.Indexed {
			t.Fatalf("确认后 Codex 与 Pi 均应为按需搜索：%+v", cl)
		}
	}
}

func TestBatchS6ReviewRealPreviewThreeConfirmationPaths(t *testing.T) {
	// 走真实 PreviewExposurePlan 流程验证单项确认、共享确认与批量确认均展示 PreservedIndexRows 且无冲突指引文案。
	t.Run("单项确认与批量确认", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		installSingleSkill(t, l, filepath.Join(l.Home, "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()
		tablePath := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")

		// 1. 单项确认：beta 改为按需（真实预览流程，无冲突指引文案；若后端下发 PreservedIndexRows 则必展示）。
		clickAll(t, v, "beta 档位 常驻自动", "按需搜索")
		if c := a.Model().ExposurePreview; c != nil && len(c.Impact.PreservedIndexRows) > 0 {
			if !strings.Contains(strings.Join(v.Texts(), " "), tablePath+"：保留 alpha") {
				t.Fatalf("真实单项确认未展示保留索引行：%v", v.Texts())
			}
		}
		clickAll(t, v, "取消")

		// 2. 批量确认：alpha+beta 同时切按需（alpha 无需变化，beta 改档），真实展示保留 alpha 索引行。
		clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
		if !strings.Contains(strings.Join(v.Texts(), " "), tablePath+"：保留 alpha") {
			t.Fatalf("真实批量确认未展示保留索引行：%v", v.Texts())
		}
		clickAll(t, v, "取消", "取消批选")
	})

	t.Run("共享确认", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "pi")
		installSingleSkill(t, l, filepath.Join(l.Home, "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		a := installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		shared := filepath.Join(l.Home, ".agents/skills/beta")
		if err := os.MkdirAll(filepath.Dir(shared), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(l.Home, "beta"), shared); err != nil {
			t.Fatal(err)
		}
		a.Rescan()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()
		tablePath := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")

		clickAll(t, v, "展开 beta", "beta · Codex 档位 常驻自动", "按需搜索")
		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, "共享入口仍可读") {
			t.Fatalf("真实共享确认缺少共享说明：%v", v.Texts())
		}
		if c := a.Model().ExposurePreview; c != nil && len(c.Impact.PreservedIndexRows) > 0 {
			if !strings.Contains(joined, tablePath+"：保留 alpha") {
				t.Fatalf("真实共享确认未展示保留索引行：%v", v.Texts())
			}
		}
		clickAll(t, v, "取消")
	})
}

func TestBatchS6ReviewAsyncRepeatEnterClickCancelAndLateInterleaving(t *testing.T) {
	t.Run("重复Enter点击确认与取消只执行一次", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "pi")
		installSingleSkill(t, l, filepath.Join(l.Home, "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
		installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

		posted := make(chan func(), 16)
		a := app.OpenWithPost(l, func(fn func()) { posted <- fn })
		defer a.TerminateInFlight()
		(<-posted)()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
		label := "确认批量调整（2 个技能，2 处改动）"
		if err := v.Focus(label); err != nil {
			t.Fatal(err)
		}
		// 连续两次 Enter + 再次点击确认 + 点击取消，均不得触发第二次执行。
		v.Key(0, ui.KeyEnter)
		v.Frame()
		v.Key(0, ui.KeyEnter)
		v.Frame()
		_ = v.Click(label)
		_ = v.Click("取消")
		v.Advance(time.Second)

		select {
		case fn := <-posted:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("未收到批处理完成回调")
		}
		v.Advance(time.Second)
		if len(posted) != 0 {
			t.Fatalf("重复 Enter/点击触发了额外回调：remaining=%d", len(posted))
		}
		if rep := a.Model().ExposureReport; rep == nil || len(rep.Outcomes) != 2 || rep.Err != nil {
			t.Fatalf("异步单次执行结果异常：%+v", rep)
		}
	})

	t.Run("迟到异步刷新与旧批结果不覆盖新预览也不提交旧选择", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "pi")
		installSingleSkill(t, l, filepath.Join(l.Home, "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Direct})
		installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Direct})
		regPath := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
		regBefore, _ := os.ReadFile(regPath)

		posted := make(chan func(), 16)
		a := app.OpenWithPost(l, func(fn func()) { posted <- fn })
		defer a.TerminateInFlight()
		(<-posted)()

		state := newWindowState(a)
		v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
		defer v.Close()

		// 1. 预览期间触发异步重扫：旧预览不会自动提交旧选择，零写入。
		clickAll(t, v, "批量调整", "Codex", "预览本次批量调整")
		a.Rescan()
		select {
		case fn := <-posted:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("未收到异步重扫回调")
		}
		v.Advance(time.Second)
		if got, _ := os.ReadFile(regPath); !bytes.Equal(got, regBefore) {
			t.Fatal("迟到重扫刷新意外提交了旧选择")
		}

		// 2. 第一批执行中，在回调暂扣期间实际生成第二批预览，再投递第一批结果：第二批身份与确认 ID 不变且不显示第一批「全部生效」。
		clickAll(t, v, "预览本次批量调整")
		if err := v.Click("确认批量调整（2 个技能，2 处改动）"); err != nil {
			t.Fatal(err)
		}
		v.Frame()
		firstOrigin := state.batch.currentOrigin.Peek()
		var firstDone func()
		select {
		case firstDone = <-posted:
		case <-time.After(3 * time.Second):
			t.Fatal("未收到第一批完成回调")
		}
		// 暂扣第一批回调，开启第二批并真正生成 Pi 的新预览。
		vis, _ := visibleManagedPersonal(a.Model(), state)
		state.batch.enter(vis)
		v.Frame()
		clickAll(t, v, "Pi", "预览本次批量调整")
		batch2Origin := state.batch.currentOrigin.Peek()
		batch2Preview := a.Model().ExposurePreview
		if batch2Origin == "" || batch2Origin == firstOrigin || batch2Preview == nil || batch2Preview.ID == 0 || batch2Preview.Origin != batch2Origin {
			t.Fatalf("未生成独立的第二批预览：first=%q batch2=%q preview=%+v", firstOrigin, batch2Origin, batch2Preview)
		}
		batch2ID := batch2Preview.ID

		// 投递迟到的第一批结果：不得关闭第二批、不得覆盖第二批身份与确认 ID、不得显示第一批「全部生效」。
		firstDone()
		v.Advance(time.Second)
		if !state.batch.active.Peek() {
			t.Fatalf("迟到的第一批结果(%s)不应关闭已开启的第二批(%s)", firstOrigin, batch2Origin)
		}
		if got := state.batch.currentOrigin.Peek(); got != batch2Origin {
			t.Fatalf("迟到的第一批结果覆盖了第二批身份：got=%q want=%q", got, batch2Origin)
		}
		if cur := a.Model().ExposurePreview; cur == nil || cur.Origin != batch2Origin || cur.ID != batch2ID {
			t.Fatalf("迟到的第一批结果覆盖了第二批预览：got=%+v wantOrigin=%q wantID=%d", cur, batch2Origin, batch2ID)
		}
		if strings.Contains(strings.Join(v.Texts(), " "), "全部生效") {
			t.Fatalf("迟到的第一批结果不应在第二批中显示「全部生效」：%v", v.Texts())
		}
		clickAll(t, v, "取消", "取消批选")
	})
}
