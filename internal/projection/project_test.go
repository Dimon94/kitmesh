package projection_test

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/legacyresidue"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type projectFixture struct {
	p.Locations
	registry       *registry.Registry
	records        p.Records
	a, b           p.Entry
	codex, pi, dir string
}

func projectFixtureFor(t *testing.T) projectFixture {
	t.Helper()
	l := testkit.New(t)
	f := projectFixture{Locations: l, registry: registry.New(l)}
	a, b := filepath.Join(l.Home, "A"), filepath.Join(l.Home, "B")
	const rel = ".agents/skills/release"
	const body = "---\nname: release\ndescription: Release fixture\n---\n"
	testkit.Write(t, filepath.Join(a, rel, "SKILL.md"), body)
	testkit.Write(t, filepath.Join(a, rel, "reference.txt"), "原项目资源")
	testkit.Repository(t, a, "https://example.invalid/owner/project.git")
	testkit.Git(t, a, "worktree", "add", "--detach", b)
	testkit.Write(t, filepath.Join(a, rel, "reference.txt"), "未提交的资源")
	testkit.Write(t, filepath.Join(a, "notes.txt"), "未跟踪文件")
	testkit.Write(t, filepath.Join(l.Home, ".agents/skills/release/SKILL.md"), body+"个人")
	for _, host := range []p.Host{p.Pi, p.Codex} {
		path := filepath.Join(l.Home, ".local/bin", string(host))
		if runtime.GOOS == "windows" {
			path += ".exe"
		}
		testkit.Write(t, path, "fixture")
		if err := os.Chmod(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	f.dir = filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	f.codex = filepath.Join(l.Home, ".codex", "config.toml")
	f.pi = filepath.Join(l.Home, ".pi", "agent")
	doc := map[string]any{
		"schemaVersion": 1,
		"projectScanRoots": []map[string]string{
			{"asFoundPath": a, "canonicalPath": a}, {"asFoundPath": b, "canonicalPath": b},
		},
		"sourceMappings":       map[string]any{},
		"checkoutObservations": map[string]any{},
		"fixtureExtension":     "keep",
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(f.dir, "registry.json"), string(data))
	f.records, err = f.registry.Load()
	if err != nil {
		t.Fatal(err)
	}
	scan := discovery.ScanProjects(l.Home, f.records.ProjectRoots)
	for _, entry := range scan.Entries {
		switch entry.AsFound {
		case filepath.Join(a, rel):
			f.a = entry
		case filepath.Join(b, rel):
			f.b = entry
		}
	}
	if f.a.Dir == "" || f.b.Dir == "" || scan.Projects[f.b.Workspace].Representative != f.a.Workspace {
		t.Fatalf("缺少两个实际工作区和同一展示代表：%+v %+v", scan.Projects, scan.Issues)
	}
	return f
}

func projectImpact(entry p.Entry, host p.Host, level p.ExposureLevel) p.Impact {
	return p.Impact{
		Scope:     p.SurfaceScope{Workspace: entry.Workspace, Host: host},
		Operation: p.ChangeExposure,
		Targets:   []p.InstallTarget{{SelectedEntry: entry, Claim: p.Claim{Host: host, Level: level}}},
	}
}

func applyProject(t *testing.T, runner *projection.Projection, impact p.Impact, records p.Records) p.Readback {
	t.Helper()
	result := runner.ApplyProject(impact, records)
	if len(result) != 1 || result[0].Entry != p.Verified || len(result[0].Issues) != 0 ||
		result[0].Rule != p.NotApplicable {
		t.Fatalf("本机设置未核实：%+v", result)
	}
	return result[0]
}

func (f *projectFixture) commit(t *testing.T, impact p.Impact) {
	t.Helper()
	target := impact.Targets[0]
	claim := p.ProjectClaim{Path: target.SelectedEntry.Dir, Host: target.Claim.Host, Level: target.Claim.Level}
	_, err := f.registry.Commit(registry.SetProjectExposure([]p.ProjectClaim{claim}))
	if err != nil && !errors.Is(err, registry.ErrNoChange) {
		t.Fatal(err)
	}
	f.records, err = f.registry.Load()
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.records.ProjectClaims, claim) != (claim.Level != p.Direct) {
		t.Fatalf("登记例外错误：%+v", f.records.ProjectClaims)
	}
}

func fileBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func absentProjectFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("预期缺少 %s，实际 %v", path, err)
	}
}

