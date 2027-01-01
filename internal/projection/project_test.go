package projection_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/legacyresidue"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// 项目 A 是有未提交改动的工作区，B 含同名技能，NewExposure 提供个人登记与宿主样本。
type projectFixture struct {
	l    p.Locations
	proj *projection.Projection
	a, b string
}

func newProjectFixture(t *testing.T) projectFixture {
	x := testkit.NewExposure(t)
	f := projectFixture{l: x.Locations, proj: projection.New(x.Locations, x.Helper),
		a: filepath.Join(x.Locations.Home, "work", "atlas"), b: filepath.Join(x.Locations.Home, "work", "borealis")}
	for _, name := range []string{"alpha", "beta", "gamma", "delta", "foo"} {
		testkit.Write(t, filepath.Join(f.a, ".agents", "skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: A 项目的 "+name+"\n---\n正文。\n")
	}
	testkit.Write(t, filepath.Join(f.a, "README.md"), "atlas\n")
	testkit.Repository(t, f.a, "")
	testkit.Write(t, filepath.Join(f.a, "README.md"), "atlas 未提交\n")
	testkit.Write(t, filepath.Join(f.a, "scratch.txt"), "未跟踪\n")
	testkit.Write(t, filepath.Join(f.b, ".agents", "skills", "alpha", "SKILL.md"), "---\nname: alpha\ndescription: B 项目的同名技能\n---\n正文。\n")
	testkit.Write(t, filepath.Join(f.b, ".agents", "skills", "foo", "SKILL.md"), "---\nname: foo\ndescription: B 项目的同名技能\n---\n正文。\n")
	testkit.Repository(t, f.b, "")
	projects, err := json.Marshal(map[string]any{"projects": map[string]any{f.a: map[string]any{}, f.b: map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(f.l.Home, ".claude.json"), string(projects))
	return f
}

func (f projectFixture) skill(root, name string) string {
	return filepath.Join(root, ".agents", "skills", name)
}

func (f projectFixture) impact(root string, host p.Host, levels map[string]p.ExposureLevel) p.Impact {
	impact := p.Impact{Scope: p.SurfaceScope{Workspace: p.CanonicalPath(root), Host: host}, Operation: p.ProjectLevel}
	for _, name := range slices.Sorted(maps.Keys(levels)) {
		impact.Targets = append(impact.Targets, p.InstallTarget{Claim: p.Claim{Host: host, Level: levels[name]}, Path: f.skill(root, name)})
	}
	return impact
}

// commit 按调用约定在全部读回成功后保存项目例外，再用新实例重开读取。
func (f projectFixture) commit(t *testing.T, impact p.Impact) p.Records {
	t.Helper()
	reg := registry.New(f.l)
	if _, err := reg.Load(); err != nil {
		t.Fatal(err)
	}
	var items []p.ProjectClaim
	for _, target := range impact.Targets {
		items = append(items, p.ProjectClaim{Path: p.CanonicalPath(target.Path), Host: target.Claim.Host, Level: target.Claim.Level})
	}
	if _, err := reg.Commit(registry.SetProjectExposure(items)); err != nil {
		t.Fatal(err)
	}
	records, err := registry.New(f.l).Load()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func allVerified(t *testing.T, got []p.Readback, n int) {
	t.Helper()
	if len(got) != n {
		t.Fatalf("读回 %d 项，期望 %d：%+v", len(got), n, got)
	}
	for _, r := range got {
		if r.Entry != p.Verified || len(r.Issues) > 0 || r.Rule != p.NotApplicable {
			t.Fatalf("%s 未核实：%+v", r.Target.Path, r)
		}
	}
}

// rejected 断言整批拒绝，且 Home 与配置目录（含两个项目和个人层）字节不变。
func (f projectFixture) rejected(t *testing.T, impact p.Impact, current p.Records) {
	t.Helper()
	before := tree(t, f.l.Home, f.l.ConfigDir)
	got := f.proj.ApplyProject(impact, current)
	if len(got) != len(impact.Targets) {
		t.Fatalf("读回 %d 项，期望 %d", len(got), len(impact.Targets))
	}
	for _, r := range got {
		if r.Entry != p.VerificationFailed || len(r.Issues) != 1 || r.Issues[0].Reason == "" {
			t.Fatalf("%s 应被拒绝：%+v", r.Target.Path, r)
		}
	}
	if diff := changed(before, tree(t, f.l.Home, f.l.ConfigDir)); len(diff) > 0 {
		t.Fatalf("拒绝后仍写入：%v", diff)
	}
}

// 确认绑定项目、宿主、技能目录与档位。换成另一项目的同名技能或清空工作区都整批拒绝。
func TestApplyProjectRejectsOtherProjectSkillAndEmptyWorkspace(t *testing.T) {
	f := newProjectFixture(t)
	for _, host := range []p.Host{p.Codex, p.Pi} {
		other := f.impact(f.a, host, map[string]p.ExposureLevel{"alpha": p.Disabled})
		other.Targets[0].Path = f.skill(f.b, "alpha")
		f.rejected(t, other, p.Records{})

		mixed := f.impact(f.a, host, map[string]p.ExposureLevel{"alpha": p.Disabled, "beta": p.Disabled})
		mixed.Targets[1].Path = f.skill(f.b, "alpha")
		f.rejected(t, mixed, p.Records{})

		empty := f.impact(f.a, host, map[string]p.ExposureLevel{"alpha": p.Disabled})
		empty.Scope.Workspace = ""
		f.rejected(t, empty, p.Records{})

		missing := f.impact(f.a, host, map[string]p.ExposureLevel{"alpha": p.Disabled})
		missing.Targets[0].Path = f.skill(f.a, "omega")
		f.rejected(t, missing, p.Records{})
	}
	// 拒绝后同一项目内的正常确认仍可执行，证明拒绝来自绑定而非装置。
	allVerified(t, f.proj.ApplyProject(f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Disabled}), p.Records{}), 1)
}

// tree 记录 Home 与配置目录下全部文件的摘要，Git 内部对象除外。
func tree(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			if d.Type()&fs.ModeSymlink != 0 {
				target, err := os.Readlink(path)
				out[path] = "link:" + target
				return err
			}
			if d.IsDir() {
				return nil
			}
			data, err := os.ReadFile(path)
			sum := sha256.Sum256(data)
			out[path] = hex.EncodeToString(sum[:])
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func changed(before, after map[string]string) []string {
	var out []string
	for path, sum := range after {
		if before[path] != sum {
			out = append(out, path)
		}
	}
	for path := range before {
		if _, ok := after[path]; !ok {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out
}

func TestApplyProjectPiFourLevelsLeaveProjectsAndPersonalUntouched(t *testing.T) {
	node, nodeErr := exec.LookPath("node")
	f := newProjectFixture(t)
	status := testkit.Git(t, f.a, "status", "--porcelain")
	before := tree(t, f.l.Home, f.l.ConfigDir)
	impact := f.impact(f.a, p.Pi, map[string]p.ExposureLevel{"alpha": p.Indexed, "beta": p.ManualOnly, "foo": p.Disabled, "delta": p.Direct})
	got := f.proj.ApplyProject(impact, p.Records{})
	allVerified(t, got, 4)
	for _, r := range got {
		want := p.NotApplicable
		if r.Target.Claim.Level == p.Indexed {
			want = p.Verified
		}
		if r.Index != want {
			t.Fatalf("%s 索引读回 %q，期望 %q", r.Target.Path, r.Index, want)
		}
	}

	cfgPath := filepath.Join(f.l.Home, ".pi", "agent", "kitmesh-project-skills.json")
	extPath := filepath.Join(f.l.Home, ".pi", "agent", "extensions", "kitmesh-project-skills", "index.ts")
	sum := sha256.Sum256([]byte(f.a))
	indexDir := filepath.Join(f.l.ConfigDir, "com.dimon.kitmesh", "project-indexes", "pi", hex.EncodeToString(sum[:8]))
	want := []string{cfgPath, extPath, filepath.Join(indexDir, "SKILL.md"), filepath.Join(indexDir, "catalog.tsv")}
	slices.Sort(want)
	if diff := changed(before, tree(t, f.l.Home, f.l.ConfigDir)); !slices.Equal(diff, want) {
		t.Fatalf("写入范围 %v，期望 %v", diff, want)
	}
	if now := testkit.Git(t, f.a, "status", "--porcelain"); now != status {
		t.Fatalf("项目 Git 状态变化：%q → %q", status, now)
	}
	var cfg struct {
		Skills         map[string]string
		SkillMeta      map[string]struct{ Name, ProjectRoot string }
		ProjectIndexes map[string]struct{ Name, FilePath string }
	}
	if err := json.Unmarshal([]byte(read(t, cfgPath)), &cfg); err != nil {
		t.Fatal(err)
	}
	md := func(root, name string) string { return filepath.Join(f.skill(root, name), "SKILL.md") }
	if !maps.Equal(cfg.Skills, map[string]string{md(f.a, "alpha"): "indexed", md(f.a, "beta"): "manualOnly", md(f.a, "foo"): "disabled"}) {
		t.Fatalf("Pi 档位：%v", cfg.Skills)
	}
	if m := cfg.SkillMeta[md(f.a, "foo")]; m.Name != "foo" || m.ProjectRoot != f.a {
		t.Fatalf("停用技能的点名拦截信息：%+v", m)
	}
	if idx := cfg.ProjectIndexes[f.a]; idx.Name != "kitmesh-project-index" || len(cfg.ProjectIndexes) != 1 {
		t.Fatalf("项目索引：%+v", cfg.ProjectIndexes)
	}
	if catalog := read(t, filepath.Join(indexDir, "catalog.tsv")); catalog != "name\tdescription\tskill_md_path\nalpha\tA 项目的 alpha\t"+md(f.a, "alpha")+"\n" {
		t.Fatalf("静态索引只应列出 indexed 技能：%q", catalog)
	}
	t.Run("scope-hooks", func(t *testing.T) {
		if nodeErr != nil {
			t.Fatal(nodeErr)
		}
		cmd := exec.CommandContext(t.Context(), node, "--input-type=module", "--eval", `
import assert from 'node:assert/strict';
import test from 'node:test';
import { pathToFileURL } from 'node:url';
const [ext, a, b, outside, index, ...files] = process.argv.slice(1);
const hooks = {};
(await import(pathToFileURL(ext))).default({ on: (name, run) => { hooks[name] = run; } });
for (const [scope, cwd, expected, action] of [
  ['project-A', a, [...files.slice(3), index], 'handled'],
  ['project-B', b, files, 'continue'],
  ['outside', outside, files, 'continue'],
]) test(scope, async () => {
  const systemPromptOptions = { cwd, skills: files.map(filePath => ({ filePath })) };
  await hooks.before_agent_start({ systemPromptOptions }, { cwd });
  assert.equal((await hooks.input({ text: '/skill:foo' }, { cwd })).action, action);
  assert.deepEqual(systemPromptOptions.skills.map(s => s.filePath), expected);
});`, extPath, filepath.Join(f.a, ".agents"), f.b, f.l.Home, filepath.Join(indexDir, "SKILL.md"),
			md(f.a, "alpha"), md(f.a, "beta"), md(f.a, "foo"), md(f.a, "delta"), md(f.b, "foo"))
		cmd.Env = append(os.Environ(), "PI_CODING_AGENT_DIR="+filepath.Dir(cfgPath))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("Pi 钩子执行失败：%v\n%s", err, out)
		}
	})
	if !legacyresidue.Inspect(f.l.Home).Empty() {
		t.Fatalf("新产物被识别为旧版残留：%+v", legacyresidue.Inspect(f.l.Home))
	}

	// 保存后重开，从新登记恢复 alpha 为常驻：索引撤掉，其余项目例外保留。
	records := f.commit(t, impact)
	if len(records.ProjectClaims) != 3 {
		t.Fatalf("重开后的项目例外：%+v", records.ProjectClaims)
	}
	restore := f.impact(f.a, p.Pi, map[string]p.ExposureLevel{"alpha": p.Direct})
	allVerified(t, f.proj.ApplyProject(restore, records), 1)
	if _, err := os.Stat(indexDir); !os.IsNotExist(err) {
		t.Fatalf("无 indexed 技能后索引目录应移除：%v", err)
	}
	cfg.Skills, cfg.ProjectIndexes = nil, nil
	if err := json.Unmarshal([]byte(read(t, cfgPath)), &cfg); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(cfg.Skills, map[string]string{md(f.a, "beta"): "manualOnly", md(f.a, "foo"): "disabled"}) || len(cfg.ProjectIndexes) != 0 {
		t.Fatalf("恢复后 Pi 配置：%+v", cfg)
	}
	records = f.commit(t, restore)
	if len(records.ProjectClaims) != 2 {
		t.Fatalf("恢复后的项目例外：%+v", records.ProjectClaims)
	}
	if now := testkit.Git(t, f.a, "status", "--porcelain"); now != status {
		t.Fatalf("项目 Git 状态变化：%q → %q", status, now)
	}
}

func TestApplyProjectCodexMergesUserConfigAndRestoresExactly(t *testing.T) {
	f := newProjectFixture(t)
	md := func(name string) string { return filepath.Join(f.skill(f.a, name), "SKILL.md") }
	configPath := filepath.Join(f.l.Home, ".codex", "config.toml")
	original := "# 用户注释\nmodel = \"gpt-5\"\n\n[projects." + strconv.Quote(f.a) + "]\ntrust_level = \"trusted\"\n\n" +
		"[[skills.config]]\npath = " + strconv.Quote(md("beta")) + "\nenabled = true\n\n[mcp_servers.docs]\ncommand = \"docs-mcp\"\n"
	testkit.Write(t, configPath, original)
	status := testkit.Git(t, f.a, "status", "--porcelain")
	project := tree(t, f.a, f.b)

	disable := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Disabled, "beta": p.Disabled})
	allVerified(t, f.proj.ApplyProject(disable, p.Records{}), 2)
	merged := read(t, configPath)
	want := strings.Replace(original, "enabled = true", "enabled = false", 1) +
		"\n[[skills.config]] # kitmesh-project-skills\npath = " + strconv.Quote(md("alpha")) + "\nenabled = false\n"
	if merged != want {
		t.Fatalf("合并结果：\n%s\n期望：\n%s", merged, want)
	}
	if got := read(t, configPath+".kitmesh-project-backup"); got != original {
		t.Fatalf("首写备份：%q", got)
	}
	records := f.commit(t, disable)

	// 不支持的组合整批拒绝，配置零写入。
	for _, bad := range []p.Impact{
		f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"gamma": p.Disabled, "delta": p.Indexed}),
		f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"gamma": p.ManualOnly}),
		f.impact(f.a, p.Claude, map[string]p.ExposureLevel{"gamma": p.Disabled}),
		f.impact(f.a, p.Antigravity, map[string]p.ExposureLevel{"gamma": p.Direct}),
	} {
		before := tree(t, f.l.Home, f.l.ConfigDir)
		for _, r := range f.proj.ApplyProject(bad, records) {
			if r.Entry != p.VerificationFailed || len(r.Issues) != 1 || r.Issues[0].Reason == "" {
				t.Fatalf("%s %s 应被拒绝：%+v", bad.Scope.Host, r.Target.Claim.Level, r)
			}
		}
		if diff := changed(before, tree(t, f.l.Home, f.l.ConfigDir)); len(diff) > 0 {
			t.Fatalf("拒绝后仍写入：%v", diff)
		}
	}

	restore := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Direct, "beta": p.Direct})
	allVerified(t, f.proj.ApplyProject(restore, records), 2)
	if got := read(t, configPath); got != original {
		t.Fatalf("恢复后应与原文一致：\n%s", got)
	}
	if got := read(t, configPath+".kitmesh-project-backup"); got != original {
		t.Fatalf("单槽备份被改写：%q", got)
	}
	if len(f.commit(t, restore).ProjectClaims) != 0 {
		t.Fatal("恢复常驻后应撤掉项目例外")
	}
	if diff := changed(project, tree(t, f.a, f.b)); len(diff) > 0 {
		t.Fatalf("项目文件变化：%v", diff)
	}
	if now := testkit.Git(t, f.a, "status", "--porcelain"); now != status {
		t.Fatalf("项目 Git 状态变化：%q → %q", status, now)
	}
}

