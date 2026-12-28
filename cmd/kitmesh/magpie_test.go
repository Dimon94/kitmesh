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
	registry := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh")
	write := func(dir, description string) {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: launch\ndescription: "+description+"\n---\n")
	}
	write(filepath.Join(library, "launch"), "magpie-direct")
	write(filepath.Join(library, "stale"), "unlisted-link")
	write(filepath.Join(shared, "plain"), "ordinary-copy")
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
		target, err := filepath.Rel(shared, filepath.Join(library, name))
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
	for _, query := range []string{"magpie-direct", "ordinary-copy", "unlisted-link"} {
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
