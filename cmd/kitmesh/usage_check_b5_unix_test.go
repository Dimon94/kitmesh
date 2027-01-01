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

func TestUsageB5BatchLoading(t *testing.T) {
	l, _ := setupBatchS6Fixture(t)
	posted := make(chan func(), 8)
	a := app.OpenWithPost(l, func(f func()) { posted <- f })
	defer a.TerminateInFlight()
	state := newWindowState(a)
	v := ui.NewTester(func() { batchEntryBar(a, state) }, 860, 640)
	defer v.Close()
	if _, ok := v.AccessNamed("批量调整"); ok || a.Model().Loaded {
		t.Fatal("首次加载不应显示批量调整")
	}
	for !a.Model().Loaded {
		(<-posted)()
	}
	v.Frame()
	before, ok := v.AccessNamed("批量调整")
	if !ok || before.Disabled {
		t.Fatal(v.Texts())
	}
	a.Rescan()
	v.Frame()
	during, ok := v.AccessNamed("批量调整")
	if !a.Model().Loading || !ok || !during.Disabled || during.Bounds != before.Bounds {
		t.Errorf("刷新应原位禁用批量调整，刷新前 %v，刷新中 %v", before.Bounds, during.Bounds)
	}
	for a.Model().Loading {
		(<-posted)()
	}
}

func TestUsageB5Feedback(t *testing.T) {
	for _, scenario := range []string{"改档和全停", "解除管理", "重新接管", "目录受限", "父目录受限", "链接目标上级受限", "使用检查"} {
		t.Run(scenario, func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			sourceHostsWithGitCmd(t, l, "codex", "claude")
			var a *app.App
			if scenario == "解除管理" || scenario == "重新接管" {
				seedUsageAlpha(t, l)
				a = app.Open(l)
			} else {
				a = installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			}
			project := filepath.Join(l.Home, "Atlas")
			if scenario == "使用检查" {
				testkit.Write(t, filepath.Join(project, ".claude/skills/demo/SKILL.md"), "---\nname: demo\ndescription: 示例\n---\n")
				testkit.Repository(t, project, "")
				if err := a.AddProject(project); err != nil {
					t.Fatal(err)
				}
				a.SelectScope(app.Personal)
				a.Search("alph")
			}
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			require := func(parts ...string) {
				t.Helper()
				for _, part := range parts {
					if !strings.Contains(strings.Join(v.Texts(), " "), part) {
						t.Fatalf("缺少 %q：%v", part, v.Texts())
					}
				}
			}
			switch scenario {
			case "改档和全停":
				clickAll(t, v, "alpha 档位 常驻自动", "仅手动", "确认更改")
				require("用法统计按已核实的入口计算；有技能无法核实时，沿用上次记录。", "之前启动的会话和近 30 天历史仍按原用法计算；重复刷新不多计。", "新会话调用尚未验证")
				clickAll(t, v, "更多 alpha", "全部停用", "确认停用")
				require("仍保留在列表中；以后可直接从这里恢复用法。")
				if _, ok := v.AccessNamed("使用位置　alpha · Codex"); !ok {
					t.Fatal(v.Texts())
				}
			case "解除管理", "重新接管":
				clickAll(t, v, "交给 KitMesh 接管", "Codex", "确认接管并启用", "更多 alpha", "移除", "确认解除管理")
				require("已解除 alpha 的管理 · 原文件已保留在 "+filepath.Join(l.Home, "alpha"), "这是最后一个已管理技能。现在没有由 KitMesh 管理的技能。", "之前的启动和近 30 天历史仍按当时用法计算，不会被清除。")
				if scenario == "解除管理" {
					clickAll(t, v, "知道了")
					if v.HasText("已解除 alpha") || len(a.Model().Records.Managed) != 0 {
						t.Fatal(v.Texts())
					}
				}
				clickAll(t, v, "交给 KitMesh 接管", "Codex", "确认接管并启用")
				if len(a.Model().Records.Managed) != 1 || v.HasText("已解除 alpha") || v.HasText("现在没有由 KitMesh 管理的技能") {
					t.Fatal(v.Texts())
				}
			case "目录受限", "父目录受限", "链接目标上级受限":
				dir := filepath.Join(l.Home, ".codex", "skills")
				locked := dir
				switch scenario {
				case "父目录受限":
					locked = filepath.Dir(dir)
				case "链接目标上级受限":
					locked = filepath.Join(l.Home, "private")
					target := filepath.Join(locked, "inner")
					if err := os.Mkdir(locked, 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(dir, target); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, dir); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Chmod(locked, 0); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(locked, 0755)
				a.Rescan()
				v.Frame()
				const title = "个人技能目录读取受限"
				detail := dir + "　" + a.Model().Issues[0].Detail()
				if strings.Count(strings.Join(v.Texts(), " "), detail) != 1 {
					t.Errorf("受限目录应只列一次：%v", v.Texts())
				}
				require(title, detail, "无法核实入口的 AI 沿用上次用法记录，其他 AI 单独计算。", "恢复该目录及其上级目录的读取权限后，点右侧「重新检查」刷新当前状态。")
				if err := os.Chmod(locked, 0755); err != nil {
					t.Fatal(err)
				}
				clickAll(t, v, "重新检查")
				m := a.Model()
				if v.HasExactText(title) || m.Outcome != p.Complete || len(m.Issues) != 0 || len(m.Records.Managed) != 1 {
					t.Fatal(v.Texts(), m.Issues)
				}
			case "使用检查":
				clickAll(t, v, "展开 alpha", "alpha · Codex 档位 常驻自动", "仅手动", "确认更改", "使用位置　alpha · Codex")
				require("使用检查", "仅个人范围")
				if a.Model().Inspection.Report.Scope != (p.SurfaceScope{Host: p.Codex}) {
					t.Fatal(v.Texts())
				}
				choose := func(label string, key ui.Key) {
					t.Helper()
					clickAll(t, v, label)
					v.Key(0, key)
					v.Key(0, ui.KeyEnter)
					v.Advance(time.Second)
				}
				choose("选择 AI 宿主", ui.KeyHome)
				if a.Model().Inspection.Report.Scope.Host != p.Claude {
					t.Fatal(v.Texts())
				}
				choose("选择 AI 宿主", ui.KeyDown)
				choose("选择检查范围", ui.KeyDown)
				inspection := a.Model().Inspection
				if string(inspection.Report.Scope.Workspace) != project || inspection.Report.Scope.Host != p.Codex {
					t.Fatal(v.Texts())
				}
				choose("选择检查范围", ui.KeyHome)
				inspection = a.Model().Inspection
				clickAll(t, v, "复制命令")
				if inspection.Report.Scope.Workspace != "" || v.Clipboard() != "$alpha" || v.Clipboard() != inspection.Detail.Command {
					t.Fatal(v.Clipboard(), v.Texts())
				}
				clickAll(t, v, "关闭")
				if _, ok := v.AccessNamed("收起 alpha"); !ok || a.Model().Query != "alph" || a.Model().Inspection != nil {
					t.Fatal(v.Texts())
				}
			}
		})
	}
}