func TestApplyProjectCodexKeepsEditedOwnedEntryAndRefusesLinkedConfig(t *testing.T) {
	f := newProjectFixture(t)
	md := filepath.Join(f.skill(f.a, "alpha"), "SKILL.md")
	configPath := filepath.Join(f.l.Home, ".codex", "config.toml")
	disable := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Disabled})
	allVerified(t, f.proj.ApplyProject(disable, p.Records{}), 1)
	if _, err := os.Stat(configPath + ".kitmesh-project-backup-missing"); err != nil {
		t.Fatalf("原配置缺失时应留下空标记：%v", err)
	}
	if !legacyresidue.Inspect(f.l.Home).Empty() {
		t.Fatalf("自有段被识别为旧版残留：%+v", legacyresidue.Inspect(f.l.Home))
	}
	records := f.commit(t, disable)

	// 用户在自有段追加了键，恢复时只改 enabled，不删除该段。
	edited := "[[skills.config]] # kitmesh-project-skills\npath = " + strconv.Quote(md) + "\nenabled = false\nnote = \"mine\"\n"
	testkit.Write(t, configPath, edited)
	restore := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Direct})
	allVerified(t, f.proj.ApplyProject(restore, records), 1)
	if got := read(t, configPath); got != strings.Replace(edited, "enabled = false", "enabled = true", 1) {
		t.Fatalf("用户改过的自有段：%q", got)
	}

	// 配置是链接时拒绝替换，链接目标保持原样。
	real := filepath.Join(f.l.Home, "dotfiles", "config.toml")
	testkit.Write(t, real, "model = \"gpt-5\"\n")
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, configPath); err != nil {
		t.Fatal(err)
	}
	for _, r := range f.proj.ApplyProject(disable, p.Records{}) {
		if r.Entry != p.VerificationFailed || len(r.Issues) == 0 {
			t.Fatalf("链接配置应拒写：%+v", r)
		}
	}
	if got := read(t, real); got != "model = \"gpt-5\"\n" {
		t.Fatalf("链接目标被改写：%q", got)
	}
}

