package app_test

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func publishProjectResult(t *testing.T, posted <-chan func()) {
	t.Helper()
	select {
	case f := <-posted:
		f()
	case <-time.After(5 * time.Second):
		t.Fatal("未收到项目读取或提交结果")
	}
}

func TestProjectConfigDriftSeparatesFailureDetails(t *testing.T) {
	const expired = "上次确认已失效，请重新选择。"
	for _, mode := range []string{"Synchronous", "Background"} {
		t.Run(mode, func(t *testing.T) {
			for _, tc := range []struct {
				name, invalid, raw string
				host               p.Host
			}{
				{"PiEmpty", "", "unexpected end of JSON input", p.Pi},
				{"PiMalformed", "{]", "invalid character ']' looking for beginning of object key string", p.Pi},
				{"CodexMalformed", "[skills.\n", "", p.Codex},
			} {
				t.Run(tc.name, func(t *testing.T) {
					l := testkit.New(t)
					testkit.SourceHosts(t, l, "pi", "codex")
					root := filepath.Join(l.Home, "Atlas")
					dir := filepath.Join(root, ".agents/skills/beta")
					pi := filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json")
					codex := filepath.Join(l.Home, ".codex/config.toml")
					testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("beta"))
					testkit.Write(t, pi, "{}\n")
					testkit.Write(t, codex, "# 保留原配置\n")
					a := app.Open(l)
					if err := a.AddProject(root); err != nil {
						t.Fatal(err)
					}
					posted := make(chan func(), 2)
					background := mode == "Background"
					if background {
						a = app.OpenWithPost(l, func(f func()) { posted <- f })
						defer a.TerminateInFlight()
						publishProjectResult(t, posted)
					}
					loc := p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)}
					a.PreviewExposurePlan("beta", []p.Selection{
						{Location: loc, Host: p.Codex, Level: p.Disabled},
						{Location: loc, Host: p.Pi, Level: p.Disabled},
					})
					if background {
						publishProjectResult(t, posted)
					}
					plan := a.Model().ExposurePreview
					if plan == nil || plan.ID == 0 {
						t.Fatalf("配置正常时应生成确认凭据：%+v", plan)
					}
					config, hostName := pi, "Pi"
					if tc.host == p.Codex {
						config, hostName = codex, "Codex"
					}
					testkit.Write(t, config, tc.invalid)
					before := disk(t, l)
					err := a.ConfirmExposurePlan(plan.ID)
					if background {
						if err != nil {
							t.Fatal(err)
						}
						publishProjectResult(t, posted)
					} else if err == nil {
						t.Fatal("配置漂移时必须拒绝确认")
					}
					if !reflect.DeepEqual(before, disk(t, l)) {
						t.Error("配置漂移后改变了两边配置、登记或其他文件")
					}
					report := a.Model().ExposureReport
					if report == nil || report.Err == nil || len(report.Outcomes) != 2 {
						t.Fatalf("缺少两项拒写回执：%+v", report)
					}
					assertExpired := func(err error) {
						t.Helper()
						if err == nil || !strings.Contains(err.Error(), expired) ||
							strings.Contains(err.Error(), config) || tc.raw != "" && strings.Contains(err.Error(), tc.raw) {
							t.Errorf("确认失效文案应与配置路径、原文分开：%v", err)
						}
					}
					assertExpired(report.Err)
					for _, outcome := range report.Outcomes {
						assertExpired(outcome.Err)
						if outcome.AppliedProject {
							t.Errorf("%s 不应标为已执行", outcome.Host)
						}
						issues := outcome.Readback.Issues
						if outcome.Host == tc.host {
							if len(issues) != 1 || issues[0].Path != config || issues[0].RawErr != tc.raw ||
								!strings.HasPrefix(issues[0].Reason, hostName+" 项目配置不可解析") ||
								!strings.Contains(issues[0].Reason, "请修复或移走该文件后重试") ||
								tc.raw != "" && strings.Contains(issues[0].Reason, tc.raw) {
								t.Errorf("%s 的路径、原因、解析器原文应分开：%+v", tc.host, issues)
							}
						} else if len(issues) != 0 || outcome.Err == nil || !strings.Contains(outcome.Err.Error(), "未执行") {
							t.Errorf("%s 应报告未执行：错误=%v，问题=%+v", outcome.Host, outcome.Err, issues)
						}
					}
					a.RecheckExposure()
					if background {
						publishProjectResult(t, posted)
					}
					rechecked := a.Model().ExposureReport
					summary := strings.Join(rechecked.RecheckSummary, "\n")
					if !rechecked.Rechecked || !strings.Contains(summary, "状态未知") ||
						!strings.Contains(summary, "项目配置不可解析") || tc.raw != "" && strings.Contains(summary, tc.raw) {
						t.Errorf("重查的未知状态只应显示原因：%s", summary)
					}
				})
			}
		})
	}
}