func TestUsageB5History(t *testing.T) {
	for _, scenario := range []string{"同宿主入口缺失", "历史损坏改档", "历史损坏解除最后一项"} {
		t.Run(scenario, func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			testkit.SourceHosts(t, l, "codex")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			history := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
			missing := scenario == "同宿主入口缺失"
			if missing {
				a = installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
				a.Rescan()
				if err := os.Rename(filepath.Join(l.Home, ".codex", "skills", "beta"), filepath.Join(l.Home, "moved")); err != nil {
					t.Fatal(err)
				}
			} else {
				testkit.Write(t, history, "broken-history")
			}
			before, err := os.ReadFile(history)
			if err != nil || len(before) == 0 {
				t.Fatal(err)
			}
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
			defer v.Close()
			if scenario == "历史损坏解除最后一项" {
				clickAll(t, v, "更多 alpha", "移除", "确认解除管理")
				if len(a.Model().Records.Managed) != 0 || !v.HasText("已解除 alpha 的管理") {
					t.Fatal(v.Texts())
				}
			} else {
				clickAll(t, v, "alpha 档位 常驻自动", "仅手动", "确认更改")
				if !v.HasText("alpha · Codex 已改为仅手动。") {
					t.Fatal(v.Texts())
				}
			}
			after, err := os.ReadFile(history)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("用法历史被改写", err)
			}
			if v.HasText("已清空当前用法") || v.HasText("当前用法已按实际入口更新") {
				t.Error(v.Texts())
			}
			load := a.Model().Load
			if missing {
				if load.Err != nil || !v.HasText("有技能无法核实时，沿用上次记录。") {
					t.Fatal(v.Texts())
				}
			} else if load.Err == nil || !v.HasText("用法统计未能更新") || !v.HasText(load.Err.Error()) || v.HasText("broken-history") {
				t.Fatal(v.Texts())
			}
		})
	}
}

