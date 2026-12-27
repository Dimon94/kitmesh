package projection_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func searchLink() string {
	if runtime.GOOS == "windows" {
		return "search.exe"
	}
	return "search"
}

func indexPlan(t *testing.T, f *fixture, host p.Host, op p.SurfaceOperation, mode p.IndexMode, targets ...p.InstallTarget) projection.IndexPlan {
	t.Helper()
	plan, err := f.projector.PreviewIndex(p.SelectionSet{Scope: p.SurfaceScope{Host: host}, Operation: op, IndexMode: mode}, targets, f.records)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func checkedIndex(t *testing.T, result projection.IndexResult, mode p.IndexMode, count int) p.IndexHealth {
	t.Helper()
	h := result.Health
	if result.Index != p.Verified || len(result.Issues) != 0 || h.RowCount == nil || *h.RowCount != count ||
		h.SelectedMode != mode || count > 0 && (h.ActualMode != mode || h.State != p.IndexReady) ||
		count == 0 && (h.ActualMode != "" || h.State != p.IndexNotGenerated) {
		t.Fatalf("索引读回异常 %+v", result)
	}
	return h
}

func (f *fixture) readModeFixture(host p.Host, mode p.IndexMode) {
	f.t.Helper()
	path := registryPath(f.locations)
	var disk map[string]json.RawMessage
	if err := json.Unmarshal([]byte(read(f.t, path)), &disk); err != nil {
		f.t.Fatal(err)
	}
	modes := make(map[p.Host]p.IndexMode)
	if data := disk["indexModes"]; data != nil {
		if err := json.Unmarshal(data, &modes); err != nil {
			f.t.Fatal(err)
		}
	}
	modes[host] = mode
	disk["indexModes"], _ = json.Marshal(modes)
	data, err := json.Marshal(disk)
	if err != nil {
		f.t.Fatal(err)
	}
	testkit.Write(f.t, path, string(data))
	f.registry = registry.New(f.locations)
	f.records = f.load()
}

func (f *fixture) withoutClaims(targets []p.InstallTarget) {
	f.t.Helper()
	f.records.Claims = slices.DeleteFunc(slices.Clone(f.records.Claims), func(claim p.Claim) bool {
		return slices.ContainsFunc(targets, func(t p.InstallTarget) bool { return t.Claim == claim })
	})
}

func m06Body(name, description, resource string) string {
	return fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n# 原件正文\n读取 resource.txt。\n%s\n", name, description, resource)
}

func TestIndexS13S21S25(t *testing.T) {
	f := newFixture(t, testkit.New(t), "", "codex")
	var items []p.Registration
	for i := 50; i >= 0; i-- {
		items = append(items, f.local(fmt.Sprintf("src/s%02d", i), m06Body(fmt.Sprintf("row-s%02d", i), `"first\nsecond\tthird"`, "内容"), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}))
	}
	first := f.preview(items[:50]...)
	results := f.finish(first, items[:50]...)
	for _, result := range results {
		if result.Entry != p.Verified || result.Index != p.Verified {
			t.Fatalf("首装失败 %+v", result)
		}
	}
	h := f.projector.InspectExpectedIndex(p.Codex, f.records)
	if h.State != p.IndexReady || *h.RowCount != 50 || projection.SuggestCLI(h) {
		t.Fatalf("50 条不应建议切换 %+v", h)
	}
	last := f.preview(items[50])
	target := last.Targets[0]
	plan := indexPlan(t, f, p.Codex, p.ChangeExposure, "", target)
	last.Targets[0].Work.AddIndexRow = false
	if r := f.finish(last, items[50])[0]; r.Entry != p.Verified || r.Index != p.VerificationFailed {
		t.Fatalf("待合入的入口状态不符 %+v", r)
	}
	h = checkedIndex(t, f.projector.ApplyIndex(plan, f.records, []p.InstallTarget{target}), p.IndexCatalog, 51)
	if h.State != p.IndexReady || *h.RowCount != 51 || !projection.SuggestCLI(h) || h.ActualMode != p.IndexCatalog {
		t.Fatalf("51 条静态建议不符 %+v", h)
	}
	index := h.Path
	table := filepath.Join(index, "catalog.tsv")
	lines := strings.Split(strings.TrimSuffix(read(t, table), "\n"), "\n")
	if lines[0] != "name\tdescription\tskill_md_path" || len(lines) != 52 {
		t.Fatalf("三列合同不符 %q", lines[0])
	}
	for i, line := range lines[1:] {
		want := fmt.Sprintf("row-s%02d\tfirst second third\t", i) + filepath.Join(filepath.Dir(index), fmt.Sprintf("s%02d", i), "SKILL.md")
		if line != want {
			t.Fatalf("第 %d 行 %q，预期 %q", i, line, want)
		}
	}
	body := read(t, filepath.Join(index, "SKILL.md"))
	const description = "当用户提出写作、研究、分析等可能需要技能的业务任务时，先查 KitMesh 技能索引寻找相关已安装技能。用户无需提供技能名。"
	_, instructions, _ := strings.Cut(body, "\n---\n")
	if !strings.HasPrefix(body, "---\nname: kitmesh-skill-index\ndescription: "+description+"\n---\n") ||
		*h.StartupTokens != loadreport.StartupTokens("kitmesh-skill-index", description) ||
		*h.OnDemandTokens != p.EstimateTokens(len([]rune(instructions+read(t, table)))) {
		t.Fatalf("固定入口或两项估算不符 %+v", h)
	}
	one := first.Targets[0]
	protected := first.Targets[1]
	protectedBody := filepath.Join(protected.Path, "SKILL.md")
	generated := read(t, protectedBody)
	testkit.Write(t, protectedBody, "用户手改的旧端")
	preserve := frozen(t, table)
	same := indexPlan(t, f, p.Codex, p.ChangeExposure, "", one)
	if len(same.Change().Before.Rows) != 51 || len(same.Change().After.Rows) != 51 {
		t.Fatalf("预览丢失未选消费者 %+v", same.Change())
	}
	checkedIndex(t, f.projector.ApplyIndex(same, f.records, []p.InstallTarget{one}), p.IndexCatalog, 51)
	preserve()
	old := read(t, table)
	foreign := old + "foreign\tforeign\t" + filepath.Join(f.locations.Home, "foreign", "SKILL.md") + "\n"
	testkit.Write(t, table, foreign)
	selection := p.SelectionSet{Scope: p.SurfaceScope{Host: p.Codex}, Operation: p.ChangeExposure}
	if _, err := f.projector.PreviewIndex(selection, []p.InstallTarget{one}, f.records); err == nil {
		t.Fatal("不明行应阻断整表覆盖")
	}
	if result := f.projector.ApplyIndex(same, f.records, []p.InstallTarget{one}); result.Index != p.VerificationFailed {
		t.Fatalf("旧确认必须失效 %+v", result)
	}
	equal(t, table, foreign)
	equal(t, filepath.Join(protected.Path, "SKILL.md"), "用户手改的旧端")
	testkit.Write(t, table, old)
	testkit.Write(t, protectedBody, generated)

	if runtime.GOOS != "windows" {
		invalid := f.local("src/tab\tpath", m06Body("invalid", "unrepresentable", "内容"), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		r := f.finish(f.preview(invalid), invalid)[0]
		if r.Entry != p.Verified || r.Index != p.VerificationFailed {
			t.Fatalf("路径错误应只影响索引行 %+v", r)
		}
		failedAt(t, r, filepath.Join(r.Target.Path, "SKILL.md"))
		equal(t, table, old)
	}
	t.Logf("静态表 50/51，L1 %d，L2 %d，旧行和手改正文保全", *h.StartupTokens, *h.OnDemandTokens)
}

func TestIndexS14S15S16S18S22(t *testing.T) {
	artifact := os.Getenv("KITMESH_254_SEARCH")
	if artifact == "" {
		t.Skip("设置 KITMESH_254_SEARCH 为本机 #194 预构建工件")
	}
	loc := testkit.New(t)
	bin := "kitmesh-skill-search"
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	helper := filepath.Join(loc.Home, "app", bin)
	symlink(t, artifact, helper)
	f := newFixture(t, loc, helper, "codex", "claude")
	specs := [][3]string{
		{"d-description", "fourth", "about PROBE"}, {"ß-name", "with probe", "name hit"},
		{"b-description", "second", "about probe"}, {"z-exact", "Probe", "exact hit"},
		{"c-description", "third", "about probe"}, {"z-name", "PROBE first", "name hit"},
		{"a-description", "first", "about probe"},
	}
	for i := 0; i < 93; i++ {
		specs = append(specs, [3]string{fmt.Sprintf("unrelated-%02d", i), "unrelated", "other"})
	}
	var items []p.Registration
	for _, spec := range specs {
		item := f.local("src/"+spec[0], m06Body(spec[1], spec[2], spec[0]), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		testkit.Write(t, filepath.Join(string(item.Original.Path), "resource.txt"), spec[0]+" 独有资源")
		items = append(items, item)
	}
	claude := f.local("src/claude-only", m06Body("other-host-only", "claude", "其他宿主"), map[p.Host]p.ExposureLevel{p.Claude: p.Indexed})
	direct := f.local("src/direct-only", m06Body("automatic-only", "direct", "常驻"), map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	manual := f.local("src/manual-only", m06Body("manual-only", "manual", "手动"), map[p.Host]p.ExposureLevel{p.Codex: p.ManualOnly})
	items = append(items, claude, direct, manual)
	approved := f.preview(items...)
	var targets []p.InstallTarget
	for _, r := range f.finish(approved, items...) {
		if r.Entry != p.Verified || r.Target.Claim.Level == p.Indexed && r.Index != p.Verified {
			t.Fatalf("首装产物不可用 %+v", r)
		}
		if r.Target.Claim.Host == p.Codex && r.Target.Claim.Level == p.Indexed {
			targets = append(targets, r.Target)
		}
	}
	other := filepath.Join(f.projector.InspectExpectedIndex(p.Claude, f.records).Path, "catalog.tsv")
	keepOther := frozen(t, other)
	before := f.projector.InspectExpectedIndex(p.Codex, f.records)
	index := before.Path
	static := filepath.Join(index, "catalog.tsv")
	staticReference := read(t, static)
	preserve := frozen(t, static)
	switchPlan := indexPlan(t, f, p.Codex, p.SelectIndexMode, p.IndexCLITop5)
	if r := f.projector.ApplyIndex(switchPlan, f.records, nil); r.Index != p.VerificationFailed {
		t.Fatalf("登记模式未提交却开始写入 %+v", r)
	}
	preserve()
	f.readModeFixture(p.Codex, p.IndexCLITop5)
	mismatch := f.projector.InspectExpectedIndex(p.Codex, f.records)
	if mismatch.State != p.IndexUnavailable || mismatch.ActualMode != p.IndexCatalog || mismatch.SelectedMode != p.IndexCLITop5 {
		t.Fatalf("未分报所选和实际模式 %+v", mismatch)
	}
	h := checkedIndex(t, f.projector.ApplyIndex(switchPlan, f.records, nil), p.IndexCLITop5, 100)
	link := h.CommandPath
	linkTo(t, link, helper)
	if h.Command != p.Verified || *h.StartupTokens != *before.StartupTokens || *h.OnDemandTokens == *before.OnDemandTokens {
		t.Fatalf("CLI 与静态估算不符 %+v %+v", before, h)
	}
	var expected []string
	for _, slug := range []string{"z-exact", "z-name", "ß-name", "a-description", "b-description"} {
		expected = append(expected, filepath.Join(filepath.Dir(index), slug, "SKILL.md"))
	}
	query := func(label, word string, code int, stdout, stderrPart string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), filepath.Join(index, searchLink()), word)
		cmd.Dir, cmd.Env = index, []string{"HOME=" + loc.Home, "PATH=" + os.Getenv("PATH")}
		var out, errout bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errout
		err := cmd.Run()
		exit := 0
		if err != nil {
			failure, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatal(err)
			}
			exit = failure.ExitCode()
		}
		if exit != code || out.String() != stdout || stderrPart == "" && errout.Len() != 0 ||
			stderrPart != "" && !strings.Contains(errout.String(), stderrPart) {
			t.Fatalf("%s exit=%d stdout=%q stderr=%q", label, exit, out.String(), errout.String())
		}
		if evidence := os.Getenv("KITMESH_254_EVIDENCE"); evidence != "" {
			dir := filepath.Join(evidence, label)
			testkit.Write(t, filepath.Join(dir, "stdout"), out.String())
			testkit.Write(t, filepath.Join(dir, "stderr"), errout.String())
			testkit.Write(t, filepath.Join(dir, "exit"), fmt.Sprintf("%d\n", exit))
			for _, path := range strings.FieldsFunc(out.String(), func(r rune) bool { return r == '\n' }) {
				slug := filepath.Base(filepath.Dir(path))
				body := read(t, path)
				resource := read(t, filepath.Join(filepath.Dir(path), "resource.txt"))
				testkit.Write(t, filepath.Join(dir, slug, "SKILL.md"), body)
				testkit.Write(t, filepath.Join(dir, slug, "resource.txt"), resource)
			}
		}
		t.Logf("%s exit=%d stdout=%q stderr=%q", label, exit, out.String(), errout.String())
	}
	want := strings.Join(expected, "\n") + "\n"
	query("rank", " \t PROBE \n", 0, want, "")
	for _, path := range expected {
		slug := filepath.Base(filepath.Dir(path))
		if !strings.Contains(read(t, path), "\n"+slug+"\n") {
			t.Fatalf("查询未指向原目标 %s", path)
		}
		equal(t, filepath.Join(filepath.Dir(path), "resource.txt"), slug+" 独有资源")
	}
	for _, word := range []string{"other-host-only", "manual-only", "automatic-only", "disabled-only"} {
		query(word, word, 0, "", "")
	}
	remove(t, link)
	missing := f.projector.InspectExpectedIndex(p.Codex, f.records)
	if missing.State != p.IndexUnavailable || missing.Command != p.VerificationFailed || *missing.RowCount != 100 ||
		*missing.StartupTokens != *h.StartupTokens || missing.OnDemandTokens != nil || missing.Issues[0].Path != link {
		t.Fatalf("缺命令应保留可读项 %+v", missing)
	}
	if runtime.GOOS != "windows" {
		notExecutable := filepath.Join(loc.Home, "not-executable")
		testkit.Write(t, notExecutable, "隔离不可执行程序")
		before := frozen(t, notExecutable)
		noExec := projection.New(loc, notExecutable)
		plan, err := noExec.PreviewIndex(p.SelectionSet{Scope: p.SurfaceScope{Host: p.Codex}, Operation: p.RepairIndex}, nil, f.records)
		if err != nil {
			t.Fatal(err)
		}
		if r := noExec.ApplyIndex(plan, f.records, nil); r.Index != p.VerificationFailed || r.Issues[0].Path != notExecutable {
			t.Fatalf("不可执行程序不应被修复 %+v", r)
		}
		info, err := os.Stat(notExecutable)
		if err != nil || info.Mode().Perm()&0o111 != 0 {
			t.Fatalf("程序执行位被修改 %v %v", info, err)
		}
		before()
		absent(t, link)
	}
	checkedIndex(t, f.projector.ApplyIndex(indexPlan(t, f, p.Codex, p.RepairIndex, ""), f.records, nil), p.IndexCLITop5, 100)
	remove(t, link)
	symlink(t, other, link)
	wrong := f.projector.InspectExpectedIndex(p.Codex, f.records)
	if wrong.State != p.IndexUnavailable || wrong.Command != p.VerificationFailed || wrong.Issues[0].Reason == missing.Issues[0].Reason {
		t.Fatalf("缺失和错指应区分 %+v", wrong)
	}
	checkedIndex(t, f.projector.ApplyIndex(indexPlan(t, f, p.Codex, p.RepairIndex, ""), f.records, nil), p.IndexCLITop5, 100)
	table := filepath.Join(index, "index.json")
	tableBytes := read(t, table)
	testkit.Write(t, table, "[")
	broken := f.projector.InspectExpectedIndex(p.Codex, f.records)
	if broken.State != p.IndexUnavailable || broken.RowCount != nil || broken.Command != p.Verified {
		t.Fatalf("损坏数据应独立于命令能力 %+v", broken)
	}
	query("malformed", "probe", 1, "", "index.json")
	query("malformed-empty", " \t", 2, "", "关键词")
	checkedIndex(t, f.projector.ApplyIndex(indexPlan(t, f, p.Codex, p.RepairIndex, ""), f.records, nil), p.IndexCLITop5, 100)
	query("repaired", "probe", 0, want, "")
	testkit.Write(t, static, staticReference)
	interrupted := f.projector.InspectExpectedIndex(p.Codex, f.records)
	if interrupted.State != p.IndexUnavailable || interrupted.ActualMode != p.IndexCLITop5 {
		t.Fatalf("切换残留应保留实际入口模式 %+v", interrupted)
	}
	checkedIndex(t, f.projector.ApplyIndex(indexPlan(t, f, p.Codex, p.RepairIndex, ""), f.records, nil), p.IndexCLITop5, 100)
	absent(t, static)

	unknown := fmt.Sprintf(`[{"name":"foreign","description":"别处","skill_md_path":%q}]`, filepath.Join(loc.Home, "external", "SKILL.md"))
	testkit.Write(t, table, unknown)
	selection := p.SelectionSet{Scope: p.SurfaceScope{Host: p.Codex}, Operation: p.RepairIndex}
	if _, err := f.projector.PreviewIndex(selection, nil, f.records); err == nil {
		t.Fatal("修复无权覆盖未归因行")
	}
	equal(t, table, unknown)
	testkit.Write(t, table, tableBytes)
	moved := index + "-parked"
	if err := os.Rename(index, moved); err != nil {
		t.Fatal(err)
	}
	if h := f.projector.InspectExpectedIndex(p.Codex, f.records); h.State != p.IndexUnavailable || h.RowCount != nil {
		t.Fatalf("缺失预期目录读回异常 %+v", h)
	}
	testkit.Write(t, filepath.Join(index, "unmanaged"), "外部占位")
	if _, err := f.projector.PreviewIndex(selection, nil, f.records); err == nil {
		t.Fatal("修复无权覆盖异源目录")
	}
	equal(t, filepath.Join(index, "unmanaged"), "外部占位")
	remove(t, filepath.Join(index, "unmanaged"), index)
	if err := os.Rename(moved, index); err != nil {
		t.Fatal(err)
	}
	for i := range targets {
		targets[i].IndexMode = p.IndexCLITop5
	}
	checkedIndex(t, f.projector.WithdrawIndex(indexPlan(t, f, p.Codex, p.DisableExposure, "", targets[50:]...), f.records), p.IndexCLITop5, 50)
	f.withoutClaims(targets[50:])
	checkedIndex(t, f.projector.WithdrawIndex(indexPlan(t, f, p.Codex, p.DisableExposure, "", targets[:50]...), f.records), p.IndexCLITop5, 0)
	absent(t, index)
	f.withoutClaims(targets[:50])
	actual := f.load()
	if actual.IndexModes[p.Codex] != p.IndexCLITop5 {
		t.Fatal("撤回索引丢失偏好")
	}
	added := f.local("src/new-probe", m06Body("new-probe", "增项", "新"), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	// 用实际登记文件移除旧主张，再按原偏好走首装。
	var disk map[string]json.RawMessage
	if err := json.Unmarshal([]byte(read(t, registryPath(loc))), &disk); err != nil {
		t.Fatal(err)
	}
	var claims []json.RawMessage
	if err := json.Unmarshal(disk["visibilityClaims"], &claims); err != nil {
		t.Fatal(err)
	}
	claims = slices.DeleteFunc(claims, func(value json.RawMessage) bool {
		var c struct {
			Host  string `json:"host"`
			Level string `json:"exposureLevel"`
		}
		return json.Unmarshal(value, &c) == nil && c.Host == string(p.Codex) && c.Level == string(p.Indexed)
	})
	disk["visibilityClaims"], _ = json.Marshal(claims)
	file, _ := json.Marshal(disk)
	testkit.Write(t, registryPath(loc), string(file))
	f.registry = registry.New(loc)
	f.records = f.load()
	readback := f.finish(f.preview(added), added)[0]
	verified(t, readback)
	newTarget := readback.Target
	path := filepath.Join(newTarget.Path, "SKILL.md")
	query("added", "new-probe", 0, path+"\n", "")
	toStatic := indexPlan(t, f, p.Codex, p.SelectIndexMode, p.IndexCatalog)
	f.readModeFixture(p.Codex, p.IndexCatalog)
	checkedIndex(t, f.projector.ApplyIndex(toStatic, f.records, nil), p.IndexCatalog, 1)
	catalogPaths(t, newTarget, path)
	equal(t, filepath.Join(newTarget.Path, "resource.txt"), "上游资源")
	keepOther()
}

func TestIndexS5FourHostsTwoModes(t *testing.T) {
	for _, mode := range []p.IndexMode{p.IndexCatalog, p.IndexCLITop5} {
		t.Run(mode, func(t *testing.T) {
			l := testkit.New(t)
			helper := filepath.Join(l.Home, "app", "kitmesh-skill-search.exe")
			testkit.Write(t, helper, "仅核对链接")
			if err := os.Chmod(helper, 0o755); err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, registryPath(l), `{"schemaVersion":3,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[],"managedSkills":[]}`)
			f := newFixture(t, l, helper, "codex", "claude", "pi", "antigravity")
			hosts := []p.Host{p.Codex, p.Claude, p.Pi, p.Antigravity}
			for _, host := range hosts {
				if mode == p.IndexCLITop5 {
					f.readModeFixture(host, mode)
				}
			}
			var items []p.Registration
			for _, level := range []p.ExposureLevel{p.Direct, p.Indexed, p.ManualOnly} {
				levels := make(map[p.Host]p.ExposureLevel)
				for _, host := range hosts {
					levels[host] = level
				}
				name := string(level)
				items = append(items, f.local("src/"+name, m06Body(name, "独立档位", name), levels))
			}
			impact := f.preview(items...)
			for _, r := range f.finish(impact, items...) {
				verified(t, r)
				entryFacts(t, r.Target, string(r.Target.Original.Path))
			}
			for _, host := range hosts {
				h := f.projector.InspectExpectedIndex(host, f.records)
				if h.State != p.IndexReady || *h.RowCount != 1 || h.ActualMode != mode {
					t.Fatalf("%s 必须只有按需行 %+v", host, h)
				}
				plan := indexPlan(t, f, host, p.RepairIndex, "")
				row := plan.Change().After.Rows[0]
				if row.Name != string(p.Indexed) || row.Path != filepath.Join(filepath.Dir(h.Path), string(p.Indexed), "SKILL.md") {
					t.Fatalf("非按需行出现在 %s %+v", host, row)
				}
				checkedIndex(t, f.projector.ApplyIndex(plan, f.records, nil), mode, 1)
				equal(t, filepath.Join(filepath.Dir(row.Path), "resource.txt"), "上游资源")
				for _, target := range impact.Targets {
					if target.Claim.Host == host && target.Claim.Level == p.Indexed {
						checkedIndex(t, f.projector.WithdrawIndex(indexPlan(t, f, host, p.DisableExposure, "", target), f.records), mode, 0)
						absent(t, h.Path)
						break
					}
				}
			}
		})
	}
}

