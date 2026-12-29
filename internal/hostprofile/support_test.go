package hostprofile_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

const skill = "---\nname: demo\ndescription: 同名样本\n---\n正文\n"

// TestReadersS1S3S19 经 Registry、Discovery 与 Identity 得到实际入口，再按四个 Profile 查读者。
func TestReadersS1S3S19(t *testing.T) {
	x := testkit.NewExposure(t)
	home := x.Locations.Home
	claudeDemo := filepath.Join(home, ".claude/skills/demo")
	codexDemo := filepath.Join(home, ".codex/skills/demo")
	testkit.Write(t, filepath.Join(claudeDemo, "SKILL.md"), skill)
	testkit.Write(t, filepath.Join(codexDemo, "SKILL.md"), skill)
	a, b := filepath.Join(home, "work/A"), filepath.Join(home, "work/B")
	testkit.Write(t, filepath.Join(a, ".pi/skills/demo/SKILL.md"), skill)
	testkit.Write(t, filepath.Join(a, ".codex/skills/demo/SKILL.md"), skill)
	testkit.Write(t, filepath.Join(b, ".pi/skills/demo/SKILL.md"), skill)

	records, err := registry.New(x.Locations).Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{a, b} {
		root, err := discovery.ProjectRoot(home, dir)
		if err != nil {
			t.Fatal(err)
		}
		records.ProjectRoots = append(records.ProjectRoots, root)
	}
	missing := filepath.Join(home, "work/gone")
	records.ProjectRoots = append(records.ProjectRoots, p.RegisteredRoot{AsFound: missing, Path: p.CanonicalPath(missing)})
	scan := discovery.ScanProjects(home, records.ProjectRoots).
		WithPersonal(discovery.Scan(discovery.Roots(home), records.Originals))
	catalog := identity.Resolve(scan, records, identity.ReadEvidence(x.Locations, scan, records))
	profiles := hostprofile.Available(x.Locations)
	if len(profiles) != 4 {
		t.Fatalf("应有四个可用宿主：%+v", profiles)
	}

	got := make(map[string][]p.Reach)
	for _, entry := range catalog.Installations {
		if strings.HasPrefix(entry.AsFound, missing) {
			t.Fatalf("失联登记不应产生入口：%+v", entry)
		}
		if entry.Dir == p.CanonicalPath(x.MainDir) || entry.Dir == p.CanonicalPath(x.LinkedDir) {
			t.Fatalf("纯源码不应有安装：%+v", entry)
		}
		for _, profile := range profiles {
			got[entry.AsFound] = append(got[entry.AsFound], hostprofile.Readers(profile, entry)...)
		}
	}
	reader := func(host p.Host, path string) p.Reach { return p.Reach{Host: host, Path: path, Kind: p.ReachReader} }
	want := map[string][]p.Reach{
		x.Shared:   {reader(p.Codex, x.Shared), reader(p.Pi, x.Shared), reader(p.Antigravity, x.Shared)},
		claudeDemo: {reader(p.Claude, claudeDemo)},
		codexDemo:  {reader(p.Codex, codexDemo)},
	}
	for path, reach := range want {
		if !sameReach(got[path], reach) {
			t.Fatalf("%s 的读者应为 %+v，得到 %+v", path, reach, got[path])
		}
	}
	candidates := map[string]p.Host{
		filepath.Join("A", ".pi/skills/demo"):    p.Pi,
		filepath.Join("A", ".codex/skills/demo"): p.Codex,
		filepath.Join("B", ".pi/skills/demo"):    p.Pi,
	}
	for path, reach := range got {
		for suffix, host := range candidates {
			if strings.HasSuffix(path, suffix) {
				if len(reach) != 1 || reach[0].Host != host || reach[0].Kind != p.ReachCandidate || reach[0].Path != path {
					t.Fatalf("项目入口 %s 应只是 %s 的候选：%+v", path, host, reach)
				}
				delete(candidates, suffix)
				t.Logf("%s：%s 候选，提示 %s", path, host, hostprofile.NativeCommand(host, "demo"))
			}
		}
	}
	if len(candidates) != 0 {
		t.Fatalf("缺少项目候选：%v，全部读者 %+v", candidates, got)
	}
	commands := map[p.Host]string{p.Codex: "$demo", p.Claude: "/demo", p.Pi: "/skill:demo", p.Antigravity: "/demo"}
	for host, command := range commands {
		if got := hostprofile.NativeCommand(host, "demo"); got != command {
			t.Fatalf("%s 的原生提示应为 %s，得到 %s", host, command, got)
		}
	}
	t.Logf("共享入口 %s 的读者 %+v；同名个人入口各归本宿主", x.Shared, got[x.Shared])
}

func sameReach(got, want []p.Reach) bool {
	return len(got) == len(want) && !slices.ContainsFunc(want, func(r p.Reach) bool { return !slices.Contains(got, r) })
}

