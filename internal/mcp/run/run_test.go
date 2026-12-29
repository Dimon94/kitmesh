package run_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// outcome 是假会话一次列举的结局：列举结果、关闭时返回的错误（可带清理凭据）。
type outcome struct {
	tools []transport.Tool
	err   error
	close error
}

// peers 在传输边界替身 transport.Open：按定义名为每项放行一次结局，并记录打开次数与峰值占用。
type peers struct {
	mu     sync.Mutex
	gates  map[string]chan outcome
	opens  map[string]int
	open   int
	peak   int
	opened chan string
}

func newPeers(names ...string) *peers {
	p := &peers{gates: map[string]chan outcome{}, opens: map[string]int{}, opened: make(chan string, 64)}
	for _, n := range names {
		p.gates[n] = make(chan outcome, 1)
	}
	return p
}

func (p *peers) Open(ctx context.Context, d definition.Definition, _ func(string) (string, bool)) (transport.Session, error) {
	p.mu.Lock()
	p.opens[d.Name]++
	p.open++
	p.peak = max(p.peak, p.open)
	p.mu.Unlock()
	p.opened <- d.Name
	return &session{p: p, gate: p.gates[d.Name]}, nil
}

type session struct {
	p     *peers
	gate  chan outcome
	close error
}

func (s *session) ListTools(ctx context.Context) ([]transport.Tool, error) {
	select {
	case o := <-s.gate:
		s.close = o.close
		return o.tools, o.err
	case <-ctx.Done():
		return nil, &transport.Failure{Stage: transport.StageList, Category: transport.Canceled}
	}
}

func (s *session) CallTool(context.Context, string, json.RawMessage) (transport.ToolResult, error) {
	panic("M05 只列举，不得调用工具")
}

func (s *session) Close() error {
	s.p.mu.Lock()
	s.p.open--
	s.p.mu.Unlock()
	return s.close
}

func (p *peers) count(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opens[name]
}

func (p *peers) total() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, c := range p.opens {
		n += c
	}
	return n
}

// waitOpened 等待恰好这些项被打开（顺序不限）。
func (p *peers) waitOpened(t *testing.T, names ...string) {
	t.Helper()
	want := map[string]bool{}
	for _, n := range names {
		want[n] = true
	}
	for range names {
		select {
		case n := <-p.opened:
			if !want[n] {
				t.Fatalf("意外打开 %s，期望 %v", n, names)
			}
			delete(want, n)
		case <-time.After(5 * time.Second):
			t.Fatalf("等待打开 %v 超时", want)
		}
	}
}

func (p *peers) noneOpened(t *testing.T) {
	t.Helper()
	select {
	case n := <-p.opened:
		t.Fatalf("不应补位，却打开了 %s", n)
	case <-time.After(50 * time.Millisecond):
	}
}

type library struct {
	mu       sync.Mutex
	snapshot mcp.Snapshot
	err      error
	reads    int
}

func (l *library) Read() (mcp.Snapshot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reads++
	return l.snapshot, l.err
}

func (l *library) Save(mcp.Change) (mcp.Snapshot, error)        { return l.Read() }
func (l *library) Resolve(mcp.Resolution) (mcp.Snapshot, error) { return l.Read() }

func (l *library) set(entries ...mcp.Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.snapshot = mcp.Snapshot{Entries: entries}
}

// entry 生成合成登记项；第二个参数控制总开关，第三个控制是否分配给宿主。
func entry(id string, enabled, assigned bool) mcp.Entry {
	hosts := map[mcp.AgentHost]struct{}{}
	if assigned {
		hosts["claude"] = struct{}{}
	}
	d := definition.Definition{Name: id, Link: definition.Stdio{Command: "synthetic-" + id}}
	return mcp.Entry{Version: 1, Server: mcp.LocalServer{ID: id, Definition: d, Enabled: enabled, Assignments: hosts}}
}

func targets(entries ...mcp.Entry) []run.Target {
	var ts []run.Target
	for _, e := range entries {
		ts = append(ts, run.Target{Server: e.Server, Version: e.Version})
	}
	return ts
}

func newRun(l *library, p *peers) *run.Run {
	return run.New(l.Read, p.Open, func(string) (string, bool) { return "", false })
}

func phases(r *run.Run) map[string]run.Phase {
	out := map[string]run.Phase{}
	for _, row := range r.Rows() {
		out[row.Target.Server.ID] = row.Phase
	}
	return out
}