func projectDigest(t *testing.T, roots ...string) map[string][32]byte {
	t.Helper()
	digests := make(map[string][32]byte)
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				digests[path] = sha256.Sum256([]byte(fileBytes(t, path)))
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return digests
}

func TestProjectPiS10S19(t *testing.T) {
	f := projectFixtureFor(t)
	runner := projection.New(f.Locations, "")
	filename := filepath.Join(f.pi, "kitmesh-project-skills.json")
	personalIndex := filepath.Join(f.pi, "skills/kitmesh-skill-index/catalog.tsv")
	testkit.Write(t, personalIndex, "个人索引")
	testkit.Write(t, f.codex, "# 独立设置\n[mcp_servers.keep]\ncommand = 'keep'\n")
	before := projectDigest(t, string(f.a.Workspace), string(f.b.Workspace))
	git := testkit.Git(t, string(f.a.Workspace), "status", "--porcelain")
	if !strings.Contains(git, "?? notes.txt") {
		t.Fatal(git)
	}
	b := projectImpact(f.b, p.Pi, p.ManualOnly)
	applyProject(t, runner, b, f.records)
	f.commit(t, b)
	baseline := fileBytes(t, filename)
	wrongScope := projectImpact(f.b, p.Pi, p.Disabled)
	wrongScope.Scope.Workspace = f.a.Workspace
	rejected := runner.ApplyProject(wrongScope, f.records)
	if len(rejected) != 1 || rejected[0].Entry != p.VerificationFailed || fileBytes(t, filename) != baseline {
		t.Fatalf("展示代表获得了另一工作区的写权限：%+v", rejected)
	}
	var index string
	var configs []string
	for _, level := range []p.ExposureLevel{p.Indexed, p.ManualOnly, p.Disabled, p.Direct} {
		impact := projectImpact(f.a, p.Pi, level)
		result := applyProject(t, runner, impact, f.records)
		f.commit(t, impact)
		runner = projection.New(f.Locations, "")
		actual, observed := runner.InspectProject(impact.Scope, f.a)
		if actual != level || observed.Entry != p.Verified || observed.Index != result.Index {
			t.Fatalf("重开实际档位 %s，期望 %s，读回 %+v", actual, level, observed)
		}
		configs = append(configs, fileBytes(t, filename))
		if level == p.Indexed {
			index = result.Target.IndexPath
			catalog := fileBytes(t, filepath.Join(index, "catalog.tsv"))
			if result.Index != p.Verified || !strings.Contains(catalog, filepath.Join(string(f.a.Dir), "SKILL.md")) ||
				strings.Contains(catalog, string(f.b.Dir)) {
				t.Fatal(result, catalog)
			}
		} else {
			absentProjectFile(t, filepath.Join(index, "catalog.tsv"))
			absentProjectFile(t, filepath.Join(index, "SKILL.md"))
		}
		if actual, got := runner.InspectProject(b.Scope, f.b); actual != p.ManualOnly || got.Entry != p.Verified {
			t.Fatalf("B 串槽：%s %+v", actual, got)
		}
	}
	if !reflect.DeepEqual(before, projectDigest(t, string(f.a.Workspace), string(f.b.Workspace))) ||
		git != testkit.Git(t, string(f.a.Workspace), "status", "--porcelain") ||
		fileBytes(t, personalIndex) != "个人索引" || fileBytes(t, f.codex) != "# 独立设置\n[mcp_servers.keep]\ncommand = 'keep'\n" ||
		!legacyresidue.Inspect(f.Home).Empty() {
		t.Fatal("项目、其他宿主、个人索引或旧残留盘点变化")
	}
	checkPiProjectHooks(t, f, configs)
}

