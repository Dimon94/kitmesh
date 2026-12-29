// Package run 实现 M05（#304、#314）面板持有的一轮连接测试。
//
// 一轮从 Start 开始：先经面板重读资源库并逐项核对所见范围，通过后才清旧结果、入队。
// 同一互斥锁串行处理开始、候选结果、释放、取消与失效事件；最多 Slots 项同时占用，
// 本项释放完成才提交终态并补位。Done 在排队已撤销且全部已启动项释放后关闭一次。
package run

import (
	"context"
	"errors"
	"reflect"
	"sync"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// Slots 是同时占用的最大项数；清理中和受阻仍占名额。
const Slots = 3

var (
	// ErrNotImplemented 只留给 internal/app 尚未接线的窗口外回收桩（HoldMCP、LeaveMCP、WaitMCP）。
	ErrNotImplemented = errors.New("M05 窗口外回收尚未接线")
	ErrBusy           = errors.New("本轮测试尚未结束，请等待释放完成")
	ErrEmpty          = errors.New("资源库没有可测试的服务器")
	ErrUnreadable     = errors.New("无法读取资源库，请重新核对后再选择")
	ErrChanged        = errors.New("测试范围已变化，请重新选择")
	ErrNotBlocked     = errors.New("该项没有待重新检查的清理")
)

type Target struct {
	Server  mcp.LocalServer
	Version uint64
}

// Selection 是用户确认时所见的范围。All 时 Targets 按打开清单时的库中顺序列出全部已保存项。
type Selection struct {
	All     bool
	Targets []Target
}

type Phase string

const (
	Idle     Phase = "idle"
	Queued   Phase = "queued"
	Running  Phase = "running"
	Passed   Phase = "passed"
	Failed   Phase = "failed"
	Auth     Phase = "auth"
	Stopping Phase = "stopping"
	Cleaning Phase = "cleaning"
	Blocked  Phase = "blocked"
	Canceled Phase = "canceled"
)

// Row 只在 Passed 带 Tools，Failed、Auth 带 Problem，Blocked 带 Cleanup。
type Row struct {
	Target  Target
	Phase   Phase
	Tools   []transport.Tool
	Problem *transport.Failure
	Cleanup *transport.Cleanup
}

// Open 与 transport.Open 同签名，测试可注入。
type Open func(context.Context, definition.Definition, func(string) (string, bool)) (transport.Session, error)

// Run 是面板独占的内存值。Rows 只含本面板测过且定义未变的项，缺席即未测试。
type Run struct {
	mu       sync.Mutex
	read     func() (mcp.Snapshot, error)
	open     Open
	lookup   func(string) (string, bool)
	starting *pendingStart
	round    uint64
	order    []string
	rows     map[string]Row
	tasks    map[string]*task
	queue    []*task
	occupied int
	stopped  bool
	done     chan struct{}
}

type pendingStart struct {
	shown    Selection
	rejected error
	synced   bool
}

// task 是本轮一项的回收身份。hidden 表示定义已变或移除，只保留资源回收，不再写行。
type task struct {
	round    uint64
	target   Target
	phase    Phase
	result   Row
	cleanup  *transport.Cleanup
	cancel   context.CancelFunc
	canceled bool
	hidden   bool
	released bool
}

// New 用 read 重读资源库（面板传入自己的 Reload），open 建立短会话，lookup 只在本轮执行时查询变量。
func New(read func() (mcp.Snapshot, error), open Open, lookup func(string) (string, bool)) *Run {
	done := make(chan struct{})
	close(done)
	return &Run{read: read, open: open, lookup: lookup, rows: map[string]Row{}, tasks: map[string]*task{}, done: done}
}

// Start 重读期间仍接收取消和失效。取消返回 context.Canceled，失效要求重选，均不派发。
func (r *Run) Start(shown Selection) error {
	r.mu.Lock()
	if r.starting != nil || !finished(r.done) {
		r.mu.Unlock()
		return ErrBusy
	}
	pending := &pendingStart{shown: shown}
	r.starting = pending
	r.mu.Unlock()

	snapshot, err := r.read()

	r.mu.Lock()
	defer r.mu.Unlock()
	r.starting = nil
	if pending.rejected != nil {
		return pending.rejected
	}
	if err != nil {
		return ErrUnreadable
	}
	targets, err := scope(shown, snapshot.Entries)
	if err != nil {
		return err
	}
	if !pending.synced {
		r.sync(snapshot.Entries)
	}
	r.round++
	r.done = make(chan struct{})
	r.stopped = false
	r.tasks = map[string]*task{}
	r.queue = nil
	for _, target := range targets {
		t := &task{round: r.round, target: target, phase: Queued}
		r.tasks[target.Server.ID] = t
		r.queue = append(r.queue, t)
		r.show(t)
	}
	r.dispatch()
	return nil
}

// scope 按本次读回核对所见范围：ID、版本、定义、总开关、分配集合，全部范围另核对次序与数量。
func scope(shown Selection, entries []mcp.Entry) ([]Target, error) {
	if shown.All && len(shown.Targets) != len(entries) {
		return nil, ErrChanged
	}
	current := make(map[string]mcp.Entry, len(entries))
	for _, e := range entries {
		current[e.Server.ID] = e
	}
	seen := map[string]bool{}
	targets := make([]Target, 0, len(shown.Targets))
	for i, t := range shown.Targets {
		e, ok := current[t.Server.ID]
		if !ok || seen[t.Server.ID] || !same(e, t) || shown.All && entries[i].Server.ID != t.Server.ID {
			return nil, ErrChanged
		}
		seen[t.Server.ID] = true
		targets = append(targets, Target{Server: e.Server, Version: e.Version})
	}
	if len(targets) == 0 {
		return nil, ErrEmpty
	}
	return targets, nil
}

func same(e mcp.Entry, t Target) bool {
	return e.Version == t.Version && reflect.DeepEqual(e.Server, t.Server)
}

// Sync 消费面板读回：定义改变或移除的项立即撤掉旧行；本轮在途项停止并只保留回收身份。
func (r *Run) Sync(entries []mcp.Entry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.starting; p != nil && p.rejected == nil {
		p.synced = true
		_, p.rejected = scope(p.shown, entries)
	}
	r.sync(entries)
	r.dispatch()
}

func (r *Run) sync(entries []mcp.Entry) {
	current := make(map[string]mcp.Entry, len(entries))
	r.order = r.order[:0]
	for _, e := range entries {
		current[e.Server.ID] = e
		r.order = append(r.order, e.Server.ID)
	}
	for id, row := range r.rows {
		if e, ok := current[id]; ok && same(e, row.Target) {
			continue
		}
		delete(r.rows, id)
		t := r.tasks[id]
		if t == nil || t.released {
			continue
		}
		t.hidden = true
		r.stop(t)
	}
}

// dispatch 在未取消时按队列补满名额，并在无排队、无占用时关闭 Done。
func (r *Run) dispatch() {
	for !r.stopped && len(r.queue) > 0 && r.occupied < Slots {
		t := r.queue[0]
		r.queue = r.queue[1:]
		ctx, cancel := context.WithCancel(context.Background())
		t.cancel = cancel
		t.phase = Running
		r.occupied++
		r.show(t)
		go r.work(ctx, t)
	}
	if !finished(r.done) && len(r.queue) == 0 && r.occupied == 0 {
		close(r.done)
	}
}

// work 在后台为一项开一次新短会话，只列举不调用。打开成功的每条路径都关闭并取回清理凭据。
func (r *Run) work(ctx context.Context, t *task) {
	defer t.cancel()
	session, err := r.open(ctx, t.target.Server.Definition, r.lookup)
	if err != nil {
		r.settled(t, verdict(t.target, nil, err))
		r.closed(t, cleanupOf(err))
		return
	}
	tools, err := session.ListTools(ctx)
	r.settled(t, verdict(t.target, tools, err))
	r.closed(t, cleanupOf(session.Close()))
}

func cleanupOf(err error) *transport.Cleanup {
	var c *transport.Cleanup
	if errors.As(err, &c) {
		return c
	}
	return nil
}

// verdict 只按原始 Stage 与 Category 形成候选结果，不解析错误文字。
func verdict(target Target, tools []transport.Tool, err error) Row {
	if err == nil {
		return Row{Target: target, Phase: Passed, Tools: tools}
	}
	var f *transport.Failure
	errors.As(err, &f)
	switch {
	case f != nil && f.Category == transport.Canceled:
		return Row{Target: target, Phase: Canceled}
	case f != nil && f.Category == transport.Authentication:
		return Row{Target: target, Phase: Auth, Problem: f}
	default:
		return Row{Target: target, Phase: Failed, Problem: f}
	}
}

// settled 登记候选结果并进入清理中（T13、T14）。已取消时候选改为取消。
func (r *Run) settled(t *task, result Row) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t.canceled {
		result = Row{Target: t.target, Phase: Canceled}
	}
	t.result = result
	r.cleaning(t)
}

