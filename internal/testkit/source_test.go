package testkit_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestSourceRepository(t *testing.T) {
	locations, checkout := testkit.NewSource(t)
	root := string(checkout.Root)
	head := strings.TrimSpace(testkit.Git(t, root, "rev-parse", "--verify", "HEAD^{commit}"))
	if head == "" || !strings.HasPrefix(root, locations.Home+string(os.PathSeparator)) {
		t.Fatalf("隔离工作树或版本无效：%s %s", root, head)
	}
	for _, name := range []string{"alpha", "beta"} {
		for _, file := range []string{"SKILL.md", "resource.txt"} {
			path := name + "/" + file
			disk, err := os.ReadFile(filepath.Join(root, name, file))
			if err != nil || !strings.Contains(string(disk), name) || string(disk) != testkit.Git(t, root, "show", head+":"+path) {
				t.Fatalf("%s 与提交不符：%q，%v", path, disk, err)
			}
		}
	}
	t.Logf("%s HEAD=%s，alpha 和 beta 的正文与兄弟资源均匹配提交", checkout.Source, head)
}

func TestSourceHosts(t *testing.T) {
	locations := testkit.New(t)
	if err := os.MkdirAll(filepath.Join(locations.Home, ".codex", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, locations)
	if path, err := exec.LookPath("codex"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("空宿主样本发现命令 %s，%v", path, err)
	}
	testkit.SourceHosts(t, locations, "codex")
	path, err := exec.LookPath("codex")
	if err != nil || filepath.Dir(path) != filepath.Join(locations.Home, "bin") {
		t.Fatalf("未定位隔离命令：%s，%v", path, err)
	}
	cmd := exec.Command(path)
	if runtime.GOOS == "windows" {
		cmd = exec.Command(os.Getenv("ComSpec"), "/d", "/c", path)
	}
	if out, err := cmd.Output(); err != nil || strings.TrimSpace(string(out)) != "codex" {
		t.Fatalf("宿主样本执行失败：%q，%v", out, err)
	}
	t.Logf("空宿主无命令，添加后执行 %s", path)
}
