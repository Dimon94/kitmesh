//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestExposure337StopWithLinkedRoot(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	root := filepath.Join(l.Home, ".codex", "skills")
	realRoot := root + ".real"
	entry := filepath.Join(root, "alpha")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := os.Stat(filepath.Join(entry, "SKILL.md"))
	must(err)
	source := filepath.Join(l.Home, "alpha", "SKILL.md")
	sourceBefore, err := os.ReadFile(source)
	must(err)

	w := openSurfaceWindow(t, a, l)
	w.click("alpha · Codex")
	if plan := a.Model().ExposurePreview; plan == nil || plan.Err != nil || plan.ID == 0 {
		t.Fatalf("缺少可确认的停用预览：%+v", plan)
	}
	must(os.Rename(root, realRoot))
	must(os.Symlink(realRoot, root))
	w.click("确认停用")
	report := a.Model().ExposureReport
	if report == nil || report.Err == nil || report.Exit == nil || report.Exit.Stage != app.ExitReadback ||
		!slices.ContainsFunc(report.Exit.Items, func(item app.ExitItem) bool {
			return item.Status == app.ExitRemoved && item.Kind == app.ExitEntry && item.Host == p.Codex && item.Path == entry
		}) {
		t.Fatalf("应先撤回受管入口，随后报告读回失败：%+v", report)
	}
	rejected := strings.Join(w.view.Texts(), "\n")
	if !strings.Contains(rejected, "读回核实未完成") ||
		!strings.Contains(rejected, "此位置不是实际目录") || !w.view.HasExactText(root) {
		t.Fatalf("确认未指出技能目录变为符号链接：%s", rejected)
	}
	target, err := os.Readlink(root)
	must(err)
	if target != realRoot {
		t.Fatalf("技能目录链接目标已变化：%q，预期 %q", target, realRoot)
	}
	if _, err := os.Lstat(filepath.Join(target, "alpha")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("读回失败时链接目标内的受管入口应已撤回：%v", err)
	}
	sourceAfter, err := os.ReadFile(source)
	must(err)
	if !bytes.Equal(sourceBefore, sourceAfter) {
		t.Fatal("停用改动了技能原件")
	}
	t.Log("确认后读回报错；技能目录链接目标未变，目标目录中的受管入口已撤回，技能原件字节不变")

	reopened := openSurfaceWindow(t, app.Open(l), l)
	claims := reopened.a.Model().Records.Claims
	if len(claims) != 1 || claims[0].Host != p.Codex || claims[0].Level != p.Disabled {
		t.Fatalf("重开后的登记未停用 Codex：%+v", claims)
	}
	if _, ok := reopened.view.AccessNamed("alpha 档位 停用"); !ok {
		t.Fatalf("重开列表未显示停用：%v", reopened.view.Texts())
	}
	reopened.open("alpha")
	reopened.pick(p.Codex)
	reopened.expect([]string{"已在 Codex 停用，但部分位置无法确认", "Codex 受限", root, hostprofile.RootNotDirectory},
		[]string{"入口已撤回"})
	t.Log("重开：登记和列表均为停用，使用检查提示部分位置无法确认、Codex 受限，并指出技能目录")

	savedRegistry := registryBytes(t, l)
	must(os.Remove(root))
	must(os.Rename(realRoot, root))
	reopened.click("重查")
	if _, err := os.Lstat(entry); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("恢复目录后受管入口仍在或读回失败：%v", err)
	}
	if !bytes.Equal(savedRegistry, registryBytes(t, l)) {
		t.Fatal("使用检查重查改写了停用登记")
	}
	reopened.clean("Codex")
	t.Log("恢复实际目录后只需重查；登记仍为停用、磁盘无入口，使用检查确认入口已撤回")
}