// eventually 等行进入期望阶段；释放与补位在后台发生，界面只读快照。
func eventually(t *testing.T, r *run.Run, id string, phase run.Phase) run.Row {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, row := range r.Rows() {
			if row.Target.Server.ID == id && row.Phase == phase {
				return row
			}
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("%s 未进入 %s，当前 %v", id, phase, phases(r))
	return run.Row{}
}

func done(t *testing.T, r *run.Run) {
	t.Helper()
	select {
	case <-r.Done():
	case <-time.After(5 * time.Second):
		t.Fatalf("本轮未结束：%v", phases(r))
	}
}

func blocked() (*transport.Cleanup, chan struct{}) {
	released := make(chan struct{})
	return &transport.Cleanup{Resources: []string{transport.ResourceDirectory}, Released: released}, released
}

var listed = []transport.Tool{{Name: "search"}}

// TestM05RunStartRereadsScope 核对 R6：开始前重读资源库，读失败与范围变化各自拒绝，零打开且保留旧行。
func TestM05RunStartRereadsScope(t *testing.T) {
	a, b := entry("a", true, true), entry("b", true, true)
	cases := []struct {
		name  string
		shown run.Selection
		after func(*library)
		want  error
	}{
		{"读失败", run.Selection{All: true, Targets: targets(a, b)}, func(l *library) { l.err = errors.New("部分读取") }, run.ErrUnreadable},
		{"版本变化", run.Selection{Targets: targets(a)}, func(l *library) { c := a; c.Version = 2; l.set(c, b) }, run.ErrChanged},
		{"定义变化", run.Selection{Targets: targets(a)}, func(l *library) { c := entry("a", true, true); c.Server.Definition.Notes = "改"; l.set(c, b) }, run.ErrChanged},
		{"分配变化", run.Selection{Targets: targets(a)}, func(l *library) { l.set(entry("a", true, false), b) }, run.ErrChanged},
		{"已移除", run.Selection{Targets: targets(b)}, func(l *library) { l.set(a) }, run.ErrChanged},
		{"全部时新增", run.Selection{All: true, Targets: targets(a, b)}, func(l *library) { l.set(a, b, entry("c", true, true)) }, run.ErrChanged},
		{"全部时重排", run.Selection{All: true, Targets: targets(a, b)}, func(l *library) { l.set(b, a) }, run.ErrChanged},
		{"空库", run.Selection{All: true}, func(l *library) { l.set() }, run.ErrEmpty},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l := &library{}
			l.set(a, b)
			p := newPeers("a", "b")
			r := newRun(l, p)
			if err := r.Start(run.Selection{Targets: targets(a)}); err != nil {
				t.Fatal(err)
			}
			p.gates["a"] <- outcome{tools: listed}
			done(t, r)
			c.after(l)
			if err := r.Start(c.shown); !errors.Is(err, c.want) {
				t.Fatalf("Start = %v，期望 %v", err, c.want)
			}
			if p.total() != 1 {
				t.Fatalf("拒绝后仍打开了连接：%d", p.total())
			}
			select {
			case <-r.Done():
			default:
				t.Fatal("拒绝启动不应占用本轮")
			}
		})
	}
}

// TestM05RunThreeSlotsBackfill 核对 R1/R3（S5、S11）：全部按库序入队，三席并发，只有释放后才补一席，失败不阻断，受阻仍占名额。
func TestM05RunThreeSlotsBackfill(t *testing.T) {
	entries := []mcp.Entry{
		entry("a", true, true), entry("paused", false, true), entry("only", true, false),
		entry("d", true, true), entry("e", true, true), entry("f", true, true),
	}
	l := &library{}
	l.set(entries...)
	p := newPeers("a", "paused", "only", "d", "e", "f")
	r := newRun(l, p)
	if l.reads != 0 || p.total() != 0 {
		t.Fatal("构造 Run 不得读库或连接")
	}
	if err := r.Start(run.Selection{All: true, Targets: targets(entries...)}); err != nil {
		t.Fatal(err)
	}
	if l.reads != 1 {
		t.Fatalf("开始应重读资源库一次，实际 %d", l.reads)
	}
	if err := r.Start(run.Selection{All: true, Targets: targets(entries...)}); !errors.Is(err, run.ErrBusy) {
		t.Fatalf("重复启动 = %v，期望忙", err)
	}
	p.waitOpened(t, "a", "paused", "only")
	p.noneOpened(t)
	got := phases(r)
	for _, id := range []string{"d", "e", "f"} {
		if got[id] != run.Queued {
			t.Fatalf("%s = %s，期望排队", id, got[id])
		}
	}

	// 乱序完成：第三席先失败，且清理受阻，不补位。
	cleanup, release := blocked()
	p.gates["only"] <- outcome{err: &transport.Failure{Stage: transport.StageList, Category: transport.ProtocolError}, close: cleanup}
	row := eventually(t, r, "only", run.Blocked)
	if row.Cleanup != cleanup || row.Problem != nil {
		t.Fatalf("受阻行只带清理凭据：%+v", row)
	}
	p.noneOpened(t)

	p.gates["paused"] <- outcome{tools: listed}
	p.waitOpened(t, "d")
	p.noneOpened(t)

	close(release)
	row = eventually(t, r, "only", run.Failed)
	if row.Problem == nil || row.Problem.Category != transport.ProtocolError || row.Cleanup != nil {
		t.Fatalf("释放后提交原失败：%+v", row)
	}
	p.waitOpened(t, "e")

	p.gates["a"] <- outcome{err: &transport.Failure{Stage: transport.StageInitialize, Category: transport.Authentication}}
	p.waitOpened(t, "f")
	for _, id := range []string{"d", "e", "f"} {
		p.gates[id] <- outcome{tools: []transport.Tool{}}
	}
	done(t, r)
	if p.peak != run.Slots {
		t.Fatalf("峰值占用 %d，期望 %d", p.peak, run.Slots)
	}
	want := map[string]run.Phase{"a": run.Auth, "paused": run.Passed, "only": run.Failed, "d": run.Passed, "e": run.Passed, "f": run.Passed}
	rows := r.Rows()
	for i, row := range rows {
		if row.Target.Server.ID != entries[i].Server.ID || row.Phase != want[row.Target.Server.ID] {
			t.Fatalf("第 %d 行 = %s/%s", i, row.Target.Server.ID, row.Phase)
		}
		if p.count(row.Target.Server.ID) != 1 {
			t.Fatalf("%s 打开了 %d 次", row.Target.Server.ID, p.count(row.Target.Server.ID))
		}
	}
	if rows[0].Problem == nil || rows[0].Tools != nil || rows[3].Tools == nil || rows[3].Problem != nil {
		t.Fatalf("行字段按阶段携带：%+v / %+v", rows[0], rows[3])
	}
}