func TestUsageB5InvalidMapping(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	testkit.SourceHosts(t, l, "codex")
	path := p.CanonicalPath(filepath.Join(l.Home, ".codex", "skills", "copy"))
	testkit.Write(t, filepath.Join(string(path), "SKILL.md"), "---\nname: copy\ndescription: 示例\n---\n")
	r := registry.New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(registry.AddMapping(path, p.SkillID{Source: "github.com/demo/missing"})); err != nil {
		t.Fatal(err)
	}
	a := app.Open(l)
	m := a.Model()
	if m.Outcome != p.Complete || len(m.Issues) != 1 || m.Catalog.Mappings[path].State != p.Invalid {
		t.Fatal(m.Issues, m.Catalog.Mappings)
	}
	v := exposureView(a)
	defer v.Close()
	if v.HasText("恢复目录读取权限") || v.HasText("个人技能目录读取受限") || !v.HasText(m.Issues[0].Detail()) {
		t.Fatal(v.Texts())
	}
}

func TestUsageB5Reinstall(t *testing.T) {
	for _, name := range []string{"alpha", "beta"} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			testkit.SourceHosts(t, l, "codex")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 594)
			defer v.Close()
			clickAll(t, v, "更多 alpha", "移除", "确认解除管理")
			a.Rescan()
			v.Advance(time.Second)
			if !v.HasText("现在没有由 KitMesh 管理的技能") {
				t.Fatal(v.Texts())
			}
			dir := filepath.Join(l.Home, name)
			if name == "beta" {
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: beta\ndescription: demo\n---\n")
			}
			a.PreviewSource(dir)
			a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			a.ConfirmInstall(a.Model().Preview.Review.ID)
			a.CancelPreview()
			v.Advance(time.Second)

			if len(a.Model().Records.Managed) != 1 {
				t.Fatal("安装失败", v.Texts())
			}
			if v.HasText("现在没有由 KitMesh 管理的技能") || v.HasText("已解除 alpha") != (name == "beta") {
				t.Error(v.Texts())
			}
		})
	}
}

func TestUsageB5Queue(t *testing.T) {
	for _, scenario := range []string{"先坏后好", "先好后坏"} {
		t.Run(scenario, func(t *testing.T) {
			recoverHistory := scenario == "先坏后好"
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			testkit.SourceHosts(t, l, "codex")
			alphaDir := filepath.Join(l.Home, "kit", "alpha")
			betaDir := filepath.Join(l.Home, "kit", "beta")
			installSingleSkill(t, l, alphaDir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			installSingleSkill(t, l, betaDir, "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})

			history := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
			good, err := os.ReadFile(history)
			if err != nil {
				t.Fatal(err)
			}
			if recoverHistory {
				testkit.Write(t, history, "damaged")
			}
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

			if (a.Model().Load.Err != nil) != recoverHistory {
				t.Fatal(a.Model().Load.Err)
			}
			if recoverHistory {
				testkit.Write(t, history, string(good))
			} else {
				testkit.Write(t, history, "damaged")
			}
			clickAll(t, v, "alpha 档位 常驻自动", "仅手动", "确认更改")
			first := next()
			clickAll(t, v, "beta 档位 常驻自动", "仅手动", "确认更改")
			second := next()
			first()
			v.Frame()
			second()
			v.Advance(time.Second)
			for _, name := range []string{"alpha", "beta"} {
				if !v.HasText(name + " · Codex 已改为仅手动。") {
					t.Fatal(v.Texts())
				}
			}
			err = a.Model().Load.Err
			text := strings.Join(v.Texts(), " ")
			if recoverHistory {
				if err != nil || strings.Contains(text, "用法统计未能更新") || strings.Count(text, "用法统计按已核实的入口计算") != 2 {
					t.Fatal(err, text)
				}
			} else if err == nil || strings.Contains(text, "用法统计按已核实的入口计算") || strings.Count(text, "用法统计未能更新") != 1 || strings.Count(text, err.Error()) != 1 {
				t.Fatal(err, text)
			}
		})
	}
}

func TestUsageB5RestrictedWithBrokenHistory(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	testkit.SourceHosts(t, l, "codex")
	installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	app.Open(l)
	history := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
	good, err := os.ReadFile(history)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(l.Home, ".codex", "skills")
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0755)
	testkit.Write(t, history, "bad")
	a := app.Open(l)
	v := exposureView(a)
	defer v.Close()
	m := a.Model()
	if m.Load.Err == nil || len(m.Issues) != 1 || !v.HasText("用法统计未能更新。"+m.Load.Err.Error()) || v.HasText("沿用上次用法记录") {
		t.Fatal(v.Texts())
	}
	if !v.HasExactText("个人技能目录读取受限") || !v.HasExactText(root+"　"+m.Issues[0].Detail()) || !v.HasText("恢复该目录及其上级目录的读取权限后") {
		t.Fatal(v.Texts())
	}
	if button, ok := v.AccessNamed("重新检查"); !ok || button.Disabled {
		t.Fatal(v.Texts())
	}

	if err := os.Chmod(root, 0755); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, history, string(good))
	clickAll(t, v, "重新检查")
	m = a.Model()
	if m.Load.Err != nil || m.Outcome != p.Complete || len(m.Issues) != 0 || v.HasText("用法统计未能更新") || v.HasText("个人技能目录读取受限") {
		t.Fatal(v.Texts(), m.Load.Err, m.Issues)
	}
}

