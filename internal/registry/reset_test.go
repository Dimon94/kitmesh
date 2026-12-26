package registry_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func restricted(t *testing.T, r *registry.Registry, reason registry.Reason) {
	t.Helper()
	var failure *registry.LoadError
	if _, err := r.Load(); !errors.As(err, &failure) || failure.Reason != reason {
		t.Fatalf("应受限 %s，得到 %v", reason, err)
	}
}

func rejectReset(t *testing.T, r *registry.Registry, confirmed bool, message string) {
	t.Helper()
	path, err := r.Reset(confirmed)
	if err == nil || path != "" || !strings.Contains(err.Error(), message) {
		t.Fatalf("应拒绝重置并提示 %s，得到 %q %v", message, path, err)
	}
	t.Log(err)
}

func TestResetS16NeedsRestrictedRead(t *testing.T) {
	l := testkit.New(t)
	p := registryPath(l)
	r := registry.New(l)
	rejectReset(t, r, true, p)
	load(t, r)
	rejectReset(t, r, true, p)
	if _, err := os.Stat(filepath.Dir(p)); !os.IsNotExist(err) {
		t.Fatalf("首次使用创建了登记目录 %v", err)
	}
	testkit.Write(t, p, minimal)
	load(t, r)
	rejectReset(t, r, true, p)
	checkOnlyRegistry(t, p, minimal)

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		testkit.Write(t, p, "{")
		restricted(t, r, registry.Corrupt)
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		restricted(t, r, registry.Unreadable)
		if err := os.Chmod(p, 0600); err != nil {
			t.Fatal(err)
		}
		rejectReset(t, r, true, "重新读取")
		checkOnlyRegistry(t, p, "{")
	}
}

func TestResetS16S17(t *testing.T) {
	for _, tc := range []struct {
		reason registry.Reason
		raw    string
	}{
		{registry.Corrupt, "{\x00\xff\n"},
		{registry.FutureVersion, `{"schemaVersion":4,` + common + " }\n"},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			l := testkit.New(t)
			p := registryPath(l)
			dir := filepath.Dir(p)
			testkit.Write(t, p, tc.raw)
			r := registry.New(l)
			restricted(t, r, tc.reason)
			rejectReset(t, r, false, "确认")
			rejected(t, r, registry.RemoveProject("/projects"), "重新读取")
			checkOnlyRegistry(t, p, tc.raw)

			repo := filepath.Join(dir, "Sources", "example")
			link := filepath.Join(l.Home, ".codex", "skills", "example")
			files := map[string]string{
				filepath.Join(repo, "SKILL.md"):                                         "original",
				filepath.Join(l.Home, ".claude.json"):                                   "{}",
				filepath.Join(filepath.Dir(link), "kitmesh-skill-index", "catalog.tsv"): "index",
				filepath.Join(dir, "audit-history.json"):                                "history",
				filepath.Join(dir, "magpie-takeover-journal.json"):                      "progress",
				filepath.Join(dir, "registry.reset-old.json"):                           "old",
			}
			for path, value := range files {
				testkit.Write(t, path, value)
			}
			if err := os.Symlink(repo, link); err != nil {
				t.Fatal(err)
			}
			testkit.Repository(t, repo, "")
			head := testkit.Git(t, repo, "rev-parse", "HEAD")
			saved, err := r.Reset(true)
			if err != nil || saved == p || filepath.Dir(saved) != dir {
				t.Fatalf("保留位置 %q，%v", saved, err)
			}
			checkFile(t, saved, tc.raw)
			checkDocument(t, l, minimal)
			if got := load(t, registry.New(l)); got.SchemaVersion != 3 || len(got.ProjectRoots)+len(got.Mappings)+len(got.Observations) != 0 {
				t.Fatalf("重开未读到空 v3 %+v", got)
			}
			rejectReset(t, r, true, p)
			if _, err := r.Commit(registry.RemoveMapping("/copy", personal.SkillID{Source: "github.com/Owner/repo"})); !errors.Is(err, registry.ErrNoChange) {
				t.Fatalf("同一实例没有恢复提交 %v", err)
			}
			for path, value := range files {
				checkFile(t, path, value)
			}
			if got, err := os.Readlink(link); err != nil || got != repo ||
				testkit.Git(t, repo, "rev-parse", "HEAD") != head || testkit.Git(t, repo, "status", "--porcelain") != "" {
				t.Fatalf("安装链接或 Git 状态变化 %q %v", got, err)
			}
			t.Logf("原字节保留在 %s，链接、Git、技能、宿主、索引、历史、进度和旧备份未变", saved)
		})
	}
}

func TestResetS18Drift(t *testing.T) {
	for _, name := range []string{"changed", "removed", "sameBytesReplacement"} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			p := registryPath(l)
			testkit.Write(t, p, "{")
			r := registry.New(l)
			restricted(t, r, registry.Corrupt)
			switch name {
			case "changed":
				testkit.Write(t, p, minimal)
			case "removed", "sameBytesReplacement":
				if err := os.Rename(p, filepath.Join(l.ConfigDir, "moved")); err != nil {
					t.Fatal(err)
				}
				if name == "sameBytesReplacement" {
					testkit.Write(t, p, "{")
				}
			}
			rejectReset(t, r, true, "重新读取")
			switch name {
			case "changed":
				checkOnlyRegistry(t, p, minimal)
				if load(t, r).SchemaVersion != 3 {
					t.Fatal("未读到替换登记")
				}
			case "removed":
				files, err := os.ReadDir(filepath.Dir(p))
				if err != nil || len(files) != 0 || load(t, r).SchemaVersion != 0 {
					t.Fatalf("外部移走后应按缺失处理 %v %v", files, err)
				}
			default:
				checkOnlyRegistry(t, p, "{")
				restricted(t, r, registry.Corrupt)
				checkOnlyRegistry(t, p, "{")
			}
		})
	}
}

func TestResetS19CannotPreserve(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("当前用户不受 POSIX 写权限限制")
	}
	l := testkit.New(t)
	p := registryPath(l)
	testkit.Write(t, p, "{")
	r := registry.New(l)
	restricted(t, r, registry.Corrupt)
	if err := os.Chmod(filepath.Dir(p), 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Dir(p), 0700)
	rejectReset(t, r, true, p)
	checkOnlyRegistry(t, p, "{")
	restricted(t, r, registry.Corrupt)
}
