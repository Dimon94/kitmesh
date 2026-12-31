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

func dangle(t *testing.T, path string) func() {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(filepath.Dir(path), "gone"), path); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Remove(path) }
}

func unreadable(t *testing.T, dir string) func() {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	restore := func() { _ = os.Chmod(dir, 0o755) }
	t.Cleanup(restore)
	return restore
}

func checkUnread(t *testing.T, d readmodel.SurfaceDetail, path string) {
	t.Helper()
	if d.Status != readmodel.SurfaceUnverified || !d.EntryUnread || len(d.Unread) != 1 || d.Unread[0].Path != path || d.Unread[0].Reason == "" || len(d.Gaps) != 0 {
		t.Errorf("应说明 %s 读不到：状态 %v，EntryUnread %v，Unread %+v，Gaps %v，Problem %q", path, d.Status, d.EntryUnread, d.Unread, d.Gaps, d.Problem)
	}
}

func checkMissing(t *testing.T, d readmodel.SurfaceDetail) {
	t.Helper()
	if d.Status != readmodel.SurfaceMissing || d.EntryUnread || len(d.Unread) != 0 || len(d.Gaps) != 0 || d.Problem != "" {
		t.Errorf("应为尚未安装：状态 %v，EntryUnread %v，Unread %+v，Gaps %v，Problem %q", d.Status, d.EntryUnread, d.Unread, d.Gaps, d.Problem)
	}
}

func breakMarker(t *testing.T, path string) func() {
	t.Helper()
	testkit.Write(t, path, "{")
	testkit.Write(t, filepath.Join(filepath.Dir(path), "SKILL.md"), skill("alpha"))
	return func() { _ = os.RemoveAll(filepath.Dir(path)) }
}

// 所选 AI 没有入口，但它读取的位置有问题时，不能说成尚未安装。
func TestSurfaceEntryUnreadPersonal(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		host       p.Host
		spoil      func(*testing.T, string) func()
	}{
		{"根不可读", ".claude/skills", p.Claude, unreadable},
		{"同名入口悬空", ".claude/skills/alpha", p.Claude, dangle},
		{"共享根不可读", ".agents/skills", p.Pi, unreadable},
		{"归属标记损坏", ".claude/skills/alpha/.kitmesh-managed.json", p.Claude, breakMarker},
		{"入口仅大小写不同", ".claude/skills/Alpha", p.Claude, dangle},
		{"仅大小写不同的归属标记损坏", ".claude/skills/Alpha/.kitmesh-managed.json", p.Claude, breakMarker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
			_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			path := filepath.Join(l.Home, tc.path)
			restore := tc.spoil(t, path)
			a := app.Open(l)
			checkUnread(t, inspectDetail(a, sk.Row, "", tc.host), path)
			// 已有入口的 Codex 不受影响；其他 AI 的专属目录不算 Antigravity 的问题。
			if d := inspectDetail(a, sk.Row, "", p.Codex); d.EntryUnread || d.Status != readmodel.SurfacePresent {
				t.Errorf("Codex 已有入口，不应改变：%+v", d)
			}
			if tc.host == p.Claude {
				checkMissing(t, inspectDetail(a, sk.Row, "", p.Antigravity))
			}
			restore()
			checkMissing(t, inspectDetail(a, sk.Row, "", tc.host))
		})
	}
}

func TestSurfaceEntryUnreadIgnoresOtherSkills(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude")
	_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	dangle(t, filepath.Join(l.Home, ".claude/skills/alpha-2"))
	dangle(t, filepath.Join(l.Home, ".claude/skills/Alpha-3"))
	dangle(t, filepath.Join(l.Home, ".claude/skills/beta"))
	checkMissing(t, inspectDetail(app.Open(l), sk.Row, "", p.Claude))
}

func TestSurfaceEntryUnreadProject(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		host       p.Host
		spoil      func(*testing.T, string) func()
	}{
		{"根悬空", ".claude/skills", p.Claude, dangle},
		{"根不可读", ".claude/skills", p.Claude, unreadable},
		{"Antigravity 备用目录", "_agent/skills", p.Antigravity, unreadable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude", "antigravity")
			broken, clean := filepath.Join(l.Home, "broken"), filepath.Join(l.Home, "clean")
			for _, root := range []string{broken, clean} {
				testkit.Write(t, filepath.Join(root, ".codex/skills/sample/SKILL.md"), skill("sample"))
			}
			path := filepath.Join(broken, tc.path)
			restore := tc.spoil(t, path)
			a := app.Open(l)
			a.AddProject(broken)
			a.AddProject(clean)
			row := rowAt(t, a, filepath.Join(broken, ".codex/skills/sample"))
			other := rowAt(t, a, filepath.Join(clean, ".codex/skills/sample"))
			checkUnread(t, inspectDetail(a, row, row.Workspace, tc.host), path)
			checkMissing(t, inspectDetail(a, other, other.Workspace, tc.host))
			restore()
			checkMissing(t, inspectDetail(a, row, row.Workspace, tc.host))
		})
	}
}

