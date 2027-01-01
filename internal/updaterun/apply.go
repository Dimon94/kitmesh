package updaterun

import (
	"context"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/eligibility"
	"github.com/Dimon94/kitmesh/internal/git"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
)

// 直到最后一次同步发布返回才释放计划。重复确认和回调内重入立即失败。
func (r *Runner) consume(id p.ReviewID) ([]item, error) {
	if !r.mu.TryLock() {
		return nil, errExpired
	}
	if id == "" || id != r.id {
		r.mu.Unlock()
		return nil, errExpired
	}
	items := r.pending
	r.id, r.pending = "", nil
	return items, nil
}

func (r *Runner) terminal(i item, outcome p.UpdateOutcome, reason p.UpdateFailure, noop bool) error {
	e := i.event
	e.Phase, e.Outcome, e.FailureReason, e.Noop = p.UpdateTerminal, outcome, reason, noop
	return r.record(e)
}

func (r *Runner) Cancel(id p.ReviewID) error {
	items, err := r.consume(id)
	if err != nil {
		return err
	}
	defer r.mu.Unlock()
	for _, i := range items {
		if i.root != nil {
			r.invalid[i.event.Checkout] = i.observation
		}
		err = errors.Join(err, r.terminal(i, p.UpdateCancelled, "", false))
	}
	return err
}

func gitFailure(err error) *git.UpdateError {
	var f *git.UpdateError
	if errors.As(err, &f) {
		return f
	}
	return changed(err.Error())
}

func failed(i item, stage p.UpdateStage, f *git.UpdateError) p.Result {
	if f.FailureReason == p.FetchFailure {
		stage = p.UpdateFetch
	}
	if f.FailureReason == p.UpdateVerificationFailed {
		stage = p.UpdateVerify
	}
	return p.Result{RunID: i.event.RunID, Path: i.event.Checkout, Stage: stage, Outcome: p.UpdateFailed, FailureReason: f.FailureReason, Reason: f.Reason, Recovery: f.Recovery}
}

var errImpactChanged = changed("使用位置、读者或保护范围已变化。")

func (r *Runner) recheck(ctx context.Context, i item, confirmedCopies map[p.CanonicalPath]bool) error {
	s, err := r.scan(ctx, confirmedCopies)
	if err != nil {
		return err
	}
	path := i.event.Checkout
	if issue, changedCopy := s.changedCopies[path]; changedCopy {
		return changed("原件或关联已变化。" + issue.Reason)
	}
	ids := i.event.Plan.AffectedSkills
	if !maps.Equal(i.mappings, s.bindings(ids)) {
		return changed("来源映射已变化。")
	}
	var readers []p.Reach
	if i.root != nil {
		if !slices.Equal(s.members(i.root.Candidate.Target.Checkout), ids) {
			return changed("检出或技能成员已变化。")
		}
		readers = i.root.Readers
	} else {
		m, anchor, ok := s.managed(path)
		if !ok || m.Upstream == nil || anchor != i.copy.Anchor || *m.Upstream != i.copy.Upstream {
			return changed("原件或关联已变化。")
		}
		readers = i.copy.Readers
	}
	impact, current, err := r.exposure(ctx, s, path, ids)
	if err != nil {
		return err
	}
	if !slices.Equal(readers, current) {
		return changed(errImpactChanged.Reason)
	}
	if !reflect.DeepEqual(impact, i.impact()) {
		return errImpactChanged
	}
	return nil
}

// 检出已自行到达确认版本时，旧入口可能与新正文不同。只读确认当前版本，不取得刷新权限。
func (r *Runner) atConfirmedTip(ctx context.Context, i item) (p.Facts, bool) {
	c := i.root.Candidate
	f, err := r.g.Inspect(ctx, c.Target.Checkout)
	if err != nil || f.Identity != c.Target.Identity || f.Upstream != c.Target.Upstream || f.Head != c.Tip || f.TrackingSHA != c.Tip {
		return f, false
	}
	observation := i.observation
	observation.RemoteTipSHA = c.Tip
	return f, eligibility.Evaluate(c.Target.Checkout, f, &observation).State == p.UpToDate
}

