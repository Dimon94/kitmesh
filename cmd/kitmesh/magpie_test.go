package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestMagpieReadOnly(t *testing.T) {
	loc := testkit.New(t)
	magpie := filepath.Join(loc.Home, ".config", "magpie")
	library := filepath.Join(magpie, "library", "skills")
	shared := filepath.Join(loc.Home, ".agents", "skills")
	syncRoot := filepath.Join(loc.Home, "sync")
	actualShared := filepath.Join(syncRoot, ".agents", "skills")
	registry := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh")
	write := func(dir, description string) {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: launch\ndescription: "+description+"\n---\n")
	}
	write(filepath.Join(library, "launch"), "magpie-direct")
	write(filepath.Join(library, "stale"), "unlisted-link")
	write(filepath.Join(actualShared, "plain"), "ordinary-copy")
	write(filepath.Join(syncRoot, ".config", "magpie", "library", "skills", "launch"), "ordinary-relative")
	if err := os.Mkdir(filepath.Dir(shared), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(actualShared, shared); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../.config/magpie/library/skills/launch", filepath.Join(actualShared, "relative")); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(magpie, "library.json"), `{
  "skills": [
    {"name":"launch","agents":["codex","copilot"]},
    {"name":"paused","agents":["pi"],"offHere":true}
  ],
  "applied": {"claude":{"skills":["stale"]}}
}`)
	testkit.Write(t, filepath.Join(registry, "registry.json"), `{"schemaVersion":1, "sourceMappings":{}, "checkoutObservations":{}, "projectScanRoots":[]}`)
	testkit.Write(t, filepath.Join(registry, "magpie-takeover-journal.json"), fmt.Sprintf(
		`{"skills":[{"phase":"completed","originalSourcePath":%q,"relocatedSourcePath":%q}]}`,
		filepath.Join(library, "stale"), filepath.Join(shared, "plain")))
	direct := filepath.Join(shared, "launch")
	for _, name := range []string{"launch", "stale"} {
		target, err := filepath.Rel(actualShared, filepath.Join(library, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(shared, name)); err != nil {
			t.Fatal(err)
		}
	}
	before := magpieDisk(t, loc)

	a := app.Open(loc)
	a.Rescan()
	m := a.Model()
	skills := m.Catalog.Magpie
	if m.Blocked != nil || len(skills) != 2 || skills[0].Name != "launch" ||
		!slices.Equal(skills[0].Agents, []string{"codex", "copilot"}) ||
		skills[1].Name != "paused" || !skills[1].OffHere || len(skills[1].Installations) != 0 {
		t.Fatalf("名单或本机停用状态错误，登记错误 %v，名单 %+v", m.Blocked, skills)
	}
	if entries := skills[0].Installations; len(entries) != 1 || entries[0].AsFound != direct ||
		entries[0].Dir != p.CanonicalPath(filepath.Join(library, "launch")) ||
		!slices.Equal(entries[0].Hosts, []p.Host{p.Codex, p.Pi, p.Antigravity}) {
		t.Fatalf("入口路径或读者错误 %+v", entries)
	}

	const message = "Magpie 当前无限定作用域的写入口，无法安全接管，请在 Magpie 内手动处理"
	icon, err := ui.DecodeBitmap(iconPNG)
	if err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(func() { mainWindow(a, loc, icon) }, 940, 720)
	defer view.Close()
	checkText := func(want string) {
		t.Helper()
		if !slices.Contains(view.Texts(), want) {
			t.Fatalf("缺少 %q，窗口文本 %q", want, view.Texts())
		}
	}
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
		view.Frame()
	}
	checkText(message)
	for _, query := range []string{"magpie-direct", "ordinary-copy", "ordinary-relative", "unlisted-link"} {
		a.Search(query)
		view.Frame()
		checkText(query)
		if marked := slices.Contains(view.Texts(), "Magpie 分发入口"); marked != (query == "magpie-direct") {
			t.Fatalf("%s 的 Magpie 行归属错误，窗口文本 %q", query, view.Texts())
		}
	}
	click("设置")
	for _, want := range []string{message, "Magpie 名单　codex · copilot", "入口读者　Codex · Pi · Antigravity", direct, "本机停用"} {
		checkText(want)
	}
	section, ok := view.AccessByRole(ui.RoleGroup, "Magpie 分发")
	if !ok {
		t.Fatal("设置中缺少 Magpie 分发区域")
	}
	subtree := map[uint64]bool{section.ID: true}
	for _, node := range view.AccessAll() {
		if !subtree[node.ParentID] {
			continue
		}
		subtree[node.ID] = true
		switch node.Role {
		case ui.RoleGroup, ui.RoleStatus, ui.RoleText:
		default:
			t.Fatalf("Magpie 设置含非文本操作 %+v", node)
		}
	}
	click("完成")
	checkText(message)
	if after := magpieDisk(t, loc); !reflect.DeepEqual(before, after) {
		t.Fatal("扫描或查看改变了隔离目录、文件字节或软链接")
	}
	t.Log("技能页、技能行和设置状态已读回。登记、名单、历史、技能文件和链接保持原样。")
}

func TestMagpieReadOnlyBlocksInstallation(t *testing.T) {
	loc := testkit.New(t)
	magpie := filepath.Join(loc.Home, ".config", "magpie")
	dir := filepath.Join(magpie, "library", "skills", "launch")
	ordinary := filepath.Join(loc.Home, "independent", "launch")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: launch\ndescription: retained-magpie\n---\n")
	testkit.Write(t, filepath.Join(ordinary, "SKILL.md"), "---\nname: launch\ndescription: independent-original\n---\n")
	codex := filepath.Join(loc.Home, ".codex", "skills")
	if err := os.MkdirAll(codex, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, filepath.Join(codex, "launch")); err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, loc, "claude", "codex")

	a := app.Open(loc)
	onlyLibrary := map[p.Host]p.ExposureLevel{}
	claude := map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}
	selectSource := func(dir string, targets map[p.Host]p.ExposureLevel) *app.SourcePreview {
		t.Helper()
		a.PreviewSource(dir)
		v := a.Model().Preview
		if v == nil || len(v.Candidates) != 1 {
			t.Fatalf("未读回原件 %s，预览 %+v", dir, v)
		}
		a.SelectInstall([]p.SkillID{v.Candidates[0].ID}, targets)
		return a.Model().Preview
	}
	for _, original := range []string{dir, ordinary} {
		v := selectSource(original, onlyLibrary)
		if v.Review == nil {
			t.Fatalf("无法预置隔离登记 %+v", v)
		}
		a.ConfirmInstall(v.Review.ID)
		if v = a.Model().Preview; v.Result == nil {
			t.Fatalf("隔离登记未写入 %+v", v)
		}
	}

	const message = "Magpie 当前无限定作用域的写入口，无法安全接管，请在 Magpie 内手动处理"
	blocked := func() {
		t.Helper()
		if v := a.Model().Preview; v == nil || v.Review != nil || v.Result != nil || v.Err == nil || v.Err.Error() != message {
			t.Fatalf("Magpie 原件未拒绝写入 %+v", v)
		}
	}
	manifest := filepath.Join(magpie, "library.json")
	const listed = `{"skills":[{"name":"launch","agents":["codex","claude"]}]}`
	for _, targets := range []map[p.Host]p.ExposureLevel{claude, onlyLibrary} {
		testkit.Write(t, manifest, `{"skills":[]}`)
		a.Rescan()
		v := selectSource(dir, targets)
		if v.Review == nil || len(v.Review.Impact.Targets) != len(targets) {
			t.Fatalf("名单改变前应能确认 %+v", v)
		}
		testkit.Write(t, manifest, listed)
		before := magpieDisk(t, loc)
		a.ConfirmInstall(v.Review.ID)
		blocked()
		if after := magpieDisk(t, loc); !reflect.DeepEqual(before, after) {
			t.Fatal("使用旧确认改变了隔离目录或登记")
		}
	}

	a.Rescan()
	before := magpieDisk(t, loc)
	a.Search("retained-magpie")
	row := a.Model().Library.Groups[0].Rows[0]
	icon, err := ui.DecodeBitmap(iconPNG)
	if err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(func() { mainWindow(a, loc, icon) }, 940, 720)
	defer view.Close()
	if !slices.Contains(view.Texts(), "Magpie 分发入口") || !slices.Contains(view.Texts(), dir) {
		t.Fatal("技能行未保留状态和原件路径", view.Texts())
	}
	if _, ok := view.AccessByRole(ui.RoleButton, "预览安装　"+dir); ok {
		t.Error("Magpie 原件行仍提供安装")
	}
	a.Search("independent-original")
	view.Frame()
	if _, ok := view.AccessByRole(ui.RoleButton, "预览安装　"+ordinary); !ok {
		t.Fatal("同名独立原件失去安装入口", view.Texts())
	}

	a.PreviewRetained(row.RowID, row.Dir)
	blocked()
	for _, targets := range []map[p.Host]p.ExposureLevel{onlyLibrary, claude} {
		selectSource(dir, targets)
		blocked()
	}
	if v := selectSource(ordinary, claude); v.Review == nil || len(v.Review.Impact.Targets) != 1 {
		t.Fatalf("同名独立原件无法预览安装 %+v", v)
	}
	a.CancelPreview()
	if after := magpieDisk(t, loc); !reflect.DeepEqual(before, after) {
		t.Fatal("被拒绝的预览或允许查看的预览改变了隔离目录或登记")
	}
	t.Log("已登记 Magpie 原件的安装入口、预览和旧确认均已阻断。同名独立原件仍可预览安装。")
}

func magpieDisk(t *testing.T, loc p.Locations) map[string]struct {
	Mode fs.FileMode
	Time time.Time
	Data string
} {
	t.Helper()
	type state = struct {
		Mode fs.FileMode
		Time time.Time
		Data string
	}
	disk := make(map[string]state)
	for _, root := range []string{loc.Home, loc.ConfigDir} {
		err := filepath.WalkDir(root, func(path string, dir fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := dir.Info()
			if err != nil {
				return err
			}
			file := state{Mode: info.Mode(), Time: info.ModTime()}
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				file.Data, err = os.Readlink(path)
			case info.Mode().IsRegular():
				var data []byte
				data, err = os.ReadFile(path)
				file.Data = string(data)
			}
			disk[path] = file
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return disk
}