func TestPiProjectConfirmPreservesInvalidConfig(t *testing.T) {
	const malformed = "{]"
	const syntaxError = "invalid character ']' looking for beginning of object key string"
	for _, mode := range []string{"Synchronous", "Background"} {
		t.Run(mode, func(t *testing.T) {
			for _, tc := range []struct {
				name       string
				beforeScan string
				afterScan  *string
				mixed      bool
				wantRaw    string
			}{
				{name: "EmptyBeforeScan", wantRaw: "unexpected end of JSON input"},
				{name: "EmptyAfterScan", beforeScan: "{}", afterScan: new(""), wantRaw: "unexpected end of JSON input"},
				{name: "EmptyMixed", beforeScan: "{}", afterScan: new(""), mixed: true, wantRaw: "unexpected end of JSON input"},
				{name: "Missing"},
				{name: "Malformed", beforeScan: malformed, wantRaw: syntaxError},
				{name: "MalformedMixedBeforeScan", beforeScan: malformed, mixed: true, wantRaw: syntaxError},
				{name: "MalformedMixedAfterScan", beforeScan: "{}", afterScan: new(malformed), mixed: true, wantRaw: syntaxError},
			} {
				t.Run(tc.name, func(t *testing.T) {
					l := testkit.New(t)
					testkit.SourceHosts(t, l, "pi", "codex")
					root := filepath.Join(l.Home, "Atlas")
					dir := filepath.Join(root, ".agents/skills/beta")
					config := filepath.Join(l.Home, ".pi/agent/kitmesh-project-skills.json")
					testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("beta"))
					if tc.wantRaw != "" {
						testkit.Write(t, config, tc.beforeScan)
					}
					if tc.mixed {
						testkit.Write(t, filepath.Join(l.Home, ".codex/config.toml"), "# 保留原配置\n")
					}
					a := app.Open(l)
					if err := a.AddProject(root); err != nil {
						t.Fatal(err)
					}
					posted := make(chan func(), 2)
					background := mode == "Background"
					if background {
						a = app.OpenWithPost(l, func(f func()) { posted <- f })
						defer a.TerminateInFlight()
						publishProjectResult(t, posted)
					}
					if tc.afterScan != nil {
						testkit.Write(t, config, *tc.afterScan)
					}
					items := []p.Selection{{
						Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)},
						Host:     p.Pi, Level: p.Disabled,
					}}
					if tc.mixed {
						codex := items[0]
						codex.Host = p.Codex
						items = append(items, codex)
					}
					a.PreviewExposurePlan("beta", items)
					if background {
						publishProjectResult(t, posted)
					}
					plan := a.Model().ExposurePreview
					if plan == nil || plan.ID == 0 || plan.Err != nil {
						t.Fatalf("缺少可确认的项目预览：%+v", plan)
					}
					if tc.wantRaw != "" {
						key := projection.ProjectTarget{
							SurfaceScope: p.SurfaceScope{Workspace: p.CanonicalPath(root), Host: p.Pi},
							Dir:          p.CanonicalPath(dir),
						}
						actual := plan.ProjectUses[key]
						if actual.Level != p.Unselected || !strings.Contains(actual.Gap.Reason, "项目配置不可解析") {
							t.Errorf("无效配置应显示未知：%+v", actual)
						}
					}
					before := disk(t, l)
					err := a.ConfirmExposurePlan(plan.ID)
					if background {
						if err != nil {
							t.Fatal(err)
						}
						publishProjectResult(t, posted)
					}
					report := a.Model().ExposureReport
					after := disk(t, l)
					registry := filepath.Join(support(l), "registry.json")
					if tc.wantRaw == "" {
						if err != nil || report == nil || report.Err != nil || after[config] == "" ||
							before[registry] == after[registry] || len(a.Model().Records.ProjectClaims) != 1 ||
							a.Model().Records.ProjectClaims[0].Level != p.Disabled {
							t.Fatalf("缺失配置应正常新建并登记停用：错误=%v，回执=%+v", err, report)
						}
						return
					}
					if !reflect.DeepEqual(before, after) {
						t.Errorf("拒写后磁盘字节或目录发生变化：Pi 配置 %d→%d 字节，登记 %d→%d 字节",
							len(before[config]), len(after[config]), len(before[registry]), len(after[registry]))
					}
					if (!background && err == nil) || report == nil || report.Err == nil {
						t.Fatalf("无效 Pi 配置必须拒绝确认：%v，回执 %+v", err, report)
					}
					if !slices.ContainsFunc(report.Outcomes, func(o app.ExposureTargetOutcome) bool {
						return o.Host == p.Pi && slices.ContainsFunc(o.Readback.Issues, func(i p.Issue) bool {
							return i.Path == config && strings.Contains(i.Reason, "项目配置不可解析") &&
								strings.Contains(i.Reason, "请修复或移走该文件后重试") && i.RawErr == tc.wantRaw
						})
					}) {
						t.Fatalf("Pi 回执缺少配置路径、原因或解析器原文 %q：%+v", tc.wantRaw, report.Outcomes)
					}
					if tc.mixed && !slices.ContainsFunc(report.Outcomes, func(o app.ExposureTargetOutcome) bool {
						return o.Host == p.Codex && !o.AppliedProject && o.Err != nil && strings.Contains(o.Err.Error(), "未执行")
					}) {
						t.Fatal("Codex 应报告因 Pi 配置不可解析而未执行")
					}
				})
			}
		})
	}
}

