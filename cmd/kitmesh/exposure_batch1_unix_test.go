//go:build !windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func treeDigests(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range roots {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			out[path] = hex.EncodeToString(sum[:])
			return nil
		}); err != nil {
			t.Fatal(root, err)
		}
	}
	return out
}

func assertSameDigests(t *testing.T, label string, before, after map[string]string) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("%s 文件数变化：before=%d after=%d", label, len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Fatalf("%s 文件摘要变化：%s", label, k)
		}
	}
}

func clickAll(t *testing.T, v *ui.Tester, labels ...string) {
	t.Helper()
	for _, label := range labels {
		if err := v.Click(label); err != nil {
			t.Fatalf("点击 %q 失败：%v texts=%v", label, err, v.Texts())
		}
		v.Advance(time.Second)
	}
}

// S1 + S22：开窗、交集筛选、阅读、退出重开前后登记和 Git 同时不变。
func TestBatch1S1WindowFilterReadReopenPreservesGitAndRegistry(t *testing.T) {
	l := testkit.New(t)

	repoDir := filepath.Join(l.Home, ".agents", "skills", "repo-kit")
	gammaDir := filepath.Join(repoDir, "gamma")
	deltaDir := filepath.Join(repoDir, "delta")
	testkit.Write(t, filepath.Join(gammaDir, "SKILL.md"), "---\nname: gamma\ndescription: 第一技能\n---\n# Gamma\n")
	testkit.Write(t, filepath.Join(deltaDir, "SKILL.md"), "---\nname: delta\ndescription: 第二技能\n---\n# Delta\n")
	testkit.Repository(t, repoDir, "https://github.com/demo/repo-kit.git")
	beforeHead := mustTip(t, repoDir)
	beforeStatus := testkit.Git(t, repoDir, "status", "--porcelain")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, "claude", "codex")
	if err := os.Symlink(realGit, filepath.Join(l.Home, "bin", "git")); err != nil {
		t.Fatal(err)
	}

	// 同时保留一条已接管个人登记，验证筛选、阅读与重开前后登记和 Git 均不变。
	installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Claude: p.Direct, p.Codex: p.Indexed})
	beforeReg := registryBytes(t, l)
	beforeFiles := treeDigests(t, repoDir, filepath.Join(l.Home, ".claude", "skills"), filepath.Join(l.Home, ".codex", "skills"))

	a := app.Open(l)
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 640)

	// 交集筛选（来源 + 宿主 + 状态）、搜索、阅读并关闭阅读器。
	clickAll(t, v, "筛选", "来源", "alpha", "宿主", "Codex", "状态", "按需搜索")
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	if !v.HasExactText("筛选 3") {
		t.Fatalf("未生效交集筛选：%v", v.Texts())
	}
	clickAll(t, v, "搜索 3 个技能")
	v.Type("alpha")
	v.Advance(time.Second)
	if !strings.Contains(strings.Join(v.Texts(), " "), "alpha") || strings.Contains(strings.Join(v.Texts(), " "), "第二技能") {
		t.Fatalf("搜索与筛选交集结果不符：%v", v.Texts())
	}
	if len(a.Model().Library.Groups) == 0 || len(a.Model().Library.Groups[0].Rows) == 0 {
		t.Fatalf("筛选后无匹配行：%+v", a.Model().Library)
	}
	a.Read(a.Model().Library.Groups[0].Rows[0].RowID, "")
	if a.Model().Reader == nil || !strings.Contains(a.Model().Reader.Text, "alpha") {
		t.Fatalf("阅读器内容不符：%+v", a.Model().Reader)
	}
	a.CloseReader()
	v.Key(0, ui.KeyEscape)
	v.Advance(time.Second)
	clickAll(t, v, "清除筛选")
	v.Close()

	// 退出并重开窗口。
	reopened := app.Open(l)
	v2 := ui.NewTester(func() { mainWindow(reopened, l, newWindowState(reopened)) }, 860, 640)
	defer v2.Close()
	if reopened.Model().Exposure != nil || reopened.Model().Library.Count != 3 {
		t.Fatalf("重开状态异常：exposure=%+v count=%d", reopened.Model().Exposure, reopened.Model().Library.Count)
	}
	if !bytes.Equal(beforeReg, registryBytes(t, l)) {
		t.Fatal("开窗、筛选、阅读或重开改写了登记")
	}
	if got := mustTip(t, repoDir); got != beforeHead {
		t.Fatalf("Git HEAD 变化：%s -> %s", beforeHead, got)
	}
	if got := testkit.Git(t, repoDir, "status", "--porcelain"); got != beforeStatus {
		t.Fatalf("Git 工作区状态变化：%q -> %q", beforeStatus, got)
	}
	assertSameDigests(t, "仓库与宿主目录", beforeFiles, treeDigests(t, repoDir, filepath.Join(l.Home, ".claude", "skills"), filepath.Join(l.Home, ".codex", "skills")))
}

