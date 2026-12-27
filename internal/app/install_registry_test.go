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

func TestInstallUnreadableRegistryRequiresRescan(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	file := filepath.Join(support(l), "registry.json")
	writeJSON(t, file, registration(2))
	prior := readFile(t, file)
	dir := filepath.Join(l.Home, "notes")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("notes"))
	a := app.Open(l)
	a.PreviewSource(dir)
	plan := review(t, a, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	saved := file + ".saved"
	if err := os.Rename(file, saved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o700); err != nil {
		t.Fatal(err)
	}
	a.ConfirmInstall(plan.ID)
	m := a.Model()
	if m.Blocked == nil || m.Preview != nil || !strings.Contains(m.Blocked.Error(), file) ||
		!strings.Contains(m.Blocked.Error(), "重新读取") {
		t.Errorf("登记不可读必须进入受限重读，错误 %v，预览 %+v", m.Blocked, m.Preview)
	}
	if !bytes.Equal(prior, readFile(t, saved)) || !bytes.Equal(prior, readFile(t, plan.MigrationPath)) {
		t.Fatal("发生读取失败后，旧登记和迁移留存应继续可用")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(saved, file); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	a.ConfirmInstall(plan.ID)
	m = a.Model()
	if m.Blocked != nil || m.Preview != nil || m.Records.SchemaVersion != 2 || !bytes.Equal(prior, readFile(t, file)) {
		t.Fatal("重读须回到列表并废弃之前的安装确认", m.Blocked, m.Preview, m.Records)
	}
	for _, path := range []string{filepath.Join(l.Home, ".codex"), filepath.Join(support(l), "remembered-source-hosts.json")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("恢复过程中出现安装写入", path, err)
		}
	}
	t.Log("登记恢复后重回列表，原确认未重放，宿主与偏好零写")
}
