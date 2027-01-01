package projection_test

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// installIndexed 经 PreviewInstallation 与 Install 装入 dirs，每项按 levels 给出各宿主档位。
func (f *fixture) installIndexed(levels map[p.Host]p.ExposureLevel, dirs ...string) []p.SkillID {
	f.t.Helper()
	var items []p.Registration
	var ids []p.SkillID
	for _, dir := range dirs {
		item := f.local(filepath.Join("src", dir), fmt.Sprintf("---\nname: %s\ndescription: 查找 %s 资料\n---\n正文。\n", dir, dir), levels)
		items = append(items, item)
		ids = append(ids, item.Install.ID)
	}
	for _, r := range f.finish(f.preview(items...), items...) {
		verified(f.t, r)
	}
	return ids
}

func withLevel(r p.Records, host p.Host, level p.ExposureLevel, ids ...p.SkillID) p.Records {
	r.Claims = slices.Clone(r.Claims)
	for i, c := range r.Claims {
		if c.Host == host && (len(ids) == 0 || slices.Contains(ids, c.ID)) {
			r.Claims[i].Level = level
		}
	}
	return r
}

func withMode(r p.Records, host p.Host, mode p.IndexMode) p.Records {
	r.IndexModes = maps.Clone(r.IndexModes)
	if r.IndexModes == nil {
		r.IndexModes = map[p.Host]string{}
	}
	r.IndexModes[host] = string(mode)
	return r
}

func healthy(t *testing.T, h p.IndexHealth, mode p.IndexMode, rows int) {
	t.Helper()
	if h.State != p.IndexHealthy || h.Actual != mode || h.Rows != (p.Count{Value: rows, Known: true}) ||
		!h.FirstTurn.Known || !h.OnDemand.Known || len(h.Issues) != 0 {
		t.Fatalf("索引应健康：%+v", h)
	}
}

// search 在索引目录运行真实 ./search，返回标准输出与退出码。
func search(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command("./search", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), exit.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(out), 0
}

