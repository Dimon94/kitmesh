//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// projectStop 描述一个项目技能的登记档位、实际配置和入口情况。
type projectStop struct {
	host               p.Host
	registered, actual p.ExposureLevel
	badConfig          bool
	noProgram          bool
	linked             bool // 宿主入口是指向项目源码目录的链接
	arrange            func(t *testing.T, root, entry string)
}

func (c projectStop) config(home string) string {
	if c.host == p.Codex {
		return filepath.Join(home, ".codex/config.toml")
	}
	return filepath.Join(home, ".pi/agent/kitmesh-project-skills.json")
}

// open 按登记和实际配置准备项目技能，打开它的使用检查。
func (c projectStop) open(t *testing.T) (surfaceWindow, p.Locations) {
	t.Helper()
	l := testkit.New(t)
	command, folder := "pi", ".pi"
	if c.host == p.Codex {
		command, folder = "codex", ".codex"
	}
	if c.noProgram {
		command = "claude"
	}
	sourceHostsWithGitCmd(t, l, command)
	root := filepath.Join(l.Home, "Atlas")
	entry := filepath.Join(root, folder, "skills/alpha")
	dir := entry
	if c.linked {
		dir = filepath.Join(root, "source/alpha")
		if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dir, entry); err != nil {
			t.Fatal(err)
		}
	}
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 测试\n---\n")
	if err := app.Open(l).AddProject(root); err != nil {
		t.Fatal(err)
	}
	store := registry.New(l)
	records, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.actual != p.Unselected {
		impact := p.Impact{Operation: p.ProjectLevel, Scope: p.SurfaceScope{Workspace: p.CanonicalPath(root), Host: c.host},
			Targets: []p.InstallTarget{{Path: dir, Claim: p.Claim{Host: c.host, Level: c.actual}}}}
		for _, r := range projection.New(l, "").ApplyProject(impact, records) {
			if !app.Installed(r) {
				t.Fatalf("%+v", r)
			}
		}
	}
	if c.registered != p.Unselected {
		if _, err := store.Commit(registry.SetProjectExposure([]p.ProjectClaim{{Path: p.CanonicalPath(dir), Host: c.host, Level: c.registered}})); err != nil {
			t.Fatal(err)
		}
	}
	if c.badConfig {
		testkit.Write(t, c.config(l.Home), "{坏")
	}
	a := app.Open(l)
	find := func(s p.Skill) bool { return string(s.Dir) == dir }
	m := a.Model()
	i := slices.IndexFunc(m.Catalog.Skills, find)
	var row p.Row
	if i >= 0 {
		row = m.Catalog.Skills[i].Row
	} else {
		for _, r := range m.Catalog.Unattributed {
			if string(r.Dir) == dir {
				row = r
			}
		}
	}
	if row.Dir == "" {
		t.Fatal("没有找到项目技能行")
	}
	if c.arrange != nil {
		c.arrange(t, root, entry)
	}
	w := openSurfaceWindow(t, a, l)
	w.sameFiles(l, "打开", func() {
		a.InspectSkill(row, p.SurfaceScope{Host: c.host, Workspace: p.CanonicalPath(root)})
		w.view.Advance(time.Second)
	})
	w.sameFiles(l, "重查", func() { w.click("重查") })
	return w, l
}

// 登记或实际为停用时照实写，不再给调用命令。
func TestSurfaceProjectDisabled(t *testing.T) {
	for _, host := range []p.Host{p.Pi, p.Codex} {
		name := hostNames([]p.Host{host})
		found := "在 " + name + " 中找到入口"
		for _, tt := range []struct {
			label         string
			stop          projectStop
			want, exclude []string
			command       bool
		}{
			{"均停用", projectStop{registered: p.Disabled, actual: p.Disabled}, []string{"已在 " + name + " 停用", "项目文件仍保留", "回主列表重新启用"}, []string{found, "会话未核实"}, false},
			{"登记停用实际启用", projectStop{registered: p.Disabled}, []string{"登记为停用，但 " + name + " 仍可能读取", "登记与实际配置不一致"}, []string{"已在 " + name + " 停用", found}, false},
			{"登记启用实际停用", projectStop{actual: p.Disabled}, []string{"实际配置已停用，" + name + " 当前不会加载", "登记与实际配置不一致"}, []string{found}, false},
			{"登记停用实际读不到", projectStop{registered: p.Disabled, badConfig: true}, []string{"无法确认是否已在 " + name + " 停用", "项目配置不可解析", "CONFIG"}, []string{found}, false},
			{"均未停用", projectStop{}, []string{found, "已找到入口（会话未核实）"}, []string{"停用"}, true},
			{"登记启用实际读不到", projectStop{badConfig: true}, []string{found, "项目配置不可解析"}, []string{"停用"}, true},
		} {
			t.Run(name+"/"+tt.label, func(t *testing.T) {
				tt.stop.host = host
				w, l := tt.stop.open(t)
				for i, part := range tt.want {
					if part == "CONFIG" {
						tt.want[i] = tt.stop.config(l.Home)
					}
				}
				w.expect(tt.want, tt.exclude)
				if panel := w.panel(); strings.Contains(panel, "复制命令") != tt.command || strings.Contains(panel, "命令格式") {
					t.Fatalf("命令显示不符：\n%s", panel)
				}
			})
		}
	}
}

