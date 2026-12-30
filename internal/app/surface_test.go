package app_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// surfaceSample 在合成登记上加一条 Codex 按需主张和 Main 原件，使 testkit 会话样本与当前期望一致。
func surfaceSample(t *testing.T) (testkit.Exposure, *app.App) {
	t.Helper()
	x := testkit.NewExposure(t)
	// 让扫描独立找到另一份同名原件，不能单凭会话自报路径认领。
	if err := os.Symlink(x.LinkedDir, filepath.Join(x.Locations.Home, ".agents/skills/linked")); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(x.Locations.Home, "package.json"), codexPackage)
	for _, root := range []p.CanonicalPath{x.Main.Root, x.Linked.Root} {
		for _, e := range discovery.ScanSource(root).Entries {
			for i, s := range x.Sessions {
				if s.Target.Dir == e.Dir {
					x.Sessions[i].TargetDigest = e.Fingerprint
					x.Sessions[i].ControlSession = "control"
				}
			}
		}
	}
	x.Sessions[3].Level = p.Unselected
	control := x.Sessions[1]
	control.Session, control.ControlSession = "control", ""
	control.Evidence = filepath.Join(x.Locations.Home, "sessions/control.jsonl")
	testkit.Write(t, control.Evidence, `{"session":"control"}`)
	x.Sessions = append(x.Sessions, control)
	return x, surfaceOpen(t, x)
}

// surfaceOpen 改写 x 的登记后打开应用。projects 追加为手动项目根。
func surfaceOpen(t *testing.T, x testkit.Exposure, projects ...string) *app.App {
	t.Helper()
	file := filepath.Join(x.Locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	claim := `{"skillSourceKey":"` + string(x.ID.Source) + `","repositoryRelativePath":"demo","host":"codex","exposureLevel":"indexed"},`
	root := `{"canonicalPath":"` + x.MainDir + `","asFoundPath":"` + x.MainDir + `"}`
	for _, dir := range projects {
		root += `,{"canonicalPath":"` + dir + `","asFoundPath":"` + dir + `"}`
	}
	doc := strings.Replace(string(data), `"visibilityClaims":[`, `"visibilityClaims":[`+claim, 1)
	testkit.Write(t, file, strings.Replace(doc, `"projectScanRoots":[]`, `"projectScanRoots":[`+root+`]`, 1))
	return app.Open(x.Locations)
}

func surfaceHost(t *testing.T, r readmodel.SurfaceReport, dir string, host p.Host) readmodel.SurfaceHost {
	t.Helper()
	for _, path := range r.Paths {
		if string(path.Location.Dir) != dir {
			continue
		}
		for _, h := range path.Hosts {
			if h.Host == host {
				return h
			}
		}
	}
	t.Fatalf("核对缺少 %s 的 %s 行：%+v", dir, host, r.Paths)
	return readmodel.SurfaceHost{}
}

func verdicts(h readmodel.SurfaceHost) map[p.Dimension]p.Verdict {
	out := map[p.Dimension]p.Verdict{}
	for _, c := range h.Cells {
		out[c.Dimension] = c.Verdict
	}
	return out
}

// S17：同名两份检出分列，各自三维度独立判定；错目标只作反证；切换范围清空旧证据。
func TestSurfaceSessionsS17S18(t *testing.T) {
	x, a := surfaceSample(t)
	a.InspectSurface(p.SurfaceScope{})
	r := a.Model().Inspection.Report
	main := surfaceHost(t, r, x.MainDir, p.Codex)
	if main.Expected != p.Indexed || main.Mode != p.StaticIndex {
		t.Fatalf("期望档位或模式错误：%+v", main)
	}
	for _, c := range main.Cells {
		if c.Verdict != p.Unknown || c.Reason == "" {
			t.Fatalf("无会话证据时应为 Unknown 并给原因：%+v", c)
		}
	}
	if pi := surfaceHost(t, r, x.MainDir, p.Pi); pi.Expected != p.Disabled {
		t.Fatalf("Pi 应读到停用主张：%+v", pi)
	}
	for _, s := range x.Sessions {
		a.ReviewSession(s)
	}
	r = a.Model().Inspection.Report
	got := verdicts(surfaceHost(t, r, x.MainDir, p.Codex))
	want := map[p.Dimension]p.Verdict{p.FirstTurn: p.No, p.OnDemand: p.Yes, p.Explicit: p.Yes}
	for d, v := range want {
		if got[d] != v {
			t.Fatalf("%s 应为 %q，实际 %q", d, v, got[d])
		}
	}
	linked := surfaceHost(t, r, x.LinkedDir, p.Codex)
	for _, c := range linked.Cells {
		if c.Verdict != p.Unknown {
			t.Fatalf("错目标样本不能判定 Linked：%+v", c)
		}
		if c.Dimension == p.OnDemand && (len(c.Counter) != 1 || c.Counter[0].Deviation == "") {
			t.Fatalf("错目标样本应作为反证保留偏差：%+v", c)
		}
	}

	stale := x.Sessions[0]
	stale.Session, stale.Mode = "stale-mode", p.CLIIndex
	a.ReviewSession(stale)
	if verdicts(surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex))[p.FirstTurn] != p.No {
		t.Fatal("模式不符的样本不应覆盖当前格")
	}
	contra := x.Sessions[1]
	contra.Session, contra.Verdict = "on-demand-2", p.No
	a.ReviewSession(contra)
	h := surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex)
	for _, c := range h.Cells {
		if c.Dimension == p.OnDemand && (c.Verdict != p.Unknown || len(c.Samples) != 2) {
			t.Fatalf("矛盾证据应为 Unknown 且双方保留：%+v", c)
		}
		if c.Dimension == p.Explicit && c.Verdict != p.Yes {
			t.Fatalf("矛盾只影响对应格：%+v", c)
		}
	}
	dup := x.Sessions[2]
	dup.Dimension = p.FirstTurn
	a.ReviewSession(dup)
	for _, c := range surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex).Cells {
		if (c.Dimension == p.FirstTurn || c.Dimension == p.Explicit) && c.Verdict != p.Unknown {
			t.Fatalf("重复会话的格应为 Unknown：%+v", c)
		}
	}

	a.InspectSurface(p.SurfaceScope{Host: p.Codex})
	r = a.Model().Inspection.Report
	for _, c := range surfaceHost(t, r, x.MainDir, p.Codex).Cells {
		if c.Verdict != p.Unknown || len(c.Samples) != 0 {
			t.Fatalf("切换范围后应清空旧证据：%+v", c)
		}
	}
	for _, path := range r.Paths {
		if len(path.Hosts) != 1 {
			t.Fatalf("宿主筛选后只列 Codex：%+v", path.Hosts)
		}
	}
}