func TestUsageB5HistoryRescan(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	testkit.SourceHosts(t, l, "codex")
	installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	app.Open(l)
	history := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
	read := func() []byte {
		t.Helper()
		data, err := os.ReadFile(history)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	good := read()
	const damaged = "broken-history"
	testkit.Write(t, history, damaged)
	posts := make(chan func(), 8)
	a := app.OpenWithPost(l, func(f func()) { posts <- f })
	defer a.TerminateInFlight()
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 594)
	defer v.Close()
	finish := func() {
		t.Helper()
		if !a.Model().Loading {
			t.Fatal("未开始扫描", v.Texts())
		}
		for a.Model().Loading {
			select {
			case f := <-posts:
				f()
			case <-time.After(5 * time.Second):
				t.Fatal("等待扫描结果超时")
			}
		}
		v.Advance(time.Second)
	}
	finish()
	for i := 0; i < 2; i++ {
		if i == 1 {
			v.Key(ui.Cmd, ui.KeyR)
			finish()
		}
		if a.Model().Load.Err == nil || !v.HasText("用法统计未能更新。用法历史 "+history+" 格式错误。请修复后重新扫描。") || string(read()) != damaged {
			t.Fatal(v.Texts())
		}
	}
	testkit.Write(t, history, string(good))
	for i := 0; i < 2; i++ {
		v.Key(ui.Cmd, ui.KeyR)
		finish()
		if a.Model().Load.Err != nil || v.HasText("用法统计未能更新") || !bytes.Equal(good, read()) {
			t.Fatal("恢复后历史或提示不符", i, v.Texts())
		}
	}
}

func TestUsageB5HistoryExitViewport(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	testkit.SourceHosts(t, l, "codex")
	l.ConfigDir = filepath.Join(l.ConfigDir, strings.Repeat("long-history-path-", 6))
	installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	app.Open(l)
	history := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json")
	if err := os.Chmod(history, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(history, 0600)
	_, readErr := os.ReadFile(history)
	if readErr == nil {
		t.Fatal("未触发历史读取失败")
	}
	a := app.Open(l)
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 594)
	defer v.Close()
	clickAll(t, v, "beta · Codex")
	policy := filepath.Join(l.Home, ".codex", "skills", "beta", "agents")
	if err := os.Chmod(policy, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(policy, 0755)
	clickAll(t, v, "确认停用")
	if !v.HasText("用法统计未能更新。无法读取用法历史 " + history + "。请检查文件和读取权限，修复后重新扫描。系统原文：" + readErr.Error()) {
		t.Fatal(v.Texts())
	}
	for _, label := range []string{"关闭", "重新检查"} {
		r, ok := v.Find(label)
		t.Logf("%s %+v", label, r)
		if !ok || r.Y < 0 || r.Y+r.H > 594 || r.H <= 0 || r.X < 0 || r.X+r.W > 860 || r.W <= 0 {
			t.Errorf("%s 不在首屏：%+v", label, r)
		}
	}
}

func TestUsageB5DirectoryDisclosure(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	testkit.SourceHosts(t, l, "codex", "claude")
	root := filepath.Join(l.Home, ".codex", "skills")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0o755)
	a := app.Open(l)
	v := exposureView(a)
	defer v.Close()
	expanded := func() bool {
		t.Helper()
		for _, node := range v.AccessAll() {
			if strings.HasPrefix(node.Name, "目录情况　") {
				return node.Expanded
			}
		}
		t.Fatal("未找到目录情况", v.Texts())
		return false
	}
	issues := a.Model().Issues
	if len(issues) != 1 || issues[0].Path != root || expanded() || !v.HasExactText("个人技能目录读取受限") ||
		strings.Count(strings.Join(v.Texts(), " "), root+"　"+issues[0].Detail()) != 1 {
		t.Fatal("只有权限问题时应收起目录详情，完整问题只显示一次", v.Texts())
	}

	other := filepath.Join(l.Home, ".claude", "skills")
	testkit.Write(t, other, "普通文件")
	a.Rescan()
	v.Advance(time.Second)
	issues = a.Model().Issues
	if len(issues) != 2 || !v.HasExactText("个人技能目录读取受限") {
		t.Fatal(issues, v.Texts())
	}
	for _, issue := range issues {
		if issue.Path == other {
			if !expanded() || !v.HasExactText(other+"　"+issue.Detail()) {
				t.Fatal("非权限问题未自动展示", issue, v.Texts())
			}
			return
		}
	}
	t.Fatal("未触发第二个根目录的问题", issues)
}