// S2 + S22：不可写与悬空链接行在窗口内无法确认并给出位置原因，恢复后只读重扫恢复资格。
func TestBatch1S2WindowUnqualifiedAndReadOnlyRecovery(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 忽略目录只读权限")
	}
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Direct})

	// 空根：Antigravity 仅有空目录、无程序，不可确认。
	if err := os.MkdirAll(filepath.Join(l.Home, ".gemini", "config", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	// 不可写：Codex 专属根只读。
	codexRoot := filepath.Join(l.Home, ".codex", "skills")
	if err := os.Chmod(codexRoot, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(codexRoot, 0o755)
	// 失效：Pi 专属根为悬空链接。
	piRoot := filepath.Join(l.Home, ".pi", "agent", "skills")
	if err := os.RemoveAll(piRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(l.Home, "gone"), piRoot); err != nil {
		t.Fatal(err)
	}

	beforeReg := registryBytes(t, l)
	a.Rescan()
	v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
	defer v.Close()

	clickAll(t, v, "展开 alpha")
	if _, ok := v.AccessNamed("alpha · Antigravity 档位 停用"); ok {
		t.Fatal("仅有空目录的 Antigravity 不应出现改档入口")
	}

	// 不可写 Codex：无法确认，展示路径与原因。
	clickAll(t, v, "alpha · Codex 档位 常驻自动", "仅手动")
	if _, ok := v.AccessNamed("确认更改"); ok {
		t.Fatalf("不可写 Codex 不应提供确认按钮：%v", v.Texts())
	}
	if !strings.Contains(strings.Join(v.Texts(), " "), codexRoot+"　此目录无法写入。") {
		t.Fatalf("不可写 Codex 未给出位置与原因：%v", v.Texts())
	}
	clickAll(t, v, "取消")

	// 失效 Pi：无法确认，展示路径与原因。
	clickAll(t, v, "alpha · Pi 档位 常驻自动", "仅手动")
	if _, ok := v.AccessNamed("确认更改"); ok {
		t.Fatalf("坏链 Pi 不应提供确认按钮：%v", v.Texts())
	}
	if !strings.Contains(strings.Join(v.Texts(), " "), piRoot+"　此位置需要实际目录。") {
		t.Fatalf("坏链 Pi 未给出位置与原因：%v", v.Texts())
	}
	clickAll(t, v, "取消")
	if !bytes.Equal(beforeReg, registryBytes(t, l)) {
		t.Fatal("拒绝改档后登记发生变化")
	}

	// 恢复目录后仅做只读重扫：登记不变、不建空目录，再次打开预览恢复确认资格。
	if err := os.Chmod(codexRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(piRoot); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	v.Frame()
	if !bytes.Equal(beforeReg, registryBytes(t, l)) {
		t.Fatal("恢复后只读重扫改写了登记")
	}
	if _, err := os.Lstat(piRoot); !os.IsNotExist(err) {
		t.Fatalf("只读重扫不应重建 Pi 目录：%v", err)
	}
	clickAll(t, v, "alpha · Codex 档位 常驻自动", "仅手动")
	if _, ok := v.AccessNamed("确认更改"); !ok {
		t.Fatalf("恢复后 Codex 未恢复确认资格：%v", v.Texts())
	}
	clickAll(t, v, "取消")
}

// S10 + S22：同一窗口内对项目 A 的 Pi 完成四档流转并重开切 B，对照个人、Codex、项目全文件与 Git 不变。
func TestBatch1S10WindowPiFourLevelsReopenAndIsolation(t *testing.T) {
	l := testkit.New(t)

	// 两个独立 Git 项目 A 与 B。
	projA := filepath.Join(l.Home, "proj-a")
	projB := filepath.Join(l.Home, "proj-b")
	skillA := filepath.Join(projA, ".agents", "skills", "lint")
	skillB := filepath.Join(projB, ".agents", "skills", "lint")
	testkit.Write(t, filepath.Join(skillA, "SKILL.md"), "---\nname: lint\ndescription: A 检查\n---\nA 内容\n")
	testkit.Write(t, filepath.Join(skillB, "SKILL.md"), "---\nname: lint\ndescription: B 检查\n---\nB 内容\n")
	testkit.Repository(t, projA, "")
	testkit.Repository(t, projB, "")
	beforeHeadA, beforeHeadB := mustTip(t, projA), mustTip(t, projB)
	beforeStatusA, beforeStatusB := testkit.Git(t, projA, "status", "--porcelain"), testkit.Git(t, projB, "status", "--porcelain")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, "pi", "codex")
	if err := os.Symlink(realGit, filepath.Join(l.Home, "bin", "git")); err != nil {
		t.Fatal(err)
	}

	// 个人技能对照。
	installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Pi: p.Direct, p.Codex: p.Direct})

	codexCfgPath := filepath.Join(l.Home, ".codex", "config.toml")
	codexCfgOriginal := "# Codex 原样保留\nmodel = \"gpt-5\"\n"
	testkit.Write(t, codexCfgPath, codexCfgOriginal)

	a := app.Open(l)
	if err := a.AddProject(projA); err != nil {
		t.Fatal(err)
	}
	if err := a.AddProject(projB); err != nil {
		t.Fatal(err)
	}

	beforePersonal, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	beforeProjFiles := treeDigests(t, projA, projB)

	a.SelectScope(app.Projects)
	v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)

	// 选项目 A，先验证取消零写。
	clickAll(t, v, "范围：全部项目", "proj-a · 1 个技能", "展开 lint", "lint · Pi 档位 常驻自动", "按需搜索", "取消")
	piCfgPath := filepath.Join(l.Home, ".pi", "agent", "kitmesh-project-skills.json")
	if _, err := os.Stat(piCfgPath); !os.IsNotExist(err) {
		t.Fatalf("取消不应写入 Pi 项目配置：%v", err)
	}

	// 四档依次流转：按需搜索 -> 仅手动 -> 停用 -> 常驻自动。
	steps := []struct {
		from, to   string
		claimLevel p.ExposureLevel
		expectJSON string
	}{
		{"常驻自动", "按需搜索", p.Indexed, `"indexed"`},
		{"按需搜索", "仅手动", p.ManualOnly, `"manualOnly"`},
		{"仅手动", "停用", p.Disabled, `"disabled"`},
		{"停用", "常驻自动", p.Direct, ""},
	}
	for _, st := range steps {
		clickAll(t, v, "lint · Pi 档位 "+st.from, st.to, "确认更改")
		if res := a.Model().Exposure; res == nil || res.Err != nil {
			t.Fatalf("Pi 切至 %s 失败：%+v", st.to, res)
		}
		joined := strings.Join(v.Texts(), " ")
		if !strings.Contains(joined, "新会话调用尚未验证") {
			t.Fatalf("Pi 切至 %s 缺少会话未验证提示：%v", st.to, v.Texts())
		}
		records, err := registry.New(l).Load()
		if err != nil {
			t.Fatal(err)
		}
		if st.claimLevel == p.Direct {
			if len(records.ProjectClaims) != 0 {
				t.Fatalf("恢复常驻后应清空项目例外：%+v", records.ProjectClaims)
			}
		} else {
			if len(records.ProjectClaims) != 1 || records.ProjectClaims[0].Path != p.CanonicalPath(skillA) || records.ProjectClaims[0].Host != p.Pi || records.ProjectClaims[0].Level != st.claimLevel {
				t.Fatalf("切至 %s 后项目例外不符：%+v", st.to, records.ProjectClaims)
			}
			cfgBytes, err := os.ReadFile(piCfgPath)
			if err != nil || !strings.Contains(string(cfgBytes), st.expectJSON) {
				t.Fatalf("切至 %s 后 Pi 项目配置不符：err=%v data=%q", st.to, err, string(cfgBytes))
			}
		}
	}

	// 再次切为按需搜索，检验“使用位置”只读入口并重开窗口核对 A 与 B。
	clickAll(t, v, "lint · Pi 档位 常驻自动", "按需搜索", "确认更改", "使用位置　lint · Pi")
	if insp := a.Model().Inspection; insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Pi, Workspace: p.CanonicalPath(projA)}) {
		t.Fatalf("使用位置定位不符：%+v", insp)
	}
	clickAll(t, v, "关闭")
	v.Close()

	// 重开窗口：A 保持按需搜索，切到 B 仍为常驻自动。
	reopened := app.Open(l)
	reopened.SelectScope(app.Projects)
	v2 := ui.NewTester(func() { mainWindow(reopened, l, newWindowState(reopened)) }, 860, 640)
	defer v2.Close()

	clickAll(t, v2, "范围：全部项目", "proj-a · 1 个技能", "展开 lint")
	if _, ok := v2.AccessNamed("lint · Pi 档位 按需搜索"); !ok {
		t.Fatalf("重开后项目 A 未保持按需搜索：%v", v2.Texts())
	}
	clickAll(t, v2, "范围：proj-a", "proj-b · 1 个技能", "展开 lint")
	if _, ok := v2.AccessNamed("lint · Pi 档位 常驻自动"); !ok {
		t.Fatalf("项目 B 应保持常驻自动：%v", v2.Texts())
	}

	// 对照个人主张、Codex 配置、项目全文件摘要与 Git 状态全部不变。
	afterRecords, err := registry.New(l).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(afterRecords.Claims, beforePersonal.Claims) {
		t.Fatalf("个人主张内容变化：before=%+v after=%+v", beforePersonal.Claims, afterRecords.Claims)
	}
	if got, err := os.ReadFile(codexCfgPath); err != nil || string(got) != codexCfgOriginal {
		t.Fatalf("Codex 配置被改动：err=%v got=%q", err, string(got))
	}
	assertSameDigests(t, "项目 A 与 B 全文件", beforeProjFiles, treeDigests(t, projA, projB))
	if mustTip(t, projA) != beforeHeadA || mustTip(t, projB) != beforeHeadB ||
		testkit.Git(t, projA, "status", "--porcelain") != beforeStatusA ||
		testkit.Git(t, projB, "status", "--porcelain") != beforeStatusB {
		t.Fatal("项目 A 或 B 的 Git 状态发生变化")
	}
}