func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			out[path] = "-> " + target
			return err
		}
		if !info.IsDir() {
			data, err := os.ReadFile(path)
			out[path] = info.Mode().String() + string(data)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestS5S13S14SwitchQueryAndWithdraw(t *testing.T) {
	l := testkit.New(t)
	helper := testkit.SkillSearch(t, filepath.Join(l.Home, "app"))
	f := newFixture(t, l, helper, "codex", "claude")
	indexed := f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Direct}, "c-gamma", "a-alpha", "b-beta")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Direct}, "d-direct")
	codex := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index")
	claude := filepath.Join(l.Home, ".claude", "skills", "kitmesh-skill-index")

	h := f.projector.InspectIndex(p.Codex, p.StaticIndex)
	healthy(t, h, p.StaticIndex, 3)
	if h.Command != p.NotApplicable || h.SuggestCLI {
		t.Fatalf("静态表不应校验命令或建议切换：%+v", h)
	}
	root := filepath.Dir(codex)
	equal(t, filepath.Join(codex, "catalog.tsv"), "name\tdescription\tskill_md_path\n"+
		"a-alpha\t查找 a-alpha 资料\t"+filepath.Join(root, "a-alpha", "SKILL.md")+"\n"+
		"b-beta\t查找 b-beta 资料\t"+filepath.Join(root, "b-beta", "SKILL.md")+"\n"+
		"c-gamma\t查找 c-gamma 资料\t"+filepath.Join(root, "c-gamma", "SKILL.md")+"\n")
	if h := f.projector.InspectIndex(p.Claude, p.CLIIndex); h.State != p.IndexNotGenerated || h.Rows != (p.Count{Known: true}) {
		t.Fatalf("Claude 没有按需技能，应为零行未生成：%+v", h)
	}
	absent(t, claude)

	cli := withMode(f.records, p.Codex, p.CLIIndex)
	h = f.projector.SyncIndex(p.Codex, cli)
	healthy(t, h, p.CLIIndex, 3)
	if h.Command != p.Verified {
		t.Fatalf("CLI 应校验查询命令：%+v", h)
	}
	absent(t, filepath.Join(codex, "catalog.tsv"))
	linkTo(t, filepath.Join(codex, "search"), helper)
	out, code := search(t, codex, "beta")
	if code != 0 || out != filepath.Join(root, "b-beta", "SKILL.md")+"\n" {
		t.Fatalf("./search beta = %q %d", out, code)
	}
	if out, code := search(t, codex, "不存在的词"); code != 0 || out != "" {
		t.Fatalf("未知词应零命中：%q %d", out, code)
	}
	if _, code := search(t, codex); code != 2 {
		t.Fatalf("缺参数应退出 2，实际 %d", code)
	}
	absent(t, claude)

	// 盘面已切到 CLI，登记仍是静态表：只读诊断报告不一致，不写文件。
	before := snapshot(t, codex)
	if h := f.projector.InspectIndex(p.Codex, p.StaticIndex); h.State != p.IndexMismatch || h.Actual != p.CLIIndex {
		t.Fatalf("应报告模式不一致：%+v", h)
	}
	if after := snapshot(t, codex); !maps.Equal(before, after) {
		t.Fatalf("诊断不应写文件")
	}

	// 明确切回静态表只改 Codex。
	healthy(t, f.projector.SyncIndex(p.Codex, f.records), p.StaticIndex, 3)
	absent(t, filepath.Join(codex, "index.json"), filepath.Join(codex, "search"), claude)

	// 逐项退出到零行，只撤回本宿主受管索引；重新加入沿用登记模式。
	h = f.projector.SyncIndex(p.Codex, withLevel(cli, p.Codex, p.Direct, indexed[0], indexed[1]))
	healthy(t, h, p.CLIIndex, 1)
	h = f.projector.SyncIndex(p.Codex, withLevel(cli, p.Codex, p.Direct))
	if h.State != p.IndexNotGenerated || len(h.Issues) != 0 {
		t.Fatalf("零行应撤回索引：%+v", h)
	}
	absent(t, codex)
	for _, dir := range []string{"a-alpha", "d-direct"} {
		read(t, filepath.Join(root, dir, "SKILL.md"))
	}
	healthy(t, f.projector.SyncIndex(p.Codex, cli), p.CLIIndex, 3)
}

func TestS13SuggestsCLIAboveFifty(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "codex")
	var dirs []string
	for i := range 51 {
		dirs = append(dirs, fmt.Sprintf("s%02d", i))
	}
	ids := f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}, dirs...)
	h := f.projector.InspectIndex(p.Codex, p.StaticIndex)
	healthy(t, h, p.StaticIndex, 51)
	if !h.SuggestCLI {
		t.Fatalf("51 行应建议改用 CLI：%+v", h)
	}
	if h.Actual != p.StaticIndex {
		t.Fatalf("建议不应自动切换：%+v", h)
	}
	h = f.projector.SyncIndex(p.Codex, withLevel(f.records, p.Codex, p.Direct, ids[0]))
	healthy(t, h, p.StaticIndex, 50)
	if h.SuggestCLI {
		t.Fatalf("50 行不应建议：%+v", h)
	}
}

