package registry

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestExposureReplacementS9S16(t *testing.T) {
	const old = `{"schemaVersion":1,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{}}`
	t.Run("必要升级只替换一次", func(t *testing.T) {
		r := New(testkit.New(t))
		testkit.Write(t, r.path, old)
		if _, err := r.Load(); err != nil {
			t.Fatal(err)
		}
		preserved := r.MigrationPath(1)
		calls := 0
		r.replace = func(from, to string) (bool, error) {
			calls++
			data, err := os.ReadFile(preserved)
			if err != nil || string(data) != old {
				t.Fatalf("替换前未保留原字节 %q %v", data, err)
			}
			return replaceFile(from, to)
		}
		got, err := r.Commit(SetProjectExposure([]p.ProjectClaim{{Path: "/project/alpha", Host: p.Pi, Level: p.Indexed}}))
		if err != nil || calls != 1 || got.SchemaVersion != 3 || len(got.ProjectClaims) != 1 {
			t.Fatalf("升级替换 %d 次，得到 %+v %v", calls, got, err)
		}
	})
	for _, replace := range []bool{false, true} {
		name := "退出替换前失败"
		if replace {
			name = "退出替换后待核实"
		}
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			r := New(l)
			testkit.Write(t, r.path, `{"schemaVersion":3,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},
				"managedSkills":[{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"alpha","upstreamCheckoutCanonicalPath":"/checkout","directorySlug":"alpha"}],
				"visibilityClaims":[{"skillSourceKey":"github.com/Owner/skills","repositoryRelativePath":"alpha","host":"pi","exposureLevel":"indexed"}]}`)
			before, err := r.Load()
			if err != nil {
				t.Fatal(err)
			}
			scope := p.ExitScope{Operation: p.ReleaseManagement, Managed: before.Managed, Targets: []p.InstallTarget{{Claim: before.Claims[0]}}}
			calls := 0
			r.replace = func(from, to string) (bool, error) {
				calls++
				if !replace {
					return false, os.ErrPermission
				}
				if err := os.Rename(from, to); err != nil {
					return false, err
				}
				return true, errors.New("目录同步失败")
			}
			change := FinishExit(scope, p.Withdrawal{Verified: true})
			got, err := r.Commit(change)
			reason := WriteFailed
			if replace {
				reason = DurabilityUnconfirmed
			}
			var failure *CommitError
			if !errors.As(err, &failure) || failure.Reason != reason || !reflect.DeepEqual(got, p.Records{}) {
				t.Fatalf("退出保存应返回 %s 和空记录，得到 %+v %v", reason, got, err)
			}
			reopened, err := r.Load()
			if err != nil || calls != 1 || !replace && !reflect.DeepEqual(reopened, before) ||
				replace && (len(reopened.Managed) != 0 || len(reopened.Claims) != 0) {
				t.Fatalf("重读未反映实际替换，调用 %d 次，得到 %+v %v", calls, reopened, err)
			}
		})
	}
}

func TestDurabilityUnconfirmed(t *testing.T) {
	l := testkit.New(t)
	r := New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(l.Home, "new")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := discovery.ProjectRoot(l.Home, dir)
	if err != nil {
		t.Fatal(err)
	}
	r.replace = func(from, to string) (bool, error) {
		if err := os.Rename(from, to); err != nil {
			return false, err
		}
		return true, errors.New("fsync failed")
	}
	got, err := r.Commit(AddProject(root))
	if err == nil || !strings.Contains(err.Error(), "重新读取") || len(got.ProjectRoots) != 0 {
		t.Fatalf("持久化未确认时返回 %+v %v", got, err)
	}
	t.Log(err)
	got, err = r.Load()
	if err != nil || len(got.ProjectRoots) != 1 || got.ProjectRoots[0] != root {
		t.Fatalf("没有读到实际替换结果 %+v %v", got, err)
	}
}

func TestResetS19WriteFailure(t *testing.T) {
	l := testkit.New(t)
	r := New(l)
	dir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	path := filepath.Join(dir, "registry.json")
	history := filepath.Join(dir, "audit-history.json")
	testkit.Write(t, history, "history")
	testkit.Write(t, path, "{")
	if _, err := r.Load(); err == nil {
		t.Fatal("坏登记未受限")
	}
	r.replace = func(from, to string) (bool, error) {
		files, err := filepath.Glob(filepath.Join(dir, "registry.reset-*.json"))
		if err != nil || len(files) != 1 {
			t.Fatalf("替换前未保全 %v %v", files, err)
		}
		if b, err := os.ReadFile(files[0]); err != nil || string(b) != "{" {
			t.Fatalf("保留原件 %q %v", b, err)
		}
		return false, os.ErrPermission
	}
	saved, err := r.Reset(true)
	if !errors.Is(err, os.ErrPermission) || saved == "" || !strings.Contains(err.Error(), saved) ||
		!strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "重新读取") {
		t.Fatalf("无法定位写入失败 %q %v", saved, err)
	}
	t.Log(err)
	if _, err := r.Commit(RemoveProject("/projects")); err == nil || !strings.Contains(err.Error(), "重新读取") {
		t.Fatalf("失败后允许提交 %v", err)
	}
	if _, err := New(l).Load(); err == nil {
		t.Fatal("重开误报首次使用")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(); err == nil || !strings.Contains(err.Error(), saved) {
		t.Fatalf("失败后缺失登记未保留恢复方向 %v", err)
	}
	if _, err := r.Reset(true); err == nil {
		t.Fatal("重放了过期确认")
	}
	for p, want := range map[string]string{saved: "{", history: "history"} {
		if b, err := os.ReadFile(p); err != nil || string(b) != want {
			t.Fatalf("文件变化 %s %q %v", p, b, err)
		}
	}
	testkit.Write(t, path, `{"schemaVersion":1,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{}}`)
	if got, err := r.Load(); err != nil || got.SchemaVersion != 1 {
		t.Fatalf("修复后未按盘面重读 %+v %v", got, err)
	}
}