// cleaning 同时处理首次清理和受阻后的重新检查（T16）。
func (r *Run) cleaning(t *task) {
	t.phase = Cleaning
	r.show(t)
}

// closed 收取清理凭据：无凭据即已释放；否则进入受阻（T15），等自然释放或手动重查。
func (r *Run) closed(t *task, c *transport.Cleanup) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c == nil {
		r.release(t)
		return
	}
	t.cleanup = c
	t.phase = Blocked
	r.show(t)
	go func() {
		<-c.Released
		r.mu.Lock()
		defer r.mu.Unlock()
		r.release(t)
	}()
}

// release 按轮次与 ID 只消费一次释放：提交候选终态（T3、T4、T5、T8），归还名额并补位。
func (r *Run) release(t *task) {
	if t.released {
		return
	}
	if t.phase == Blocked {
		r.cleaning(t)
	}
	t.released = true
	t.phase = t.result.Phase
	r.show(t)
	r.occupied--
	r.dispatch()
}

// CheckRelease 只调用原凭据的 Check，绝不重新连接。仍未释放时返回同一凭据并保持受阻。
func (r *Run) CheckRelease(id string) error {
	r.mu.Lock()
	t := r.tasks[id]
	if t == nil || t.phase != Blocked {
		r.mu.Unlock()
		return ErrNotBlocked
	}
	c := t.cleanup
	r.cleaning(t)
	r.mu.Unlock()
	err := c.Check()
	r.mu.Lock()
	defer r.mu.Unlock()
	if t.released {
		return nil
	}
	if err != nil {
		t.phase = Blocked
		r.show(t)
		return err
	}
	r.release(t)
	return nil
}

