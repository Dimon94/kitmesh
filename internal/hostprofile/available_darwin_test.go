package hostprofile_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestAvailableMacApplicationS4S15(t *testing.T) {
	loc := testkit.New(t)
	testkit.SourceHosts(t, loc, "codex")
	contents := filepath.Join(loc.Home, "Applications/Codex.app/Contents")
	testkit.Write(t, filepath.Join(contents, "Info.plist"),
		`<plist version="1.0"><dict><key>CFBundleExecutable</key><string>Launcher</string></dict></plist>`)
	executable := filepath.Join(contents, "MacOS/Launcher")
	if err := os.Mkdir(filepath.Dir(executable), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(loc.Home, "bin/codex"), executable); err != nil {
		t.Fatal(err)
	}
	if got := hostprofile.Available(loc); len(got) != 1 || got[0].Host != p.Codex {
		t.Fatalf("未找到隔离应用入口：%+v", got)
	}
	if err := os.Chmod(executable, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := hostprofile.Available(loc); len(got) != 0 {
		t.Fatalf("无执行权限的应用不可选：%+v", got)
	}
	t.Logf("识别 %s，撤去执行权限后不再可选", executable)
}
