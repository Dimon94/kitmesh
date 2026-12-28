package app_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestSurfaceS1S2S4S16(t *testing.T) {
	f := testkit.NewSurface(t)
	project := filepath.Join(f.Home, "Work")
	claudeRoot := filepath.Join(f.Home, ".claude", "skills")
	for _, path := range []string{
		filepath.Join(project, ".claude/skills/alpha"),
		filepath.Join(project, ".agents/skills/alpha"),
		filepath.Join(project, ".codex/skills/candidate"),
		filepath.Join(claudeRoot, "alpha"), filepath.Join(claudeRoot, "other"),
	} {
		testkit.Write(t, filepath.Join(path, "SKILL.md"), skill("alpha")+path)
	}
	testkit.Repository(t, project, "")
	testkit.Write(t, filepath.Join(project, "tracked-by-no-one"), "脏工作区")
	writeJSON(t, filepath.Join(f.Home, ".claude.json"), map[string]any{"projects": map[string]bool{project: true}})
	alias := filepath.Join(filepath.Dir(f.SharedPath), "alpha-alias")
	dangling := filepath.Join(claudeRoot, "dangling")
	for link, target := range map[string]string{alias: string(f.First.Root) + "/alpha", dangling: filepath.Join(f.Home, "missing")} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	testkit.Write(t, filepath.Join(f.Home, ".local/bin/claude"), "不可执行")
	program := filepath.Join(f.Home, ".local/bin/codex")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	testkit.Write(t, program, "合成程序")
	if err := os.Chmod(program, 0755); err != nil {
		t.Fatal(err)
	}
	before := disk(t, f.Locations)
	a := app.Open(f.Locations)
	a.Search("alpha")
	a.FilterSurface(readmodel.SurfaceFilter{SurfaceScope: p.SurfaceScope{Host: p.Codex}, Source: string(f.First.Source), State: readmodel.SurfaceInstalled})
	m := a.Model()
	if m.Library.Count != 1 || len(m.Library.Groups[0].Rows) != 1 || len(m.Catalog.Checkouts) < 2 {
		t.Fatalf("来源、宿主与状态没有取交集：%+v，登记 %v", m.Library, m.Blocked)
	}
	row := m.Library.Groups[0].Rows[0]
	report := m.Surface(row.RowID)
	shared := 0
	for _, loc := range report.Locations {
		if loc.Path() == f.SharedPath {
			shared++
			if len(loc.Readers) != 3 || !slices.Equal(loc.Entry.Aliases, []string{alias}) {
				t.Fatal(loc)
			}
		}
	}
	if shared != 3 {
		t.Fatalf("预期一个物理入口和三条独立宿主事实：%+v", report)
	}
	a.OpenSurface(row.RowID)
	a.CloseSurface()
	a.Read(row.RowID, "")
	if got := a.Model().Reader.Path; got != filepath.Join(string(row.Dir), "SKILL.md") {
		t.Fatal(got)
	}
	a.CloseReader()
	a.OpenSurfaceReview(row.RowID, p.SurfaceScope{Host: p.Codex}, f.SharedPath)
	sharedTarget := a.Model().SurfaceView.Location
	rt := readmodel.SessionRuntime{Platform: runtime.GOOS, Version: "synthetic", Form: "fixture"}
	a.SelectSessionRuntime(rt)
	a.ReviewSession(sharedTarget.Scope, []p.SessionObservation{{
		Scope: sharedTarget.Scope, Dir: sharedTarget.Entry.Dir, DirectoryID: sharedTarget.Entry.DirectoryID,
		MarkdownID: sharedTarget.Entry.MarkdownID, Platform: rt.Platform, Version: rt.Version, RuntimeForm: rt.Form,
		Dimension: p.NativeInvoked, Result: p.SessionYes, Proof: p.NativeResourceRead, Alias: "shared-native",
		At: time.Now(), ValidUntil: time.Now().Add(time.Hour), TargetPath: f.SharedPath,
		EvidencePath: filepath.Join(f.Home, "native.txt"), Reason: "合成轨迹", ObservedPath: p.CanonicalPath(filepath.Join(alias, "SKILL.md")),
		ResourcePath: filepath.Join(alias, "resource.txt"),
	}})
	expectCells(t, a, p.SessionUnknown, p.SessionUnknown, p.SessionYes)
	a.FilterSurface(readmodel.SurfaceFilter{SurfaceScope: p.SurfaceScope{Workspace: p.CanonicalPath(project), Host: p.Codex}, State: readmodel.SurfaceCandidate})
	m = a.Model()
	if m.Library.Count != 1 || m.Library.Groups[0].Workspace != p.CanonicalPath(project) {
		t.Fatalf("版本候选或实际工作区丢失：%+v", m.Library)
	}
	candidate := m.Surface(m.Library.Groups[0].Rows[0].RowID).Locations
	if !slices.ContainsFunc(candidate, func(loc readmodel.SurfaceLocation) bool {
		return slices.ContainsFunc(loc.Readers, func(r p.Reach) bool { return r.Candidate != nil && r.Candidate.Version != "" })
	}) {
		t.Fatal(candidate)
	}
	collisions := 0
	for _, loc := range m.Inventory.Locations {
		if loc.Scope.Host == p.Claude && loc.Scope.Workspace == "" &&
			slices.ContainsFunc(loc.Conflicts, func(issue p.Issue) bool { return strings.Contains(issue.Reason, "歧义") }) &&
			slices.ContainsFunc(loc.Conflicts, func(issue p.Issue) bool { return strings.Contains(issue.Reason, "遮蔽") }) {
			collisions++
		}
	}
	if collisions == 0 || !slices.ContainsFunc(m.Inventory.Issues, func(issue p.Issue) bool { return issue.Path == dangling }) {
		t.Fatal("缺少同范围歧义、跨层遮蔽或失效链接", collisions)
	}
	if m.Inventory.Hosts[0].ProgramIssue.Path == "" || m.Inventory.Hosts[1].Program != program {
		t.Fatal("健康宿主被失效程序掩盖", m.Inventory.Hosts)
	}
	a.Rescan()
	app.Open(f.Locations)
	if !reflect.DeepEqual(before, disk(t, f.Locations)) {
		t.Fatal("只读查询、读取、重查或重开改变磁盘")
	}
	t.Log("S1 S2 S4 三读者、别名、实际工作区、候选、Claude Code 两种同名冲突与只读复开")

	for _, version := range []int{1, 2, 3, 4} {
		l := testkit.New(t)
		path := filepath.Join(support(l), "registry.json")
		writeJSON(t, path, registration(version))
		before := readFile(t, path)
		m := app.Open(l).Model()
		if version <= 3 && (m.Blocked != nil || m.Records.SchemaVersion != version) ||
			version > 3 && (m.Blocked == nil || len(m.Records.Claims) != 0 || m.Filter != (readmodel.SurfaceFilter{})) ||
			!bytes.Equal(before, readFile(t, path)) {
			t.Fatalf("登记版本 %d：%v", version, m.Blocked)
		}
	}
	t.Log("S16 v1–v3 只读，未来版进入受限")
}

