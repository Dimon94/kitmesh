//go:build !race

package run_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// 竞态检测下单步变慢百倍，本检查只在普通构建运行；竞态由其余 M05 测试覆盖。
// 本文件是 #304 R1、R3、R4 的项目专用有界检查：五项、三个名额、两轮，
// 穷举完成、受阻、释放、取消与替换（定义变化）的全部交错次序。
// 每条路径都从头重放到真实 Run，抽象状态相同的前缀只展开一次。
// 判定来自传输边界替身的资源记录与参考模型，不读 Run 内部状态：
//   R1 任意时刻占用资源（未关闭会话 + 未释放清理）不超过三，同轮同项只打开一次；
//   R3 取消后零新连接，排队项零启动，终态只在释放后出现且不被迟到事件覆写；
//   R4 受阻项占名额直到原凭据释放，Done 只在全部释放后关闭，之后零连接。

const (
	modelItems  = 5
	modelRounds = 2
)

type modelStatus int

const (
	mQueued modelStatus = iota
	mRunning
	mBlocked
	mTerminal
)

type modelItem struct {
	status    modelStatus
	phase     run.Phase // 终态，或受阻时的候选
	hidden    bool      // 本轮被替换，旧任务不写行
	version   uint64
	opens     int
	replaced  bool
	everShown bool
}

type model struct {
	round    int
	items    []modelItem
	stopped  bool
	blocks   int
	replaces int
	cancels  int
}

func (m model) clone() model {
	m.items = slices.Clone(m.items)
	return m
}

func (m model) key() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d %v %d %d %d|", m.round, m.stopped, m.blocks, m.replaces, m.cancels)
	for _, it := range m.items {
		fmt.Fprintf(&b, "%d%s%v%d%d,", it.status, it.phase, it.hidden, it.version, it.opens)
	}
	return b.String()
}

func (m model) occupied() int {
	n := 0
	for _, it := range m.items {
		if it.status == mRunning || it.status == mBlocked {
			n++
		}
	}
	return n
}

func (m model) finished() bool {
	for _, it := range m.items {
		if it.status != mTerminal {
			return false
		}
	}
	return true
}

// backfill 按库序补满名额，与 Run 的派发次序一致。
func (m *model) backfill() {
	for i := range m.items {
		if m.stopped || m.occupied() >= run.Slots {
			return
		}
		if m.items[i].status == mQueued {
			m.items[i].status = mRunning
			m.items[i].opens++
		}
	}
}

func (m *model) start() {
	m.round++
	m.stopped, m.blocks, m.replaces, m.cancels = false, 0, 0, 0
	for i := range m.items {
		m.items[i] = modelItem{status: mQueued, version: m.items[i].version}
	}
	m.backfill()
}

// release 提交候选终态并补位。
func (m *model) release(i int) {
	m.items[i].status = mTerminal
	m.backfill()
}

type action struct {
	kind string
	item int
}

func (a action) String() string { return fmt.Sprintf("%s(%d)", a.kind, a.item) }

func (m model) actions() []action {
	if m.finished() {
		if m.round < modelRounds {
			return []action{{"start", -1}}
		}
		return nil
	}
	var as []action
	for i, it := range m.items {
		switch it.status {
		case mRunning:
			as = append(as, action{"pass", i})
			if m.blocks == 0 {
				as = append(as, action{"block", i})
			}
		case mBlocked:
			as = append(as, action{"free", i})
		}
		if m.replaces == 0 && !it.replaced {
			as = append(as, action{"replace", i})
		}
	}
	if m.cancels == 0 {
		as = append(as, action{"cancel", -1})
	}
	return as
}

func (m model) apply(a action) model {
	m = m.clone()
	switch a.kind {
	case "start":
		m.start()
	case "pass", "fail":
		it := &m.items[a.item]
		it.phase = map[string]run.Phase{"pass": run.Passed, "fail": run.Failed}[a.kind]
		m.release(a.item)
	case "block":
		m.items[a.item].status, m.items[a.item].phase = mBlocked, run.Failed
		m.blocks++
	case "free":
		m.release(a.item)
	case "cancel":
		m.cancels++
		m.stopped = true
		for i := range m.items {
			m.stop(i)
		}
	case "replace":
		m.replaces++
		it := &m.items[a.item]
		it.version++
		it.replaced = true
		it.hidden = true
		m.stop(a.item)
		m.backfill()
	}
	return m
}

