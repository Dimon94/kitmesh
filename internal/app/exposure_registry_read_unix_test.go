//go:build unix

package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestPersonalExecutionKeepsUnreadableRegistryUnknownForBothHosts(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受文件读取权限限制")
	}
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude")
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 合成技能\n---\n# alpha\n")
	a := Open(l)
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed})
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()
	m := a.Model()
	if len(m.Catalog.Skills) != 1 || len(m.Records.Originals) != 1 {
		t.Fatal("合成安装未完成")
	}
	skill, original := m.Catalog.Skills[0], m.Records.Originals[0]
	var items []p.Selection
	for _, host := range []p.Host{p.Codex, p.Claude} {
		items = append(items, p.Selection{
			Location: p.Location{RowID: skill.RowID, Dir: skill.Dir, DirectoryID: skill.DirectoryID},
			ID:       skill.ID, Original: original, Host: host, Level: p.Direct,
		})
	}
	plan := a.PreviewExposurePlan("alpha", items)
	if plan == nil || plan.ID == 0 || len(plan.Impact.Targets) != 2 || plan.Err != nil {
		t.Fatalf("应有两处待改档位置：%+v", plan)
	}
	path := registryFilePath(l)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	verify := registry.New(l)
	if _, err := verify.Load(); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("合成登记未触发读取权限错误：%v", err)
	}
	results, withdrew, _ := a.applyPersonalTargets(context.Background(), plan.Impact, plan.exits, m.Records)
	if len(results) != 2 || withdrew {
		t.Fatalf("登记无法核对时执行了撤回，或漏报宿主：%+v", results)
	}
	for _, r := range results {
		if !r.RegistryUnknown || r.ClaimSaved || len(r.Issues) != 1 ||
			r.Issues[0].Path != path || !strings.Contains(r.Issues[0].RawErr, path) ||
			!strings.Contains(r.Issues[0].RawErr, "permission denied") {
			t.Errorf("%s 未保留未知状态和读取权限原文：%+v", r.Target.Claim.Host, r.Issues)
		}
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("读取失败改动了登记：%v", err)
	}
	a.RecheckExposure()
	retry := a.PreviewExposurePlan("alpha", items)
	if retry == nil || retry.ID == 0 {
		t.Fatalf("重新读取后未恢复确认：%+v", retry)
	}
	if err := a.ConfirmExposurePlan(retry.ID); err != nil {
		t.Fatal(err)
	}
}
