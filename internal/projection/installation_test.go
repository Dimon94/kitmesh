package projection_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

const original = "---\nname: sample\ndescription: Read the sample\n---\n# 原件正文\n读取 resource.txt。\n"

type fixture struct {
	t         *testing.T
	locations p.Locations
	registry  *registry.Registry
	projector *projection.Projection
	records   p.Records
}

func newFixture(t *testing.T, locations p.Locations, helper string, hosts ...string) *fixture {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, locations, hosts...)
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+filepath.Dir(gitPath))
	f := &fixture{t: t, locations: locations, registry: registry.New(locations), projector: projection.New(locations, helper)}
	f.records = f.load()
	return f
}

func (f *fixture) load() p.Records {
	f.t.Helper()
	records, err := f.registry.Load()
	if err != nil {
		f.t.Fatal(err)
	}
	return records
}

func registryPath(l p.Locations) string {
	return filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json")
}

func registration(t *testing.T, dir string, checkout p.Checkout, targets map[p.Host]p.ExposureLevel) p.Registration {
	t.Helper()
	o, err := discovery.OriginalAt(p.CanonicalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	in := &p.FirstInstall{Root: o.Path, ID: p.SkillID{Source: p.SourceKey(o.Path)}, Slug: filepath.Base(dir), Targets: targets}
	if checkout.Root != "" {
		relative, err := filepath.Rel(string(checkout.Root), dir)
		if err != nil {
			t.Fatal(err)
		}
		in.Root, in.ID = checkout.Root, p.SkillID{Source: checkout.Source, RelativeDir: filepath.ToSlash(relative)}
	}
	return p.Registration{Original: o, Install: in}
}

func (f *fixture) local(dir, markdown string, targets map[p.Host]p.ExposureLevel) p.Registration {
	f.t.Helper()
	dir = filepath.Join(f.locations.Home, dir)
	testkit.Write(f.t, filepath.Join(dir, "SKILL.md"), markdown)
	testkit.Write(f.t, filepath.Join(dir, "resource.txt"), "上游资源")
	return registration(f.t, dir, p.Checkout{}, targets)
}

func (f *fixture) catalog() p.Catalog {
	f.t.Helper()
	scan := discovery.ScanProjects(f.locations.Home, f.records.ProjectRoots).
		WithPersonal(discovery.Scan(discovery.Roots(f.locations.Home), f.records.Originals))
	return identity.Resolve(scan, f.records, p.LocalEvidence{})
}

func (f *fixture) preview(items ...p.Registration) p.Impact {
	f.t.Helper()
	impact, err := f.projector.PreviewInstallation(items, f.catalog(), f.records)
	if err != nil {
		f.t.Fatal(err)
	}
	return impact
}

func (f *fixture) rejects(at string, items ...p.Registration) {
	f.t.Helper()
	impact, err := f.projector.PreviewInstallation(items, f.catalog(), f.records)
	if err == nil || !strings.Contains(err.Error(), at) || len(impact.Targets) != 0 {
		f.t.Fatalf("应阻断 %q，实际 %+v %v", at, impact, err)
	}
	f.t.Logf("阻断预览 %v", err)
}

func (f *fixture) commit(change registry.Change) {
	f.t.Helper()
	records, err := f.registry.Commit(change)
	if err != nil {
		f.t.Fatal(err)
	}
	f.records = records
}

func (f *fixture) finish(impact p.Impact, items ...p.Registration) []p.Readback {
	f.t.Helper()
	f.commit(registry.RegisterOriginals(items))
	return f.projector.Install(impact, f.records)
}

func (f *fixture) reopen() *projection.Projection {
	f.t.Helper()
	f.registry = registry.New(f.locations)
	if records := f.load(); !reflect.DeepEqual(records, f.records) {
		f.t.Fatalf("登记重读不符\n%+v\n%+v", records, f.records)
	}
	return f.projector
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func equal(t *testing.T, path, want string) {
	t.Helper()
	if data := read(t, path); data != want {
		t.Fatalf("%s 的内容为 %q，预期 %q", path, data, want)
	}
}

func absent(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("%s 应不存在，实际 %v", path, err)
		}
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func linkTo(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.Readlink(path)
	if err != nil || got != want {
		t.Fatalf("%s 指向 %s，预期 %s，错误 %v", path, got, want, err)
	}
}

func remove(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

func verified(t *testing.T, r p.Readback) {
	t.Helper()
	index, rule := p.NotApplicable, p.NotApplicable
	if r.Target.Claim.Level == p.Indexed {
		index = p.Verified
		if r.Target.Claim.Host == p.Antigravity {
			rule = p.Verified
		}
	}
	if r.Entry != p.Verified || r.Index != index || r.Rule != rule || len(r.Issues) != 0 {
		t.Fatalf("读回状态不符 %+v", r)
	}
	t.Logf("磁盘 %s %s %s 入口 %s 索引 %s 规则 %s", r.Target.Claim.Host, r.Target.Claim.Level, r.Target.Path, r.Entry, r.Index, r.Rule)
}

func failedAt(t *testing.T, r p.Readback, path string) {
	t.Helper()
	if !slices.ContainsFunc(r.Issues, func(issue p.Issue) bool { return issue.Path == path && strings.Contains(issue.Reason, "请") }) {
		t.Fatalf("缺少 %s 的失败位置和恢复动作 %+v", path, r)
	}
	t.Logf("磁盘失败 %s，入口 %s 索引 %s 规则 %s，%+v", path, r.Entry, r.Index, r.Rule, r.Issues)
}

func entryFacts(t *testing.T, target p.InstallTarget, source string) {
	t.Helper()
	file := filepath.Join(target.Path, "SKILL.md")
	body := read(t, file)
	if !strings.Contains(body, "# 原件正文\n读取 resource.txt。\n") ||
		strings.Contains(body, "disable-model-invocation: true") != (target.Claim.Level != p.Direct) {
		t.Fatalf("正文或隔离档位不符 %s\n%s", file, body)
	}
	linkTo(t, filepath.Join(target.Path, "resource.txt"), filepath.Join(source, "resource.txt"))
	path := filepath.Join(target.Path, ".kitmesh-managed.json")
	var marker map[string]any
	if err := json.Unmarshal([]byte(read(t, path)), &marker); err != nil ||
		marker["schemaVersion"] != float64(1) || marker["kind"] != "skill-projection" ||
		marker["host"] != string(target.Claim.Host) || marker["skillSourceKey"] != string(target.Claim.ID.Source) ||
		marker["repositoryRelativePath"] != target.Claim.ID.RelativeDir || marker["upstreamCheckoutCanonicalPath"] != string(target.Root) {
		t.Fatalf("归属标记不符 %s %+v %v", path, marker, err)
	}
	policy := filepath.Join(target.Path, "agents", "openai.yaml")
	if target.Claim.Level == p.Direct {
		absent(t, policy)
	} else {
		equal(t, policy, "policy:\n  allow_implicit_invocation: false\n")
	}
}

func catalogPaths(t *testing.T, target p.InstallTarget, paths ...string) {
	t.Helper()
	file := filepath.Join(target.IndexPath, "catalog.tsv")
	text := strings.Split(strings.TrimSuffix(read(t, file), "\n"), "\n")
	if text[0] != "name\tdescription\tskill_md_path" || len(text) != len(paths)+1 {
		t.Fatalf("索引格式或行数不符 %s %v", file, text)
	}
	for i, path := range paths {
		fields := strings.Split(text[i+1], "\t")
		if len(fields) != 3 || fields[2] != path || !filepath.IsAbs(fields[2]) {
			t.Fatalf("索引行不符 %v，预期路径 %s", fields, path)
		}
	}
	t.Logf("索引 %s 共 %d 行 %v", file, len(paths), paths)
}

func TestS1S11RetainedCheckout(t *testing.T) {
	for _, count := range []int{1, 3} {
		t.Run(fmt.Sprintf("skills=%d", count), func(t *testing.T) {
			l, sample := testkit.NewSource(t)
			root := filepath.Join(filepath.Dir(registryPath(l)), "Sources", "97FC440B-5760-45BC-B13D-EC43B70090B3")
			if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(string(sample.Root), root); err != nil {
				t.Fatal(err)
			}
			names := []string{"alpha", "beta", "gamma"}
			for _, name := range names {
				testkit.Write(t, filepath.Join(root, name, "SKILL.md"), strings.Replace(original, "name: sample", "name: "+name, 1))
				testkit.Write(t, filepath.Join(root, name, "resource.txt"), name+" 上游资源")
			}
			testkit.Git(t, root, "add", ".")
			testkit.Git(t, root, "commit", "-qm", "三条技能样本")
			hosts := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
			if count == 3 {
				hosts[p.Claude] = p.Indexed
			}
			var selected []p.Registration
			for _, name := range names[:count] {
				selected = append(selected, registration(t, filepath.Join(root, name), p.Checkout{Source: sample.Source, Root: p.CanonicalPath(root)}, hosts))
			}
			f := newFixture(t, l, "", "codex", "claude", "pi")
			impact := f.preview(selected...)
			if len(impact.Targets) != count*len(hosts) {
				t.Fatalf("披露目标数 %d", len(impact.Targets))
			}
			absent(t, filepath.Join(l.Home, ".codex"), registryPath(l))
			var paths = make(map[p.Host][]string)
			for _, r := range f.finish(impact, selected...) {
				verified(t, r)
				entryFacts(t, r.Target, string(r.Target.Original.Path))
				paths[r.Target.Claim.Host] = append(paths[r.Target.Claim.Host], filepath.Join(r.Target.Path, "SKILL.md"))
			}
			pj := f.reopen()
			for _, target := range impact.Targets {
				verified(t, pj.InspectInstallation(target))
				catalogPaths(t, target, paths[target.Claim.Host]...)
			}
			if len(f.records.Originals) != count || len(f.records.Claims) != count*len(hosts) {
				t.Fatalf("登记超出已选范围 %+v", f.records)
			}
			for _, name := range names {
				equal(t, filepath.Join(root, name, "resource.txt"), name+" 上游资源")
			}
			absent(t, filepath.Join(l.Home, ".pi"), filepath.Join(l.Home, ".gemini"))
			if count == 1 {
				absent(t, filepath.Join(l.Home, ".claude"), filepath.Join(l.Home, ".codex/skills/beta"))
			}
		})
	}
}

func TestS5S15AnchoredOriginal(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "codex", "pi")
	item := f.local("originals/alpha", original, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	beta := f.local("originals/beta", original, nil)
	pi := filepath.Join(l.Home, ".pi/agent/skills/unrelated/keep")
	testkit.Write(t, pi, "未选宿主")
	f.commit(registry.RegisterOriginals([]p.Registration{{Original: item.Original}}))
	if impact := f.preview(p.Registration{Original: item.Original}); len(impact.Targets) != 0 {
		t.Fatalf("仅入库不应生成目标 %+v", impact)
	}
	absent(t, filepath.Join(l.Home, ".codex"))
	f.reopen()
	impact := f.preview(item)
	r := f.finish(impact, item)[0]
	verified(t, r)
	entryFacts(t, r.Target, string(item.Original.Path))
	catalogPaths(t, r.Target, filepath.Join(r.Target.Path, "SKILL.md"))
	for _, o := range []p.Original{item.Original, beta.Original} {
		equal(t, filepath.Join(string(o.Path), "SKILL.md"), original)
		equal(t, filepath.Join(string(o.Path), "resource.txt"), "上游资源")
	}
	equal(t, pi, "未选宿主")
	absent(t, filepath.Join(l.Home, ".codex/skills/beta"), filepath.Join(filepath.Dir(registryPath(l)), "Sources"))
}

func TestS7LateHostAndEntry(t *testing.T) {
	for _, hostGone := range []bool{false, true} {
		t.Run(fmt.Sprintf("hostGone=%t", hostGone), func(t *testing.T) {
			l := testkit.New(t)
			f := newFixture(t, l, "", "codex")
			item := f.local("alpha", original, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			impact := f.preview(item)
			target := impact.Targets[0]
			f.commit(registry.RegisterOriginals([]p.Registration{item}))
			path := target.Path
			if hostGone {
				host, err := exec.LookPath("codex")
				if err != nil {
					t.Fatal(err)
				}
				remove(t, host)
				path = filepath.Dir(path)
			} else {
				testkit.Write(t, path, "确认后占位")
			}
			r := f.projector.Install(impact, f.records)[0]
			if r.Entry != p.VerificationFailed {
				t.Fatalf("旧影响仍可执行 %+v", r)
			}
			failedAt(t, r, path)
			f.rejects(path, item)
			absent(t, target.IndexPath)
			if !hostGone {
				equal(t, target.Path, "确认后占位")
			}
		})
	}
}

func TestS8PreservesReadersAndRejectsConflicts(t *testing.T) {
	l, checkout := testkit.NewSource(t)
	second := filepath.Join(l.Home, "another-checkout")
	testkit.Write(t, filepath.Join(second, "alpha/SKILL.md"), original)
	testkit.Repository(t, second, "https://"+string(checkout.Source)+".git")
	f := newFixture(t, l, "", "codex", "pi", "claude")
	codex := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	a := f.local("one/alpha", original, codex)
	b := f.local("two/alpha", original, codex)
	f.rejects(filepath.Join(l.Home, ".codex/skills/alpha"), a, b)
	shared := filepath.Join(l.Home, ".agents/skills/alpha")
	symlink(t, string(a.Original.Path), shared)
	f.rejects(shared, a)
	thirdParty := filepath.Join(l.Home, "other-tool/distribution.json")
	testkit.Write(t, thirdParty, "{\"alpha\":[\"pi\",\"cursor\"]}")
	linkTo(t, shared, string(a.Original.Path))
	alien := filepath.Join(l.Home, ".codex/skills/alpha/SKILL.md")
	testkit.Write(t, alien, original)
	f.rejects(filepath.Dir(alien), a)
	equal(t, alien, original)
	project := filepath.Join(l.Home, "project")
	projectFile := filepath.Join(project, ".claude/skills/alpha/SKILL.md")
	testkit.Write(t, projectFile, original)
	registered, err := discovery.ProjectRoot(l.Home, project)
	if err != nil {
		t.Fatal(err)
	}
	f.commit(registry.AddProject(registered))
	unselected := filepath.Join(l.Home, ".pi/agent/skills/alpha")
	symlink(t, string(a.Original.Path), unselected)
	a.Install.Targets = map[p.Host]p.ExposureLevel{p.Claude: p.Direct}
	impact := f.preview(a)
	readers := make(map[string][]p.Host)
	for _, preserved := range impact.Targets[0].Preserved {
		readers[preserved.AsFound] = preserved.Hosts
	}
	for path, hosts := range map[string][]p.Host{
		shared: {p.Codex, p.Pi, p.Antigravity}, unselected: {p.Pi},
		filepath.Dir(alien): {p.Codex}, filepath.Dir(projectFile): {p.Claude},
	} {
		if !slices.Equal(readers[path], hosts) {
			t.Fatalf("读者披露 %s 为 %v，预期 %v，全部 %+v", path, readers[path], hosts, impact.Targets[0].Preserved)
		}
	}
	t.Logf("保留入口和读者 %+v", impact.Targets[0].Preserved)
	verified(t, f.finish(impact, a)[0])
	equal(t, thirdParty, "{\"alpha\":[\"pi\",\"cursor\"]}")
	equal(t, projectFile, original)
	linkTo(t, shared, string(a.Original.Path))
	linkTo(t, unselected, string(a.Original.Path))
	testkit.Write(t, registryPath(l), fmt.Sprintf(
		`{"schemaVersion":3,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[],"managedSkills":[{"skillSourceKey":%q,"repositoryRelativePath":"alpha","upstreamCheckoutCanonicalPath":%q,"directorySlug":"alpha"}]}`,
		checkout.Source, checkout.Root))
	f.records = f.load()
	other := registration(t, filepath.Join(second, "alpha"), p.Checkout{Root: p.CanonicalPath(second), Source: checkout.Source}, codex)
	f.rejects(string(checkout.Root), other)
	pending := f.local("one/pending", strings.Replace(original, "name: sample", "name: pending", 1), codex)
	f.preview(pending)
	f.commit(registry.RegisterOriginals([]p.Registration{pending}))
	contested := f.local("two/pending", strings.Replace(original, "name: sample", "name: pending", 1), codex)
	reserved := filepath.Join(l.Home, ".codex/skills/pending")
	f.rejects(reserved, contested)
	absent(t, reserved)
}

func TestS10RequiresSuccessfulMigration(t *testing.T) {
	l := testkit.New(t)
	prior := `{"schemaVersion":2,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"old","host":"codex","exposureLevel":"explicitOnly"}]}`
	testkit.Write(t, registryPath(l), prior)
	f := newFixture(t, l, "", "codex")
	old := filepath.Join(l.Home, ".codex/skills/old/SKILL.md")
	testkit.Write(t, old, original)
	item := f.local("new", strings.Replace(original, "name: sample", "name: new", 1), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	impact := f.preview(item)
	target := impact.Targets[0]
	equal(t, registryPath(l), prior)
	if r := f.projector.Install(impact, f.records)[0]; r.Entry != p.VerificationFailed {
		t.Fatalf("旧档未经提交却安装 %+v", r)
	} else {
		failedAt(t, r, target.Path)
	}
	testkit.Write(t, registryPath(l), prior+"\n")
	unsaved, err := f.registry.Commit(registry.RegisterOriginals([]p.Registration{item}))
	if err == nil {
		t.Fatal("外部登记变化期间提交成功")
	}
	if r := f.projector.Install(impact, unsaved)[0]; r.Entry != p.VerificationFailed {
		t.Fatalf("提交失败却安装 %+v", r)
	}
	absent(t, target.Path, target.IndexPath)
	f.records = f.load()
	impact = f.preview(item)
	verified(t, f.finish(impact, item)[0])
	equal(t, old, original)
	backups, err := filepath.Glob(filepath.Join(filepath.Dir(registryPath(l)), "registry.v2.pre-migration-*.json"))
	if err != nil || len(backups) != 2 {
		t.Fatalf("两次不同原始字节的迁移尝试各保留一份，实际 %v，错误 %v", backups, err)
	}
	var versions []string
	for _, backup := range backups {
		versions = append(versions, read(t, backup))
	}
	slices.Sort(versions)
	if !slices.Equal(versions, []string{prior, prior + "\n"}) {
		t.Fatalf("迁移前原字节不符 %q", versions)
	}
	t.Logf("两次不同原始字节的迁移尝试各保留一份，%v", backups)
	if f.records.SchemaVersion != 3 || len(f.records.Claims) != 2 || f.records.Claims[0].Level != p.ManualOnly {
		t.Fatalf("旧主张迁移不符 %+v", f.records)
	}
	verified(t, f.reopen().InspectInstallation(impact.Targets[0]))
	catalogPaths(t, target, filepath.Join(target.Path, "SKILL.md"))
}

func TestS12FourHostsThreeLevels(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "codex", "claude", "pi", "antigravity")
	rule := filepath.Join(l.Home, ".gemini/GEMINI.md")
	const previous = "# 个人规则\r\n请保留原格式。\n"
	testkit.Write(t, rule, previous)
	if err := os.Chmod(rule, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, level := range []p.ExposureLevel{p.Direct, p.ManualOnly, p.Indexed} {
		t.Run(string(level), func(t *testing.T) {
			selected := string(level)
			markdown := strings.Replace(original, "name: sample", "name: "+selected, 1)
			markdown = strings.Replace(markdown, "Read the sample", `Use "Pi": l'utilisateur choisit`, 1)
			item := f.local(selected, markdown, map[p.Host]p.ExposureLevel{
				p.Codex: level, p.Claude: level, p.Pi: level, p.Antigravity: level,
			})
			testkit.Write(t, filepath.Join(string(item.Original.Path), "agents/details.yaml"), "upstream: true\n")
			testkit.Write(t, filepath.Join(string(item.Original.Path), "agents/openai.yaml"), "policy:\n  allow_implicit_invocation: true\n")
			impact := f.preview(item)
			if len(impact.Targets) != 4 {
				t.Fatalf("宿主数不符 %+v", impact)
			}
			for _, target := range impact.Targets {
				absent(t, target.Path)
				if target.Claim.Host == p.Antigravity && level == p.Indexed {
					if target.RulePath != rule || !strings.Contains(target.Guidance, filepath.Join(target.IndexPath, "SKILL.md")) || target.Undo == "" {
						t.Fatalf("Antigravity 披露不完整 %+v", target)
					}
				} else if target.RulePath != "" {
					t.Fatalf("多余个人规则写入 %+v", target)
				}
			}
			equal(t, rule, previous)
			for _, result := range f.finish(impact, item) {
				verified(t, result)
				target := result.Target
				entryFacts(t, target, string(item.Original.Path))
				linkTo(t, filepath.Join(target.Path, "agents/details.yaml"), filepath.Join(string(item.Original.Path), "agents/details.yaml"))
				if body := read(t, filepath.Join(target.Path, "SKILL.md")); !strings.Contains(body, `description: 'Use "Pi": l''utilisateur choisit'`) {
					t.Fatalf("简介不可读 %s", body)
				}
				if level == p.Indexed {
					catalogPaths(t, target, filepath.Join(target.Path, "SKILL.md"))
					if target.RulePath != "" {
						info, err := os.Stat(rule)
						rules := read(t, rule)
						if err != nil || info.Mode().Perm() != 0o600 || !strings.HasPrefix(rules, previous) ||
							strings.Count(rules, target.Guidance) != 1 || !strings.Contains(rules, "kitmesh:skill-discovery:end") {
							t.Fatalf("个人正文或规则不符 %s %v", rules, err)
						}
					}
				} else {
					absent(t, target.IndexPath)
				}
				verified(t, f.projector.InspectInstallation(target))
			}
			equal(t, filepath.Join(string(item.Original.Path), "SKILL.md"), markdown)
		})
	}
}

func frozen(t *testing.T, path string) func() {
	t.Helper()
	stamp := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	data := read(t, path)
	return func() {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil || !info.ModTime().Equal(stamp) {
			t.Fatalf("已成功文件被重写 %s %v %v", path, info, err)
		}
		equal(t, path, data)
	}
}

func TestS12AntigravityRuleWaitsForReadableIndex(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "antigravity")
	item := f.local("alpha", original, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	impact := f.preview(item)
	target := impact.Targets[0]
	const prior = "个人正文\n"
	testkit.Write(t, target.RulePath, prior)
	f.commit(registry.RegisterOriginals([]p.Registration{item}))
	testkit.Write(t, target.IndexPath, "不可用索引")
	result := f.projector.Install(impact, f.records)[0]
	if result.Entry != p.Verified || result.Index != p.VerificationFailed || result.Rule != p.VerificationFailed {
		t.Fatalf("索引不可用期间规则状态不符 %+v", result)
	}
	failedAt(t, result, target.IndexPath)
	failedAt(t, result, target.RulePath)
	equal(t, target.RulePath, prior)
	equal(t, target.IndexPath, "不可用索引")
}

func TestS13FillsOnlyConfirmedGaps(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "codex", "claude", "pi", "antigravity")
	item := f.local("alpha", original, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Antigravity: p.Indexed, p.Claude: p.Direct})
	prior := fmt.Sprintf(`{"schemaVersion":3,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[{"skillSourceKey":%q,"repositoryRelativePath":"","host":"pi","exposureLevel":"disabled","previousLevel":"manualOnly"}],"managedSkills":[{"skillSourceKey":%q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%q,"directorySlug":"alpha"}],"indexModes":{"pi":"cliTop5"}}`,
		item.Original.Path, item.Original.Path, item.Original.Path)
	testkit.Write(t, registryPath(l), prior)
	f.records = f.load()
	impact := f.preview(item)
	byHost := make(map[p.Host]p.InstallTarget)
	for _, target := range impact.Targets {
		byHost[target.Claim.Host] = target
	}
	f.commit(registry.RegisterOriginals([]p.Registration{item}))
	agy, codex, claude := byHost[p.Antigravity], byHost[p.Codex], byHost[p.Claude]
	testkit.Write(t, agy.RulePath+"/keep", "占用个人规则")
	testkit.Write(t, codex.IndexPath, "索引占位")
	testkit.Write(t, claude.Path, "入口占位")
	for _, r := range f.projector.Install(impact, f.records) {
		switch r.Target.Claim.Host {
		case p.Antigravity:
			if r.Rule != p.VerificationFailed || r.Entry != p.Verified || r.Index != p.Verified {
				t.Fatalf("规则占位未独立报告 %+v", r)
			}
			failedAt(t, r, agy.RulePath)
		case p.Codex:
			if r.Index != p.VerificationFailed || r.Entry != p.Verified {
				t.Fatalf("索引占位未独立报告 %+v", r)
			}
			failedAt(t, r, codex.IndexPath)
		case p.Claude:
			if r.Entry != p.VerificationFailed {
				t.Fatalf("入口占位未独立报告 %+v", r)
			}
			failedAt(t, r, claude.Path)
		}
	}
	equal(t, agy.RulePath+"/keep", "占用个人规则")
	equal(t, codex.IndexPath, "索引占位")
	equal(t, claude.Path, "入口占位")
	preserveBody := frozen(t, filepath.Join(codex.Path, "SKILL.md"))
	preserveMarker := frozen(t, filepath.Join(agy.Path, ".kitmesh-managed.json"))
	preserveTable := frozen(t, filepath.Join(agy.IndexPath, "catalog.tsv"))
	f.reopen()
	changed := *item.Install
	changed.Targets = map[p.Host]p.ExposureLevel{p.Codex: p.ManualOnly}
	f.rejects(codex.Path, p.Registration{Original: item.Original, Install: &changed})
	changed.Targets = map[p.Host]p.ExposureLevel{p.Pi: p.Indexed}
	f.rejects(filepath.Join(l.Home, ".pi/agent/skills/alpha"), p.Registration{Original: item.Original, Install: &changed})
	changed.Slug = "elsewhere"
	f.rejects(string(item.Original.Path), p.Registration{Original: item.Original, Install: &changed})
	altered := p.Impact{Targets: slices.Clone(impact.Targets)}
	altered.Targets[0].Path = filepath.Join(filepath.Dir(altered.Targets[0].Path), "elsewhere")
	result := f.projector.Install(p.Impact{Targets: altered.Targets[:1]}, f.records)[0]
	failedAt(t, result, altered.Targets[0].Path)
	absent(t, altered.Targets[0].Path, filepath.Join(l.Home, ".pi"))
	remove(t, agy.RulePath+"/keep", agy.RulePath, codex.IndexPath, claude.Path)
	remove(t, filepath.Join(codex.Path, "resource.txt"))
	redo := f.preview(item)
	for _, r := range f.finish(redo, item) {
		verified(t, r)
		verified(t, f.projector.InspectInstallation(r.Target))
		entryFacts(t, r.Target, string(item.Original.Path))
	}
	preserveBody()
	preserveMarker()
	preserveTable()
	if len(f.records.Claims) != 4 || f.records.Claims[0].Level != p.Disabled || f.records.Claims[0].PreviousLevel != p.ManualOnly ||
		f.records.IndexModes[p.Pi] != "cliTop5" {
		t.Fatalf("原档位、停用语义或偏好变化 %+v", f.records)
	}
	absent(t, filepath.Join(l.Home, ".pi"))
}

func TestS14PreservesExistingIndexModesAndRows(t *testing.T) {
	for _, mode := range []string{"catalog", "cliTop5"} {
		t.Run(mode, func(t *testing.T) {
			l := testkit.New(t)
			testkit.Write(t, registryPath(l), fmt.Sprintf(`{"schemaVersion":3,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[],"managedSkills":[],"indexModes":{"codex":%q}}`, mode))
			helper := filepath.Join(l.Home, "app/skill-search.exe")
			testkit.Write(t, helper, "#!/bin/sh\nexit 0\n")
			if err := os.Chmod(helper, 0o755); err != nil {
				t.Fatal(err)
			}
			f := newFixture(t, l, helper, "codex")
			hosts := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
			a := f.local("alpha", strings.Replace(original, "name: sample", "name: alpha", 1), hosts)
			b := f.local("beta", strings.Replace(original, "name: sample", "name: beta", 1), hosts)
			c := f.local("gamma", strings.Replace(original, "name: sample", "name: gamma", 1), hosts)
			ra := f.finish(f.preview(a), a)[0]
			verified(t, ra)
			index := ra.Target.IndexPath
			preserveEntry := frozen(t, filepath.Join(ra.Target.Path, "SKILL.md"))
			preserveMarker := frozen(t, filepath.Join(ra.Target.Path, ".kitmesh-managed.json"))
			preserveIndex := frozen(t, filepath.Join(index, "SKILL.md"))
			other := filepath.Join(index, "notes")
			testkit.Write(t, other, "保留无关文件")
			ta := filepath.Join(ra.Target.Path, "SKILL.md")
			rb := f.finish(f.preview(b), b)[0]
			verified(t, rb)
			tb := filepath.Join(rb.Target.Path, "SKILL.md")
			if rb.Target.IndexMode != mode || f.records.IndexModes[p.Codex] != mode {
				t.Fatalf("偏好或实际模式变化 %+v %+v", rb, f.records.IndexModes)
			}
			name := "catalog.tsv"
			unknown := filepath.Join(l.Home, "missing", "SKILL.md")
			unknownData := "name\tdescription\tskill_md_path\nunknown\tunknown\t" + unknown + "\n"
			if mode == "catalog" {
				catalogPaths(t, rb.Target, ta, tb)
				absent(t, filepath.Join(index, "index.json"), filepath.Join(index, "search"))
			} else {
				name = "index.json"
				var rows []map[string]string
				if err := json.Unmarshal([]byte(read(t, filepath.Join(index, name))), &rows); err != nil || len(rows) != 2 {
					t.Fatalf("CLI 表格式不符 %v %v", rows, err)
				}
				for i, path := range []string{ta, tb} {
					if len(rows[i]) != 3 || rows[i]["skill_md_path"] != path || rows[i]["name"] == "" || rows[i]["description"] == "" {
						t.Fatalf("CLI 行不符合 #194 合同 %v", rows[i])
					}
				}
				t.Logf("CLI 索引 %s %v", filepath.Join(index, name), rows)
				linkTo(t, filepath.Join(index, "search"), helper)
				unknownData = fmt.Sprintf(`[{"name":"unknown","description":"unknown","skill_md_path":%q}]`, unknown)
				absent(t, filepath.Join(index, "catalog.tsv"))
			}
			f.reopen()
			verified(t, f.projector.InspectInstallation(ra.Target))
			verified(t, f.projector.InspectInstallation(rb.Target))
			preserveEntry()
			preserveMarker()
			preserveIndex()
			data := filepath.Join(index, name)
			testkit.Write(t, data, unknownData)
			testkit.Write(t, ta, original+"手改正文")
			tc := f.finish(f.preview(c), c)[0]
			if tc.Entry != p.Verified || tc.Index != p.VerificationFailed {
				t.Fatalf("旧行失败应与入口分开 %+v", tc)
			}
			failedAt(t, tc, unknown)
			equal(t, data, unknownData)
			equal(t, ta, original+"手改正文")
			equal(t, other, "保留无关文件")
			inspect := f.reopen().InspectInstallation(ra.Target)
			if inspect.Entry != p.VerificationFailed {
				t.Fatalf("手改正文被当成有效入口 %+v", inspect)
			}
			failedAt(t, inspect, ta)
			preserveMarker()
			preserveIndex()
			markerPath := filepath.Join(ra.Target.Path, ".kitmesh-managed.json")
			testkit.Write(t, markerPath, `{"kind":"edited"}`)
			f.rejects(markerPath, a)
			equal(t, markerPath, `{"kind":"edited"}`)
		})
	}
}
