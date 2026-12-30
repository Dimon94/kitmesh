package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestSurfaceScopeAmbiguityS4(t *testing.T) {
	for _, name := range []string{"AmbiguityOnly", "SwitchProjects"} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "claude")
			atlas, other := filepath.Join(l.Home, "Atlas"), filepath.Join(l.Home, "Other")
			install := func(root, slug, skill string) string {
				dir := filepath.Join(root, ".claude", "skills", slug)
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+skill+"\ndescription: "+filepath.Base(root)+slug+"\n---\n"+slug)
				return dir
			}
			first := install(atlas, "release", "release")
			sibling := install(other, "release", "release")
			a := app.Open(l)
			for _, root := range []string{atlas, other} {
				if err := a.AddProject(root); err != nil {
					t.Fatal(err)
				}
			}
			before := string(registryBytes(t, l))
			a.SelectScope(app.Projects)
			state := newWindowState(a)
			state.scope.Set(windowScope{Kind: app.Projects, Project: p.CanonicalPath(atlas)})
			view := ui.NewTester(func() { setTheme(); library(a, state, exposureDialog(a)) }, 860, 640)
			defer view.Close()
			click := func(labels ...string) {
				t.Helper()
				for _, label := range labels {
					if err := view.Click(label); err != nil {
						t.Fatal(err, view.Texts())
					}
					view.Advance(time.Second)
				}
			}
			click("展开 release", "更多 release", "使用位置", "查看技术详情")
			check := func(want, exclude string, ambiguity bool) string {
				t.Helper()
				v := a.Model().Inspection
				if v == nil || v.Report.Scope.Host != p.Claude || string(v.Report.Scope.Workspace) != want || string(v.Row.Dir) != first {
					t.Fatalf("选择或范围错误 %+v", v)
				}
				_, panel, ok := strings.Cut(strings.Join(view.Texts(), " "), "使用检查")
				if !ok || !strings.Contains(panel, "收起技术详情") {
					t.Fatal("未打开原面板", panel)
				}
				if strings.Contains(panel, exclude) || strings.Contains(panel, "遮蔽") {
					t.Error("串入其他项目路径或误报个人遮蔽")
				}
				for _, path := range v.Report.Paths {
					for _, r := range path.Routes {
						if string(r.Workspace) != want || strings.HasPrefix(r.Path, exclude) {
							t.Error("跨项目路由", r)
						}
					}
				}
				for _, pair := range v.Report.Collisions {
					if pair.Shadows || string(pair.First.Workspace) != want || string(pair.Second.Workspace) != want {
						t.Error("错误同名关系", pair)
					}
				}
				d := v.Detail
				if want == atlas {
					if len(d.Entries) != 1 || string(d.Entries[0].Dir) != first || d.Command != "/release" || !strings.Contains(panel, "复制命令") || !view.HasExactText("/release") {
						t.Errorf("Atlas 未保留原目标或命令 %+v", d)
					}
				} else if len(d.Entries) != 0 || d.CommandDir != "" || d.Command != "" || strings.Contains(panel, "复制命令") || view.HasExactText("/release") {
					t.Errorf("Other 继承了原目标或命令 %+v", d)
				}
				if strings.Contains(panel, "检测到同名入口") != ambiguity || (d.Status == readmodel.SurfaceConflict) != ambiguity || strings.Contains(panel, "同范围歧义") != ambiguity {
					t.Errorf("同范围歧义应为 %v", ambiguity)
				}
				return panel
			}
			if name == "AmbiguityOnly" {
				second := install(atlas, "second", "release")
				click("重查")
				panel := check(atlas, other, true)
				if !strings.Contains(panel, first) || !strings.Contains(panel, second) || len(a.Model().Inspection.Report.Collisions) != 1 {
					t.Error("两条同范围入口未同时列出")
				}
			} else {
				switchTo := func(key ui.Key) {
					click("选择检查范围")
					view.Key(0, key)
					view.Key(0, ui.KeyEnter)
					view.Advance(time.Second)
				}
				if !strings.Contains(check(atlas, other, false), first) {
					t.Error("初始入口缺失")
				}
				switchTo(ui.KeyDown)
				for i := 0; i < 2; i++ {
					if i == 1 {
						install(other, "unrelated-a", "build")
						install(other, "unrelated-b", "build")
						click("重查")
						pairs := a.Model().Inspection.Report.Collisions
						if len(pairs) != 1 || pairs[0].Host != p.Claude || pairs[0].Name != "build" {
							t.Fatal("缺少其他名称的真实冲突", pairs)
						}
					}
					panel := check(other, atlas, false)
					d := a.Model().Inspection.Detail
					if d.Status != readmodel.SurfaceMissing || len(d.Conflicts) != 0 || len(d.SameNameHints) != 1 || d.SameNameHints[0].AsFound != sibling || !strings.Contains(panel, "当前范围无入口") || !strings.Contains(panel, sibling) || !strings.Contains(panel, "同名线索") || strings.Contains(panel, "unrelated-") {
						t.Error("Other 应仅列一条同名线索", panel)
					}
				}
				second := install(other, "second", "release")
				click("重查")
				if text := check(other, atlas, true); !strings.Contains(text, sibling) || !strings.Contains(text, second) {
					t.Error("Other 的两个入口应只报告歧义，不继承命令")
				}
				switchTo(ui.KeyUp)
				check(atlas, other, false)
				click("重查")
				if !strings.Contains(check(atlas, other, false), first) {
					t.Error("回切后原入口缺失")
				}
			}
			if string(registryBytes(t, l)) != before {
				t.Error("改动登记")
			}
		})
	}
}