func (r *Runner) execute(ctx context.Context, i item, confirmedCopies map[p.CanonicalPath]bool) (p.Result, p.Impact) {
	path := i.event.Checkout
	result := p.Result{RunID: i.event.RunID, Path: path, Outcome: p.UpdateSuccess}
	if err := r.recheck(ctx, i, confirmedCopies); err != nil {
		if err == errImpactChanged && i.root != nil {
			if facts, atTip := r.atConfirmedTip(ctx, i); atTip {
				result.Stage, result.Outcome, result.Reason, result.Facts = p.UpdateForward, p.UpdateSkipped, "已是最新。", &facts
				return result, p.Impact{}
			}
		}
		return failed(i, p.UpdateReview, gitFailure(err)), p.Impact{}
	}
	impact := i.impact()
	if i.root != nil {
		result.Stage = p.UpdateForward
		facts, err := r.g.FastForward(ctx, *i.root)
		if errors.Is(err, git.ErrUpToDate) {
			result.Outcome, result.Reason = p.UpdateSkipped, "已是最新。"
			impact = p.Impact{}
		} else if err != nil {
			result = failed(i, result.Stage, gitFailure(err))
			impact = p.Impact{}
		}
		result.Facts = &facts
		return result, impact
	}
	stage, err := r.g.StageCopy(ctx, i.copy.Copy)
	if err != nil {
		return failed(i, p.UpdateStageCopy, gitFailure(err)), p.Impact{}
	}
	if ctx.Err() != nil {
		os.RemoveAll(string(stage.Dir))
		return p.Result{}, p.Impact{}
	}
	result.Stage = p.UpdateReplace
	committed, err := r.reg.Commit(registry.ReplaceCopy(*i.copy, stage))
	if err != nil {
		failure := changed(err.Error())
		var ce *registry.CommitError
		if errors.As(err, &ce) && ce.Reason == registry.DurabilityUnconfirmed {
			failure.FailureReason = p.InterruptedUnknown
			failure.Recovery = "请人工核对留存原件、当前目录和登记后重新扫描。"
		} else {
			os.RemoveAll(string(stage.Dir))
		}
		return failed(i, result.Stage, failure), p.Impact{}
	}
	for _, o := range committed.Originals {
		if o.Path == path {
			for j := range impact.Targets {
				impact.Targets[j].Original = o
			}
		}
	}
	return result, impact
}

// Apply 同步发布逐项结果。批末仅对成功项的既有入口发布一次刷新读回。完整重扫归 App。
func (r *Runner) Apply(ctx context.Context, id p.ReviewID, publish func(p.Result)) error {
	items, err := r.consume(id)
	if err != nil {
		return err
	}
	defer r.mu.Unlock()
	confirmedCopies := make(map[p.CanonicalPath]bool)
	for _, i := range items {
		if i.copy != nil {
			confirmedCopies[i.event.Checkout] = true
		}
	}
	approved := p.Impact{Operation: projection.UpdateExisting}
	for _, i := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		start := i.event
		start.Phase = p.UpdateStarted
		historyErr := r.record(start)
		if err := ctx.Err(); err != nil {
			return err
		}
		result, impact := r.execute(ctx, i, confirmedCopies)
		if err := ctx.Err(); err != nil {
			return err
		}
		if result.Outcome == p.UpdateFailed && i.root != nil {
			r.invalid[result.Path] = i.observation
		}
		outcome := result.Outcome
		if outcome == p.UpdateSkipped {
			outcome = p.UpdateSuccess
		}
		result.HistoryErr = errors.Join(historyErr, r.terminal(i, outcome, result.FailureReason, result.Outcome == p.UpdateSkipped))
		approved.Targets = append(approved.Targets, impact.Targets...)
		publish(result)
	}
	if len(approved.Targets) == 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	result := p.Result{Stage: p.UpdateRefresh, Outcome: p.UpdateSuccess}
	records, err := r.reg.Load()
	if err != nil {
		result.Outcome, result.Reason, result.Recovery = p.UpdateFailed, err.Error(), "请重新读取登记并核对使用位置。"
	} else {
		result.Readbacks = r.proj.ReconcileContext(ctx, approved, records)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for _, b := range result.Readbacks {
			if len(b.Issues) > 0 {
				result.Outcome = p.UpdateFailed
			}
		}
	}
	publish(result)
	return ctx.Err()
}
