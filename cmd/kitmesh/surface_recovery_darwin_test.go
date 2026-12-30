package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestSurfaceHostRecoveryS2(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude", "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Claude: p.Direct, p.Codex: p.Direct})
	before := string(registryBytes(t, l))
	view := exposureView(a)
	defer view.Close()
	click := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if err := view.Click(label); err != nil {
				t.Fatal(err, view.Texts())
			}
			view.Frame()
		}
	}
	click("更多 alpha", "使用位置", "查看技术详情")
	change := func(key ui.Key) { click("选择 AI 宿主"); view.Key(0, key); view.Key(0, ui.KeyEnter); view.Frame() }
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Join(l.Home, ".claude/skills")
	cmd := filepath.Join(l.Home, "bin/claude")
	entry := filepath.Join(root, "alpha")
	saved := filepath.Join(l.Home, "saved")
	must(os.Rename(entry, saved))
	click("重查")
	if !strings.Contains(strings.Join(view.Texts(), " "), "受管入口缺少已确认产物") || !strings.Contains(strings.Join(view.Texts(), " "), entry) {
		t.Error("空目录没有显示缺少的入口及原因")
	}
	must(os.Rename(saved, entry))
	click("重查")
	if strings.Contains(strings.Join(view.Texts(), " "), "受管入口缺少已确认产物") {
		t.Error("恢复后仍显示缺件")
	}
	for _, tc := range []struct {
		name, path, reason string
		breakHost, restore func()
	}{
		{"空目录", root, "未检测到该宿主程序", func() { must(os.Rename(cmd, cmd+".off")); must(os.Rename(entry, saved)) }, func() { must(os.Rename(saved, entry)); must(os.Rename(cmd+".off", cmd)) }},
		{"程序失效", cmd, "没有执行权限", func() { must(os.Chmod(cmd, 0644)) }, func() { must(os.Chmod(cmd, 0755)) }},
		{"根不可写", root, "此目录无法写入", func() { must(os.Chmod(root, 0555)) }, func() { must(os.Chmod(root, 0755)) }},
		{"坏链接", root, "此位置需要实际目录", func() { must(os.Rename(root, root+".off")); must(os.Symlink(filepath.Join(l.Home, "gone"), root)) }, func() { must(os.Remove(root)); must(os.Rename(root+".off", root)) }},
	} {
		tc.breakHost()
		click("重查")
		text := strings.Join(view.Texts(), " ")
		b := a.Model().Inspection.Detail.Blocked
		if b == nil || b.Path != tc.path || !strings.Contains(b.Reason, tc.reason) {
			t.Errorf("%s 模型缺口 %+v", tc.name, b)
		}
		if !strings.Contains(text, tc.reason) || !view.HasExactText(tc.path) {
			t.Errorf("%s 未展示原因及路径", tc.name)
		}
		change(ui.KeyDown)
		if v := a.Model().Inspection; v.Report.Scope.Host != p.Codex || v.Detail.Host.Readback == nil || v.Detail.Host.Readback.Entry != p.Verified {
			t.Errorf("%s 影响健康宿主", tc.name)
		}
		change(ui.KeyUp)
		tc.restore()
		click("重查")
		v := a.Model().Inspection
		if v.Detail.Blocked != nil || v.Detail.Host.Readback == nil || v.Detail.Host.Readback.Entry != p.Verified || strings.Contains(strings.Join(view.Texts(), " "), tc.reason) {
			t.Errorf("%s 恢复后仍有旧问题", tc.name)
		}
	}
	if string(registryBytes(t, l)) != before {
		t.Fatal("重查改写了登记")
	}
}