// Cancel 停止派发：排队项零启动改为取消（T6），在途项先停止（T7），清理中与受阻只把候选改为取消（T17、T18）。
func (r *Run) Cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.starting; p != nil && p.rejected == nil {
		p.rejected = context.Canceled
	}
	if finished(r.done) {
		return
	}
	r.stopped = true
	for _, t := range r.tasks {
		r.stop(t)
	}
	r.dispatch()
}

func (r *Run) stop(t *task) {
	switch t.phase {
	case Queued:
		t.phase = Canceled
		t.released = true
		r.queue = without(r.queue, t)
	case Running:
		t.phase = Stopping
		t.canceled = true
		t.cancel()
	case Stopping, Cleaning, Blocked:
		t.canceled = true
		t.result = Row{Target: t.target, Phase: Canceled}
	default:
		return
	}
	r.show(t)
}

func without(queue []*task, t *task) []*task {
	kept := queue[:0]
	for _, q := range queue {
		if q != t {
			kept = append(kept, q)
		}
	}
	return kept
}

// show 把任务阶段写成行；已失效的任务不写行。
func (r *Run) show(t *task) {
	if t.hidden {
		return
	}
	row := Row{Target: t.target, Phase: t.phase}
	switch t.phase {
	case Passed:
		row.Tools = t.result.Tools
	case Failed, Auth:
		row.Problem = t.result.Problem
	case Blocked:
		row.Cleanup = t.cleanup
	}
	r.rows[t.target.Server.ID] = row
}

// Done 在排队已撤销且全部已启动项释放后关闭一次，不依赖界面线程。
func (r *Run) Done() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done
}

// Rows 按最近一次读回的库中顺序返回快照。
func (r *Run) Rows() []Row {
	r.mu.Lock()
	defer r.mu.Unlock()
	rows := make([]Row, 0, len(r.rows))
	for _, id := range r.order {
		if row, ok := r.rows[id]; ok {
			rows = append(rows, row)
		}
	}
	return rows
}

func finished(done chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}