// S11 + S22：窗口内 Codex 项目两档切换、拒绝不支持档位/宿主、配置漂移拒绝覆盖且重查后可确认。
func TestBatch1S11WindowCodexTwoLevelsAndConfigDrift(t *testing.T) {
	l := testkit.New(t)
	root := filepath.Join(l.Home, "codex-proj")
	lintDir := filepath.Join(root, ".agents", "skills", "lint")
	deployDir := filepath.Join(root, ".claude", "skills", "deploy")
	testkit.Write(t, filepath.Join(lintDir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
	testkit.Write(t, filepath.Join(deployDir, "SKILL.md"), "---\nname: deploy\ndescription: 发布\n---\n")
	testkit.Repository(t, root, "")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, "codex", "claude", "antigravity")
	if err := os.Symlink(realGit, filepath.Join(l.Home, "bin", "git")); err != nil {
		t.Fatal(err)
	}

	configPath := filepath.Join(l.Home, ".codex", "config.toml")
	initialConfig := "# 注释保留\nmodel = \"gpt-5\"\n\n[mcp_servers.docs]\ncommand = \"docs-mcp\"\n"
	testkit.Write(t, configPath, initialConfig)

	a := app.Open(l)
	if err := a.AddProject(root); err != nil {
		t.Fatal(err)
	}
	a.SelectScope(app.Projects)
	v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
	defer v.Close()

	// 另两宿主项目操作被禁用并说明原因。
	for _, label := range []string{"deploy · Claude Code", "lint · Antigravity"} {
		if item, ok := v.AccessNamed(label); !ok || !item.Disabled || item.Description == "" {
			t.Fatalf("%s 应禁用并说明原因：ok=%v item=%+v", label, ok, item)
		}
	}

	// Codex 项目不支持按需搜索和仅手动。
	clickAll(t, v, "展开 lint", "lint · Codex 档位 常驻自动")
	for _, bad := range []string{"按需搜索", "仅手动"} {
		if item, ok := v.AccessNamed(bad); !ok || !item.Disabled || !strings.Contains(item.Description, "Codex") {
			t.Fatalf("Codex 项目应禁用 %s：ok=%v item=%+v", bad, ok, item)
		}
	}

	// 预览停用，在确认前制造 config.toml 漂移。
	clickAll(t, v, "停用")
	driftedConfig := initialConfig + "\n[mcp_servers.external]\ncommand = \"ext-mcp\"\n"
	testkit.Write(t, configPath, driftedConfig)
	clickAll(t, v, "确认更改")

	if res := a.Model().Exposure; res == nil || res.Err == nil || strings.Contains(res.Err.Error(), "请重新应用") {
		t.Fatalf("配置漂移后应拒写且无请重新应用：%+v", res)
	}
	joinedTexts := strings.Join(v.Texts(), " ")
	if strings.Count(joinedTexts, configPath) != 1 || strings.Count(joinedTexts, "配置文件在预览后被改动。") != 1 ||
		strings.Count(joinedTexts, "重新选择") != 1 || !v.HasText("上次确认已失效，请重新选择。") || v.HasExactText("原文") || strings.Contains(joinedTexts, "请重新应用") {
		t.Fatalf("窗口漂移错误提示不符：%v", v.Texts())
	}
	if got, err := os.ReadFile(configPath); err != nil || string(got) != driftedConfig {
		t.Fatalf("漂移后不应覆盖配置：err=%v got=%q", err, string(got))
	}
	if len(a.Model().Records.ProjectClaims) != 0 {
		t.Fatalf("漂移失败后不应写入项目例外：%+v", a.Model().Records.ProjectClaims)
	}

	// 从失败结果进入“使用位置”只读检查，不改配置。
	clickAll(t, v, "使用位置　lint · Codex")
	if insp := a.Model().Inspection; insp == nil || insp.Report.Scope != (p.SurfaceScope{Host: p.Codex, Workspace: p.CanonicalPath(root)}) {
		t.Fatalf("漂移后使用位置定位不符：%+v", insp)
	}
	clickAll(t, v, "关闭")
	if got, err := os.ReadFile(configPath); err != nil || string(got) != driftedConfig {
		t.Fatalf("只读检查不应改写配置：err=%v got=%q", err, string(got))
	}

	// 重新核对并确认停用，再恢复常驻自动。
	clickAll(t, v, "lint · Codex 档位 常驻自动", "停用", "确认更改")
	if res := a.Model().Exposure; res == nil || res.Err != nil {
		t.Fatalf("重新核对后确认停用失败：%+v", res)
	}
	afterDisable, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := strconv.Quote(filepath.Join(lintDir, "SKILL.md"))
	for _, want := range []string{"# 注释保留", `[mcp_servers.docs]`, `[mcp_servers.external]`, wantPath, `enabled = false`} {
		if !strings.Contains(string(afterDisable), want) {
			t.Fatalf("停用后缺少 %q：\n%s", want, string(afterDisable))
		}
	}
	clickAll(t, v, "lint · Codex 档位 停用", "常驻自动", "确认更改")
	if res := a.Model().Exposure; res == nil || res.Err != nil {
		t.Fatalf("恢复常驻失败：%+v", res)
	}
	if got, err := os.ReadFile(configPath); err != nil || string(got) != driftedConfig {
		t.Fatalf("恢复后未还原漂移后原配置：err=%v got=%q", err, string(got))
	}
}

func TestExposureDialogRescan(t *testing.T) {
	for _, name := range []string{"alpha", "lint"} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "pi")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
			if name == "lint" {
				root := filepath.Join(l.Home, "project")
				testkit.Write(t, filepath.Join(root, ".agents/skills/lint/SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
				if err := a.AddProject(root); err != nil {
					t.Fatal(err)
				}
				a.SelectScope(app.Projects)
			}
			v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 640)
			defer v.Close()
			before := treeDigests(t, l.Home, l.ConfigDir)
			clickAll(t, v, name+" 档位 常驻自动", "仅手动")
			if !v.HasExactText("更改档位") || !v.HasExactText("确认更改") {
				t.Fatal(v.Texts())
			}
			rescanFromMenu(v)
			assertSameDigests(t, name, before, treeDigests(t, l.Home, l.ConfigDir))
			if a.Model().ExposurePreview != nil || v.HasExactText("更改档位") {
				t.Fatal("重新扫描后弹窗未关闭", v.Texts())
			}
		})
	}
}