// Git 仓库根技能的入口名取自来源地址，与显示名和原件目录名都可能不同。
func TestSurfaceEntryUnreadUsesInstalledName(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(l.Home, "local-copy")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("shown"))
	testkit.Repository(t, dir, "https://example.com/team/pack.git")
	sourceHostsWithGit(t, l, "codex", "claude", "antigravity")
	link := filepath.Join(l.Home, ".codex/skills/local-copy")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"local-copy", "shown"} {
		dangle(t, filepath.Join(l.Home, ".claude/skills", name))
	}
	a := app.Open(l)
	row := rowAt(t, a, dir)
	entry := filepath.Join(l.Home, ".claude/skills/pack")
	check := func() {
		t.Helper()
		checkMissing(t, inspectDetail(a, row, "", p.Claude))
		restore := dangle(t, entry)
		checkUnread(t, inspectDetail(a, row, "", p.Claude), entry)
		restore()
	}
	check()
	c := a.PreviewTakeover("row:shown", row.RowID)
	c = a.SelectTakeover(c.SelectedOriginal, map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
	if err := a.ConfirmExposurePlan(c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(l.Home, ".gemini/config/skills/pack/SKILL.md")); err != nil {
		t.Fatalf("实际入口名应为 pack：%v；预览 %+v", err, c)
	}
	check()
}

// 技能根本身是坏链接时，受限原因已说明同一问题，不再重复列出。
func TestSurfaceEntryUnreadSharesBlockedReason(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude")
	_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	root := filepath.Join(l.Home, ".claude/skills")
	dangle(t, root)
	d := inspectDetail(app.Open(l), sk.Row, "", p.Claude)
	if d.Status != readmodel.SurfaceUnverified || !d.EntryUnread || len(d.Unread) != 0 || len(d.Gaps) != 0 || d.Blocked == nil || d.Blocked.Path != root {
		t.Errorf("应只由受限原因说明一次：%+v", d)
	}
}

// 已登记的入口读不到时，读回失败与扫描问题说的是同一处。
func TestSurfaceEntryUnreadSharesReadbackFailure(t *testing.T) {
	for _, name := range []string{"alpha", "Alpha"} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "claude")
			_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
			root := filepath.Join(l.Home, ".claude/skills")
			if err := os.RemoveAll(filepath.Join(root, "alpha")); err != nil {
				t.Fatal(err)
			}
			entry := filepath.Join(root, name)
			dangle(t, entry)
			checkUnread(t, inspectDetail(app.Open(l), sk.Row, "", p.Claude), entry)
		})
	}
}

func TestSurfaceEntryUnreadRefusesInstall(t *testing.T) {
	for name, spoil := range map[string]func(*testing.T, string){
		"同名入口悬空": func(t *testing.T, root string) { dangle(t, filepath.Join(root, "alpha")) },
		"根不可读":   func(t *testing.T, root string) { unreadable(t, root) },
	} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude")
			_, sk, orig := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			root := filepath.Join(l.Home, ".claude/skills")
			spoil(t, root)
			a := app.Open(l)
			// 快照时临时放开读取权限，核对根内没有新增内容。
			snapshot := func() map[string]string {
				info, err := os.Stat(root)
				if err != nil {
					t.Fatal(err)
				}
				_ = os.Chmod(root, 0o755)
				defer func() { _ = os.Chmod(root, info.Mode().Perm()) }()
				return disk(t, l)
			}
			before := snapshot()
			c := a.PreviewExposurePlan("alpha@claude", []p.Selection{batch2Selection(t, a, sk.ID, orig.Path, p.Claude, p.Direct)})
			err := a.ConfirmExposurePlan(c.ID)
			after := a.Model().ExposurePreview
			t.Logf("预览：ID=%v Err=%v Skipped=%+v；确认：%v；界面：%+v", c.ID, c.Err, c.Impact.Skipped, err, after)
			if err == nil && c.Err == nil && len(c.Impact.Skipped) == 0 {
				t.Error("应拒绝开启")
			}
			if slices.ContainsFunc(a.Model().Records.Claims, func(c p.Claim) bool { return c.Host == p.Claude }) {
				t.Error("不应登记 Claude Code")
			}
			if !reflect.DeepEqual(before, snapshot()) {
				t.Error("拒绝开启时改动了登记或文件")
			}
		})
	}
}

func TestSurfaceBlockedReasonNamesRecheck(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	d := inspectDetail(app.Open(l), sk.Row, "", p.Claude)
	if d.Blocked == nil || !strings.HasSuffix(d.Blocked.Reason, "安装宿主后点「重查」。") {
		t.Errorf("应指向「重查」 %+v", d.Blocked)
	}
	if d.Status != readmodel.SurfaceMissing || d.EntryUnread {
		t.Errorf("只缺程序时没有读不到的位置 %+v", d)
	}
}
