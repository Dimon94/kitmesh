package app

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestProjectQueueCarriesVerifiedConfigWithoutRegistryWrite(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	root := filepath.Join(l.Home, "Atlas")
	workspace := p.CanonicalPath(root)
	alpha, beta := filepath.Join(root, ".agents/skills/alpha"), filepath.Join(root, ".agents/skills/beta")
	for _, dir := range []string{alpha, beta} {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+filepath.Base(dir)+"\ndescription: 项目样本\n---\n")
	}
	testkit.Write(t, filepath.Join(l.Home, ".codex/config.toml"), fmt.Sprintf("[[skills.config]]\npath = %q\nenabled = false\n", filepath.Join(alpha, "SKILL.md")))
	a := Open(l)
	if err := a.AddProject(root); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	a.exposureTail = &exposureBatch{done: start, records: a.Model().Records}
	posted := make(chan func(), 2)
	a.post = func(publish func()) { posted <- publish }
	confirm := func(dir string, level p.ExposureLevel) {
		t.Helper()
		c := a.PreviewExposurePlan(filepath.Base(dir), []p.Selection{{
			Location: p.Location{Workspace: workspace, Dir: p.CanonicalPath(dir)}, Host: p.Codex, Level: level,
		}})
		if c.ID == 0 {
			t.Fatal(c.Err)
		}
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatal(err)
		}
	}
	defer a.TerminateInFlight()
	release := sync.OnceFunc(func() { close(start) })
	defer release()
	confirm(alpha, p.Direct)
	confirm(beta, p.Disabled)
	release()

	for _, want := range []string{"alpha", "beta"} {
		select {
		case publish := <-posted:
			publish()
		case <-time.After(5 * time.Second):
			t.Fatal("队列未到达发布点")
		}
		report := a.Model().ExposureReport
		if report == nil || report.Origin != want || report.Err != nil {
			t.Errorf("%s 应成功并承接已核实的配置：%+v", want, report)
		}
	}
	m := a.Model()
	claims := m.Records.ProjectClaims
	if len(claims) != 1 || claims[0].Path != p.CanonicalPath(beta) || claims[0].Level != p.Disabled {
		t.Fatalf("登记应仅保留 beta 的停用例外：%+v", claims)
	}
	if u, ok := m.ProjectUse(workspace, p.CanonicalPath(alpha), p.Codex); !ok || u.Level != p.Direct || u.Registered != p.Unselected {
		t.Fatalf("alpha 应恢复默认常驻：%+v", u)
	}
}