// S2/S15：只读核对报告磁盘缺件的具体位置，不写登记。
func TestSurfaceReadbackS2S15(t *testing.T) {
	x, a := surfaceSample(t)
	file := filepath.Join(x.Locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
	before, _ := os.ReadFile(file)
	a.InspectSurface(p.SurfaceScope{})
	r := a.Model().Inspection.Report
	codex := surfaceHost(t, r, x.MainDir, p.Codex)
	if codex.Readback == nil || codex.Readback.Entry == p.Verified || len(codex.Readback.Issues) == 0 {
		t.Fatalf("未安装的按需入口应给出读回失败位置：%+v %+v", codex.Readback, r.Issues)
	}
	if codex.Command == "" {
		t.Fatal("缺少点名入口提示")
	}
	if len(r.Indexes) == 0 {
		t.Fatal("缺少索引健康")
	}
	after, _ := os.ReadFile(file)
	if string(before) != string(after) {
		t.Fatal("只读核对改写了登记")
	}
}

// S23/S26：启动写一次用法快照；受限登记不写假空记录。
func TestSurfaceLoadReportS23S26(t *testing.T) {
	x, a := surfaceSample(t)
	history := filepath.Join(x.Locations.ConfigDir, "com.dimon.kitmesh", "load-history.json")
	v := a.Model().Load
	if v == nil || v.Err != nil {
		t.Fatalf("启动后应刷新用法：%+v", v)
	}
	if _, err := os.Stat(history); err != nil {
		t.Fatalf("启动后应写入用法快照：%v", err)
	}

	y := testkit.NewExposure(t)
	testkit.Write(t, filepath.Join(y.Locations.ConfigDir, "com.dimon.kitmesh", "registry.json"), `{"schemaVersion":99}`)
	b := app.Open(y.Locations)
	if b.Model().Blocked == nil {
		t.Fatal("未来版登记应受限")
	}
	if _, err := os.Stat(filepath.Join(y.Locations.ConfigDir, "com.dimon.kitmesh", "load-history.json")); !os.IsNotExist(err) {
		t.Fatalf("受限时不应写用法记录：%v", err)
	}

	z := testkit.NewExposure(t)
	testkit.Write(t, filepath.Join(z.Locations.ConfigDir, "com.dimon.kitmesh", "load-history.json"), "{坏")
	c := app.Open(z.Locations)
	if v := c.Model().Load; v == nil || v.Err == nil || v.Report.HasData() {
		t.Fatalf("历史损坏时应报错且不沿用合计：%+v", v)
	}
	if c.Model().Library.Count == 0 && len(c.Model().Catalog.Skills) == 0 {
		t.Fatal("历史损坏不应影响读技能")
	}
}

// A3：平台、宿主版本、运行形态或时间任一缺失，样本不判通过或失败。
func TestSurfaceMissingTraceA3(t *testing.T) {
	x, a := surfaceSample(t)
	for name, clear := range map[string]func(*p.SessionObservation){
		"平台":   func(s *p.SessionObservation) { s.Platform = "" },
		"宿主版本": func(s *p.SessionObservation) { s.HostVersion = "" },
		"运行形态": func(s *p.SessionObservation) { s.Runtime = "" },
		"时间":   func(s *p.SessionObservation) { s.At = time.Time{} },
	} {
		a.CloseInspection()
		a.InspectSurface(p.SurfaceScope{})
		s := x.Sessions[1]
		clear(&s)
		a.ReviewSession(s)
		for _, c := range surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex).Cells {
			if c.Dimension == p.OnDemand && (c.Verdict != p.Unknown || c.Reason == "") {
				t.Fatalf("缺少%s的样本应为 Unknown 并给原因：%+v", name, c)
			}
		}
	}
}

