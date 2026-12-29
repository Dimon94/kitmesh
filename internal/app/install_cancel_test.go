package app_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// 登记已提交、安装被取消：重开后能看到未安装的已登记技能，并可从保留行重新安装。
func TestReopenAfterCanceledInstall(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	dir := filepath.Join(l.Home, "local", "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("alpha"))
	o, err := discovery.OriginalAt(p.CanonicalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	targets := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	item := p.Registration{Original: o, Install: &p.FirstInstall{Root: o.Path, ID: p.SkillID{Source: p.SourceKey(o.Path)}, Slug: "alpha", Targets: targets}}
	reg := registry.New(l)
	records, err := reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	scan := discovery.ScanProjects(l.Home, records.ProjectRoots).WithPersonal(discovery.Scan(discovery.Roots(l.Home), records.Originals))
	proj := projection.New(l, "")
	impact, err := proj.PreviewInstallation([]p.Registration{item}, identity.Resolve(scan, records, p.LocalEvidence{}), records)
	if err != nil {
		t.Fatal(err)
	}
	if records, err = reg.Commit(registry.RegisterOriginals([]p.Registration{item})); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := proj.InstallContext(ctx, impact, records)[0]; app.Installed(r) {
		t.Fatal("取消后仍安装", r)
	}
	entry := filepath.Join(l.Home, ".codex/skills/alpha")
	if _, err := os.Lstat(entry); !os.IsNotExist(err) {
		t.Fatal("取消后写入入口", err)
	}

	a := app.Open(l)
	m := a.Model()
	if len(m.Records.Originals) != 1 || len(m.Catalog.Installations) != 0 {
		t.Fatal("重开未显示未完成状态", m.Records, m.Catalog.Installations)
	}
	a.SelectScope(app.Projects)
	a.Search("说明 alpha")
	row := a.Model().Library.Groups[0].Rows[0]
	a.PreviewRetained(row.RowID, row.Dir)
	a.ConfirmInstall(review(t, a, targets).ID)
	if v := a.Model().Preview; v.Err != nil || v.Result == nil || len(v.Result.Readbacks) != 1 || !app.Installed(v.Result.Readbacks[0]) {
		t.Fatal("重新安装失败", v)
	}
	if _, err := os.Lstat(entry); err != nil {
		t.Fatal(err)
	}
	t.Log("取消后重开可见未安装登记，重新安装完成", entry, len(m.Records.Claims))
}
