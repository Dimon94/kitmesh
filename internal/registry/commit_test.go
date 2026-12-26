package registry_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func load(t *testing.T, r *registry.Registry) personal.Records {
	t.Helper()
	got, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func commit(t *testing.T, r *registry.Registry, c registry.Change) personal.Records {
	t.Helper()
	got, err := r.Commit(c)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func rejected(t *testing.T, r *registry.Registry, c registry.Change, message string) {
	t.Helper()
	got, err := r.Commit(c)
	if err == nil || !strings.Contains(err.Error(), message) || !reflect.DeepEqual(got, personal.Records{}) {
		t.Fatalf("应拒绝写入并提示 %s，得到 %+v %v", message, got, err)
	}
	t.Log(err)
}

func project(t *testing.T, l personal.Locations, path string) personal.RegisteredRoot {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := discovery.ProjectRoot(l.Home, path)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func disk(t *testing.T, l personal.Locations) string {
	t.Helper()
	b, err := os.ReadFile(registryPath(l))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("登记原文 %s", b)
	return string(b)
}

func TestManualProjects(t *testing.T) {
	l := testkit.New(t)
	work := filepath.Join(l.Home, "work")
	a := project(t, l, work)
	b := project(t, l, filepath.Join(l.Home, "empty"))
	alias := filepath.Join(l.Home, "alias")
	if err := os.Symlink(work, alias); err != nil {
		t.Fatal(err)
	}
	skill := filepath.Join(work, "source", "SKILL.md")
	host := filepath.Join(l.Home, ".claude.json")
	testkit.Write(t, host, fmt.Sprintf(`{"projects":{%q:{}}}`, work))
	testkit.Write(t, skill, "before")
	testkit.Write(t, filepath.Join(work, ".agents", "skills", "demo", "SKILL.md"), "installed")
	testkit.Repository(t, work, "")
	testkit.Write(t, skill, "local change")
	status := testkit.Git(t, work, "status", "--porcelain")
	r := registry.New(l)
	load(t, r)
	commit(t, r, registry.AddProject(a))
	commit(t, r, registry.AddProject(b))
	raw := disk(t, l)
	duplicate, err := discovery.ProjectRoot(l.Home, alias)
	if err != nil {
		t.Fatal(err)
	}
	rejected(t, r, registry.AddProject(duplicate), "已添加")
	checkOnlyRegistry(t, registryPath(l), raw)
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]os.FileMode{registryPath(l): 0600, filepath.Dir(registryPath(l)): 0700} {
			if s, err := os.Stat(path); err != nil || s.Mode().Perm() != mode {
				t.Fatalf("权限不符 %s %v %v", path, s, err)
			}
		}
	}
	if err := os.Remove(b.AsFound); err != nil {
		t.Fatal(err)
	}
	r = registry.New(l)
	got := load(t, r)
	if got.SchemaVersion != 3 || !slices.Equal(got.ProjectRoots, []personal.RegisteredRoot{a, b}) {
		t.Fatalf("重开顺序 %+v", got)
	}
	if _, err := discovery.ProjectRoot(l.Home, b.AsFound); err == nil {
		t.Fatal("失联目录仍可用")
	}
	commit(t, r, registry.RemoveProject(a.Path))
	got = load(t, registry.New(l))
	if !slices.Equal(got.ProjectRoots, []personal.RegisteredRoot{b}) || project(t, l, b.AsFound) != b {
		t.Fatalf("失联登记丢失 %+v", got)
	}
	checkFile(t, skill, "local change")
	checkFile(t, host, fmt.Sprintf(`{"projects":{%q:{}}}`, work))
	if testkit.Git(t, work, "status", "--porcelain") != status {
		t.Fatal("移除改变了工作树")
	}
	t.Logf("重开后 %+v，Git 状态 %q", got.ProjectRoots, status)
}

func TestRegistryDrift(t *testing.T) {
	for _, tc := range []struct{ name, before, after string }{
		{"replaced", minimal, `{"schemaVersion":1,` + common + `}`},
		{"created", "", minimal},
		{"removed", minimal, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			p := registryPath(l)
			if tc.before != "" {
				testkit.Write(t, p, tc.before)
			}
			r := registry.New(l)
			load(t, r)
			if tc.after != "" {
				testkit.Write(t, p, tc.after)
			} else if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			add := registry.AddProject(project(t, l, filepath.Join(l.Home, "new")))
			rejected(t, r, add, "重新读取")
			if tc.after != "" {
				checkOnlyRegistry(t, p, tc.after)
			} else if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			got := load(t, r)
			var want []personal.RegisteredRoot
			if tc.name == "replaced" {
				want = []personal.RegisteredRoot{{Path: "/projects", AsFound: "/alias"}}
			}
			if !slices.Equal(got.ProjectRoots, want) || !reflect.DeepEqual(got, load(t, registry.New(l))) {
				t.Fatalf("重放了旧操作 %+v", got)
			}
		})
	}
}