// A4：期望按物理目标匹配。同源未接管的 Linked 与同名旁路路径不继承 Main 的主张。
func TestSurfacePhysicalTargetA4(t *testing.T) {
	x, a := surfaceSample(t)
	a.InspectSurface(p.SurfaceScope{})
	other := filepath.Join(t.TempDir(), "demo")
	stray := x.Sessions[3]
	stray.Session, stray.Target = "stray", p.Location{Dir: p.CanonicalPath(other)}
	a.ReviewSession(x.Sessions[3])
	a.ReviewSession(stray)
	r := a.Model().Inspection.Report
	if h := surfaceHost(t, r, x.MainDir, p.Codex); h.Expected != p.Indexed {
		t.Fatalf("Main 应读到按需主张：%+v", h)
	}
	for _, dir := range []string{x.LinkedDir, other} {
		if h := surfaceHost(t, r, dir, p.Codex); h.Expected != p.Unselected {
			t.Fatalf("%s 不是主张的物理目标，应为未选：%+v", dir, h)
		}
	}
	i := slices.IndexFunc(r.Paths, func(path readmodel.SurfacePath) bool { return string(path.Location.Dir) == other })
	if r.Paths[i].ID != (p.SkillID{}) {
		t.Fatalf("旁路路径不应按同名继承身份：%+v", r.Paths[i])
	}
}