func TestProjectPreviewReadsCurrentConfig(t *testing.T) {
	for _, tc := range []struct {
		host     p.Host
		config   string
		broken   string
		repaired string
	}{
		{p.Pi, ".pi/agent/kitmesh-project-skills.json", "{", "{}\n"},
		{p.Codex, ".codex/config.toml", "[skills.\n", "# 外部修复\n"},
	} {
		t.Run(string(tc.host), func(t *testing.T) {
			for _, scenario := range []string{"Repaired", "Drift", "Unknown", "Unreadable"} {
				t.Run(scenario, func(t *testing.T) {
					l := testkit.New(t)
					testkit.SourceHosts(t, l, string(tc.host))
					root := filepath.Join(l.Home, "Atlas")
					dir := filepath.Join(root, ".agents/skills/beta")
					config := filepath.Join(l.Home, filepath.FromSlash(tc.config))
					testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("beta"))
					initial := tc.repaired
					if scenario == "Repaired" {
						initial = tc.broken
					}
					testkit.Write(t, config, initial)
					a := app.Open(l)
					if err := a.AddProject(root); err != nil {
						t.Fatal(err)
					}
					scope := p.SurfaceScope{Workspace: p.CanonicalPath(root), Host: tc.host}
					target := projection.ProjectTarget{SurfaceScope: scope, Dir: p.CanonicalPath(dir)}
					sel := p.Selection{Location: p.Location{Workspace: scope.Workspace, Dir: target.Dir}, Host: tc.host, Level: p.Disabled}
					cached, ok := a.Model().ProjectUse(scope.Workspace, target.Dir, tc.host)
					wantInitial := p.Direct
					if scenario == "Repaired" {
						wantInitial = p.Unselected
					}
					if !ok || cached.Level != wantInitial {
						t.Fatalf("扫描基线有误：%+v", cached)
					}
					switch scenario {
					case "Repaired":
						testkit.Write(t, config, tc.repaired)
					case "Unknown":
						testkit.Write(t, config, tc.broken)
					case "Unreadable":
						if err := os.Remove(config); err != nil {
							t.Fatal(err)
						}
						if err := os.Mkdir(config, 0o755); err != nil {
							t.Fatal(err)
						}
					}

					plan := a.PreviewExposurePlan("beta", []p.Selection{sel})
					actual, present := plan.ProjectUses[target]
					if scenario == "Unknown" || scenario == "Unreadable" {
						reason := "项目配置不可解析"
						if scenario == "Unreadable" {
							reason = "无法读取项目配置"
							if plan.ID != 0 || plan.Err == nil || !strings.Contains(plan.Err.Error(), "不是普通文件") {
								t.Errorf("读盘失败应说明文件类型并禁用确认：ID=%d，错误=%v", plan.ID, plan.Err)
							}
						}
						if !present || actual.Level != p.Unselected || actual.Gap.Path != config || actual.Gap.Reason != reason {
							t.Fatalf("实际配置应为未知并说明 %s：%+v", reason, actual)
						}
						return
					}
					if !present || actual.Level != p.Direct || actual.Gap.Reason != "" {
						t.Errorf("第一次预览应读取当前常驻档位：%+v", actual)
					}
					if plan.ID == 0 || plan.Err != nil {
						t.Fatalf("预览无法确认：%+v", plan)
					}
					if scenario == "Drift" {
						testkit.Write(t, config, tc.broken)
						before := disk(t, l)
						if err := a.ConfirmExposurePlan(plan.ID); err == nil || !strings.Contains(err.Error(), "上次确认已失效") {
							t.Fatalf("配置外改后确认应拒绝：%v", err)
						}
						if after := disk(t, l); !reflect.DeepEqual(before, after) {
							t.Fatal("拒写后登记、项目配置或其他文件发生变化")
						}
						return
					}
					if err := a.ConfirmExposurePlan(plan.ID); err != nil {
						t.Fatalf("第一次确认应成功：%v", err)
					}
					m := a.Model()
					report := m.ExposureReport
					use, ok := m.ProjectUse(scope.Workspace, target.Dir, tc.host)
					if report == nil || report.Err != nil || len(report.Outcomes) != 1 || !report.Outcomes[0].AppliedProject ||
						!ok || use.Level != p.Disabled || use.Registered != p.Disabled {
						t.Fatalf("首次确认应核实配置与登记已停用：%+v，回执 %+v", use, report)
					}
				})
			}
		})
	}
}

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