// stop 对应停止一项：排队项零启动取消；在途项被取消上下文后立即回收；受阻项只换候选。
func (m *model) stop(i int) {
	it := &m.items[i]
	switch it.status {
	case mQueued:
		it.status, it.phase = mTerminal, run.Canceled
	case mRunning:
		it.phase = run.Canceled
		m.release(i)
	case mBlocked:
		it.phase = run.Canceled
	}
}

// rows 是模型预期的公开行：被替换项无行，受阻项显示受阻。
func (m model) rows() map[string]run.Phase {
	out := map[string]run.Phase{}
	for i, it := range m.items {
		if it.hidden || (m.round == 0) {
			continue
		}
		id := string(rune('a' + i))
		switch it.status {
		case mQueued:
			out[id] = run.Queued
		case mRunning:
			out[id] = run.Running
		case mBlocked:
			out[id] = run.Blocked
		case mTerminal:
			out[id] = it.phase
		}
	}
	return out
}

// world 是传输边界替身：记录每个会话与清理凭据，并在打开时检查 R1、R3、R4。
type world struct {
	t        *testing.T
	mu       sync.Mutex
	sessions map[string]*modelSession
	opens    map[string]int
	held     int
	stopped  bool
	done     bool
	errs     []string
}

type modelSession struct {
	w       *world
	id      string
	gate    chan outcome
	close   error
	closed  bool
	release chan struct{}
}

func (w *world) open(ctx context.Context, d definition.Definition, _ func(string) (string, bool)) (transport.Session, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.held++
	w.opens[d.Name]++
	if w.held > run.Slots {
		w.errs = append(w.errs, fmt.Sprintf("R1 占用 %d 超过名额", w.held))
	}
	if w.stopped || w.done {
		w.errs = append(w.errs, "R3/R4 取消或结束后仍新建连接 "+d.Name)
	}
	s := &modelSession{w: w, id: d.Name, gate: make(chan outcome, 1)}
	w.sessions[d.Name] = s
	return s, nil
}

func (s *modelSession) ListTools(ctx context.Context) ([]transport.Tool, error) {
	select {
	case o := <-s.gate:
		s.close = o.close
		return o.tools, o.err
	case <-ctx.Done():
		return nil, &transport.Failure{Stage: transport.StageList, Category: transport.Canceled}
	}
}

func (s *modelSession) CallTool(context.Context, string, json.RawMessage) (transport.ToolResult, error) {
	panic("M05 只列举，不得调用工具")
}

func (s *modelSession) Close() error {
	s.w.mu.Lock()
	defer s.w.mu.Unlock()
	s.closed = true
	if s.close == nil {
		s.w.held--
	}
	return s.close
}

func (w *world) running() map[string]bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := map[string]bool{}
	for id, s := range w.sessions {
		if !s.closed {
			out[id] = true
		}
	}
	return out
}

type replay struct {
	w   *world
	l   *library
	r   *run.Run
	m   model
	ids []string
}

func newReplay(t *testing.T) *replay {
	w := &world{t: t, sessions: map[string]*modelSession{}, opens: map[string]int{}}
	m := model{items: make([]modelItem, modelItems)}
	rp := &replay{w: w, l: &library{}, m: m}
	for i := range modelItems {
		rp.ids = append(rp.ids, string(rune('a'+i)))
		m.items[i].version = 1
	}
	rp.syncLibrary()
	rp.r = run.New(rp.l.Read, w.open, func(string) (string, bool) { return "", false })
	return rp
}

func (rp *replay) syncLibrary() {
	var entries []mcp.Entry
	for i, id := range rp.ids {
		e := entry(id, true, true)
		e.Version = rp.m.items[i].version
		entries = append(entries, e)
	}
	rp.l.set(entries...)
}