func TestSurfaceS8S13S15S17S18(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("alpha"))
	testkit.Write(t, filepath.Join(dir, "resource.txt"), "合成正文资源")
	nestedResource := filepath.Join("references", "detail.txt")
	testkit.Write(t, filepath.Join(dir, nestedResource), "合成子目录资源")
	outside := filepath.Join(l.Home, "foreign.txt")
	testkit.Write(t, outside, "另一份资源")
	testkit.SourceHosts(t, l, "codex", "claude")
	a := app.Open(l)
	a.PreviewSource(dir)
	a.ConfirmInstall(review(t, a, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}).ID)
	installed := a.Model().Preview.Result.Readbacks
	result := installed[slices.IndexFunc(installed, func(r p.Readback) bool { return r.Target.Claim.Host == p.Codex })]
	other := filepath.Join(l.Home, ".codex", "skills", "other")
	testkit.Write(t, filepath.Join(other, "SKILL.md"), skill("alpha")+"另一份正文")
	testkit.Write(t, filepath.Join(other, "resource.txt"), "另一份技能的独有资源")
	a.Rescan()
	a.ReviewInstallation(result.Target)
	view := a.Model().SurfaceView
	if view == nil || view.Location == nil || view.Location.Path() != result.Target.Path ||
		view.Session.Cells[0].Result != p.SessionUnknown || view.Location.Actual != p.Indexed {
		t.Fatalf("S18 安装结果入口未复用实际盘面：%+v", view)
	}
	loc := *view.Location
	scope := loc.Scope
	r := readmodel.SessionRuntime{Platform: runtime.GOOS, Version: "synthetic-1", Form: "fixture"}
	now := time.Now()
	base := p.SessionObservation{
		Scope: scope, Dir: loc.Entry.Dir, DirectoryID: loc.Entry.DirectoryID, MarkdownID: loc.Entry.MarkdownID,
		Platform: r.Platform, Version: r.Version, RuntimeForm: r.Form, Level: p.Indexed, ActualMode: p.IndexCatalog,
		At: now, ValidUntil: now.Add(time.Hour), TargetPath: loc.Path(), Reason: "合成轨迹索引",
	}
	first, index, native := base, base, base
	first.Dimension, first.Alias, first.Proof, first.Result = p.FirstRoundVisible, "first", p.FirstRequestExcluded, p.SessionNo
	first.ControlPath = filepath.Join(l.Home, "control", "SKILL.md")
	first.EvidencePath = filepath.Join(l.Home, "first.txt")
	index.Dimension, index.Alias, index.Proof, index.Result = p.OnDemandFound, "index", p.IndexResourceRead, p.SessionYes
	index.ObservedPath, index.IndexPath = p.CanonicalPath(filepath.Join(loc.Path(), "SKILL.md")), filepath.Join(loc.Readback.Target.IndexPath, "catalog.tsv")
	index.ResourcePath, index.EvidencePath = filepath.Join(loc.Path(), "resource.txt"), filepath.Join(l.Home, "index.txt")
	native.Dimension, native.Alias, native.Proof, native.Result = p.NativeInvoked, "native", p.NativeResourceRead, p.SessionYes
	native.ObservedPath, native.ResourcePath, native.EvidencePath = index.ObservedPath, index.ResourcePath, filepath.Join(l.Home, "native.txt")
	evidence := filepath.Join(l.Home, "synthetic.json")
	writeJSON(t, evidence, []p.SessionObservation{first, index, native})
	a.SelectSessionRuntime(r)
	a.ReadSessionEvidence(evidence)
	expectCells(t, a, p.SessionNo, p.SessionYes, p.SessionYes)
	foreignLink := filepath.Join(dir, "references", "foreign.txt")
	if err := os.Symlink(outside, foreignLink); err != nil {
		t.Fatal(err)
	}
	bodyLink := filepath.Join(dir, "references", "body.txt")
	if err := os.Symlink(filepath.Join(dir, "SKILL.md"), bodyLink); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		filepath.Join(loc.Path(), ".kitmesh-managed.json"),
		filepath.Join(loc.Path(), "agents", "openai.yaml"),
		filepath.Join(loc.Path(), "references", "missing.txt"),
		filepath.Join(loc.Path(), "references", "foreign.txt"),
		filepath.Join(loc.Path(), "references", "body.txt"),
		filepath.Join(other, "resource.txt"),
	} {
		badIndex, badNative := index, native
		badIndex.ResourcePath, badNative.ResourcePath = path, path
		a.ReviewSession(scope, []p.SessionObservation{first, badIndex, native})
		expectCells(t, a, p.SessionNo, p.SessionUnknown, p.SessionYes)
		a.ReviewSession(scope, []p.SessionObservation{first, index, badNative})
		expectCells(t, a, p.SessionNo, p.SessionYes, p.SessionUnknown)
	}
	if err := os.Remove(foreignLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(bodyLink); err != nil {
		t.Fatal(err)
	}
	nestedIndex, nestedNative := index, native
	nestedIndex.ResourcePath, nestedNative.ResourcePath = filepath.Join(loc.Path(), nestedResource), filepath.Join(loc.Path(), nestedResource)
	a.ReviewSession(scope, []p.SessionObservation{first, nestedIndex, nestedNative})
	expectCells(t, a, p.SessionNo, p.SessionYes, p.SessionYes)
	wrong := native
	wrong.ObservedPath = p.CanonicalPath(filepath.Join(other, "SKILL.md"))
	wrong.ResourcePath = filepath.Join(other, "resource.txt")
	a.ReviewSession(scope, []p.SessionObservation{first, index, wrong})
	expectCells(t, a, p.SessionNo, p.SessionYes, p.SessionNo)
	wrong.Alias = "another-native"
	a.ReviewSession(scope, []p.SessionObservation{first, index, native, wrong})
	expectCells(t, a, p.SessionNo, p.SessionYes, p.SessionUnknown)
	if len(a.Model().SurfaceView.Session.Cells[2].Evidence) != 2 {
		t.Fatal("矛盾双方未保留")
	}
	for _, mismatch := range []func(*p.SessionObservation){
		func(o *p.SessionObservation) { o.Version = "other" },
		func(o *p.SessionObservation) { o.Scope.Workspace = p.CanonicalPath(dir) },
		func(o *p.SessionObservation) { o.Level = p.Direct },
		func(o *p.SessionObservation) { o.ActualMode = p.IndexCLITop5 },
		func(o *p.SessionObservation) { o.ValidUntil = now },
		func(o *p.SessionObservation) { o.ControlPath = "" },
	} {
		copy := first
		mismatch(&copy)
		a.ReviewSession(scope, []p.SessionObservation{copy, index, native})
		expectCells(t, a, p.SessionUnknown, p.SessionYes, p.SessionYes)
	}
	index.Alias = first.Alias
	a.ReviewSession(scope, []p.SessionObservation{first, index, native})
	expectCells(t, a, p.SessionUnknown, p.SessionUnknown, p.SessionYes)
	a.InspectSurface(p.SurfaceScope{Host: p.Claude})
	if a.Model().SurfaceView != nil {
		t.Fatal("切换宿主沿用了旧会话")
	}
	t.Log("S17 资源标记、策略、正文别名与非目标资源保留 Unknown。真实子目录命中，错目标保留反证")
	t.Log("S17 合成索引：否／是／是。错目标、矛盾、失效、复用及缺对照逐格分类")
	t.Log("S18 正式安装结果进入同一路径。真实调用 Unknown")

	target := filepath.Join(loc.Path(), "SKILL.md")
	catalogPath := filepath.Join(loc.Readback.Target.IndexPath, "catalog.tsv")
	original := readFile(t, catalogPath)
	reg := readFile(t, filepath.Join(support(l), "registry.json"))
	for _, count := range []int{50, 51} {
		body := string(original)
		for i := 1; i < count; i++ {
			body += fmt.Sprintf("name%d\tdesc\t%s\n", i, filepath.Join(l.Home, fmt.Sprint(i), "SKILL.md"))
		}
		testkit.Write(t, catalogPath, body)
		a.Rescan()
		h := hostInventory(a.Model(), p.Codex).IndexHealth
		if h.RowCount == nil || *h.RowCount != count || h.StartupTokens == nil || h.OnDemandTokens == nil ||
			projection.SuggestCLI(h) != (count == 51) || h.SelectedMode != p.IndexCatalog {
			t.Fatal(h)
		}
	}
	testkit.Write(t, catalogPath, string(original))
	for _, host := range []p.Host{p.Codex, p.Claude} {
		h := hostInventory(a.Model(), host)
		writeJSON(t, filepath.Join(h.Path, "index.json"), []map[string]string{{
			"name": "alpha", "description": "失联引用", "skill_md_path": filepath.Join(dir, "SKILL.md"),
		}})
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	orphan := a.Model().Surface("")
	if len(orphan.Indexes) != 4 ||
		!slices.ContainsFunc(orphan.Indexes, func(r readmodel.SurfaceIndexRow) bool { return r.Path == target }) {
		t.Fatalf("S8 两种表与两个宿主的完整引用未保留：%+v", orphan.Indexes)
	}
	testkit.Write(t, catalogPath, "无效表")
	a.Rescan()
	h := hostInventory(a.Model(), p.Codex)
	if h.RowCount != nil || h.StartupTokens == nil || h.State != p.IndexUnavailable || len(h.Issues) == 0 ||
		!bytes.Equal(reg, readFile(t, filepath.Join(support(l), "registry.json"))) {
		t.Fatal("S15 坏表遮蔽已知估算或引发登记写入", h)
	}
	t.Log("S8 两宿主四条索引残留。S13 50/51 条。S15 坏表保留已知估算")
}

func TestSurfaceS19S20ProjectAndRequest(t *testing.T) {
	l := testkit.New(t)
	workspace := filepath.Join(l.Home, "A")
	other := filepath.Join(l.Home, "B")
	for _, root := range []string{workspace, other} {
		for _, folder := range []string{".claude", ".agents"} {
			testkit.Write(t, filepath.Join(root, folder, "skills", "alpha", "SKILL.md"), skill("alpha")+root+folder)
		}
	}
	personal := filepath.Join(l.Home, ".agents/skills/alpha")
	testkit.Write(t, filepath.Join(personal, "SKILL.md"), skill("alpha")+"个人")
	a := app.Open(l)
	for _, path := range []string{workspace, other} {
		if err := a.AddProject(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, host := range []p.Host{p.Pi, p.Codex} {
		program := filepath.Join(l.Home, ".local/bin", string(host))
		if runtime.GOOS == "windows" {
			program += ".exe"
		}
		testkit.Write(t, program, "合成程序")
		if err := os.Chmod(program, 0755); err != nil {
			t.Fatal(err)
		}
	}
	records := a.Model().Records
	project := p.CanonicalPath(workspace)
	scan := discovery.ScanProjects(l.Home, records.ProjectRoots)
	dir := p.CanonicalPath(filepath.Join(workspace, ".agents/skills/alpha"))
	entry := scan.Entries[slices.IndexFunc(scan.Entries, func(e p.Entry) bool { return e.Dir == dir })]
	adapter := projection.New(l, "")
	var claims []p.ProjectClaim
	for host, level := range map[p.Host]p.ExposureLevel{p.Codex: p.Disabled, p.Pi: p.Indexed} {
		scope := p.SurfaceScope{Host: host, Workspace: project}
		out := adapter.ApplyProject(p.Impact{Scope: scope, Operation: p.ChangeExposure,
			Targets: []p.InstallTarget{{Claim: p.Claim{Host: host, Level: level}, SelectedEntry: entry}}},
			records)
		if len(out) != 1 || out[0].Entry != p.Verified || len(out[0].Issues) != 0 {
			t.Fatalf("S19 前置真实 Adapter：%+v", out)
		}
		claims = append(claims, p.ProjectClaim{Path: dir, Host: host, Level: level})
	}
	reg := registry.New(l)
	if _, err := reg.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Commit(registry.SetProjectExposure(claims)); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	a.Search("alpha")
	a.InspectSurface(p.SurfaceScope{Host: p.Pi, Workspace: project})
	m := a.Model()
	row := m.Library.Groups[0].Rows[0].RowID
	surface := m.Surface(row)
	if m.Library.Count != 1 || !slices.ContainsFunc(surface.Locations, func(loc readmodel.SurfaceLocation) bool {
		return loc.Scope.Host == p.Pi && loc.Expected == p.Indexed && loc.Actual == p.Indexed &&
			loc.Command == "/skill:alpha" && loc.Readback.Index == p.Verified
	}) {
		t.Fatal(surface)
	}
	if !slices.ContainsFunc(surface.Locations, func(loc readmodel.SurfaceLocation) bool {
		return loc.Scope.Host == p.Codex && loc.Expected == p.Disabled && loc.Actual == p.Disabled
	}) || !slices.ContainsFunc(surface.Locations, func(loc readmodel.SurfaceLocation) bool {
		return loc.Scope.Host == p.Antigravity && loc.Limit != ""
	}) {
		t.Fatal(surface)
	}
	for _, loc := range m.Inventory.Locations {
		if loc.Scope.Workspace == p.CanonicalPath(other) && loc.Scope.Host == p.Pi && loc.Actual != p.Direct ||
			loc.Entry.Dir == p.CanonicalPath(personal) && loc.Actual != p.Unselected {
			t.Fatal("B 或个人继承了 A 的档位", loc)
		}
	}
	a.OpenSurfaceReview(row, p.SurfaceScope{Host: p.Pi, Workspace: project}, string(dir))
	expectCells(t, a, p.SessionUnknown, p.SessionUnknown, p.SessionUnknown)
	t.Log("S19 实际项目 Adapter：A Pi 按需、Codex 停用，B 个人保持，合成适配器测试无真实调用")

	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("S20 合成请求需要 sqlite3")
	}
	testkit.SourceHosts(t, l, "antigravity")
	source := filepath.Join(l.Home, "request-skill")
	testkit.Write(t, filepath.Join(source, "SKILL.md"), skill("request-skill"))
	a.PreviewSource(source)
	a.ConfirmInstall(review(t, a, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed}).ID)
	host := hostInventory(a.Model(), p.Antigravity)
	body := "<skills>\nThe following items were excluded due to context budget limits: kitmesh-skill-index\n</skills>\n" +
		"<user_rules>\n<RULE[user_global]>\n" + host.Rule.Target.Guidance + "\n</RULE[user_global]>\n</user_rules>"
	requestPath := filepath.Join(l.Home, "synthetic-request.db")
	field := func(data []byte) []byte { return append(binary.AppendUvarint([]byte{10}, uint64(len(data))), data...) }
	stmt := fmt.Sprintf("CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY,data BLOB); CREATE TABLE steps (idx INTEGER PRIMARY KEY, metadata BLOB); INSERT INTO gen_metadata VALUES (4,x'%x'),(5,x'0a00'); INSERT INTO steps VALUES (4,x'%x');",
		field(field([]byte(body))), field(binary.AppendUvarint([]byte{8}, 1796985021)))
	cmd := exec.CommandContext(t.Context(), sqlite, requestPath, stmt)
	cmd.Env = []string{"HOME=" + l.Home}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("合成请求：%v %s", err, out)
	}
	a.OpenSurface("")
	a.ReadAntigravityRequest(requestPath)
	view := a.Model().SurfaceView
	if view.Request == nil || view.Request.Issue != nil || view.Request.RequestedAt == nil ||
		view.Request.RulePresent != p.SessionYes || view.Request.IndexStatus != projection.RequestIndexTrimmed || view.Session != nil {
		t.Fatalf("S20 请求未独立发布：%+v", view.Request)
	}
	testkit.Write(t, requestPath+"-wal", "合成伴随文件")
	a.ReadAntigravityRequest(requestPath)
	if req := a.Model().SurfaceView.Request; req.Issue == nil || req.RulePresent != p.SessionUnknown || req.RequestedAt != nil {
		t.Fatal(req)
	}
	a.CloseSurface()
	a.OpenSurface("")
	if a.Model().SurfaceView.Request != nil {
		t.Fatal("重开继承了所选请求")
	}
	t.Log("S20 合成请求时间、短指引、普通索引裁剪分列，WAL Unknown，关闭释放")
}

func expectCells(t *testing.T, a *app.App, want ...p.SessionResult) {
	t.Helper()
	view := a.Model().SurfaceView
	if view == nil || view.Session == nil {
		t.Fatal("缺少会话视图")
	}
	var got []p.SessionResult
	for _, cell := range view.Session.Cells {
		got = append(got, cell.Result)
	}
	if !slices.Equal(want, got) {
		t.Fatalf("会话格：%v，期望 %v，证据 %+v", got, want, view.Session.Cells)
	}
}

func hostInventory(m app.SkillReadModel, host p.Host) readmodel.SurfaceHost {
	for _, item := range m.Inventory.Hosts {
		if item.Profile.Host == host {
			return item
		}
	}
	return readmodel.SurfaceHost{}
}