func seedUsageAlpha(t *testing.T, l p.Locations) {
	t.Helper()
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n")
	testkit.Repository(t, dir, "https://github.com/demo/alpha.git")
	seed := filepath.Join(l.Home, ".claude", "skills", "alpha-seed")
	if err := os.MkdirAll(filepath.Dir(seed), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, seed); err != nil {
		t.Fatal(err)
	}
}

func TestUsageB5ExitSaving(t *testing.T) {
	for _, scenario := range []string{"单停", "全停", "解除", "仅移除记录"} {
		for _, result := range []string{"成功", "失败", "深色成功"} {
			if result == "深色成功" && scenario != "解除" {
				continue
			}
			t.Run(scenario+"/"+result, func(t *testing.T) {
				l := testkit.New(t)
				t.Setenv("HOME", l.Home)
				sourceHostsWithGitCmd(t, l, "codex", "claude")
				if scenario == "解除" {
					seedUsageAlpha(t, l)
					v := exposureView(app.Open(l))
					clickAll(t, v, "交给 KitMesh 接管", "Codex", "确认接管并启用")
					v.Close()
				} else {
					a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
					if scenario == "仅移除记录" {
						v := exposureView(a)
						clickAll(t, v, "更多 alpha", "全部停用", "确认停用")
						v.Close()
						if err := os.Rename(filepath.Join(l.Home, "alpha"), filepath.Join(l.Home, "moved")); err != nil {
							t.Fatal(err)
						}
					}
				}
				a, v, next := usageB5AsyncWindow(t, l)
				v.SetDark(result == "深色成功")
				v.SetReduceMotion(false)
				v.Advance(time.Second)
				confirm := "确认停用"
				switch scenario {
				case "单停":
					clickAll(t, v, "alpha · Codex")
				case "全停":
					clickAll(t, v, "更多 alpha", "全部停用")
				case "解除":
					clickAll(t, v, "更多 alpha", "移除")
					confirm = "确认解除管理"
				case "仅移除记录":
					clickAll(t, v, "更多 alpha", "移除")
					confirm = "确认仅移除记录"
				}
				if result == "失败" {
					reg := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
					if err := os.Chmod(reg, 0500); err != nil {
						t.Fatal(err)
					}
					defer os.Chmod(reg, 0700)
				}
				rowY := func() float32 {
					t.Helper()
					row, ok := v.Find("alpha")
					if !ok {
						t.Fatal(v.Texts())
					}
					return row.Y
				}
				title := map[string]string{"单停": "停用 alpha 在 Codex 上的入口", "全停": "停用 alpha 在全部 AI 上的入口", "解除": "解除 alpha 的管理", "仅移除记录": "解除失联技能 alpha 的管理"}[scenario]
				before := rowY()
				if err := v.Click(confirm); err != nil {
					t.Fatal(err)
				}
				if y := rowY(); y != before {
					t.Errorf("提交首帧技能行位置变化 %v -> %v", before, y)
				}
				v.Advance(time.Second)
				if y := rowY(); y != before {
					t.Errorf("提交期间技能行位置变化 %v -> %v", before, y)
				}
				if c := a.Model().ExposurePreview; c == nil || !c.Saving || c.ID != 0 {
					t.Fatal(c)
				}
				if !v.HasExactText(title) || !v.HasText("正在处理") || v.HasText("无法确认") || v.HasText("阻断原因") || v.HasText("未删除任何文件") || v.HasText("无法解除") || v.HasText("无法停用") {
					t.Error("提交中误报", v.Texts())
				}
				for _, label := range []string{"取消", "重查", confirm} {
					if b, ok := v.AccessNamed(label); !ok || !b.Disabled {
						t.Errorf("提交时未保留禁用按钮 %s", label)
					}
				}
				for len(a.Model().PendingExposure) > 0 {
					next()
				}
				report := a.Model().ExposureReport
				if report == nil || report.Exit == nil {
					t.Fatal(a.Model().ExposurePreview)
				}
				if result == "失败" {
					if report.Err == nil || report.Exit.Stage != app.ExitCommit {
						t.Fatal(report)
					}
				} else if report.Err != nil || report.Exit.Stage != app.ExitComplete {
					t.Fatal(report)
				}
				start := v.Now()
				var firstY float32
				for _, ms := range []time.Duration{16, 32, 64, 500} {
					// Advance 结束时还会推进一帧（16 毫秒）。
					v.Advance(ms*time.Millisecond - v.Now().Sub(start) - 16*time.Millisecond)
					if v.HasText("正在处理") {
						t.Fatal(v.Texts())
					}
					if result == "失败" && !v.HasText("记录尚未保存") {
						t.Fatal(v.Texts())
					}
					if scenario == "仅移除记录" && result != "失败" {
						if !v.HasText("已仅移除管理记录") {
							t.Fatal(v.Texts())
						}
						continue
					}
					y := rowY()
					if ms == 16 {
						firstY = y
					} else if y != firstY {
						t.Errorf("%dms 结果下方技能行位置变化 %v -> %v", ms, firstY, y)
					}
					if result == "失败" {
						bottom, ok := v.Find("关闭")
						gap := y - bottom.Y - bottom.H
						if !ok || gap < 0 || gap > 60 {
							t.Errorf("%dms 失败结果与技能行间距 %v", ms, gap)
						}
						continue
					}
					if scenario != "解除" {
						level, ok := v.Find("alpha 档位 停用")
						if !ok || level.Y < y-8 || level.Y > y+8 || y > 100 || !v.HasText("已停用。") {
							t.Errorf("%dms 停用后行=%v 档位=%v %v", ms, y, level, v.Texts())
						}
						continue
					}
					row, rok := v.Find("交给 KitMesh 接管")
					level, lok := v.Find("alpha 档位 常驻自动")
					card, cok := v.Find("知道了")
					t.Logf("%v 行=%+v 档位=%+v 提示=%+v", v.Now().Sub(start), row, level, card)
					if !rok || !lok || !cok || level.Y+level.H/2 < row.Y || level.Y+level.H/2 > row.Y+row.H || row.Y-card.Y-card.H > 65 {
						t.Errorf("%dms 解除后控件错位", ms)
					}
				}
			})
		}
	}
}

