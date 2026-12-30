package app_test

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestProjectConfirmationWithUnchangedRegistry(t *testing.T) {
	for _, tc := range []struct {
		name string
		host p.Host
		next p.ExposureLevel
	}{
		{"CodexRestore", p.Codex, p.Direct},
		{"PiRestore", p.Pi, p.Direct},
		{"PiRepairIndex", p.Pi, p.Indexed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, string(tc.host))
			root := filepath.Join(l.Home, "Atlas")
			dir := filepath.Join(root, ".agents/skills/beta")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("beta"))
			a := app.Open(l)
			if err := a.AddProject(root); err != nil {
				t.Fatal(err)
			}
			scope := p.SurfaceScope{Workspace: p.CanonicalPath(root), Host: tc.host}
			sel := p.Selection{Location: p.Location{Workspace: scope.Workspace, Dir: p.CanonicalPath(dir)}, Host: tc.host, Level: tc.next}
			if tc.next == p.Direct {
				impact := p.Impact{Scope: scope, Operation: p.ProjectLevel, Targets: []p.InstallTarget{
					{Path: dir, Claim: p.Claim{Host: tc.host, Level: p.Disabled}},
				}}
				got := projection.New(l, "").ApplyProject(impact, a.Model().Records)
				if len(got) != 1 || !app.Installed(got[0]) {
					t.Fatal(got)
				}
			} else {
				first := a.PreviewExposurePlan("beta", []p.Selection{sel})
				if first.ID == 0 {
					t.Fatal(first.Err)
				}
				if err := a.ConfirmExposurePlan(first.ID); err != nil {
					t.Fatal(err)
				}
				indexes, err := filepath.Glob(filepath.Join(support(l), "project-indexes/pi/*/catalog.tsv"))
				if err != nil || len(indexes) != 1 {
					t.Fatal(indexes, err)
				}
				if err := os.Remove(indexes[0]); err != nil {
					t.Fatal(err)
				}
			}
			a.Rescan()
			use, ok := a.Model().ProjectUse(scope.Workspace, sel.Location.Dir, tc.host)
			wantBefore := p.Disabled
			if tc.next == p.Indexed {
				wantBefore = p.Unselected
			}
			if !ok || use.Expected() != tc.next || use.Level != wantBefore {
				t.Fatalf("夹具未产生预期差异：%+v", use)
			}
			before := disk(t, l)[filepath.Join(support(l), "registry.json")]
			c := a.PreviewExposurePlan("beta", []p.Selection{sel})
			if c.ID == 0 {
				t.Fatal(c.Err)
			}
			if err := a.ConfirmExposurePlan(c.ID); err != nil {
				t.Fatal(err)
			}
			report := a.Model().ExposureReport
			if report == nil || report.Err != nil || len(report.Outcomes) != 1 {
				t.Fatalf("缺少成功回执：%+v", report)
			}
			outcome := report.Outcomes[0]
			after, _ := a.Model().ProjectUse(scope.Workspace, sel.Location.Dir, tc.host)
			if outcome.Err != nil || outcome.RegistryPending || outcome.Unverified || !outcome.AppliedProject || !app.Installed(outcome.Readback) ||
				after.Level != tc.next || after.Expected() != tc.next || before != disk(t, l)[filepath.Join(support(l), "registry.json")] {
				t.Fatalf("配置和登记没有一致收口：%+v，回执 %+v", after, outcome)
			}
		})
	}
}

func TestProjectConfirmationRefusesUnsafeCodexWrite(t *testing.T) {
	for _, name := range []string{"InlineConfig", "HostRemoved"} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			root := filepath.Join(l.Home, "Atlas")
			dir := filepath.Join(root, ".agents/skills/beta")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("beta"))
			cfg := filepath.Join(l.Home, ".codex/config.toml")
			testkit.Write(t, cfg, "# 保留注释\n[skills]\nconfig = []\n\n[mcp_servers.docs]\ncommand = 'docs'\n")
			if name == "HostRemoved" {
				testkit.Write(t, cfg, "# 保留注释\n")
			}
			a := app.Open(l)
			if err := a.AddProject(root); err != nil {
				t.Fatal(err)
			}
			sel := p.Selection{Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)}, Host: p.Codex, Level: p.Disabled}
			c := a.PreviewExposurePlan("beta", []p.Selection{sel})
			if c.ID == 0 {
				t.Fatal(c.Err)
			}
			want := "无法安全合并"
			if name == "HostRemoved" {
				host := "codex"
				if runtime.GOOS == "windows" {
					host += ".cmd"
				}
				if err := os.Remove(filepath.Join(l.Home, "bin", host)); err != nil {
					t.Fatal(err)
				}
				want = "上次确认已失效"
			}
			before := disk(t, l)
			if err := a.ConfirmExposurePlan(c.ID); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("拒写应说明 %s：%v", want, err)
			}
			if after := disk(t, l); !reflect.DeepEqual(before, after) {
				t.Fatalf("拒写后配置、登记或备份改变：\n%s", after[cfg])
			}
			if err := a.ConfirmExposurePlan(c.ID); err != nil {
				t.Fatalf("旧确认不可重放：%v", err)
			}
		})
	}
}
