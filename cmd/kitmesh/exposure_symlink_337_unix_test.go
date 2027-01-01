//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

const linkedRootAlert337 = "个人技能目录为符号链接"

func TestExposure337StopWithLinkedRoot(t *testing.T) {
	l, a, root := linkedRootFixture337(t)
	realRoot := root + ".real"
	before := registryBytes(t, l)
	w := openSurfaceWindow(t, a, l)
	w.click("alpha · Codex")
	if plan := a.Model().ExposurePreview; plan == nil || plan.Err != nil || plan.ID == 0 {
		t.Fatalf("缺少可确认的停用预览：%+v", plan)
	}

	requireExposure337(t, os.Rename(root, realRoot))
	requireExposure337(t, os.Symlink(realRoot, root))
	entry := filepath.Join(realRoot, "alpha")
	original := treeDigests(t, entry)
	w.click("确认停用")
	plan := a.Model().ExposurePreview
	if plan == nil || !plan.Stale || plan.ID != 0 || !w.view.HasText("此位置不是实际目录") || !w.view.HasText(root) {
		t.Errorf("确认未按技能目录问题阻断：%v", w.view.Texts())
	}
	if !bytes.Equal(before, registryBytes(t, l)) {
		t.Error("阻断停用时改写了登记")
	}
	assertLinkedEntry337(t, l, root, realRoot, original)
	t.Log("停用确认失效，登记字节、入口文件与资源链接目标均保留")

	requireExposure337(t, os.Remove(root))
	requireExposure337(t, os.Rename(realRoot, root))
	w.click("重新检查", "确认停用")
	assertStopped337(t, l, root)
	t.Log("恢复实际目录并重新确认后，重开登记为停用，磁盘无入口")
}

func TestExposure337ReopenWithLinkedEntryAfterStop(t *testing.T) {
	l, a, root := linkedRootFixture337(t)
	realRoot := root + ".real"
	requireExposure337(t, os.Rename(root, realRoot))
	stopAlpha(t, a, p.Codex)
	saved := registryBytes(t, l)
	requireExposure337(t, os.Symlink(realRoot, root))
	original := treeDigests(t, filepath.Join(realRoot, "alpha"))

	reopened := openSurfaceWindow(t, app.Open(l), l)
	if _, ok := reopened.view.AccessNamed("alpha 档位 停用"); !ok {
		t.Fatalf("重开列表未显示停用登记：%v", reopened.view.Texts())
	}
	if !reopened.view.HasExactText(linkedRootAlert337) || !reopened.view.HasText("登记可能与实际入口不一致") || !reopened.view.HasText(root) {
		t.Errorf("重开主窗未披露符号链接目录及入口不一致风险：%v", reopened.view.Texts())
	}
	reopened.open("alpha")
	reopened.pick(p.Codex)
	reopened.expect([]string{"已在 Codex 停用，但仍可读到这个技能", filepath.Join(root, "alpha"), hostprofile.RootNotDirectory},
		[]string{"入口已撤回"})
	assertLinkedEntry337(t, l, root, realRoot, original)
	if !bytes.Equal(saved, registryBytes(t, l)) {
		t.Fatal("重开或使用检查改写了停用登记")
	}
	reopened.click("关闭")
	if !reopened.view.HasExactText(linkedRootAlert337) {
		t.Fatal("关闭使用检查后主窗丢失目录告警")
	}
	t.Log("重开主窗告警，使用检查显示 Codex 仍可读到入口，登记字节和原入口都保留")

	requireExposure337(t, os.Remove(root))
	requireExposure337(t, os.Rename(realRoot, root))
	claims := reopened.a.Model().Records.Claims
	if len(claims) != 1 || claims[0].Host != p.Codex || claims[0].Level != p.Disabled {
		t.Fatalf("重开后的登记应为停用：%+v", claims)
	}
	retry := reopened.a.PreviewExit("337-retry", claims[0].ID, app.ExitStopHost, p.Codex)
	if retry.Err != nil || retry.ID == 0 {
		t.Fatalf("恢复实际目录后无法重试停用：%+v", retry)
	}
	requireExposure337(t, reopened.a.ConfirmExposurePlan(retry.ID))
	if !bytes.Equal(saved, registryBytes(t, l)) {
		t.Fatal("重试改写了已停用的登记")
	}
	assertStopped337(t, l, root)
	t.Log("恢复实际目录并重试撤回后，登记保持停用，磁盘无入口，重开告警消失")
}

func linkedRootFixture337(t *testing.T) (p.Locations, *app.App, string) {
	t.Helper()
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	testkit.Write(t, filepath.Join(l.Home, "alpha", "example.txt"), "合成资源\n")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	return l, a, filepath.Join(l.Home, ".codex", "skills")
}

func assertLinkedEntry337(t *testing.T, l p.Locations, root, realRoot string, before map[string]string) {
	t.Helper()
	target, err := os.Readlink(root)
	requireExposure337(t, err)
	if target != realRoot {
		t.Fatalf("技能目录链接目标已变化：%q，预期 %q", target, realRoot)
	}
	entry := filepath.Join(realRoot, "alpha")
	target, err = os.Readlink(filepath.Join(entry, "example.txt"))
	requireExposure337(t, err)
	if target != filepath.Join(l.Home, "alpha", "example.txt") {
		t.Fatalf("入口资源的链接目标已变化：%q", target)
	}
	assertSameDigests(t, "受管入口", before, treeDigests(t, entry))
}

func assertStopped337(t *testing.T, l p.Locations, root string) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(root, "alpha")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("停用后受管入口仍在或读回失败：%v", err)
	}
	w := openSurfaceWindow(t, app.Open(l), l)
	if w.view.HasExactText(linkedRootAlert337) {
		t.Fatalf("入口撤回后仍有目录告警：%v", w.view.Texts())
	}
	w.open("alpha")
	w.pick(p.Codex)
	w.clean("Codex")
}

func requireExposure337(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