// A5：不可写宿主的共享读者、项目候选与残留索引仍出现在核对中，并单列不可用原因。
func TestSurfaceReadersA5(t *testing.T) {
	x := testkit.NewExposure(t)
	if err := os.Remove(filepath.Join(x.Locations.Home, "bin", "pi")); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(x.Locations.Home, "work", "proj")
	testkit.Write(t, filepath.Join(project, ".agents", "skills", "cand", "SKILL.md"), "---\nname: cand\ndescription: 项目候选\n---\n候选。\n")
	a := surfaceOpen(t, x, project)
	a.InspectSurface(p.SurfaceScope{})
	r := a.Model().Inspection.Report
	reach := func(dir string, host p.Host, kind p.ReachKind) bool {
		for _, path := range r.Paths {
			if strings.HasSuffix(string(path.Location.Dir), dir) &&
				slices.ContainsFunc(path.Readers, func(x p.Reach) bool { return x.Host == host && x.Kind == kind }) {
				return true
			}
		}
		return false
	}
	if !reach(string(filepath.Separator)+"shared", p.Pi, p.ReachReader) {
		t.Fatalf("不可写的 Pi 仍应列为共享入口读者：%+v", r.Paths)
	}
	if !reach(filepath.Join("skills", "cand"), p.Codex, p.ReachCandidate) {
		t.Fatalf("个人核对应列出项目候选：%+v", r.Paths)
	}
	if !slices.ContainsFunc(r.Paths, func(path readmodel.SurfacePath) bool {
		return path.Location.Workspace == p.CanonicalPath(project) && path.Location.Dir == p.CanonicalPath(filepath.Join(project, ".agents", "skills", "cand"))
	}) {
		t.Fatal("项目候选缺少实际工作区", r.Paths)
	}
	if !slices.ContainsFunc(r.Indexes, func(h p.IndexHealth) bool { return h.Host == p.Pi }) {
		t.Fatalf("不可写宿主的索引健康也应列出：%+v", r.Indexes)
	}
	if !slices.ContainsFunc(r.Blocked, func(b p.BlockedHost) bool { return b.Host == p.Pi && b.Reason != "" }) {
		t.Fatalf("应单列 Pi 不可用原因：%+v", r.Blocked)
	}
	if h := surfaceHost(t, r, x.MainDir, p.Pi); h.Expected != p.Disabled {
		t.Fatalf("不可写宿主仍应显示期望：%+v", h)
	}
}

// A6：Antigravity 请求绑定范围、运行形态与模式；范围不符不采用，重查不复用旧观察。
func TestSurfaceAntigravityBindingA6(t *testing.T) {
	_, a := surfaceSample(t)
	db := filepath.Join(t.TempDir(), "missing.db")
	a.InspectSurface(p.SurfaceScope{Host: p.Codex})
	a.ObserveAntigravity(db, "cli")
	g := a.Model().Inspection
	if g.Antigravity == nil || g.Antigravity.Issue == nil || !strings.Contains(g.Antigravity.Issue.Reason, "codex") {
		t.Fatalf("Codex 范围不应采用 Antigravity 请求：%+v", g.Antigravity)
	}
	a.InspectSurface(p.SurfaceScope{Host: p.Antigravity})
	a.ObserveAntigravity(db, "")
	if g := a.Model().Inspection.Antigravity; g == nil || g.Issue == nil || g.Source != db || a.Model().Inspection.AntigravityRuntime != "" {
		t.Fatalf("未选运行形态仍应报告所选文件的读取错误：%+v", g)
	}
	a.ObserveAntigravity(db, "app")
	if g := a.Model().Inspection; g.AntigravityRuntime != "app" || g.AntigravityMode != p.StaticIndex {
		t.Fatalf("请求应绑定运行形态与模式：%+v", g)
	}
	a.InspectSurface(p.SurfaceScope{Host: p.Antigravity})
	if g := a.Model().Inspection.Antigravity; g != nil {
		t.Fatalf("同一范围重查不应复用旧观察：%+v", g)
	}
}

func TestSurfaceAntigravityDirectMode(t *testing.T) {
	x := testkit.NewExposure(t)
	file := filepath.Join(x.Locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, file, strings.Replace(string(data), `"host":"pi","exposureLevel":"disabled","previousLevel":"manualOnly"`, `"host":"antigravity","exposureLevel":"direct"`, 1))
	a := surfaceOpen(t, x)
	a.InspectSurface(p.SurfaceScope{Host: p.Antigravity})
	sample := x.Sessions[0]
	sample.Host, sample.Level, sample.Mode, sample.Verdict = p.Antigravity, p.Direct, p.CLIIndex, p.Yes
	a.ReviewSession(sample)
	h := surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Antigravity)
	if h.Expected != p.Direct || h.Mode != p.StaticIndex || verdicts(h)[p.FirstTurn] != p.Unknown {
		t.Fatalf("常驻自动采用了错模式样本 %+v", h)
	}
}
