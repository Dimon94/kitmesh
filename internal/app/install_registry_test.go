package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestMigrationRejectsOccupiedLinks(t *testing.T) {
	for _, kind := range []string{"registry-symlink", "dangling-symlink", "registry-hardlink"} {
		t.Run(kind, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			file := filepath.Join(support(l), "registry.json")
			writeJSON(t, file, registration(1))
			prior := readFile(t, file)
			dir := filepath.Join(l.Home, "notes")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("notes"))
			a := app.Open(l)
			a.PreviewSource(dir)
			plan := review(t, a, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			link, target := os.Symlink, file
			switch kind {
			case "dangling-symlink":
				target += ".missing"
			case "registry-hardlink":
				link = os.Link
			}
			if err := link(target, plan.MigrationPath); err != nil {
				t.Fatal(err)
			}
			before, err := os.Lstat(plan.MigrationPath)
			if err != nil {
				t.Fatal(err)
			}
			a.ConfirmInstall(plan.ID)
			m := a.Model()
			if m.Blocked == nil || !strings.Contains(m.Blocked.Error(), plan.MigrationPath) ||
				!strings.Contains(m.Blocked.Error(), "移走占用文件") || m.Preview != nil {
				t.Errorf("留存占位未进入受限恢复，错误 %v，预览 %+v", m.Blocked, m.Preview)
			}
			if !bytes.Equal(prior, readFile(t, file)) {
				t.Error("旧登记的原字节被改动")
			}
			after, err := os.Lstat(plan.MigrationPath)
			if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
				t.Error("留存路径上的链接被替换", err)
			}
			if kind != "registry-hardlink" {
				if got, err := os.Readlink(plan.MigrationPath); err != nil || got != target {
					t.Error("留存路径上的链接目标被改动", got, err)
				}
			}
			if _, err := os.Lstat(filepath.Join(l.Home, ".codex")); !os.IsNotExist(err) {
				t.Error("留存失败仍写宿主", err)
			}
		})
	}
}