func TestRuleS7S12(t *testing.T) {
	for _, originalRule := range []string{"", "我的规则\r\n末行\n"} {
		t.Run(fmt.Sprintf("bytes-%d", len(originalRule)), func(t *testing.T) {
			l := testkit.New(t)
			testkit.Write(t, registryPath(l), `{"schemaVersion":3,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[],"managedSkills":[]}`)
			f := newFixture(t, l, "", "antigravity")
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			testkit.Write(t, rule, originalRule)
			if err := os.Chmod(rule, 0o640); err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS == "darwin" {
				if out, err := exec.CommandContext(t.Context(), "/usr/bin/xattr", "-w", "com.kitmesh.fixture", "保留", rule).CombinedOutput(); err != nil {
					t.Fatalf("写隔离元数据 %v %s", err, out)
				}
			}
			stat, err := os.Stat(rule)
			if err != nil {
				t.Fatal(err)
			}
			a := f.local("src/alpha", m06Body("alpha", "alpha", "A"), map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
			first := f.preview(a)
			target := first.Targets[0]
			before := frozen(t, registryPath(l))
			plan := indexPlan(t, f, p.Antigravity, p.ChangeExposure, "", target)
			path, guidance, undo := plan.RuleImpact()
			if path != rule || guidance != target.Guidance || undo != target.Undo {
				t.Fatalf("首次规则披露异常 %s %s %s", path, guidance, undo)
			}
			before()
			equal(t, rule, originalRule)
			absent(t, target.IndexPath)
			first.Targets[0].Work.IndexFiles = nil
			first.Targets[0].Work.AddIndexRow = false
			first.Targets[0].Work.AppendRule = false
			r := f.finish(first, a)[0]
			if r.Entry != p.Verified || r.Index != p.VerificationFailed {
				t.Fatalf("入口需先成功，索引尚无授权 %+v", r)
			}
			equal(t, rule, originalRule)
			absent(t, target.IndexPath)
			result := f.projector.ApplyIndex(plan, f.records, []p.InstallTarget{target})
			checkedIndex(t, result, p.IndexCatalog, 1)
			if result.Rule != p.Verified || f.projector.InspectDiscoveryRule(p.Antigravity).Rule != p.Verified {
				t.Fatalf("规则未随可用索引生成 %+v", result)
			}
			withRule := read(t, rule)
			if !strings.HasPrefix(withRule, originalRule) || strings.Count(withRule, "kitmesh:skill-discovery:") != 2 ||
				strings.Count(withRule, guidance) != 1 {
				t.Fatalf("规则内容异常 %q", withRule)
			}
			b := f.local("src/beta", m06Body("beta", "beta", "B"), map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
			second := f.finish(f.preview(b), b)[0]
			verified(t, second)
			equal(t, rule, withRule)
			table := filepath.Join(target.IndexPath, "catalog.tsv")
			checkedIndex(t, f.projector.WithdrawIndex(indexPlan(t, f, p.Antigravity, p.DisableExposure, "", target), f.records), p.IndexCatalog, 1)
			f.withoutClaims([]p.InstallTarget{target})
			equal(t, rule, withRule)
			catalogPaths(t, second.Target, filepath.Join(second.Target.Path, "SKILL.md"))
			keepTable := frozen(t, table)
			after := indexPlan(t, f, p.Antigravity, p.ReleaseManagement, "", second.Target)
			testkit.Write(t, rule, withRule+"用户追加")
			if r := f.projector.WithdrawIndex(after, f.records); r.Rule != p.VerificationFailed || r.Index != p.VerificationNotExecuted {
				t.Fatalf("规则漂移应阻止末项撤回 %+v", r)
			}
			equal(t, rule, withRule+"用户追加")
			keepTable()
			testkit.Write(t, rule, strings.Replace(withRule, guidance, "其他规则", 1))
			conflict := indexPlan(t, f, p.Antigravity, p.ReleaseManagement, "", second.Target)
			if r := f.projector.WithdrawIndex(conflict, f.records); r.Rule != p.VerificationFailed {
				t.Fatalf("段冲突应阻断 %+v", r)
			}
			keepTable()
			external := filepath.Join(l.Home, "external.md")
			testkit.Write(t, external, "外部正文")
			parked := rule + "-parked"
			if err := os.Rename(rule, parked); err != nil {
				t.Fatal(err)
			}
			symlink(t, external, rule)
			externalPlan := indexPlan(t, f, p.Antigravity, p.ReleaseManagement, "", second.Target)
			if r := f.projector.WithdrawIndex(externalPlan, f.records); r.Rule != p.VerificationFailed {
				t.Fatalf("外链应阻断 %+v", r)
			}
			linkTo(t, rule, external)
			equal(t, external, "外部正文")
			keepTable()
			remove(t, rule)
			if err := os.Rename(parked, rule); err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, rule, withRule)
			if originalRule != "" {
				testkit.Write(t, rule, withRule+"段外新增")
			}
			ruleDone := f.projector.WithdrawIndex(indexPlan(t, f, p.Antigravity, p.ReleaseManagement, "", second.Target), f.records)
			checkedIndex(t, ruleDone, p.IndexCatalog, 0)
			if ruleDone.Rule != p.Verified || f.projector.InspectDiscoveryRule(p.Antigravity).Rule != p.NotApplicable ||
				len(ruleDone.Withdrawal.Items) != 2 || ruleDone.Withdrawal.Items[1].State != p.WithdrawalRemoved {
				t.Fatalf("末项规则未读回 %+v", ruleDone)
			}
			want := originalRule
			if originalRule != "" {
				want += "段外新增"
			}
			equal(t, rule, want)
			info, err := os.Stat(rule)
			if err != nil || !os.SameFile(stat, info) || info.Mode().Perm() != stat.Mode().Perm() {
				t.Fatalf("原文件身份或权限未保留 %v %v", info, err)
			}
			absent(t, target.IndexPath)
			if runtime.GOOS == "darwin" {
				out, err := exec.CommandContext(t.Context(), "/usr/bin/xattr", "-p", "com.kitmesh.fixture", rule).CombinedOutput()
				if err != nil || strings.TrimSpace(string(out)) != "保留" {
					t.Fatalf("规则扩展属性未保留 %v %s", err, out)
				}
			}
		})
	}
}