func TestUsageB5ReleaseNote(t *testing.T) {
	const note = "仍能直接读取原文件的 AI 会继续使用它，下方列表显示的是实际情况。"
	const last = "这是最后一个已管理技能。现在没有由 KitMesh 管理的技能。"
	for _, scenario := range []string{"最后一个", "非最后一个", "统计失败", "仅移除记录"} {
		t.Run(scenario, func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			testkit.SourceHosts(t, l, "codex")
			levels := map[p.Host]p.ExposureLevel{p.Codex: p.Direct}
			a := installAlpha(t, l, levels)
			if scenario == "非最后一个" {
				a = installSingleSkill(t, l, filepath.Join(l.Home, "beta"), "beta", levels)
			}
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 594)
			defer v.Close()
			only := scenario == "仅移除记录"
			if only {
				clickAll(t, v, "更多 alpha", "全部停用", "确认停用")
				if err := os.Rename(filepath.Join(l.Home, "alpha"), filepath.Join(l.Home, "moved")); err != nil {
					t.Fatal(err)
				}
				a.Rescan()
				v.Advance(time.Second)
				clickAll(t, v, "更多 alpha", "移除", "确认仅移除记录")
			} else {
				if scenario == "统计失败" {
					testkit.Write(t, filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "load-history.json"), "bad")
				}
				clickAll(t, v, "更多 alpha", "移除", "确认解除管理")
			}
			title := "已解除 alpha 的管理 · 原文件已保留在 " + filepath.Join(l.Home, "alpha")
			if only {
				title = "alpha 已仅移除管理记录（未改动磁盘目录或 AI 配置）。"
			}
			detail := note
			if scenario != "非最后一个" {
				detail = last + note
			}
			if only {
				detail = last
			}
			if !v.HasExactText(title) || !v.HasExactText(detail) || v.HasText(last) != (scenario != "非最后一个") || v.HasText("用法统计未能更新") != (scenario == "统计失败") || v.HasText(note) == only {
				t.Fatal(v.Texts())
			}
			labels := []string{title, detail, "知道了"}
			if scenario != "非最后一个" && scenario != "统计失败" {
				labels = append(labels, "之前的启动和近 30 天历史仍按当时用法计算，不会被清除。")
			}
			for _, label := range labels {
				r, ok := v.Find(label)
				if !ok || r.X < 0 || r.Y < 52 || r.W <= 0 || r.H <= 0 || r.X+r.W > 860 || r.Y+r.H > 594 {
					t.Errorf("%s 超出首屏 %+v", label, r)
				}
			}
			clickAll(t, v, "知道了")
			if v.HasText(title) || v.HasText(note) {
				t.Fatal(v.Texts())
			}
		})
	}
}