// TestM05RunCancel 核对 R3（S6、S11）：取消停派发，排队项零启动，在途先停后清，受阻只换候选、释放后才计取消，已提交终态保留。
func TestM05RunCancel(t *testing.T) {
	entries := []mcp.Entry{entry("a", true, true), entry("b", true, true), entry("c", true, true), entry("d", true, true), entry("e", true, true)}
	l := &library{}
	l.set(entries...)
	p := newPeers("a", "b", "c", "d", "e")
	r := newRun(l, p)
	if err := r.Start(run.Selection{All: true, Targets: targets(entries...)}); err != nil {
		t.Fatal(err)
	}
	p.waitOpened(t, "a", "b", "c")
	p.gates["a"] <- outcome{tools: listed}
	p.waitOpened(t, "d")
	cleanup, release := blocked()
	p.gates["c"] <- outcome{err: &transport.Failure{Stage: transport.StageList, Category: transport.Timeout}, close: cleanup}
	eventually(t, r, "c", run.Blocked)

	r.Cancel()
	eventually(t, r, "b", run.Canceled)
	eventually(t, r, "d", run.Canceled)
	if got := phases(r); got["a"] != run.Passed || got["c"] != run.Blocked || got["e"] != run.Canceled {
		t.Fatalf("取消后 = %v", got)
	}
	if p.count("e") != 0 {
		t.Fatal("排队项不得启动")
	}
	if err := r.Start(run.Selection{Targets: targets(entries[0])}); !errors.Is(err, run.ErrBusy) {
		t.Fatalf("未释放前重开 = %v，期望忙", err)
	}
	select {
	case <-r.Done():
		t.Fatal("受阻项未释放前不得结束本轮")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	eventually(t, r, "c", run.Canceled)
	done(t, r)
	p.noneOpened(t)
	if rows := r.Rows(); rows[0].Tools == nil {
		t.Fatal("已通过项保留工具清单")
	}
}

// TestM05RunSyncInvalidates 核对定义改变立即撤旧行、迟到结果不覆盖、新定义从未测试开始，且旧任务仍回收后才结束本轮。
func TestM05RunSyncInvalidates(t *testing.T) {
	a, b := entry("a", true, true), entry("b", true, true)
	l := &library{}
	l.set(a, b)
	p := newPeers("a", "b")
	r := newRun(l, p)
	if err := r.Start(run.Selection{All: true, Targets: targets(a, b)}); err != nil {
		t.Fatal(err)
	}
	p.waitOpened(t, "a", "b")
	changed := a
	changed.Version = 2
	l.set(changed, b)
	r.Sync(l.snapshot.Entries)
	if _, ok := phases(r)["a"]; ok {
		t.Fatal("定义改变后应立即撤旧行")
	}
	p.gates["b"] <- outcome{tools: listed}
	done(t, r)
	if got := phases(r); len(got) != 1 || got["b"] != run.Passed {
		t.Fatalf("迟到事件不得写回旧行：%v", got)
	}

	// 重新连接只入队所选项并清掉其旧工具。
	if err := r.Start(run.Selection{Targets: targets(b)}); err != nil {
		t.Fatal(err)
	}
	if row := r.Rows()[0]; row.Phase == run.Passed || row.Tools != nil {
		t.Fatalf("入队应清旧结果：%+v", row)
	}
	p.waitOpened(t, "b")
	p.gates["b"] <- outcome{tools: listed}
	done(t, r)
	if p.count("a") != 1 || p.count("b") != 2 {
		t.Fatalf("打开次数 a=%d b=%d", p.count("a"), p.count("b"))
	}
}
