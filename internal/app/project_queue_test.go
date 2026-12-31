package app

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func awaitProjectPost(t *testing.T, posted <-chan func()) func() {
	t.Helper()
	select {
	case publish := <-posted:
		return publish
	case <-time.After(5 * time.Second):
		t.Fatal("未收到项目后台结果")
		return nil
	}
}

func TestProjectPreviewPostsCurrentSelection(t *testing.T) {
	for _, host := range []p.Host{p.Pi, p.Codex} {
		t.Run(string(host), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, string(host))
			root := filepath.Join(l.Home, "Atlas")
			dir := filepath.Join(root, ".agents/skills/beta")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: beta\ndescription: 项目样本\n---\n")
			a := Open(l)
			if err := a.AddProject(root); err != nil {
				t.Fatal(err)
			}
			posted := make(chan func(), 4)
			a.post = func(publish func()) { posted <- publish }
			defer a.TerminateInFlight()
			scope := p.SurfaceScope{Workspace: p.CanonicalPath(root), Host: host}
			target := projection.ProjectTarget{SurfaceScope: scope, Dir: p.CanonicalPath(dir)}
			sel := p.Selection{Location: p.Location{Workspace: scope.Workspace, Dir: target.Dir}, Host: host, Level: p.Disabled}
			preview := func() *ExposureConfirm { return a.PreviewExposurePlan("beta", []p.Selection{sel}) }

			lock := &a.codexReplaceMu
			if host == p.Pi {
				lock = &a.piReplaceMu
			}
			lock.Lock()
			unlock := sync.OnceFunc(lock.Unlock)
			defer unlock()
			opened := make(chan *ExposureConfirm, 1)
			go func() { opened <- preview() }()
			var loading *ExposureConfirm
			select {
			case loading = <-opened:
			case <-time.After(5 * time.Second):
				t.Fatal("项目配置读取阻塞预览入口")
			}
			if !loading.Reading || loading.ID != 0 || len(loading.ProjectUses) != 0 || a.Model().ExposurePreview != loading {
				t.Fatalf("后台读取期间应显示待处理预览：%+v", loading)
			}
			if err := a.ConfirmExposurePlan(loading.ID); err != nil || len(a.Model().PendingExposure) != 0 || a.Model().ExposurePreview != loading {
				t.Fatalf("后台读取期间不能确认：%v", err)
			}
			unlock()
			publish := awaitProjectPost(t, posted)
			if a.Model().ExposurePreview != loading {
				t.Fatal("后台结果必须由事件循环发布")
			}
			publish()
			ready := a.Model().ExposurePreview
			if ready == nil || ready.Reading || ready.ID == 0 || ready.ProjectUses[target].Level != p.Direct {
				t.Fatalf("发布后应可确认并显示实际档位：%+v", ready)
			}

			t.Run("Cancel", func(t *testing.T) {
				preview()
				late := awaitProjectPost(t, posted)
				a.CancelPreview()
				late()
				if got := a.Model().ExposurePreview; got != nil {
					t.Fatalf("已取消的预览被迟到结果恢复：%+v", got)
				}
			})
			t.Run("Reselect", func(t *testing.T) {
				preview()
				late := awaitProjectPost(t, posted)
				sel.Level = p.Direct
				replacement := preview()
				late()
				if got := a.Model().ExposurePreview; got != replacement || !got.Reading {
					t.Fatalf("迟到结果覆盖了同一行的新选择：%+v", got)
				}
				awaitProjectPost(t, posted)()
				if got := a.Model().ExposurePreview; got.Reading || got.ID == 0 || got.Items[0].Level != p.Direct {
					t.Fatalf("新选择没有进入可确认状态：%+v", got)
				}
			})
			t.Run("Rescan", func(t *testing.T) {
				preview()
				late := awaitProjectPost(t, posted)
				a.Rescan()
				awaitProjectPost(t, posted)()
				late()
				if m := a.Model(); m.Loading || m.ExposurePreview != nil {
					t.Fatalf("扫描完成后迟到结果恢复了旧预览：%+v", m.ExposurePreview)
				}
			})
		})
	}
}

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
		a.PreviewExposurePlan(filepath.Base(dir), []p.Selection{{
			Location: p.Location{Workspace: workspace, Dir: p.CanonicalPath(dir)}, Host: p.Codex, Level: level,
		}})
		awaitProjectPost(t, posted)()
		c := a.Model().ExposurePreview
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
		awaitProjectPost(t, posted)()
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

func TestProjectQueueCarriesBothHostSnapshots(t *testing.T) {
	for _, background := range []bool{false, true} {
		mode := "Synchronous"
		if background {
			mode = "Background"
		}
		t.Run(mode, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "pi")
			root := filepath.Join(l.Home, "Atlas")
			dirs := []string{filepath.Join(root, ".agents/skills/alpha"), filepath.Join(root, ".agents/skills/beta")}
			for _, dir := range dirs {
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+filepath.Base(dir)+"\ndescription: 项目样本\n---\n")
			}
			a := Open(l)
			if err := a.AddProject(root); err != nil {
				t.Fatal(err)
			}
			posted := make(chan func(), 2)
			release := func() {}
			if background {
				start := make(chan struct{})
				a.exposureTail = &exposureBatch{done: start, records: a.Model().Records}
				a.post = func(publish func()) { posted <- publish }
				release = sync.OnceFunc(func() { close(start) })
				defer a.TerminateInFlight()
				defer release()
			}
			reportFor := func(dir string) {
				t.Helper()
				report := a.Model().ExposureReport
				if report == nil || report.Origin != filepath.Base(dir) || report.Err != nil || len(report.Outcomes) != 2 {
					t.Fatalf("%s 的两个宿主都应写入成功：%+v", dir, report)
				}
			}
			for _, dir := range dirs {
				loc := p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)}
				a.PreviewExposurePlan(filepath.Base(dir), []p.Selection{
					{Location: loc, Host: p.Codex, Level: p.Disabled},
					{Location: loc, Host: p.Pi, Level: p.Disabled},
				})
				if background {
					awaitProjectPost(t, posted)()
				}
				c := a.Model().ExposurePreview
				if c == nil || c.ID == 0 {
					t.Fatalf("缺少项目确认：%+v", c)
				}
				if err := a.ConfirmExposurePlan(c.ID); err != nil {
					t.Fatal(err)
				}
				if !background {
					reportFor(dir)
				}
			}
			if background {
				release()
				for _, dir := range dirs {
					awaitProjectPost(t, posted)()
					reportFor(dir)
				}
			}
			m := a.Model()
			for _, dir := range dirs {
				for _, host := range []p.Host{p.Pi, p.Codex} {
					use, ok := m.ProjectUse(p.CanonicalPath(root), p.CanonicalPath(dir), host)
					if !ok || use.Registered != p.Disabled || use.Level != p.Disabled {
						t.Errorf("%s · %s 的配置和登记都应已停用：%+v", dir, host, use)
					}
				}
			}
		})
	}
}