func (rp *replay) step(t *testing.T, a action, path []action) {

	rp.m = rp.m.apply(a)
	switch a.kind {
	case "start":
		rp.w.mu.Lock()
		rp.w.stopped, rp.w.done, rp.w.opens = false, false, map[string]int{}
		rp.w.mu.Unlock()
		if err := rp.r.Start(run.Selection{All: true, Targets: targets(rp.l.snapshot.Entries...)}); err != nil {
			t.Fatalf("%v：Start = %v", path, err)
		}
	case "pass":
		rp.session(a).gate <- outcome{tools: listed}
	case "fail":
		rp.session(a).gate <- outcome{err: &transport.Failure{Stage: transport.StageList, Category: transport.ProtocolError}}
	case "block":
		released := make(chan struct{})
		s := rp.session(a)
		s.release = released
		s.gate <- outcome{err: &transport.Failure{Stage: transport.StageList, Category: transport.Timeout}, close: &transport.Cleanup{Resources: []string{transport.ResourceDirectory}, Released: released}}
	case "free":
		s := rp.session(a)
		rp.w.mu.Lock()
		rp.w.held--
		rp.w.mu.Unlock()
		close(s.release)
	case "cancel":
		rp.w.mu.Lock()
		rp.w.stopped = true
		rp.w.mu.Unlock()
		rp.r.Cancel()
	case "replace":
		rp.syncLibrary()
		rp.r.Sync(rp.l.snapshot.Entries)
	}
	rp.settle(t, path)
}

func (rp *replay) session(a action) *modelSession {
	rp.w.mu.Lock()
	defer rp.w.mu.Unlock()
	return rp.w.sessions[rp.ids[a.item]]
}

// settle 等真实 Run 与模型的公开行、在途会话一致，再核对打开次数与 Done。
func (rp *replay) settle(t *testing.T, path []action) {
	want := rp.m.rows()
	wantRunning := map[string]bool{}
	for i, it := range rp.m.items {
		if it.status == mRunning {
			wantRunning[rp.ids[i]] = true
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		got := phases(rp.r)
		running := rp.w.running()
		if maps.Equal(got, want) && maps.Equal(running, wantRunning) && isDone(rp.r) == rp.m.finished() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%v：行 %v 期望 %v；在途 %v 期望 %v；Done=%v", path, got, want, running, wantRunning, isDone(rp.r))
		}
		time.Sleep(200 * time.Microsecond)
	}
	rp.w.mu.Lock()
	defer rp.w.mu.Unlock()
	if len(rp.w.errs) > 0 {
		t.Fatalf("%v：%v", path, rp.w.errs)
	}
	for i, it := range rp.m.items {
		if rp.w.opens[rp.ids[i]] != it.opens {
			t.Fatalf("%v：%s 打开 %d 次，期望 %d", path, rp.ids[i], rp.w.opens[rp.ids[i]], it.opens)
		}
	}
	rp.w.done = rp.m.finished()
}

func isDone(r *run.Run) bool {
	select {
	case <-r.Done():
		return true
	default:
		return false
	}
}

func TestM05RunBoundedModel(t *testing.T) {
	if testing.Short() {
		t.Skip("有界穷举较慢")
	}
	seen := map[string]bool{}
	paths := 0
	var explore func(path []action, m model)
	explore = func(path []action, m model) {
		if seen[m.key()] {
			return
		}
		seen[m.key()] = true
		as := m.actions()
		if len(as) == 0 {
			paths++
			return
		}
		for _, a := range as {
			next := append(slices.Clone(path), a)
			rp := newReplay(t)
			for _, p := range next {
				rp.step(t, p, next)
			}
			explore(next, rp.m)
		}
	}
	explore([]action{{"start", -1}}, func() model {
		rp := newReplay(t)
		rp.step(t, action{"start", -1}, nil)
		return rp.m
	}())
	t.Logf("抽象状态 %d，完整路径 %d", len(seen), paths)
}
