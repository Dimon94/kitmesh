package panel

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestConcurrentLogo(t *testing.T) {
	var decodes atomic.Int32
	cache := logoCache{decode: func(name string, off, negative bool) *ui.Bitmap {
		decodes.Add(1)
		return decodeLogo(name, off, negative)
	}}
	start := make(chan struct{})
	results := make(chan *ui.Bitmap, 16)
	for range cap(results) {
		go func() { <-start; results <- cache.load("codex@2x", true, true) }()
	}
	close(start)
	first := <-results
	for range cap(results) - 1 {
		if b := <-results; b == nil || b != first {
			t.Error("同键并发解码产生多个位图")
		}
	}
	if decodes.Load() != 1 {
		t.Fatalf("并发解码 %d 次", decodes.Load())
	}
}

type delayedPanel struct {
	mcp.Panel
	after     uimotion.AfterFunc
	discovery mcp.Discovery
	sourceLib mcp.SourceLibrary
	delay     time.Duration
	mu        sync.Mutex
	writes    []string
	fail      bool
	read      func() (mcp.Snapshot, error)
}

func (p *delayedPanel) Reload() (mcp.Snapshot, error) {
	if p.read != nil {
		return p.read()
	}
	return p.Panel.Reload()
}

func (p *delayedPanel) Submit(a mcp.Action) (mcp.Snapshot, error) {
	p.mu.Lock()
	p.writes = append(p.writes, a.Change.ServerID)
	p.mu.Unlock()
	time.Sleep(p.delay)
	if p.fail {
		return mcp.Snapshot{}, &mcp.Failure{Reason: "写入失败。", Remedy: "请重新核对。"}
	}
	return p.Panel.Submit(a)
}

func (p *delayedPanel) order() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.writes)
}

func fixture(t *testing.T) *delayedPanel {
	loc := testkit.New(t)
	lib := library.New(loc, projection.New(loc))
	for _, name := range []string{"alpha", "beta"} {
		if _, err := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: name, CommandLine: "echo"}}}); err != nil {
			t.Fatal(err)
		}
	}
	return &delayedPanel{Panel: New(lib)}
}

func mounted(api *delayedPanel, ctrl *Controller, visible *ui.Signal[bool]) *ui.Tester {
	return ui.NewTester(func() {
		ui.Show(visible.Get, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				v := &screen{api: api, after: api.after, ctrl: ctrl, uiCtx: ui.Current(), discovery: api.discovery, sourceLib: api.sourceLib}
				v.mount(true)
			})
		}, func() { ui.Text("其他页面") })
	}, 860, 900)
}

func frame(view *ui.Tester) {
	synctest.Wait()
	view.Frame()
}

func click(t *testing.T, view *ui.Tester, label string) {
	t.Helper()
	if err := view.Click(label); err != nil {
		t.Fatal(err)
	}
}

func TestWriteQueue(t *testing.T) {
	for _, delay := range []time.Duration{0, 100 * time.Millisecond, 500 * time.Millisecond, 3 * time.Second} {
		t.Run(delay.String(), func(t *testing.T) {
			api := fixture(t)
			api.delay = delay
			synctest.Test(t, func(t *testing.T) {
				ctrl := NewController()
				visible := ui.NewSignal(true)
				view := mounted(api, ctrl, visible)
				defer view.Close()
				frame(view)
				before, err := api.Reload()
				if err != nil {
					t.Fatal(err)
				}
				const first = "分配给 Claude Code · alpha"
				const second = "分配给 Claude Code · beta"
				start := time.Now()
				click(t, view, first)
				if delay > 0 {
					click(t, view, first)
					click(t, view, "分配给 Codex · alpha")
				}
				click(t, view, second)
				ctrl.Leave()
				ctrl.Query.Set("beta")
				frame(view)
				if view.HasText("编辑 alpha") || !view.HasText("编辑 beta") || time.Since(start) > 0 {
					t.Fatal("写入阻塞搜索")
				}
				if delay > 0 && (view.Checked(second) || len(api.order()) != 1) {
					t.Fatal("写入提前显示成功或并行执行")
				}
				time.Sleep(2 * delay)
				frame(view)
				if !slices.Equal(api.order(), []string{before.Entries[0].Server.ID, before.Entries[1].Server.ID}) {
					t.Fatal("重复提交或顺序错误")
				}
				after, err := api.Reload()
				if err != nil || !view.Checked(second) || ctrl.Query.Peek() != "beta" {
					t.Fatal("切页后写入未收敛")
				}
				for _, e := range after.Entries {
					if e.Hosts[personal.Claude].State != mcp.Managed || len(e.Server.Assignments) != 1 {
						t.Fatal("个人入口与分配不符")
					}
				}
			})
		})
	}
}