// 停用与其他情形同时存在时，两类信息都保留。
func TestSurfaceProjectDisabledCombined(t *testing.T) {
	for _, host := range []p.Host{p.Pi, p.Codex} {
		c := projectStop{host: host, registered: p.Disabled, badConfig: true, noProgram: true}
		w, l := c.open(t)
		panel := w.expect([]string{"登记为停用，但读不到实际配置。", "未检测到该宿主程序", c.config(l.Home), "安装宿主后点「重查」"}, []string{"复制命令"})
		if strings.Count(panel, unreadNext) != 1 {
			t.Error(panel)
		}
	}
	for _, host := range []p.Host{p.Pi, p.Codex} {
		name := hostNames([]p.Host{host})
		for _, tt := range []struct {
			label         string
			stop          projectStop
			want, exclude []string
		}{
			{"入口消失", projectStop{linked: true, arrange: func(t *testing.T, _, entry string) {
				if err := os.Remove(entry); err != nil {
					t.Fatal(err)
				}
			}}, []string{"未找到该宿主的入口"}, []string{"仍保留", "已找到入口", "已在 " + name + " 停用"}},
			{"同名", projectStop{arrange: func(t *testing.T, root, _ string) {
				testkit.Write(t, filepath.Join(root, ".agents/skills/alpha/SKILL.md"), "---\nname: alpha\ndescription: 另一份\n---\n")
			}}, []string{"已在 " + name + " 停用", "同名入口"}, nil},
			{"路径未核实", projectStop{arrange: func(t *testing.T, _, entry string) {
				testkit.Write(t, filepath.Join(entry, ".git"), "坏")
			}}, []string{"已在 " + name + " 停用", "未核实"}, nil},
			{"宿主受限", projectStop{noProgram: true}, []string{"已在 " + name + " 停用", name + " 受限", "未检测到该宿主程序"}, nil},
		} {
			t.Run(name+"/"+tt.label, func(t *testing.T) {
				tt.stop.host, tt.stop.registered, tt.stop.actual = host, p.Disabled, p.Disabled
				w, _ := tt.stop.open(t)
				w.expect(tt.want, append(tt.exclude, "复制命令"))
			})
		}
	}
}

// 停用后重新启用，重查恢复为找到入口并给出命令。
func TestSurfaceProjectReenabled(t *testing.T) {
	for _, host := range []p.Host{p.Pi, p.Codex} {
		name := hostNames([]p.Host{host})
		t.Run(name, func(t *testing.T) {
			w, l := projectStop{host: host, registered: p.Disabled, actual: p.Disabled}.open(t)
			w.expect([]string{"已在 " + name + " 停用"}, nil)
			row := w.a.Model().Catalog.Unattributed[0]
			plan := w.a.PreviewExposurePlan("project-reenable", []p.Selection{{
				Location: p.Location{RowID: row.RowID, Dir: row.Dir, DirectoryID: row.DirectoryID, Workspace: p.CanonicalPath(filepath.Join(l.Home, "Atlas"))},
				Host:     host, Level: p.Direct,
			}})
			if plan.ID == 0 || plan.Err != nil {
				t.Fatalf("启用预览失败 %+v", plan)
			}
			if err := w.a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			w.click("重查")
			w.expect([]string{"在 " + name + " 中找到入口", "复制命令"}, []string{"停用"})
		})
	}
}