func TestWriteFailureBeforeReplace(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("当前用户不受 POSIX 写权限限制")
	}
	l := testkit.New(t)
	r := registry.New(l)
	load(t, r)
	a := project(t, l, filepath.Join(l.Home, "A"))
	b := project(t, l, filepath.Join(l.Home, "B"))
	commit(t, r, registry.AddProject(a))
	raw := disk(t, l)
	dir := filepath.Dir(registryPath(l))
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	rejected(t, r, registry.AddProject(b), "权限")
	checkOnlyRegistry(t, registryPath(l), raw)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	commit(t, r, registry.AddProject(b))
	if got := load(t, registry.New(l)); !slices.Equal(got.ProjectRoots, []personal.RegisteredRoot{a, b}) {
		t.Fatal(got)
	}
}

// 比较完整登记，忽略对象键顺序和缩进，保留数组顺序及大整数精度。
func checkDocument(t *testing.T, l personal.Locations, want string) {
	t.Helper()
	actual, expected := jsontext.Value(disk(t, l)), jsontext.Value(want)
	for _, v := range []*jsontext.Value{&actual, &expected} {
		if err := v.Format(jsontext.ReorderRawObjects(true)); err != nil {
			t.Fatal(err)
		}
	}
	if string(actual) != string(expected) {
		t.Fatalf("登记不符\n实际 %s\n预期 %s", actual, expected)
	}
}

func roundTrip(t *testing.T, l personal.Locations, raw string) {
	t.Helper()
	r := registry.New(l)
	before := load(t, r)
	root := project(t, l, filepath.Join(l.Home, "new"))
	got := commit(t, r, registry.AddProject(root))
	want := before
	want.ProjectRoots = append(slices.Clone(before.ProjectRoots), root)
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(load(t, registry.New(l)), want) {
		t.Fatalf("增项后读回不符 %+v", got)
	}
	item := fmt.Sprintf(`{"canonicalPath":%q,"asFoundPath":%q}`, root.Path, root.AsFound)
	var expected struct {
		Roots []jsontext.Value `json:"projectScanRoots"`
		Other jsontext.Value   `json:",embed"`
	}
	if err := json.Unmarshal([]byte(raw), &expected); err != nil {
		t.Fatal(err)
	}
	expected.Roots = append(expected.Roots, jsontext.Value(item))
	updated, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	checkDocument(t, l, string(updated))
	commit(t, r, registry.RemoveProject(root.Path))
	after := load(t, registry.New(l))
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("移除后读回不符 %+v", after)
	}
	checkDocument(t, l, raw)
	t.Logf("v%d 重开后项目 %+v，原件 %+v，观察 %+v", after.SchemaVersion, after.ProjectRoots, after.Originals, after.Observations)
}