// TestSupportS5S10S11 核对个人四档、项目能力表和 Registry 解码共用同一判定。
func TestSupportS5S10S11(t *testing.T) {
	x := testkit.NewExposure(t)
	a := p.CanonicalPath(filepath.Join(x.Locations.Home, "work/A"))
	b := p.CanonicalPath(filepath.Join(x.Locations.Home, "work/B"))
	project := map[p.Host][]p.ExposureLevel{
		p.Pi:    {p.Indexed, p.Direct, p.ManualOnly, p.Disabled},
		p.Codex: {p.Direct, p.Disabled},
	}
	profiles := hostprofile.Available(x.Locations)
	if len(profiles) != 4 {
		t.Fatalf("应有四个可用宿主：%+v", profiles)
	}
	for _, profile := range profiles {
		host := profile.Host
		personal := hostprofile.Support(profile, p.SurfaceScope{Host: host})
		if !slices.Equal(personal.Levels, []p.ExposureLevel{p.Indexed, p.Direct, p.ManualOnly, p.Disabled}) || personal.Limit != "" {
			t.Fatalf("%s 个人应有完整四档：%+v", host, personal)
		}
		if !slices.Equal(profile.Levels, []p.ExposureLevel{p.Indexed, p.Direct, p.ManualOnly}) {
			t.Fatalf("%s 首装应只有三种启用档：%v", host, profile.Levels)
		}
		for _, workspace := range []p.CanonicalPath{a, b} {
			support := hostprofile.Support(profile, p.SurfaceScope{Workspace: workspace, Host: host})
			if !slices.Equal(support.Levels, project[host]) {
				t.Fatalf("%s 在 %s 的项目档位应为 %v，得到 %+v", host, workspace, project[host], support)
			}
			if (host == p.Claude || host == p.Antigravity || host == p.Codex) && support.Limit == "" {
				t.Fatalf("%s 项目应说明限制：%+v", host, support)
			}
		}
		t.Logf("%s %s：个人 %v，项目 %v %q", host, profile.Root, personal.Levels,
			hostprofile.Support(profile, p.SurfaceScope{Workspace: a, Host: host}).Levels,
			hostprofile.Support(profile, p.SurfaceScope{Workspace: a, Host: host}).Limit)
	}

	for claim, ok := range map[string]bool{
		`{"canonicalSkillPath":%q,"host":"pi","exposureLevel":"indexed"},{"canonicalSkillPath":%q,"host":"codex","exposureLevel":"disabled"}`:      true,
		`{"canonicalSkillPath":%q,"host":"codex","exposureLevel":"indexed"},{"canonicalSkillPath":%q,"host":"pi","exposureLevel":"direct"}`:        false,
		`{"canonicalSkillPath":%q,"host":"claude","exposureLevel":"direct"},{"canonicalSkillPath":%q,"host":"pi","exposureLevel":"direct"}`:        false,
		`{"canonicalSkillPath":%q,"host":"antigravity","exposureLevel":"disabled"},{"canonicalSkillPath":%q,"host":"pi","exposureLevel":"direct"}`: false,
	} {
		loc := testkit.New(t)
		testkit.Write(t, filepath.Join(loc.ConfigDir, "com.dimon.kitmesh/registry.json"),
			`{"schemaVersion":3,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[],"managedSkills":[],"indexModes":{},`+
				`"projectVisibilityClaims":[`+fmtClaims(claim, string(a), string(b))+`]}`)
		_, err := registry.New(loc).Load()
		if ok != (err == nil) {
			t.Fatalf("登记 %s 应%v通过，得到 %v", claim, map[bool]string{true: "", false: "不"}[ok], err)
		}
	}
}

func fmtClaims(format, a, b string) string {
	return strings.Replace(strings.Replace(format, "%q", quote(a), 1), "%q", quote(b), 1)
}

func quote(s string) string {
	return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"`
}

// TestInstallOptionsS2S22 逐项制造不合格宿主，核对原路径和原因，恢复后只更新资格。
func TestInstallOptionsS2S22(t *testing.T) {
	loc := testkit.New(t)
	testkit.SourceHosts(t, loc, "codex", "pi", "antigravity")
	if err := os.MkdirAll(filepath.Join(loc.Home, ".claude/skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	preference := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh/remembered-source-hosts.json")
	testkit.Write(t, preference, `{"hosts":["claude","codex","pi"]}`)
	link := filepath.Join(loc.Home, ".pi/agent/skills")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(loc.Home, "gone"), link); err != nil {
		t.Fatal(err)
	}
	want := map[p.Host]string{p.Pi: link}
	command := filepath.Join(loc.Home, "bin/codex")
	if runtime.GOOS != "windows" {
		if err := os.Chmod(command, 0o644); err != nil {
			t.Fatal(err)
		}
		want[p.Codex] = command
	}
	got, blocked := hostprofile.InstallOptions(loc)
	healthy := []p.Host{p.Antigravity}
	if runtime.GOOS == "windows" {
		healthy = []p.Host{p.Codex, p.Antigravity}
	}
	if hosts := profileHosts(got); !slices.Equal(hosts, healthy) {
		t.Fatalf("空目录、旧偏好和不合格宿主不能入选，应只剩 %v：%+v", healthy, got)
	}
	if len(blocked) != len(want) {
		t.Fatalf("阻断数应为 %d：%+v", len(want), blocked)
	}
	for _, b := range blocked {
		if want[b.Host] != b.Path || b.Reason == "" {
			t.Fatalf("%s 应说明 %s 的原因：%+v", b.Host, want[b.Host], b)
		}
		t.Logf("%s 不可用：%s %s", b.Host, b.Path, b.Reason)
	}

	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(command, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	got, blocked = hostprofile.InstallOptions(loc)
	if hosts := profileHosts(got); !slices.Equal(hosts, []p.Host{p.Codex, p.Pi, p.Antigravity}) || len(blocked) != 0 {
		t.Fatalf("恢复后应有三个宿主：%+v %+v", got, blocked)
	}
	if data, err := os.ReadFile(preference); err != nil || string(data) != `{"hosts":["claude","codex","pi"]}` {
		t.Fatalf("查询不应改写偏好：%q %v", data, err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatalf("查询不应创建专属根：%v", err)
	}
}

func profileHosts(profiles []p.Profile) []p.Host {
	var hosts []p.Host
	for _, profile := range profiles {
		hosts = append(hosts, profile.Host)
	}
	return hosts
}