func TestExposureDialogBusy(t *testing.T) {
	l := testkit.New(t)
	sourceHostsWithGitCmd(t, l, "codex")
	installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	posts := make(chan func(), 8)
	a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
	defer a.TerminateInFlight()
	(<-posts)()
	v := exposureView(a)
	defer v.Close()
	clickAll(t, v, "alpha 档位 常驻自动", "仅手动")
	preview := a.Model().ExposurePreview
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{p.CanonicalPath(filepath.Join(l.Home, "alpha"))}})
	clickAll(t, v, "确认更改")
	if preview == nil || a.Model().ExposurePreview != preview || !v.HasExactText("更改档位") || !v.HasText("当前无法更改档位。请等待扫描或检查结束后重试。") {
		t.Fatal(v.Texts())
	}
	clickAll(t, v, "关闭")
	if a.Model().ExposurePreview != nil || v.HasExactText("更改档位") {
		t.Fatal(v.Texts())
	}
	(<-posts)()
}

func rescanFromMenu(v *ui.Tester) {
	for _, item := range mygo.App.Menu().Items()[0].Submenu {
		if item.Label == "重新扫描" {
			item.Click(item, nil)
			break
		}
	}
	v.Frame()
}

func TestProjectDialogRead(t *testing.T) {
	for _, tc := range []struct {
		host                       p.Host
		config, broken, fixed, raw string
	}{
		{p.Pi, ".pi/agent/kitmesh-project-skills.json", "!", "{}\n", "invalid character '!' looking for beginning of value"},
		{p.Pi, ".pi/agent/kitmesh-project-skills.json", "", "{}\n", "unexpected end of JSON input"},
		{p.Codex, ".codex/config.toml", "[skills.\n", "# 外部修复\n", ""},
	} {
		name := string(tc.host)
		if tc.broken == "" {
			name += "-empty"
		}
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			if tc.host == p.Codex {
				l.Home = filepath.Join(l.Home, strings.Repeat("long-home-", 16))
			}
			testkit.SourceHosts(t, l, string(tc.host))
			root := filepath.Join(l.Home, "Atlas")
			dir := filepath.Join(root, ".agents/skills/lint")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
			if err := app.Open(l).AddProject(root); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(l.Home, tc.config)
			testkit.Write(t, config, tc.broken)
			posts := make(chan func(), 4)
			a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
			defer a.TerminateInFlight()
			(<-posts)()
			a.SelectScope(app.Projects)
			v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 594)
			defer v.Close()
			open := func() {
				t.Helper()
				clickAll(t, v, "lint 档位 常驻自动", "停用")
				if c := a.Model().ExposurePreview; c == nil || !c.Reading || c.ID != 0 || !v.HasText("正在读取") || v.HasText("实际配置：") {
					t.Fatal(v.Texts())
				}
			}
			publish := func() { (<-posts)(); v.Frame() }
			if tc.host == p.Pi && tc.broken != "" {
				for _, action := range []string{"取消", "Esc", "重新扫描"} {
					open()
					late := <-posts
					switch action {
					case "取消":
						clickAll(t, v, "取消")
					case "Esc":
						v.Key(0, ui.KeyEscape)
						v.Frame()
					case "重新扫描":
						rescanFromMenu(v)
					}
					if a.Model().ExposurePreview != nil || v.HasExactText("更改档位") {
						t.Fatal(action, v.Texts())
					}
					if action == "重新扫描" {
						publish()
					}
					before := v.Texts()
					late()
					v.Frame()
					if a.Model().ExposurePreview != nil || !slices.Equal(before, v.Texts()) {
						t.Fatal(action, v.Texts())
					}
				}
			}
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(config, 0755); err != nil {
				t.Fatal(err)
			}
			open()
			cancel := assertInViewport(t, v, "取消", 0, 594)
			confirm := assertInViewport(t, v, "确认更改", 0, 594)
			publish()
			if b, ok := v.AccessNamed("确认更改"); !ok || !b.Disabled || !v.HasText("实际配置：未知（无法读取项目配置）") || !v.HasText("不是普通文件") {
				t.Fatal(v.Texts())
			}
			after := assertInViewport(t, v, "确认更改", 0, 594)
			if after.Bounds != confirm.Bounds {
				t.Errorf("确认更改位置变化：%v → %v", confirm.Bounds, after.Bounds)
			}
			sameButton(t, v, cancel, "取消", false)
			assertInViewport(t, v, a.Model().ExposurePreview.Err.Error(), 0, cancel.Bounds.Y)
			clickAll(t, v, "取消")
			if err := os.Remove(config); err != nil {
				t.Fatal(err)
			}
			gap := "项目配置不可解析"
			if tc.broken == "" {
				gap += "，文件为空"
			}
			for _, drift := range []bool{true, false} {
				if drift {
					testkit.Write(t, config, tc.fixed)
				} else {
					testkit.Write(t, config, tc.broken)
				}
				open()
				publish()
				if drift {
					if !v.HasExactText("实际配置：常驻自动") {
						t.Fatal(v.Texts())
					}
					testkit.Write(t, config, tc.broken)
				} else if b, ok := v.AccessNamed("确认更改"); !ok || b.Disabled || !v.HasExactText("实际配置：未知（"+gap+"）") {
					t.Fatal(v.Texts())
				}
				before := treeDigests(t, l.Home, l.ConfigDir)
				clickAll(t, v, "确认更改")
				publish()
				assertSameDigests(t, "损坏配置拒写", before, treeDigests(t, l.Home, l.ConfigDir))
				if !v.HasExactText("未完成") || !v.HasText("项目配置不可解析") || v.HasExactText("更改档位") {
					t.Fatal(v.Texts())
				}
				reason := hostNames([]p.Host{tc.host}) + " " + gap + "。请修复或移走该文件后重试。"
				text := strings.Join(v.Texts(), "\n")
				// Codex 的扫描提示还会单独列出读取失败的文件。
				if strings.Count(text, reason) != 1 || !v.HasExactText("路径") || !v.HasExactText(config) ||
					(tc.host == p.Pi && strings.Count(text, config) != 1) || !v.HasExactText("使用位置") {
					t.Error(v.Texts())
				}
				clickAll(t, v, "复制详情")
				detail := v.Clipboard()
				status := "上次确认已失效，请重新选择。"
				if !drift {
					status = "本次未执行，配置和登记均未改动。"
					if strings.Contains(detail, "已变化") || v.HasText("已变化") {
						t.Error(detail)
					}
				}
				if strings.Count(text, status) != 1 || strings.Count(detail, status) != 1 {
					t.Error(v.Texts(), detail)
				}
				if !strings.Contains(detail, "路径："+config) || strings.Count(detail, config) != 1 || strings.Count(detail, reason) != 1 {
					t.Error(detail)
				}
				if tc.raw == "" {
					if v.HasExactText("原文") || strings.Contains(detail, "原文：") {
						t.Error(detail)
					}
				} else if !v.HasExactText("原文") || !v.HasExactText(tc.raw) || strings.Count(text, tc.raw) != 1 || !strings.Contains(detail, "原文："+tc.raw) || strings.Count(detail, tc.raw) != 1 {
					t.Error(text, detail)
				}
			}
			if tc.host == p.Pi {
				clickAll(t, v, "使用位置　lint · Pi")
				publish()
				clickAll(t, v, "查看技术详情")
				if !v.HasExactText(gap) || v.HasText(gap+tc.raw) {
					t.Error(v.Texts())
				}
				clickAll(t, v, "关闭")
			}
			testkit.Write(t, config, tc.fixed)
			open()
			path := "项目技能　" + dir
			if err := v.Focus(path); err != nil {
				t.Fatal(err)
			}
			publish()
			if !v.Focused(path) || !v.HasExactText("实际配置：常驻自动") {
				t.Fatal(v.Texts())
			}
			clickAll(t, v, "确认更改")
			publish()
			m := a.Model()
			use, ok := m.ProjectUse(p.CanonicalPath(root), p.CanonicalPath(dir), tc.host)
			if m.Exposure == nil || m.Exposure.Err != nil || !ok || use.Level != p.Disabled || use.Registered != p.Disabled || v.HasExactText("更改档位") {
				t.Fatal(m.Exposure, use, v.Texts())
			}
		})
	}
}

