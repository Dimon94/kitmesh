//go:build !windows

package app_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func inspectDetail(a *app.App, row p.Row, workspace p.CanonicalPath, host p.Host) readmodel.SurfaceDetail {
	a.InspectSkill(row, p.SurfaceScope{Workspace: workspace, Host: host})
	return a.Model().Inspection.Detail
}

func rowAt(t *testing.T, a *app.App, dir string) p.Row {
	t.Helper()
	for _, e := range a.Model().Scan.Catalog.Installations {
		if string(e.Dir) == dir {
			return p.Row{RowID: e.RowID, Name: e.Name, Dir: e.Dir, Workspace: e.Workspace}
		}
	}
	t.Fatalf("没有技能行 %s", dir)
	return p.Row{}
}

func readOnly(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

// Claude Code 从未登记且程序未装，Codex 的个人目录不可写。两者的原因不能互相代替。
func TestSurfaceHostReasonS2(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	claude, codex := filepath.Join(l.Home, ".claude/skills"), filepath.Join(l.Home, ".codex/skills")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	readOnly(t, codex)
	a := app.Open(l)
	before := disk(t, l)
	checkCodex := func() {
		t.Helper()
		d := inspectDetail(a, sk.Row, "", p.Codex)
		if !slices.Contains(d.Gaps, codex) || d.Blocked == nil || d.Blocked.Path != codex || !strings.Contains(d.Blocked.Reason, "无法写入") {
			t.Errorf("Codex 应保留自己的问题 %+v %v", d.Blocked, d.Gaps)
		}
	}
	d := inspectDetail(a, sk.Row, "", p.Claude)
	if len(d.Gaps) != 0 || d.Blocked == nil || d.Blocked.Path != claude || !strings.Contains(d.Blocked.Reason, "未检测到") {
		t.Errorf("Claude Code 应只有自己的原因 %+v %v", d.Blocked, d.Gaps)
	}
	if !slices.ContainsFunc(d.Entries, func(e p.Installation) bool { return e.Root == codex }) {
		t.Error("技术详情应保留 Codex 入口")
	}
	checkCodex()
	if !reflect.DeepEqual(before, disk(t, l)) {
		t.Error("检查改动了登记或文件")
	}

	testkit.SourceHosts(t, l, "codex", "claude")
	before = disk(t, l)
	if d = inspectDetail(a, sk.Row, "", p.Claude); d.Blocked != nil || len(d.Gaps) != 0 {
		t.Errorf("恢复程序后仍有受限原因 %+v %v", d.Blocked, d.Gaps)
	}
	checkCodex()
	if !reflect.DeepEqual(before, disk(t, l)) {
		t.Error("重查改动了登记或文件")
	}
	// 重查只更新使用检查，主列表须重新扫描。
	a.CloseInspection()
	if slices.Contains(a.Model().InstalledHosts, p.Claude) {
		t.Error("关闭检查不应更新主列表")
	}
	a.Rescan()
	if !slices.Contains(a.Model().InstalledHosts, p.Claude) {
		t.Error("重新扫描后主列表应包含 Claude Code")
	}
}

func TestSurfaceSharedRootReasonS2(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
	root := filepath.Join(l.Home, ".agents/skills")
	dir := filepath.Join(root, "sample")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("sample"))
	// 损坏的 Git 指针让扫描在共享根报告问题，入口仍可读取。
	testkit.Write(t, filepath.Join(root, ".git"), "gitdir: missing\n")
	a := app.Open(l)
	row := rowAt(t, a, dir)
	for host, want := range map[p.Host]bool{p.Codex: true, p.Pi: true, p.Antigravity: true, p.Claude: false} {
		d := inspectDetail(a, row, "", host)
		if slices.Contains(d.Gaps, root) != want || len(d.Entries) != 1 {
			t.Errorf("%s 共享目录问题应为 %v，实际 %v，入口 %v", host, want, d.Gaps, d.Entries)
		}
	}
}

func TestSurfaceSkillReasonForEveryHostS2(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
	dir := filepath.Join(l.Home, ".codex/skills/sample")
	file := filepath.Join(dir, "data.txt")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("sample"))
	testkit.Write(t, file, "正文")
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	a := app.Open(l)
	row := rowAt(t, a, dir)
	for _, host := range []p.Host{p.Codex, p.Claude, p.Pi, p.Antigravity} {
		if d := inspectDetail(a, row, "", host); !slices.Contains(d.Gaps, file) {
			t.Errorf("%s 缺少技能自身的问题 %v", host, d.Gaps)
		}
	}
}

// 项目检查只保留程序本身的限制，不借用个人目录的路径或权限。
func TestSurfaceProjectReasonS2(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	project := filepath.Join(l.Home, "project")
	dir := filepath.Join(project, ".agents/skills/sample")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("sample"))
	codex := filepath.Join(l.Home, ".codex/skills")
	if err := os.MkdirAll(codex, 0o755); err != nil {
		t.Fatal(err)
	}
	readOnly(t, codex)
	a := app.Open(l)
	a.AddProject(project)
	row := rowAt(t, a, dir)
	if d := inspectDetail(a, row, row.Workspace, p.Codex); d.Blocked != nil || len(d.Gaps) != 0 {
		t.Errorf("个人目录不可写不应限制项目 %+v %v", d.Blocked, d.Gaps)
	}
	if d := inspectDetail(a, row, row.Workspace, p.Pi); d.Blocked == nil || d.Blocked.Path != "" || !strings.Contains(d.Blocked.Reason, "未检测到") {
		t.Errorf("项目应提示程序未检测到且不带个人路径 %+v", d.Blocked)
	}
	// 程序文件存在但不可执行时，路径指向程序本身，对项目同样适用。
	cmd := filepath.Join(l.Home, ".local/bin/pi")
	testkit.Write(t, cmd, "")
	if err := os.Chmod(cmd, 0o644); err != nil {
		t.Fatal(err)
	}
	if d := inspectDetail(a, row, row.Workspace, p.Pi); d.Blocked == nil || d.Blocked.Path != cmd || !strings.Contains(d.Blocked.Reason, "没有执行权限") {
		t.Errorf("项目应保留程序本身的问题 %+v", d.Blocked)
	}
}