// S11：用户自写段只换 enabled 的布尔值，行尾注释、独立注释、键序与其余字节原样保留；停用与恢复各一次。
func TestApplyProjectCodexTogglesOnlyEnabledValue(t *testing.T) {
	f := newProjectFixture(t)
	md := filepath.Join(f.skill(f.a, "alpha"), "SKILL.md")
	configPath := filepath.Join(f.l.Home, ".codex", "config.toml")
	user := "# 用户总说明\nmodel = \"gpt-5\"\n\n[[skills.config]]\n# 单独一行的说明\nenabled   =\ttrue   # 行尾说明 enabled = true\nnote = 'mine' # 次要\npath = " + strconv.Quote(md) + "\n\n[mcp_servers.x]\ncommand = \"x\"\n"
	assertCodexToggle(t, f, configPath, user, strings.Replace(user, "=\ttrue   #", "=\tfalse   #", 1))
}

func TestApplyProjectCodexCRLF(t *testing.T) {
	f := newProjectFixture(t)
	md := filepath.Join(f.skill(f.a, "alpha"), "SKILL.md")
	user := "[[skills.config]]\r\nenabled = true\r\npath = " + strconv.Quote(md)
	assertCodexToggle(t, f, filepath.Join(f.l.Home, ".codex", "config.toml"), user, strings.Replace(user, "enabled = true", "enabled = false", 1))
}