func usageB5AsyncWindow(t *testing.T, l p.Locations) (*app.App, *ui.Tester, func()) {
	t.Helper()
	posts := make(chan func(), 16)
	a := app.OpenWithPost(l, func(f func()) { posts <- f })
	t.Cleanup(a.TerminateInFlight)
	next := func() {
		t.Helper()
		select {
		case f := <-posts:
			f()
		case <-time.After(5 * time.Second):
			t.Fatal("等待后台发布超时")
		}
	}
	for !a.Model().Loaded {
		next()
	}
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)
	t.Cleanup(v.Close)
	return a, v, next
}

func TestUsageB5ChangeRecheck(t *testing.T) {
	for _, action := range []string{"取消", "确认（仅改专属）", "确认更改"} {
		t.Run(action, func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			sourceHostsWithGitCmd(t, l, "codex", "claude")
			installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			shared := action != "确认更改"
			confirm := "确认更改"
			if shared {
				confirm = "确认（仅改专属）"
				dir := filepath.Join(l.Home, ".agents", "skills")
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(l.Home, "alpha"), filepath.Join(dir, "alpha")); err != nil {
					t.Fatal(err)
				}
			}
			a, v, next := usageB5AsyncWindow(t, l)
			v.Advance(time.Second)
			clickAll(t, v, "alpha 档位 常驻自动", "仅手动")
			file := filepath.Join(l.Home, "alpha", "SKILL.md")
			old, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, file, string(old)+"drift")
			clickAll(t, v, confirm)
			for len(a.Model().PendingExposure) > 0 {
				next()
			}
			v.Advance(time.Second)
			if c := a.Model().ExposurePreview; c == nil || !c.Stale || !v.HasExactText("更改档位") {
				t.Fatal(v.Texts())
			}
			testkit.Write(t, file, string(old))
			clickAll(t, v, "重新检查")
			if c := a.Model().ExposurePreview; c == nil || isInlineSharedPreview(c) != shared || c.Stale || c.ID == 0 {
				t.Fatal(c)
			}
			if v.HasExactText("更改档位") == shared || v.HasExactText("重新检查") || !v.HasExactText(confirm) || !v.Focused("取消") {
				t.Errorf("重查后确认界面或焦点不符 %v", v.Texts())
			}
			clickAll(t, v, action)
			if action == "取消" {
				if a.Model().ExposurePreview != nil || len(a.Model().PendingExposure) != 0 || !v.HasExactText("alpha 档位 常驻自动") {
					t.Fatal(v.Texts())
				}
				return
			}
			if len(a.Model().PendingExposure) != 1 {
				t.Fatal("应只提交一次")
			}
			if !shared {
				if v.HasExactText("更改档位") || v.HasExactText(confirm) || v.HasText("正在处理") || !v.HasExactText("正在更改 alpha") {
					t.Fatal(v.Texts())
				}
			} else if b, ok := v.AccessNamed(action); !ok || !b.Disabled {
				t.Fatal("提交期间应禁止重复确认")
			}
			for len(a.Model().PendingExposure) > 0 {
				next()
			}
			v.Advance(time.Second)
			if r := a.Model().ExposureReport; r == nil || r.Err != nil || len(r.Outcomes) != 1 || !v.HasExactText("alpha 档位 仅手动") {
				t.Fatal(r, v.Texts())
			}
		})
	}
}

