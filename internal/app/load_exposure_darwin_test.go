package app_test

import (
	"bytes"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func TestLoadExposureS25RefreshesAfterIndexCutWithFailedRetirement(t *testing.T) {
	l, _, sk, o, table := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
	a := app.Open(l)
	sel := batch2Selection(t, a, sk.ID, o.Path, p.Codex, p.Direct)
	plan := planScopedIndex(t, a, []p.Selection{sel}, 1)
	if !bytes.Contains(readFile(t, table), []byte(filepath.Join(plan.Impact.Targets[0].Path, "SKILL.md"))) {
		t.Fatal("索引表应包含待撤行")
	}
	name, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(table)
	for _, entry := range []struct{ path, permission string }{
		{filepath.Dir(dir), "delete_child"},
		{dir, "delete"},
	} {
		acl := name.Username + " deny " + entry.permission
		if out, err := exec.Command("/bin/chmod", "+a", acl, entry.path).CombinedOutput(); err != nil {
			t.Fatalf("设置合成撤回边界：%v %s", err, out)
		}
		t.Cleanup(func() {
			if out, err := exec.Command("/bin/chmod", "-a", acl, entry.path).CombinedOutput(); err != nil {
				t.Errorf("清理合成撤回边界：%v %s", err, out)
			}
		})
	}
	before := readFile(t, usageHistoryPath(l))
	prior := a.Model().Load
	err = a.ConfirmExposurePlan(plan.ID)
	report := a.Model().ExposureReport
	if err == nil || !strings.Contains(err.Error(), dir) || report == nil || len(report.Outcomes) != 1 ||
		report.Outcomes[0].Readback.Index != p.VerificationFailed {
		t.Fatalf("需要索引行已撤但目录退场失败：%v %+v", err, report)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("索引目录应已清空且仍在：%v %v", entries, err)
	}
	if a.Model().Load == prior || !bytes.Equal(before, readFile(t, usageHistoryPath(l))) ||
		len(readUsageHistory(t, loadreport.NewHistory(l))) != 1 {
		t.Fatal("部分写入应刷新报表，保留未经核实的宿主用法")
	}
}