func TestS15S21DiagnoseAndRepair(t *testing.T) {
	l := testkit.New(t)
	helper := testkit.SkillSearch(t, filepath.Join(l.Home, "app"))
	f := newFixture(t, l, helper, "claude")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "alpha", "beta")
	index := filepath.Join(l.Home, ".claude", "skills", "kitmesh-skill-index")
	link := filepath.Join(index, "search")
	f.records = withMode(f.records, p.Claude, p.CLIIndex)
	healthy(t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, 2)

	// 缺查询链接：保留可读行数和首轮估算，按需开销未知。
	remove(t, link)
	h := f.projector.InspectIndex(p.Claude, p.CLIIndex)
	if h.State != p.IndexFailed || h.Rows != (p.Count{Value: 2, Known: true}) || !h.FirstTurn.Known || h.OnDemand.Known ||
		h.Command != p.VerificationFailed {
		t.Fatalf("缺链接诊断不符：%+v", h)
	}
	healthy(t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, 2)

	// 错指链接与损坏数据分别诊断，修复后查询恢复。
	remove(t, link)
	symlink(t, filepath.Join(l.Home, "elsewhere"), link)
	if h := f.projector.InspectIndex(p.Claude, p.CLIIndex); h.Command != p.VerificationFailed || h.State != p.IndexFailed || h.Protected || len(h.Issues) != 1 || !strings.Contains(h.Issues[0].Reason, "点「修复索引」") || strings.Contains(h.Issues[0].Reason, "移走占位") {
		t.Fatalf("错指链接应失败：%+v", h)
	}
	testkit.Write(t, filepath.Join(index, "index.json"), "{坏")
	if h := f.projector.InspectIndex(p.Claude, p.CLIIndex); h.State != p.IndexFailed || h.Rows.Known {
		t.Fatalf("损坏数据应报行数未知：%+v", h)
	}
	healthy(t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, 2)
	if out, code := search(t, index, "alpha"); code != 0 || !strings.Contains(out, "alpha") {
		t.Fatalf("修复后查询应恢复：%q %d", out, code)
	}
	testkit.Write(t, filepath.Join(index, "index.json"), "{坏")
	if _, code := search(t, index, "alpha"); code != 1 {
		t.Fatalf("坏索引应退出 1，实际 %d", code)
	}
	healthy(t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, 2)

	// 缺目录：有按需主张时报告不可用，修复重建。
	if err := os.RemoveAll(index); err != nil {
		t.Fatal(err)
	}
	if h := f.projector.InspectIndex(p.Claude, p.CLIIndex); h.State != p.IndexUnavailable || h.Rows.Known {
		t.Fatalf("缺目录应报不可用：%+v", h)
	}
	healthy(t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, 2)

	// 无法归属的行：整表保留，另报索引错误。
	data := read(t, filepath.Join(index, "index.json"))
	foreign := strings.Replace(data, "]", `,{"name":"x","description":"x","skill_md_path":"`+
		filepath.Join(filepath.Dir(index), "foreign", "SKILL.md")+`"}]`, 1)
	testkit.Write(t, filepath.Join(index, "index.json"), foreign)
	before := snapshot(t, index)
	h = f.projector.SyncIndex(p.Claude, f.records)
	if h.State != p.IndexFailed || len(h.Issues) == 0 {
		t.Fatalf("未知行应失败：%+v", h)
	}
	if !maps.Equal(before, snapshot(t, index)) {
		t.Fatalf("未知行时不应改表")
	}
	testkit.Write(t, filepath.Join(index, "index.json"), data)

	// 外来占位：整目录保留。
	testkit.Write(t, filepath.Join(index, ".kitmesh-managed.json"), `{"kind":"other"}`)
	before = snapshot(t, index)
	if h := f.projector.SyncIndex(p.Claude, f.records); h.State != p.IndexFailed {
		t.Fatalf("外来占位应失败：%+v", h)
	}
	if !maps.Equal(before, snapshot(t, index)) {
		t.Fatalf("外来占位时不应改目录")
	}
}

func TestS15HelperNotExecutableKeepsMode(t *testing.T) {
	l := testkit.New(t)
	helper := testkit.SkillSearch(t, filepath.Join(l.Home, "app"))
	f := newFixture(t, l, helper, "claude")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "alpha")
	index := filepath.Join(l.Home, ".claude", "skills", "kitmesh-skill-index")
	f.records = withMode(f.records, p.Claude, p.CLIIndex)
	healthy(t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, 1)
	remove(t, filepath.Join(index, "search"))
	broken := filepath.Join(l.Home, "broken-search")
	testkit.Write(t, broken, "#!/bin/sh\n")
	if err := os.Chmod(broken, 0o644); err != nil {
		t.Fatal(err)
	}
	h := projection.New(l, broken).SyncIndex(p.Claude, f.records)
	if h.State != p.IndexFailed || h.Command != p.VerificationFailed {
		t.Fatalf("不可执行工具应失败：%+v", h)
	}
	absent(t, filepath.Join(index, "search"))
	if info, err := os.Stat(broken); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("不应修改工具权限：%v %v", info.Mode(), err)
	}
}

