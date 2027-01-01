package registry

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestRegistryReadFailureKeepsUnknownCauseUntilLoad(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("当前权限模型无法用文件模式触发读取拒绝")
	}
	l := testkit.New(t)
	r := New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(l.Home, "project")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := discovery.ProjectRoot(l.Home, dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(AddProject(root)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(r.path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(r.path, 0600) })
	first := r.VerifyCurrent()
	_, next := r.Commit(RemoveProject("/synthetic"))
	if r.Ready() || !errors.Is(first, os.ErrPermission) || !errors.Is(next, first) ||
		!CommitStateUnknown(first) || !CommitStateUnknown(next) {
		t.Errorf("登记失效没有保留读取权限和未知状态：%v，%v", first, next)
	}
	if err := os.Chmod(r.path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(); err != nil || !r.Ready() || r.VerifyCurrent() != nil {
		t.Fatalf("重新读取后登记写入依据未恢复：%v", err)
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

func TestCommitWriteFailureSeparatesPermissionGuidanceAndRawError(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		cause      error
	}{
		{"permission", "请恢复配置目录写入权限后重试。", os.ErrPermission},
		{"other", "请检查磁盘空间和目录权限后重试。", errors.New("disk full \t\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			r := New(l)
			if _, err := r.Load(); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(l.Home, "project")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			root, err := discovery.ProjectRoot(l.Home, dir)
			if err != nil {
				t.Fatal(err)
			}
			raw := &os.PathError{Op: "rename", Path: filepath.Join(filepath.Dir(r.path), ".registry-12345"), Err: tc.cause}
			r.replace = func(string, string) (bool, error) { return false, raw }
			_, err = r.Commit(AddProject(root))
			var commit *CommitError
			if !errors.As(err, &commit) || commit.Reason != WriteFailed || !errors.Is(err, tc.cause) || CommitStateUnknown(err) {
				t.Fatalf("登记失败原因或错误链不符：%v", err)
			}
			reason, original := ErrorDetails(err)
			if !strings.Contains(reason, r.path) || strings.Contains(reason, ".registry-") || !strings.Contains(reason, tc.want) || original != raw.Error() || !strings.Contains(err.Error(), original) {
				t.Fatalf("登记文案或系统原文不符：%q %q", reason, original)
			}
		})
	}
}