func TestObservationAndProjectOrders(t *testing.T) {
	l := testkit.New(t)
	a := project(t, l, filepath.Join(l.Home, "A"))
	b := project(t, l, filepath.Join(l.Home, "B"))
	for _, root := range []personal.RegisteredRoot{a, b} {
		testkit.Write(t, filepath.Join(root.AsFound, "SKILL.md"), "release")
		testkit.Repository(t, root.AsFound, "https://github.com/Owner/repo.git")
	}
	slot := func(p personal.CanonicalPath) string {
		return fmt.Sprintf(`%[1]q:{"result":"success","completedAt":"2026-08-25T00:00:00Z","remoteTipSHA":"old","extra":42,
		"identityDigest":{"checkoutCanonicalPath":%[1]q,"gitCommonDirIdentifier":%[1]q,"normalizedRemoteURL":"github.com/Owner/repo","branchName":"main","upstreamRefName":"origin/main","ext":true}}`, p)
	}
	item := fmt.Sprintf(`{"canonicalPath":%q,"asFoundPath":%q}`, a.Path, a.AsFound)
	raw := func(root string) string {
		return `{"schemaVersion":3,"projectScanRoots":[` + root + `],"sourceMappings":{},"managedSkills":[],"visibilityClaims":[],"extra":123,"checkoutObservations":{` + slot(a.Path) + "," + slot(b.Path) + "}}"
	}
	for _, remove := range []bool{false, true} {
		for _, first := range []bool{false, true} {
			t.Run(fmt.Sprintf("remove=%t/observationFirst=%t", remove, first), func(t *testing.T) {
				old, newRoot := "", item
				change := registry.AddProject(a)
				if remove {
					old, newRoot = item, ""
					change = registry.RemoveProject(a.Path)
				}
				testkit.Write(t, registryPath(l), raw(old))
				r := registry.New(l)
				initial := load(t, r)
				value := initial.Observations[a.Path]
				value.CompletedAt = value.CompletedAt.Add(time.Hour)
				value.RemoteTipSHA = "new"
				changes := []registry.Change{change, registry.PutObservation(value)}
				if first {
					slices.Reverse(changes)
				}
				commit(t, r, changes[0])
				got := commit(t, r, changes[1])
				want := raw(newRoot)
				want = strings.Replace(want, "00:00:00Z", "01:00:00Z", 1)
				want = strings.Replace(want, `"old"`, `"new"`, 1)
				for _, failed := range []bool{false, true} {
					if failed {
						value.Succeeded = false
						value.RemoteTipSHA = ""
						got = commit(t, r, registry.PutObservation(value))
						want = strings.Replace(want, `"success"`, `"failure"`, 1)
						want = strings.Replace(want, `"remoteTipSHA":"new",`, "", 1)
					}
					after := load(t, registry.New(l))
					if !reflect.DeepEqual(got, after) || after.Observations[a.Path] != value || after.Observations[b.Path] != initial.Observations[b.Path] ||
						remove && len(after.ProjectRoots) != 0 || !remove && !slices.Equal(after.ProjectRoots, []personal.RegisteredRoot{a}) {
						t.Fatalf("交错后读回不符 %+v", after)
					}
					checkDocument(t, l, want)
					t.Logf("重开后项目 %+v，观察 %+v", after.ProjectRoots, after.Observations)
				}
			})
		}
	}
}

func TestLoadedForbiddenProject(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(l.Home, ".codex")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw := strings.Replace(minimal, `"projectScanRoots":[]`, fmt.Sprintf(`"projectScanRoots":[{"canonicalPath":%[1]q,"asFoundPath":%[1]q}]`, dir), 1)
	testkit.Write(t, registryPath(l), raw)
	records := load(t, registry.New(l))
	if len(records.ProjectRoots) != 1 || records.ProjectRoots[0].AsFound != dir {
		t.Fatal(records)
	}
	if _, err := discovery.ProjectRoot(l.Home, records.ProjectRoots[0].AsFound); err == nil {
		t.Fatal("已登记的个人技能目录上级仍可扫描")
	}
	checkOnlyRegistry(t, registryPath(l), raw)
}