func checkPiProjectHooks(t *testing.T, f projectFixture, configs []string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Log("Pi 协议钩子执行 Unknown，当前 PATH 缺少 Node")
		return
	}
	script := filepath.Join(f.Home, "hooks.mjs")
	extension := filepath.Join(f.pi, "extensions/kitmesh-project-skills/index.ts")
	testkit.Write(t, filepath.Join(f.Home, "extension.mjs"), fileBytes(t, extension))
	samples, err := json.Marshal(configs)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(f.Home, "samples.json"), string(samples))
	testkit.Write(t, script, `import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import register from "./extension.mjs";
const hooks = {};
register({ on: (name, callback) => { hooks[name] = callback; } });
assert.deepEqual(Object.keys(hooks), ["before_agent_start", "input"]);
const [agent, a, b, home] = process.argv.slice(2);
const personal = path.join(home, ".agents/skills/release/SKILL.md");
const skills = [a, b].map(dir => path.join(dir, ".agents/skills/release/SKILL.md")).concat(personal);
const samples = JSON.parse(fs.readFileSync(path.join(home, "samples.json"), "utf8"));
for (const [i, config] of samples.entries()) {
  fs.writeFileSync(path.join(agent, "kitmesh-project-skills.json"), config);
  for (const [cwd, removed, inject, blocked] of [[a, i === 3 ? "" : skills[0], i === 0, i === 2],
      [b, skills[1], false, false], [home, "", false, false]]) {
    const event = { systemPromptOptions: { cwd, skills: skills.map(filePath => ({ filePath })) } };
    await hooks.before_agent_start(event, { cwd });
    const current = event.systemPromptOptions.skills;
    assert.deepEqual(current.filter(s => !s.name).map(s => s.filePath), skills.filter(p => p !== removed));
    assert.equal(current.filter(s => s.name === "kitmesh-project-index").length, Number(inject));
    const result = await hooks.input({ text: "/skill:release 参数" }, { cwd });
    assert.equal(result?.action === "handled", blocked);
    assert.notEqual((await hooks.input({ text: "/skill:release-extra" }, { cwd }))?.action, "handled");
  }
}
`)
	cmd := exec.CommandContext(t.Context(), node, script, f.pi, string(f.a.Workspace), string(f.b.Workspace), f.Home)
	cmd.Env = []string{"HOME=" + f.Home, "PI_CODING_AGENT_DIR=" + f.pi, "PATH=" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Pi 两个协议钩子：%v\n%s", err, out)
	}
	t.Log("Pi 两个协议钩子在隔离 Node 中通过，真实新会话 Unknown")
}

func TestProjectCodexS11(t *testing.T) {
	f := projectFixtureFor(t)
	runner := projection.New(f.Locations, "")
	aMD := filepath.Join(string(f.a.Dir), "SKILL.md")
	bMD := filepath.Join(string(f.b.Dir), "SKILL.md")
	header := fmt.Sprintf("# 原件\r\n\"unrelated=name\" = true\r\nmodel_instructions = '''\r\n[[skills.config]]\r\npath = '%s'\r\n'''\r\n", aMD)
	header += fmt.Sprintf("[projects.%q]\r\ntrust_level = 'trusted'\r\n[mcp_servers.keep]\r\nargs = [\r\n  'test', # 保留\r\n]\r\n", string(f.b.Workspace))
	other := fmt.Sprintf("[[skills.config]]\r\npath = %q\r\nenabled = false # B\r\n", bMD)
	target := fmt.Sprintf("[[ \"skills\" . 'config' ]] # 用户条目\r\n'path' = %q\r\n  enabled  =  true # 用户备注\r\n", aMD)
	original := header + other + target
	testkit.Write(t, f.codex, original)
	off := projectImpact(f.a, p.Codex, p.Disabled)
	on := projectImpact(f.a, p.Codex, p.Direct)
	applyProject(t, runner, off, f.records)
	f.commit(t, off)
	wantOff := strings.Replace(original, "  true # 用户备注", "  false # 用户备注", 1)
	if got := fileBytes(t, f.codex); got != wantOff {
		t.Fatalf("停用改到其他字节：%q", got)
	}
	applyProject(t, runner, on, f.records)
	f.commit(t, on)
	if fileBytes(t, f.codex) != original || fileBytes(t, f.codex+".kitmesh-project-backup") != original {
		t.Fatal("用户项恢复或原件字节不符")
	}
	absentProjectFile(t, f.codex+".kitmesh-project-backup-missing")

	testkit.Write(t, f.codex, header+other)
	applyProject(t, runner, off, f.records)
	f.commit(t, off)
	generated := fileBytes(t, f.codex)
	if strings.Count(generated, "[[skills.config]] # kitmesh-project-skills") != 1 {
		t.Fatal(generated)
	}
	testkit.Write(t, f.codex, generated+"# 用户追加\r\n")
	applyProject(t, runner, on, f.records)
	f.commit(t, on)
	if got := fileBytes(t, f.codex); got != header+other+"# 用户追加\r\n" {
		t.Fatalf("受管项恢复或注释保全失败：%q", got)
	}
	retained := strings.Replace(generated, "enabled = false\r\n", "enabled = false # 用户已修改\r\n", 1)
	testkit.Write(t, f.codex, retained)
	applyProject(t, runner, on, f.records)
	wantRetained := strings.Replace(retained, "enabled = false # 用户已修改", "enabled = true # 用户已修改", 1)
	if fileBytes(t, f.codex) != wantRetained {
		t.Fatal("只凭应用标记删除了用户修改")
	}
	for _, pair := range []struct {
		host  p.Host
		level p.ExposureLevel
	}{
		{p.Codex, p.Indexed}, {p.Codex, p.ManualOnly}, {p.Claude, p.Disabled}, {p.Antigravity, p.Direct},
	} {
		impact := projectImpact(f.a, pair.host, pair.level)
		got := runner.ApplyProject(impact, f.records)
		reason := pair.host.ProjectSupport().Rejection(pair.level)
		if len(got) != 1 || got[0].Entry != p.VerificationFailed || got[0].Issues[0].Reason != reason ||
			fileBytes(t, f.codex) != wantRetained {
			t.Fatalf("拒绝依据或零写错误：%+v", got)
		}
	}
	absentProjectFile(t, filepath.Join(f.pi, "kitmesh-project-skills.json"))
}

