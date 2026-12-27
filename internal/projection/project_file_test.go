package projection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexProjectReplacementRejectsDriftS11(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("# 原字节\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := openProjectFile(path)
	if err != nil {
		t.Fatal(err)
	}
	update := []byte("# 用户刚改的配置\n")
	err = file.replace([]byte("# 不应落盘\n"), func() error { return os.WriteFile(path, update, 0600) })
	if err == nil || !strings.Contains(err.Error(), "替换前发生变化") {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || string(actual) != string(update) {
		t.Fatalf("漂移被覆盖：%q，%v", actual, err)
	}
}
