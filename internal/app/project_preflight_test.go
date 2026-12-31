package app_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestProjectMixedConfirmationChecksAllConfigBytes(t *testing.T) {
	for _, background := range []bool{false, true} {
		mode := "Synchronous"
		if background {
			mode = "Background"
		}
		t.Run(mode, func(t *testing.T) {
			for _, changedHost := range []p.Host{p.Pi, p.Codex} {
				t.Run(string(changedHost), func(t *testing.T) {
					l := testkit.New(t)
					testkit.SourceHosts(t, l, "pi", "codex")
					root := filepath.Join(l.Home, "Atlas")
					dir := filepath.Join(root, ".agents/skills/beta")
					pi := filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json")
					codex := filepath.Join(l.Home, ".codex/config.toml")
					testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("beta"))
					testkit.Write(t, pi, "{}\n")
					testkit.Write(t, codex, "# 保留配置\n")
					a := app.Open(l)
					if err := a.AddProject(root); err != nil {
						t.Fatal(err)
					}
					posted := make(chan func(), 2)
					if background {
						a = app.OpenWithPost(l, func(f func()) { posted <- f })
						defer a.TerminateInFlight()
						publishProjectResult(t, posted)
					}
					loc := p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)}
					items := []p.Selection{
						{Location: loc, Host: p.Codex, Level: p.Disabled},
						{Location: loc, Host: p.Pi, Level: p.Disabled},
					}
					preview := func() app.PreviewID {
						t.Helper()
						a.PreviewExposurePlan("beta", items)
						if background {
							publishProjectResult(t, posted)
						}
						c := a.Model().ExposurePreview
						if c == nil || c.ID == 0 || c.Err != nil {
							t.Fatalf("预览未完成：%+v", c)
						}
						return c.ID
					}
					confirm := func(id app.PreviewID) (*app.ExposureOutcomeReport, error) {
						t.Helper()
						err := a.ConfirmExposurePlan(id)
						if background {
							if err != nil {
								t.Fatal(err)
							}
							publishProjectResult(t, posted)
						}
						return a.Model().ExposureReport, err
					}
					id := preview()
					config, data := pi, "{ }\n"
					if changedHost == p.Codex {
						config, data = codex, "# 仅外部改动注释\n"
					}
					testkit.Write(t, config, data)
					before := disk(t, l)
					report, err := confirm(id)
					if after := disk(t, l); !reflect.DeepEqual(before, after) {
						t.Error("外改使旧确认失效，两份配置、备份和登记必须保持原字节")
					}
					if (!background && err == nil) || report == nil || report.Err == nil || len(report.Outcomes) != 2 {
						t.Fatalf("缺少两个宿主的拒写回执：错误=%v，回执=%+v", err, report)
					}
					for _, outcome := range report.Outcomes {
						if outcome.AppliedProject || outcome.Err == nil {
							t.Errorf("%s 应报告本次未成功：%+v", outcome.Host, outcome)
						}
						if outcome.Host != changedHost {
							if outcome.Err == nil || !strings.Contains(outcome.Err.Error(), "本次未执行") {
								t.Errorf("%s 应报告未执行：%v", outcome.Host, outcome.Err)
							}
							continue
						}
						if !slices.ContainsFunc(outcome.Readback.Issues, func(i p.Issue) bool {
							return i.Path == config && i.Reason == "配置文件在预览后被改动。" && i.RawErr == ""
						}) {
							t.Errorf("缺少 %s 的配置路径和外改原因：%+v", changedHost, outcome.Readback.Issues)
						}
						if outcome.Err == nil || !strings.Contains(outcome.Err.Error(), "上次确认已失效，请重新选择。") {
							t.Errorf("%s 应在确认失效时提示重新选择：%v", changedHost, outcome.Err)
						}
					}
					report, err = confirm(preview())
					if err != nil || report == nil || report.Err != nil || len(report.Outcomes) != 2 {
						t.Fatalf("看过新配置后应一次确认成功：错误=%v，回执=%+v", err, report)
					}
					m := a.Model()
					for _, host := range []p.Host{p.Pi, p.Codex} {
						use, ok := m.ProjectUse(loc.Workspace, loc.Dir, host)
						if !ok || use.Registered != p.Disabled || use.Level != p.Disabled {
							t.Errorf("%s 的配置和登记都应已停用：%+v", host, use)
						}
					}
				})
			}
		})
	}
}