func TestProjectRegistryS16S22(t *testing.T) {
	f := projectFixtureFor(t)
	runner := projection.New(f.Locations, "")
	regPath := filepath.Join(f.dir, "registry.json")
	old := fileBytes(t, regPath)
	migrationPath := f.registry.MigrationPath(1)
	off := projectImpact(f.a, p.Codex, p.Disabled)
	applyProject(t, runner, off, f.records)
	if fileBytes(t, regPath) != old || fileBytes(t, f.codex+".kitmesh-project-backup-missing") != "" {
		t.Fatal("宿主调和越过登记提交，或首次缺失标志错误")
	}
	absentProjectFile(t, f.codex+".kitmesh-project-backup")
	if !legacyresidue.Inspect(f.Home).Empty() {
		t.Fatal("当前 Codex 受管配置被识别为旧残留")
	}
	f.commit(t, off)
	if f.records.SchemaVersion != 3 || fileBytes(t, migrationPath) != old || !strings.Contains(fileBytes(t, regPath), "fixtureExtension") {
		t.Fatal("必要迁移或旧档原字节错误")
	}
	on := projectImpact(f.a, p.Codex, p.Direct)
	applyProject(t, runner, on, f.records)
	external := fileBytes(t, regPath) + "\n"
	testkit.Write(t, regPath, external)
	_, commitErr := f.registry.Commit(registry.SetProjectExposure([]p.ProjectClaim{{Path: f.a.Dir, Host: p.Codex, Level: p.Direct}}))
	if commitErr == nil {
		t.Fatal("登记漂移未拒绝")
	}
	records, err := registry.New(f.Locations).Load()
	actual, observed := projection.New(f.Locations, "").InspectProject(on.Scope, f.a)
	if err != nil || !slices.Contains(records.ProjectClaims, p.ProjectClaim{Path: f.a.Dir, Host: p.Codex, Level: p.Disabled}) ||
		actual != p.Direct || observed.Entry != p.Verified || fileBytes(t, regPath) != external ||
		strings.Contains(fileBytes(t, f.codex), "enabled") {
		t.Fatalf("失败后两侧差异：磁盘 %s %+v，登记 %+v，%v", actual, observed, records.ProjectClaims, err)
	}
	t.Logf("登记拒绝后重读：宿主 %s 为 %s，项目主张仍为 disabled，%v", observed.Target.Path, actual, commitErr)

	pi := projectImpact(f.a, p.Pi, p.Indexed)
	testkit.Write(t, filepath.Join(f.pi, "extensions"), "实际占位")
	got := runner.ApplyProject(pi, records)
	if len(got) != 1 || got[0].Entry != p.VerificationFailed || len(got[0].Issues) == 0 ||
		got[0].Issues[0].Path != filepath.Join(f.pi, "extensions") || !strings.Contains(got[0].Issues[0].Reason, "请") {
		t.Fatalf("受限位置或恢复方向缺失：%+v", got)
	}
	absentProjectFile(t, filepath.Join(f.pi, "kitmesh-project-skills.json"))
	testkit.Write(t, regPath, "{")
	got = runner.ApplyProject(off, records)
	if len(got) != 1 || got[0].Entry != p.VerificationFailed || got[0].Issues[0].Path != regPath ||
		strings.Contains(fileBytes(t, f.codex), "enabled") {
		t.Fatalf("受限登记仍写入：%+v", got)
	}
}