func TestUsageB5ExitRecheck(t *testing.T) {
	for _, scenario := range []string{"单停", "全停", "解除", "索引损坏", "再次外改", "取消"} {
		t.Run(scenario, func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			testkit.SourceHosts(t, l, "codex", "claude")
			installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Direct})

			// 打开已安装的技能，先完成用法历史初始化。
			a := app.Open(l)
			state := newWindowState(a)
			v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 720)
			defer v.Close()
			confirm := "确认停用"
			action := app.ExitStopAll
			switch scenario {
			case "单停":
				action = app.ExitStopHost
				clickAll(t, v, "alpha · Codex")
			case "解除":
				action = app.ExitRelease
				confirm = "确认解除管理"
				clickAll(t, v, "更多 alpha", "移除")
			default:
				clickAll(t, v, "更多 alpha", "全部停用")
			}
			source := filepath.Join(l.Home, "alpha", "SKILL.md")
			original, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			unchanged := func(button string) {
				t.Helper()
				before := treeDigests(t, l.Home, l.ConfigDir)
				clickAll(t, v, button)
				assertSameDigests(t, button, before, treeDigests(t, l.Home, l.ConfigDir))
			}
			focused := func(label string) {
				t.Helper()
				if b, ok := v.AccessNamed(label); !ok || b.Disabled || !v.Focused(label) {
					t.Fatalf("%s 不可用或未获焦点 %v", label, v.Texts())
				}
			}
			stale := func(change string) {
				t.Helper()
				testkit.Write(t, source, string(original)+change)
				unchanged(confirm)
				if c := a.Model().ExposurePreview; c == nil || !c.Stale || c.ID != 0 {
					t.Fatal(c, v.Texts())
				}
				texts := strings.Join(v.Texts(), "\n")
				if strings.Contains(texts, "退出凭据") || strings.Count(texts, "已失效") != 1 || strings.Contains(texts, "已作废") || !strings.Contains(texts, "技能文件或管理记录已变化") || !strings.Contains(texts, "请点「重新检查」") {
					t.Fatal(texts)
				}
				focused("关闭")
				if b, ok := v.AccessNamed("重新检查"); !ok || b.Disabled {
					t.Fatal(v.Texts())
				}
			}
			first := a.Model().ExposurePreview.ID
			stale("第一次修改")
			testkit.Write(t, source, string(original))
			table := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
			if scenario == "索引损坏" {
				testkit.Write(t, table, "损坏索引")
			}
			unchanged("重新检查")
			c := a.Model().ExposurePreview
			if scenario == "索引损坏" {
				if c == nil || c.Err == nil || c.ID != 0 || !v.HasText(table) || v.HasText("当前缺少可确认的退出凭据") {
					t.Fatal(v.Texts())
				}
				if b, ok := v.AccessNamed("确认停用（不可用）"); !ok || !b.Disabled || v.HasExactText(confirm) {
					t.Fatal(v.Texts())
				}
				focused("关闭")
				unchanged("关闭")
				return
			}
			if b, ok := v.AccessNamed(confirm); !ok || b.Disabled || c == nil || c.ID == 0 || c.ID == first || c.Stale || v.HasText("当前缺少可确认的退出凭据") {
				t.Fatal("重查后不可确认", v.Texts())
			}
			focused("取消")
			switch scenario {
			case "再次外改":
				stale("第二次修改")
				unchanged("重新检查")
				focused("取消")
				unchanged("取消")
			case "取消":
				unchanged("重查")
				focused("取消")
				unchanged("取消")
			default:
				clickAll(t, v, confirm)
				if r := a.Model().ExposureReport; r == nil || r.Err != nil || r.Exit == nil || r.Exit.Stage != app.ExitComplete || r.Exit.Disclosure.Action != action {
					t.Fatal(r, v.Texts())
				}
			}
			if a.Model().ExposurePreview != nil {
				t.Fatal(v.Texts())
			}
		})
	}
}
