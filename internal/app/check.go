package app

import (
	"context"
	"maps"
	"os/exec"
	"slices"
	"time"

	"github.com/Dimon94/kitmesh/internal/checkrun"
	"github.com/Dimon94/kitmesh/internal/eligibility"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type Progress struct {
	Completed, Total int
	Pending          map[p.CanonicalPath]bool
}

type CheckView struct {
	Progress     *Progress
	Summary      *p.Summary
	ByRoot       map[p.CanonicalPath]p.Assessment
	Copies       []p.CopyAssessment
	CheckBlocked string
	Errors       map[p.CanonicalPath]error
	HistoryError error
	inspectedAt  map[p.CanonicalPath]time.Time
	copyHistory  map[p.SkillID]p.History
}

type operation struct {
	ctx          context.Context
	cancel       context.CancelFunc
	done         chan struct{}
	rescanned    bool
	initialSlots map[p.CanonicalPath]p.Observation
}

func (m SkillReadModel) LastChecked() time.Time {
	var latest time.Time
	for _, o := range m.Records.Observations {
		if o.CompletedAt.After(latest) {
			latest = o.CompletedAt
		}
	}
	return latest
}

func (m SkillReadModel) Candidates() []p.Candidate {
	if m.CheckBlocked != "" {
		return nil
	}
	return eligibility.Candidates(m.Outcome, m.Catalog, m.ByRoot)
}

// 以每根读取 Git 事实的顺序合并，登记保存和桌面投递都可能延迟。
func (a *App) inspector(at map[p.CanonicalPath]time.Time) p.Inspect {
	return func(ctx context.Context, c p.Checkout) (p.Facts, error) {
		at[c.Root] = time.Now()
		return a.inspectCheckout(ctx, c)
	}
}

func (a *App) inspect(ctx context.Context, s Scan) CheckView {
	var v CheckView
	if s.Blocked != nil {
		v.CheckBlocked = s.Blocked.Error()
		return v
	}
	if _, err := exec.LookPath("git"); err != nil {
		v.CheckBlocked = "找不到 Git。请安装 Git 并重新扫描。"
		return v
	}
	if s.Outcome != p.Complete || s.Projects.Outcome != p.Complete {
		v.CheckBlocked = "扫描不完整。请处理目录问题后重新扫描。"
		return v
	}
	v.ByRoot = make(map[p.CanonicalPath]p.Assessment)
	v.inspectedAt = make(map[p.CanonicalPath]time.Time)
	inspect := a.inspector(v.inspectedAt)
	for _, c := range s.Catalog.Checkouts {
		if ctx.Err() != nil {
			break
		}
		f, _ := inspect(ctx, c)
		var last *p.Observation
		if o, ok := s.Records.Observations[c.Root]; ok {
			last = &o
		}
		v.ByRoot[c.Root] = eligibility.Evaluate(c, f, last)
	}
	return v
}

func (a *App) WindowOpened() {
	if a.windowOpen || a.exiting {
		return
	}
	a.windowOpen = true
	a.DismissCheckSummary()
	a.pendingOpen = a.inFlight == nil
	a.checkOnOpen()
}

func (a *App) WindowClosed() {
	a.windowOpen, a.pendingOpen = false, false
	if a.model.Peek().Inspection != nil {
		a.CloseInspection()
	}
	if r := a.model.Peek().Reader; r != nil && r.ReadingFile {
		a.CloseReader()
	}
}

func (a *App) checkOnOpen() {
	m := a.model.Peek()
	if !a.pendingOpen || m.Loading || len(m.PendingExposure) > 0 {
		return
	}
	a.pendingOpen = false
	if last := m.LastChecked(); !last.IsZero() && a.now().Sub(last) <= 24*time.Hour {
		return
	}
	for _, v := range m.ByRoot {
		switch v.State {
		case p.NoRemote, p.Detached, p.NoUpstream, p.UpstreamMismatch, p.SiblingConflict:
			continue
		}
		a.CheckNow()
		return
	}
}

func (a *App) DismissCheckSummary() {
	m := a.model.Peek()
	if m.Summary != nil {
		m.Summary, m.HistoryError = nil, nil
		a.model.Set(m)
	}
}

// CheckNow 冻结全量范围。后台只投递逐项结果，不等待窗口处理回调。
func (a *App) CheckNow() {
	m := a.model.Peek()
	if !a.windowOpen || a.inFlight != nil || len(m.PendingExposure) > 0 || m.Loading || m.CheckBlocked != "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	op := &operation{cancel: cancel, done: make(chan struct{}), initialSlots: m.Records.Observations}
	a.inFlight = op
	m.Summary, m.HistoryError, m.Errors = nil, nil, nil
	m.Progress = &Progress{Pending: make(map[p.CanonicalPath]bool)}
	for root := range m.ByRoot {
		m.Progress.Pending[root] = true
	}
	a.model.Set(m)
	scope := p.Scope{Scan: m.Outcome, Catalog: m.Catalog, Records: m.Records}
	at := make(map[p.CanonicalPath]time.Time)
	runner := checkrun.New(a.inspector(at), a.fetch, a.registry, a.audit.RecordCheckRun)
	run := func() {
		defer close(op.done)
		defer cancel()
		var copies copyBatch
		runner.Check(ctx, scope, func(e p.Event) {
			// 总数事件在所有检出身份绑定后发出，此时才可取回副本历史。
			if e.Result == "" && e.Summary == nil {
				copies = a.compareCopies(ctx, m.Scan)
			}
			inspected := at[e.Checkout.Root]
			publish := func() {
				if !a.exiting {
					a.applyCheck(e, inspected, copies)
				}
			}
			if a.post == nil {
				publish()
				return
			}
			a.post(func() {
				if a.model.Peek().Loading {
					a.afterScan = append(a.afterScan, publish)
					return
				}
				publish()
			})
		})
	}
	if a.post == nil {
		run()
		return
	}
	go run()
}

// 回传只改当前 Signal 的检查字段和本项已保存的观察。重扫期间先等新范围发布。
func (a *App) applyCheck(e p.Event, inspected time.Time, copies copyBatch) {
	m := a.model.Peek()
	if e.Summary != nil {
		if m.CheckBlocked == "" {
			m.copyHistory = copies.history
			m.Copies = copies.results
			if a.inFlight.rescanned {
				m.Copies = copies.compare(m.Scan)
			}
		}
		a.inFlight = nil
		m.Progress = nil
		m.Summary, m.HistoryError = e.Summary, e.Err
	} else {
		progress := *m.Progress
		progress.Total = e.Total
		m.Progress = &progress
		if e.Result != "" {
			a.applyResult(&m, e, inspected)
		}
	}
	a.model.Set(m)
}

func (a *App) applyResult(m *SkillReadModel, e p.Event, inspected time.Time) {
	root := e.Checkout.Root
	m.Progress.Pending = maps.Clone(m.Progress.Pending)
	delete(m.Progress.Pending, root)
	if e.Result != p.CheckSkipped {
		m.Progress.Completed++
	}
	// 逐根只接纳登记当前仍持有的提交。拒写保留旧槽，但不能沿用它的资格。
	if e.Observation != nil && m.Blocked == nil {
		current, ok := a.registry.Observation(root)
		if !ok {
			e.Observation = nil
		} else if current != *e.Observation {
			return
		} else if previous, exists := m.Records.Observations[root]; !exists || previous != current {
			records := make(map[p.CanonicalPath]p.Observation, len(m.Records.Observations)+1)
			maps.Copy(records, m.Records.Observations)
			records[root] = current
			m.Records.Observations = records
		}
	}
	if m.CheckBlocked != "" || !slices.Contains(m.Catalog.Checkouts, e.Checkout) {
		return
	}
	facts := e.Assessment.Facts
	if m.inspectedAt[root].After(inspected) {
		if e.Result == p.CheckSkipped {
			return
		}
		facts = m.ByRoot[root].Facts
	}
	// 拒写没有新观察。已结算的进度属于原批次，错误只属于原检出和原槽。
	if e.Err != nil && e.Observation == nil && a.inFlight.rescanned &&
		!sameCheckTarget(e.Assessment.Facts, facts, a.inFlight.initialSlots[root], m.Records.Observations[root]) {
		return
	}
	m.ByRoot = maps.Clone(m.ByRoot)
	m.ByRoot[root] = eligibility.Evaluate(e.Checkout, facts, e.Observation)
	if e.Err != nil {
		errs := make(map[p.CanonicalPath]error, len(m.Errors)+1)
		maps.Copy(errs, m.Errors)
		errs[root] = e.Err
		m.Errors = errs
	}
}

func sameCheckTarget(before, current p.Facts, original, slot p.Observation) bool {
	return before.Identity == current.Identity && before.Upstream == current.Upstream && original == slot
}

// 已发布的错误不再进入桌面队列。只对同一检出且未换槽的项保留失败，不重复计数。
func (v *CheckView) resumeCheck(next Scan, previous SkillReadModel) {
	v.Progress = previous.Progress
	for _, c := range next.Catalog.Checkouts {
		root := c.Root
		err := previous.Errors[root]
		before := previous.ByRoot[root]
		now, ok := v.ByRoot[root]
		if err == nil || !ok || !sameCheckTarget(before.Facts, now.Facts, previous.Records.Observations[root], next.Records.Observations[root]) {
			continue
		}
		if v.Errors == nil {
			v.Errors = make(map[p.CanonicalPath]error)
		}
		v.Errors[root] = err
		v.ByRoot[root] = eligibility.Evaluate(c, now.Facts, before.Last)
	}
}

// reuseCheck 只沿用已发布的历史和摘要。副本以本轮扫描和本地完整目录为准。
func (v *CheckView) reuseCheck(s Scan, previous CheckView) {
	if v.CheckBlocked != "" {
		return
	}
	v.Summary, v.HistoryError = previous.Summary, previous.HistoryError
	v.copyHistory = previous.copyHistory
	v.Copies = copyBatch{history: v.copyHistory}.compare(s)
}

type copyBatch struct {
	results []p.CopyAssessment
	history map[p.SkillID]p.History
}

// 重扫后只对本批仍在库中的原件复用已有历史，按当前关联和完整目录重新判断。
func (b copyBatch) compare(s Scan) []p.CopyAssessment {
	var results []p.CopyAssessment
	for _, record := range s.Records.Managed {
		h, ok := b.history[record.ID]
		if !ok || !slices.ContainsFunc(s.Catalog.Skills, func(skill p.Skill) bool { return skill.ID == record.ID }) {
			continue
		}
		results = append(results, identity.CompareCopies([]p.ManagedSkill{record}, s.evidence, h)...)
	}
	return results
}

func (a *App) compareCopies(ctx context.Context, s Scan) copyBatch {
	histories := make(map[string]p.History)
	copies := copyBatch{history: make(map[p.SkillID]p.History)}
	for _, record := range s.Records.Managed {
		if ctx.Err() != nil {
			break
		}
		if record.ID.Source != p.SourceKey(record.CheckoutRoot) || record.ID.RelativeDir != "" {
			continue
		}
		for _, skill := range s.Catalog.Skills {
			if skill.ID != record.ID {
				continue
			}
			var h p.History
			if skill.Upstream != nil {
				name := skill.Upstream.Repository
				var ok bool
				h, ok = histories[name]
				if !ok {
					h, _ = a.history(ctx, name)
					histories[name] = h
				}
			}
			copies.history[record.ID] = h
			copies.results = append(copies.results, identity.CompareCopies([]p.ManagedSkill{record}, s.evidence, h)...)
			break
		}
	}
	return copies
}

// TerminateInFlight 只在实际退出调用。关窗常驻时保留运行槽。
func (a *App) TerminateInFlight() {
	a.WindowClosed()
	a.exiting = true
	a.cancelLoad()
	if a.scanning != nil {
		a.scanning.cancel()
	}
	if op := a.inFlight; op != nil {
		op.cancel()
		<-op.done
		a.inFlight = nil
		m := a.model.Peek()
		m.Progress = nil
		if m.Updates.Busy() {
			m.Updates = UpdateView{}
		}
		a.model.Set(m)
	}
	if a.scanning != nil {
		<-a.scanning.done
		a.scanning = nil
	}
	a.model.Peek().Preview.discard()
	a.previewReads.Wait()
	if a.exposureTail != nil {
		<-a.exposureTail.done
	}
}