func TestS12S7AntigravityRuleSegment(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "antigravity")
	rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	personal := "# 个人指引\n保持简洁。\n"
	testkit.Write(t, rule, personal)
	if err := os.Chmod(rule, 0o600); err != nil {
		t.Fatal(err)
	}
	prior, err := os.Stat(rule)
	if err != nil {
		t.Fatal(err)
	}
	ids := f.installIndexed(map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed}, "alpha")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed}, "beta")
	text := read(t, rule)
	if strings.Count(text, "<!-- kitmesh:skill-discovery:") != 2 || !strings.HasPrefix(text, personal) {
		t.Fatalf("应只有一对标记：%q", text)
	}
	healthy(t, f.projector.InspectIndex(p.Antigravity, p.StaticIndex), p.StaticIndex, 2)

	healthy(t, f.projector.SyncIndex(p.Antigravity, withLevel(f.records, p.Antigravity, p.Direct, ids...)), p.StaticIndex, 1)
	equal(t, rule, text)

	// 段冲突：规则和索引都不改。
	index := filepath.Join(l.Home, ".gemini", "config", "skills", "kitmesh-skill-index")
	conflict := text + "<!-- kitmesh:skill-discovery:end -->\n"
	testkit.Write(t, rule, conflict)
	before := snapshot(t, index)
	if h := f.projector.SyncIndex(p.Antigravity, withLevel(f.records, p.Antigravity, p.Direct)); h.State == p.IndexNotGenerated {
		t.Fatalf("段冲突时不应撤回：%+v", h)
	}
	equal(t, rule, conflict)
	if !maps.Equal(before, snapshot(t, index)) {
		t.Fatalf("段冲突时索引不应变化")
	}
	const suffix = "\r\n# 用户后续追加\r\n保留末尾空格  "
	testkit.Write(t, rule, text+suffix)

	h := f.projector.SyncIndex(p.Antigravity, withLevel(f.records, p.Antigravity, p.Direct))
	if h.State != p.IndexNotGenerated || len(h.Issues) != 0 {
		t.Fatalf("最后一项退出应撤回：%+v", h)
	}
	equal(t, rule, personal+suffix)
	after, err := os.Stat(rule)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(prior, after) || after.Mode() != prior.Mode() {
		t.Fatalf("应保留原规则文件及权限 %v，实际 %v", prior.Mode(), after.Mode())
	}
	absent(t, index)
}

func TestS12AntigravityRuleKeepsPreexistingEmptyFile(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "antigravity")
	rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	testkit.Write(t, rule, "")
	ids := f.installIndexed(map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed}, "alpha")
	if text := read(t, rule); !strings.Contains(text, "<!-- kitmesh:skill-discovery:appended:0 -->") {
		t.Fatalf("原有空文件应追加受管段：%q", text)
	}

	f.commit(registry.SetExposure([]p.Claim{{ID: ids[0], Host: p.Antigravity, Level: p.Direct}}))
	if h := f.projector.SyncIndex(p.Antigravity, f.records); h.State != p.IndexNotGenerated || len(h.Issues) != 0 {
		t.Fatalf("末项退出应撤回索引：%+v", h)
	}
	equal(t, rule, "")
}

