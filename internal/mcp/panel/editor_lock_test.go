//go:build darwin || linux

package panel_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestLockedSaveKeepsDraftWithOtherWindowPending(t *testing.T) {
	u := newRouteUI(t, false)
	add := func(name string) (mcp.Snapshot, error) {
		return u.lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{
			Input:    definition.FormInput{Name: name, CommandLine: "echo hi"},
			Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}},
		}})
	}
	testkit.Write(t, filepath.Join(u.loc.Home, ".claude.json"), `{"mcpServers":{"taken":{"command":"local"}}}`)
	if _, err := add("demo"); err != nil {
		t.Fatal(err)
	}
	u.ctrl.Reload()
	waitEditReady(t, u.view, "编辑 demo")
	u.click("编辑 demo")
	u.click("名称")
	u.view.Key(ui.Cmd, ui.KeyA)
	u.view.Type("draft")
	if snap, err := add("taken"); err == nil || snap.Pending == nil {
		t.Fatal("另一窗口未产生待办", err)
	}
	lock, err := os.OpenFile(filepath.Join(u.loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	u.click("保存")
	waitEditorIdle(t, u.view, "无法独占写入 MCP 资源库。")
	if field, ok := u.view.AccessByRole(ui.RoleTextField, "名称"); !ok || field.Value != "draft" {
		t.Fatal("另一窗口的待办导致当前草稿丢失")
	}
}