func assertCodexToggle(t *testing.T, f projectFixture, configPath, user, disabled string) {
	t.Helper()
	testkit.Write(t, configPath, user)

	disable := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Disabled})
	allVerified(t, f.proj.ApplyProject(disable, p.Records{}), 1)
	if got := read(t, configPath); got != disabled {
		t.Errorf("停用后应只改布尔值 %q", got)
	}
	records := f.commit(t, disable)

	restore := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Direct})
	allVerified(t, f.proj.ApplyProject(restore, records), 1)
	if got := read(t, configPath); got != user {
		t.Errorf("恢复后应与原文逐字节一致 %q", got)
	}
}

func TestCodexConfigSnapshotAndCheckedApply(t *testing.T) {
	f := newProjectFixture(t)
	cfg := filepath.Join(f.l.Home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.l.Home, "other.toml")
	testkit.Write(t, target, "# other\n")

	// 符号链接与目录在读取快照阶段即被拒绝并说明路径和恢复动作。
	if err := os.Symlink(target, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := f.proj.ReadCodexConfig(); err == nil || !strings.Contains(err.Error(), cfg) || !strings.Contains(err.Error(), "普通文件") {
		t.Fatalf("符号链接应被 ReadCodexConfig 拒绝：%v", err)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := f.proj.ReadCodexConfig(); err == nil || !strings.Contains(err.Error(), cfg) || !strings.Contains(err.Error(), "普通文件") {
		t.Fatalf("目录应被 ReadCodexConfig 拒绝：%v", err)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}

	// 普通文件快照匹配时返回写入后的精确快照，外部改动时拒绝覆盖。
	testkit.Write(t, cfg, "# base\n")
	snap, err := f.proj.ReadCodexConfig()
	if err != nil || !snap.Existed || string(snap.Data) != "# base\n" {
		t.Fatalf("ReadCodexConfig = %+v, %v", snap, err)
	}
	testkit.Write(t, cfg, "# external\n")
	disable := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Disabled})
	rbs, written := f.proj.ApplyProjectChecked(disable, p.Records{}, &snap, nil)
	if written != nil || len(rbs) != 1 || len(rbs[0].Issues) != 1 || rbs[0].Issues[0].Path != cfg ||
		!strings.Contains(rbs[0].Issues[0].Reason, "重新确认") || strings.Contains(rbs[0].Issues[0].Reason, "请重新应用") ||
		read(t, cfg) != "# external\n" {
		t.Fatalf("外部改动应仅报漂移拒写且不返回快照：rbs=%+v written=%+v cfg=%q", rbs, written, read(t, cfg))
	}

	// 晚漂移：读取通过但在 replaceFile 最终替换前外部改写，应显式识别漂移且不叠加写后读回报错。
	fresh, err := f.proj.ReadCodexConfig()
	if err != nil {
		t.Fatal(err)
	}
	rbs, written = f.proj.ApplyProjectChecked(disable, p.Records{}, &fresh, func(commit func() error) error {
		testkit.Write(t, cfg, "# late-external\n")
		return commit()
	})
	if written != nil || len(rbs) != 1 || len(rbs[0].Issues) != 1 || rbs[0].Issues[0].Path != cfg ||
		!strings.Contains(rbs[0].Issues[0].Reason, "重新确认") || strings.Contains(rbs[0].Issues[0].Reason, "请重新应用") ||
		read(t, cfg) != "# late-external\n" {
		t.Fatalf("替换前晚漂移应仅报一次漂移且保留外改：rbs=%+v written=%+v cfg=%q", rbs, written, read(t, cfg))
	}

	fresh, err = f.proj.ReadCodexConfig()
	if err != nil {
		t.Fatal(err)
	}
	rbs, written = f.proj.ApplyProjectChecked(disable, p.Records{}, &fresh, nil)
	allVerified(t, rbs, 1)
	if written == nil || !written.Existed || string(written.Data) != read(t, cfg) {
		t.Fatalf("验证通过后应返回精确写入快照：written=%+v disk=%q", written, read(t, cfg))
	}
}
