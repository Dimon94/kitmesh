package checkrun

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Dimon94/kitmesh/internal/eligibility"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type Runner struct {
	inspect  p.Inspect
	fetch    p.Fetch
	registry *registry.Registry
	record   p.RecordCheckRun
}

// New 与项目设置共用同一份已加载的登记。
func New(inspect p.Inspect, fetch p.Fetch, reg *registry.Registry, record p.RecordCheckRun) *Runner {
	return &Runner{inspect, fetch, reg, record}
}

var _ p.Check = (*Runner)(nil).Check

type plan struct {
	total  int
	local  []p.Event
	groups [][]p.Target
}

// 所有目标在首次取回前绑定身份。同一公共目录按扫描顺序处理。
func (r *Runner) freeze(ctx context.Context, checkouts []p.Checkout) plan {
	var run plan
	seen := make(map[p.CanonicalPath]bool)
	group := make(map[string]int)
	for _, c := range checkouts {
		if ctx.Err() != nil {
			break
		}
		if seen[c.Root] {
			continue
		}
		seen[c.Root] = true
		facts, err := r.inspect(ctx, c)
		facts.InspectionError = err
		e := p.Event{Checkout: c, Assessment: eligibility.Evaluate(c, facts, nil)}
		switch e.Assessment.State {
		case p.NoRemote, p.Detached, p.NoUpstream, p.UpstreamMismatch, p.SiblingConflict:
			e.Result = p.CheckSkipped
			run.local = append(run.local, e)
			continue
		}
		run.total++
		id := facts.Identity
		if err == nil && (id.CheckoutRoot != c.Root || id.NormalizedRemoteURL != string(c.Source)) {
			err = changed(c)
		}
		if err != nil {
			e.Result, e.Err = p.CheckFailed, err
			run.local = append(run.local, e)
			continue
		}
		i, ok := group[id.CommonDirID]
		if !ok {
			i = len(run.groups)
			group[id.CommonDirID] = i
			run.groups = append(run.groups, nil)
		}
		run.groups[i] = append(run.groups[i], p.Target{Checkout: c, Identity: id, Upstream: facts.Upstream})
	}
	return run
}

func changed(c p.Checkout) error {
	return fmt.Errorf("%s 的目录、来源或分支已变化，请重新扫描后检查", c.Root)
}

// Check 只接收完整扫描。首个事件只有应查总数，逐项串行发布，末项带摘要。
// 至多四个公共目录同时取回。取消后等待在途调用结束，保留已提交项，不补终态。
func (r *Runner) Check(ctx context.Context, scope p.Scope, publish func(p.Event)) {
	if scope.Scan != p.Complete {
		return
	}
	run := r.freeze(ctx, scope.Catalog.Checkouts)
	if ctx.Err() != nil {
		return
	}
	publish(p.Event{Total: run.total})
	summary := p.Summary{Outcome: p.RunComplete}
	emit := func(e p.Event) {
		switch e.Result {
		case p.CheckSkipped:
			summary.Skipped++
		case p.CheckSucceeded:
			summary.Succeeded++
		case p.CheckFailed:
			summary.Failed++
		}
		e.Total = run.total
		publish(e)
	}
	for _, e := range run.local {
		if ctx.Err() != nil {
			return
		}
		emit(e)
	}

	r.fetchGroups(ctx, run.groups, emit)
	if ctx.Err() != nil {
		return
	}
	if summary.Failed > 0 {
		summary.Outcome = p.RunFailed
		if summary.Succeeded > 0 {
			summary.Outcome = p.RunPartial
		}
	}
	err := r.record(summary)
	publish(p.Event{Total: run.total, Summary: &summary, Err: err})
}

func (r *Runner) fetchGroups(ctx context.Context, groups [][]p.Target, emit func(p.Event)) {
	// 等待前一个回调结束后再读身份，避免排队期间目录已被替换。
	var publication sync.Mutex
	finish := func(t p.Target, err error) {
		publication.Lock()
		defer publication.Unlock()
		if ctx.Err() != nil {
			return
		}
		e := r.complete(ctx, t, err)
		if ctx.Err() == nil {
			emit(e)
		}
	}
	queue := make(chan []p.Target, len(groups))
	for _, group := range groups {
		queue <- group
	}
	close(queue)
	var workers sync.WaitGroup
	for range min(4, len(groups)) {
		workers.Go(func() {
			for group := range queue {
				for _, target := range group {
					if ctx.Err() != nil {
						return
					}
					finish(target, r.fetch(ctx, target))
				}
			}
		})
	}
	workers.Wait()
}

func (r *Runner) complete(ctx context.Context, t p.Target, fetchErr error) p.Event {
	c := t.Checkout
	facts, err := r.inspect(ctx, c)
	id := facts.Identity
	switch {
	case err != nil:
		facts.InspectionError = err
	case id != t.Identity || facts.Upstream != t.Upstream:
		err = changed(c)
	case fetchErr == nil && facts.TrackingSHA == "":
		err = fmt.Errorf("无法确认 %s 的上游版本，请核对跟踪分支后重新检查", c.Root)
	}
	e := p.Event{Checkout: c, Result: p.CheckFailed, Err: err}
	if err == nil && ctx.Err() == nil {
		value := p.Observation{
			CompletedAt: time.Now(), Succeeded: fetchErr == nil,
			CheckoutRoot: id.CheckoutRoot, CommonDirID: id.CommonDirID,
			NormalizedRemoteURL: id.NormalizedRemoteURL, Branch: id.Branch, UpstreamRef: id.UpstreamRef,
		}
		if value.Succeeded {
			value.RemoteTipSHA = facts.TrackingSHA
		}
		records, saveErr := r.registry.Commit(registry.PutObservation(value))
		e.Err = saveErr
		if saveErr == nil {
			saved := records.Observations[c.Root]
			e.Observation, e.Err = &saved, fetchErr
			if saved.Succeeded {
				e.Result = p.CheckSucceeded
			}
		}
	}
	e.Assessment = eligibility.Evaluate(c, facts, e.Observation)
	return e
}