func TestProjectDialogGeometry(t *testing.T) {
	for _, tc := range []struct {
		name  string
		hosts []string
	}{
		{"Pi", []string{"pi"}},
		{"Codex", []string{"codex"}},
		{"Both", []string{"pi", "codex"}},
		{"Long", []string{"codex"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			home, err := os.MkdirTemp("/tmp", "km-")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(home)
			l.Home, err = filepath.EvalSymlinks(home)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "Long" {
				l.Home = filepath.Join(l.Home, strings.Repeat("long-home-", 18))
			}
			testkit.SourceHosts(t, l, tc.hosts...)
			root := filepath.Join(l.Home, "Atlas")
			testkit.Write(t, filepath.Join(root, ".agents/skills/lint/SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
			if err := app.Open(l).AddProject(root); err != nil {
				t.Fatal(err)
			}
			posts := make(chan func(), 1)
			a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
			defer a.TerminateInFlight()
			(<-posts)()
			a.SelectScope(app.Projects)
			v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 594)
			defer v.Close()
			for _, fail := range []bool{false, true} {
				if fail {
					path := ".codex/config.toml"
					if tc.hosts[0] == "pi" {
						path = ".pi/agent/kitmesh-project-skills.json"
					}
					if err := os.MkdirAll(filepath.Join(l.Home, path), 0755); err != nil {
						t.Fatal(err)
					}
				}
				clickAll(t, v, "lint 档位 常驻自动", "停用")
				if c := a.Model().ExposurePreview; c == nil || !c.Reading || len(c.Impact.Targets) != len(tc.hosts) {
					t.Fatal(v.Texts())
				}
				dialog, ok := v.AccessByRole(ui.RoleDialog, "更改档位")
				if !ok {
					t.Fatal(v.Texts())
				}
				cancel := assertInViewport(t, v, "取消", 0, 594)
				confirm := assertInViewport(t, v, "确认更改", 0, 594)
				(<-posts)()
				v.Frame()
				ready, _ := v.AccessByRole(ui.RoleDialog, "更改档位")
				after := assertInViewport(t, v, "确认更改", 0, 594)
				back := assertInViewport(t, v, "取消", 0, 594)
				t.Logf("fail=%v dialog=%v -> %v cancel=%v -> %v confirm=%v -> %v", fail, dialog.Bounds, ready.Bounds, cancel.Bounds, back.Bounds, confirm.Bounds, after.Bounds)
				if ready.Bounds != dialog.Bounds || after.Bounds != confirm.Bounds || after.Disabled != fail {
					t.Error("弹窗位置、按钮位置或可用状态不符")
				}
				sameButton(t, v, cancel, "取消", false)
				if fail {
					assertInViewport(t, v, "不是普通文件", ready.Bounds.Y, back.Bounds.Y)
				} else {
					// 1771294 的正文按内容定高，最后一行与按钮之间只有面板的 12 点间距。
					var bottom float32
					for _, node := range v.AccessAll() {
						if node.Name == "目标用法：停用" {
							bottom = max(bottom, node.Bounds.Y+node.Bounds.H)
						}
					}
					wantHeight := bottom - ready.Bounds.Y + 12 + back.Bounds.H + 23
					if delta := ready.Bounds.H - wantHeight; delta < -0.01 || delta > 0.01 {
						t.Errorf("弹窗高度 %.2f，按正文应为 %.2f", ready.Bounds.H, wantHeight)
					}
				}
				clickAll(t, v, "取消")
			}
		})
	}
}

func TestProjectDialogMixedFailure(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "pi", "codex")
	root := filepath.Join(l.Home, "Atlas")
	testkit.Write(t, filepath.Join(root, ".agents/skills/lint/SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
	if err := app.Open(l).AddProject(root); err != nil {
		t.Fatal(err)
	}
	posts := make(chan func(), 4)
	a := app.OpenWithPost(l, func(fn func()) { posts <- fn })
	defer a.TerminateInFlight()
	(<-posts)()
	a.SelectScope(app.Projects)
	v := ui.NewTester(func() { mainWindow(a, l, newWindowState(a)) }, 860, 594)
	defer v.Close()
	preview := func(from, to string) {
		t.Helper()
		clickAll(t, v, "lint 档位 "+from, to)
		if c := a.Model().ExposurePreview; c == nil || !c.Reading || len(c.Impact.Targets) != 2 {
			t.Fatal(v.Texts())
		}
		(<-posts)()
		v.Frame()
	}
	confirm := func() {
		t.Helper()
		clickAll(t, v, "确认更改")
		(<-posts)()
		v.Frame()
	}
	disable := func() {
		t.Helper()
		preview("常驻自动", "停用")
		confirm()
		if v.HasText("未完成") || v.HasText("本次未执行") || v.HasText("请重新选择") {
			t.Fatal(v.Texts())
		}
		records, err := registry.New(l).Load()
		if err != nil || len(records.ProjectClaims) != 2 || !slices.Equal(records.ProjectClaims, a.Model().Records.ProjectClaims) {
			t.Fatal(err, records.ProjectClaims)
		}
		for _, host := range []p.Host{p.Pi, p.Codex} {
			u, ok := a.Model().ProjectUse(p.CanonicalPath(root), p.CanonicalPath(filepath.Join(root, ".agents/skills/lint")), host)
			if !ok || u.Level != p.Disabled || u.Registered != p.Disabled {
				t.Fatal(host, u)
			}
		}
	}
	pi := filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json")
	codex := filepath.Join(l.Home, ".codex/config.toml")
	reject := func() {
		t.Helper()
		before := treeDigests(t, l.Home, l.ConfigDir)
		confirm()
		assertSameDigests(t, "混选拒写", before, treeDigests(t, l.Home, l.ConfigDir))
		report := a.Model().ExposureReport
		if report == nil || len(report.Outcomes) != 2 || strings.Count(strings.Join(v.Texts(), "\n"), "未完成") != 2 || v.HasText("上次操作 · lint") || v.HasText("已完成") || v.HasText("已更改") {
			t.Fatal(v.Texts())
		}
		for _, o := range report.Outcomes {
			if o.Err == nil || !o.Unverified || o.AppliedProject {
				t.Fatal(o)
			}
		}
	}
	for _, tc := range []struct{ path, broken, host, other, raw string }{
		{pi, "!", "Pi", "Codex", "invalid character '!' looking for beginning of value"},
		{pi, "", "Pi", "Codex", "unexpected end of JSON input"},
		{codex, "[skills.\n", "Codex", "Pi", ""},
	} {
		disable()
		if !v.HasText("上次操作 · lint · Codex 已停用。") {
			t.Fatal(v.Texts())
		}
		original, err := os.ReadFile(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, tc.path, tc.broken)
		preview("停用", "常驻自动")
		reject()
		reason := tc.host + " 项目配置不可解析"
		if tc.broken == "" {
			reason += "，文件为空"
		}
		reason += "。请修复或移走该文件后重试。"
		skipped := tc.host + " 项目配置不可解析，本次未执行 " + tc.other + "。请修复 " + tc.host + " 配置后重新选择。"
		text := strings.Join(v.Texts(), "\n")
		for _, want := range []string{reason, skipped, "本次未执行，配置和登记均未改动。"} {
			if strings.Count(text, want) != 1 {
				t.Fatal(text)
			}
		}
		if v.HasText("已变化") || !v.HasExactText("路径") || !v.HasExactText(tc.path) || v.HasExactText("原文") != (tc.raw != "") || tc.raw != "" && strings.Count(text, tc.raw) != 1 {
			t.Fatal(text)
		}
		for _, o := range a.Model().ExposureReport.Outcomes {
			if hostNames([]p.Host{o.Host}) == tc.other && o.Err.Error() != skipped {
				t.Fatal(o)
			}
		}
		testkit.Write(t, tc.path, string(original))
		preview("停用", "常驻自动")
		confirm()
		if v.HasText("未完成") || v.HasText("本次未执行") || !v.HasText("上次操作 · lint · Codex 已改为常驻自动。") || !v.HasText("上次操作 · lint · Pi 已改为常驻自动。") {
			t.Fatal(v.Texts())
		}
	}

	const skipped = "项目配置已变化，本次未执行。上次确认已失效，请重新选择。"
	for _, tc := range []struct{ path, changed string }{
		{pi, "{ }\n"},
		{codex, "# 只改注释\n"},
	} {
		testkit.Write(t, pi, "{}\n")
		testkit.Write(t, codex, "# 原配置\n")
		preview("常驻自动", "停用")
		testkit.Write(t, tc.path, tc.changed)
		reject()
		text := strings.Join(v.Texts(), "\n")
		for _, o := range a.Model().ExposureReport.Outcomes {
			if o.ProjectConfigPath == tc.path {
				if len(o.Readback.Issues) != 1 || o.Readback.Issues[0].Path != tc.path || o.Readback.Issues[0].Reason != "配置文件在预览后被改动。" || o.Readback.Issues[0].RawErr != "" {
					t.Error(o.Readback.Issues)
				}
			} else if o.Err.Error() != skipped {
				t.Fatal(o)
			}
		}
		if !v.HasExactText("路径") || !v.HasExactText(tc.path) || strings.Count(text, "配置文件在预览后被改动。") != 1 || !v.HasExactText(skipped) || v.HasExactText("原文") {
			t.Fatal(text)
		}
		// 两张卡片各说明一次如何重新选择。
		if strings.Count(text, "重新选择") != 2 || strings.Count(text, "上次确认已失效，请重新选择。") != 2 {
			t.Error(text)
		}
		disable()
		preview("停用", "常驻自动")
		confirm()
	}
	preview("常驻自动", "停用")
	testkit.Write(t, pi, "!")
	reject()
	text := strings.Join(v.Texts(), "\n")
	if strings.Count(text, "Pi 项目配置不可解析。请修复或移走该文件后重试。") != 1 || strings.Count(text, "invalid character '!' looking for beginning of value") != 1 || !v.HasExactText(skipped) {
		t.Fatal(text)
	}
	testkit.Write(t, pi, "{}\n")
	disable()
}