func TestS12AntigravityRuleLinkedIsKept(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "antigravity")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed}, "alpha")
	rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	text := read(t, rule)
	other := filepath.Join(l.Home, "hardlink.md")
	if err := os.Link(rule, other); err != nil {
		t.Fatal(err)
	}
	h := f.projector.SyncIndex(p.Antigravity, withLevel(f.records, p.Antigravity, p.Direct))
	if h.State == p.IndexNotGenerated {
		t.Fatalf("外链规则不应撤回：%+v", h)
	}
	if got := read(t, rule); !bytes.Equal([]byte(got), []byte(text)) {
		t.Fatalf("外链规则不应改动")
	}
}

func TestS13BadIndexPathKeepsLegalRows(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		t.Run(string(mode), func(t *testing.T) {
			testBadIndexPathKeepsLegalRows(t, mode)
		})
	}
}

func testBadIndexPathKeepsLegalRows(t *testing.T, mode p.IndexMode) {
	t.Helper()
	l := testkit.New(t)
	var helper string
	if mode == p.CLIIndex {
		helper = testkit.SkillSearch(t, filepath.Join(l.Home, "app"))
	}
	f := newFixture(t, l, helper, "codex", "claude")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}, "alpha", "beta")
	if mode == p.CLIIndex {
		f.commit(registry.SetIndexMode(p.Codex, mode))
	}
	root := filepath.Join(f.locations.Home, ".codex", "skills")
	index := filepath.Join(root, "kitmesh-skill-index")
	other := filepath.Join(f.locations.Home, ".claude", "skills", "kitmesh-skill-index")
	before := snapshot(t, other)

	if h := f.projector.SyncIndex(p.Codex, withLevel(f.records, p.Codex, p.Direct)); h.State != p.IndexNotGenerated {
		t.Fatalf("样本应先撤下索引：%+v", h)
	}
	good, bad := filepath.Join(root, "beta"), filepath.Join(root, "beta\tbad")
	if err := os.Rename(good, bad); err != nil {
		t.Fatal(err)
	}
	drifted := f.records
	drifted.Managed = slices.Clone(drifted.Managed)
	for i := range drifted.Managed {
		if drifted.Managed[i].DirectorySlug == "beta" {
			drifted.Managed[i].DirectorySlug = filepath.Base(bad)
		}
	}
	h := f.projector.SyncIndex(p.Codex, drifted)
	if h.State != p.IndexFailed || h.Rows != (p.Count{Value: 1, Known: true}) ||
		!slices.ContainsFunc(h.Issues, func(i p.Issue) bool {
			return i.Path == filepath.Join(bad, "SKILL.md") && strings.Contains(i.Reason, "路径无法写入索引")
		}) {
		t.Fatalf("仅应报告坏路径，合法行仍在：%+v", h)
	}
	heading := "name\tdescription\tskill_md_path\n"
	alpha := "alpha\t查找 alpha 资料\t" + filepath.Join(root, "alpha", "SKILL.md") + "\n"
	table := filepath.Join(index, "catalog.tsv")
	alphaPath := filepath.Join(root, "alpha", "SKILL.md")
	if mode == p.CLIIndex {
		if out, code := search(t, index, "alpha"); code != 0 || out != alphaPath+"\n" {
			t.Fatalf("坏路径存在时 CLI 应找到合法行：%q，退出码 %d", out, code)
		}
		queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Codex), p.Verified, "", "")
	} else {
		equal(t, table, heading+alpha)
	}
	if err := os.Rename(bad, good); err != nil {
		t.Fatal(err)
	}
	healthy(t, f.projector.SyncIndex(p.Codex, f.records), mode, 2)
	if mode == p.CLIIndex {
		if out, code := search(t, index, "查找"); code != 0 || out != alphaPath+"\n"+filepath.Join(good, "SKILL.md")+"\n" {
			t.Fatalf("修好路径后 CLI 应找到两条：%q，退出码 %d", out, code)
		}
	} else {
		equal(t, table, heading+alpha+"beta\t查找 beta 资料\t"+filepath.Join(good, "SKILL.md")+"\n")
	}
	if !maps.Equal(before, snapshot(t, other)) {
		t.Fatal("Claude Code 索引发生变化")
	}
}