func TestLateReloadAndUnmount(t *testing.T) {
	api := fixture(t)
	disk, err := api.Reload()
	if err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	api.read = func() (mcp.Snapshot, error) {
		switch reads.Add(1) {
		case 2, 4:
			time.Sleep(500 * time.Millisecond)
			return mcp.Snapshot{}, nil
		case 3:
			return mcp.Snapshot{Entries: disk.Entries[1:]}, nil
		}
		return disk, nil
	}
	synctest.Test(t, func(t *testing.T) {
		ctrl := NewController()
		visible := ui.NewSignal(true)
		view := mounted(api, ctrl, visible)
		defer view.Close()
		frame(view)
		start := time.Now()
		ctrl.Reload()
		frame(view)
		click(t, view, "分配给 Claude Code · beta")
		ctrl.Query.Set("beta")
		frame(view)
		if !view.HasText("编辑 beta") || view.HasText("编辑 alpha") || len(api.order()) != 0 || time.Since(start) > 0 {
			t.Fatal("刷新期间旧列表、输入或写入守卫失效")
		}
		ctrl.Reload()
		frame(view)
		time.Sleep(500 * time.Millisecond)
		frame(view)
		if ctrl.Count.Peek() != 1 || !view.HasText("编辑 beta") || ctrl.Query.Peek() != "beta" {
			t.Fatal("迟到刷新覆盖了新结果或搜索词")
		}
		ctrl.Reload()
		frame(view)
		visible.Set(false)
		view.Frame()
		time.Sleep(500 * time.Millisecond)
		frame(view)
		if ctrl.Count.Peek() != 1 || !view.HasText("其他页面") {
			t.Fatal("卸载后仍发布刷新结果")
		}
	})
}

func TestFailedWriteKeepsInput(t *testing.T) {
	api := fixture(t)
	api.delay = 500 * time.Millisecond
	api.fail = true
	synctest.Test(t, func(t *testing.T) {
		ctrl := NewController()
		view := mounted(api, ctrl, ui.NewSignal(true))
		defer view.Close()
		frame(view)
		click(t, view, "编辑 alpha")
		click(t, view, "启用 alpha")
		frame(view)
		if !view.Checked("启用 alpha") {
			t.Fatal("提前显示暂停")
		}
		time.Sleep(api.delay)
		frame(view)
		if !view.Checked("启用 alpha") || !view.HasText("写入失败") {
			t.Fatal("暂停失败未读回")
		}
		for _, field := range []struct{ label, value string }{{"名称", "draft"}, {"命令", "echo hello"}, {"备注 · 只保存在资源库", "notes"}} {
			click(t, view, field.label)
			view.Key(ui.Cmd, ui.KeyA)
			view.Type(field.value)
		}
		click(t, view, "保存")
		click(t, view, "保存")
		time.Sleep(api.delay)
		frame(view)
		for label, want := range map[string]string{"名称": "draft", "命令": "echo hello", "备注 · 只保存在资源库": "notes"} {
			if f, ok := view.AccessByRole(ui.RoleTextField, label); !ok || f.Value != want {
				t.Fatalf("%s 输入丢失", label)
			}
		}
		click(t, view, "JSON")
		const raw = "单台服务器配置"
		f, ok := view.AccessByRole(ui.RoleTextField, raw)
		if !ok || f.Value == "" {
			t.Fatal("缺少 JSON")
		}
		click(t, view, "保存")
		time.Sleep(api.delay)
		frame(view)
		if got, ok := view.AccessByRole(ui.RoleTextField, raw); !ok || got.Value != f.Value || !view.HasText("写入失败") || len(api.order()) != 3 {
			t.Fatal("保存失败丢失 JSON 或重复提交")
		}
		click(t, view, "取消")
		if ctrl.Count.Peek() != 2 || !view.HasText("编辑 alpha") || view.HasText("编辑 draft") {
			t.Fatal("未从磁盘恢复登记")
		}
	})
}

