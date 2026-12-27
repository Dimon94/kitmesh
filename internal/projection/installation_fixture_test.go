package projection_test

import (
	"encoding/json"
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