type delayedSources struct {
	calls atomic.Int32
}

func (d *delayedSources) Sources(mcp.PersonalScope) mcp.Report {
	time.Sleep(100 * time.Millisecond)
	return mcp.Report{Rows: []mcp.SourceRow{{Name: "sample", Selection: "source", Capability: mcp.Importable}}}
}

func (d *delayedSources) Confirm(id mcp.SelectionID) (mcp.ConfirmedGroup, error) {
	return mcp.ConfirmedGroup{Selection: id}, nil
}

func (d *delayedSources) Import(mcp.ConfirmedGroup) (mcp.ImportResult, error) {
	d.calls.Add(1)
	time.Sleep(500 * time.Millisecond)
	return mcp.ImportResult{Status: mcp.Rejected}, &mcp.Failure{Reason: "来源已变化。", Remedy: "请重新扫描。"}
}

func TestAsyncImport(t *testing.T) {
	api := fixture(t)
	sources := &delayedSources{}
	api.discovery, api.sourceLib = sources, sources
	synctest.Test(t, func(t *testing.T) {
		ctrl := NewController()
		view := mounted(api, ctrl, ui.NewSignal(true))
		defer view.Close()
		frame(view)
		ctrl.OpenCreate()
		view.Frame()
		start := time.Now()
		click(t, view, "从已有配置导入")
		frame(view)
		if time.Since(start) != 0 || view.HasText("sample") {
			t.Fatal("首次扫描阻塞界面")
		}
		time.Sleep(100 * time.Millisecond)
		frame(view)
		start = time.Now()
		click(t, view, "导入")
		click(t, view, "导入")
		frame(view)
		if time.Since(start) != 0 || view.HasText("来源已变化") {
			t.Fatal("导入阻塞界面")
		}
		time.Sleep(500 * time.Millisecond)
		frame(view)
		if sources.calls.Load() != 1 || !view.HasText("来源已变化") || ctrl.Count.Peek() != 2 {
			t.Fatal("重复导入或失败未保留原登记")
		}
		click(t, view, "返回表单")
		time.Sleep(100 * time.Millisecond)
		frame(view)
		if view.HasText("sample") || !view.HasText("新的 MCP 服务器") {
			t.Fatal("迟到扫描更新了已关闭的窗口")
		}
	})
}

func TestRemountDuringWrite(t *testing.T) {
	for _, fail := range []bool{false, true} {
		api := fixture(t)
		api.fail = fail
		api.delay = 500 * time.Millisecond
		synctest.Test(t, func(t *testing.T) {
			ctrl := NewController()
			visible := ui.NewSignal(true)
			view := mounted(api, ctrl, visible)
			defer view.Close()
			frame(view)
			const label = "分配给 Claude Code · alpha"
			click(t, view, label)
			frame(view)
			ctrl.Leave()
			visible.Set(false)
			view.Frame()
			visible.Set(true)
			view.Frame()
			frame(view)
			time.Sleep(api.delay)
			frame(view)
			disk, err := api.Reload()
			if err != nil || (disk.Entries[0].Hosts[personal.Claude].State == mcp.Managed) == fail || view.Checked(label) == fail || view.HasText("写入失败") != fail {
				t.Fatal("重新挂载遗漏切页前的写入")
			}
		})
	}
}
