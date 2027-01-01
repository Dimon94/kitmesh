package app

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/eligibility"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

var _ p.UpdateApp[SkillReadModel] = (*App)(nil)

type UpdatePhase string

const (
	UpdateChecking   UpdatePhase = "checking"
	UpdateShown      UpdatePhase = "shown"
	UpdateApplying   UpdatePhase = "applying"
	UpdateRefreshing UpdatePhase = "refreshing"
	UpdateReported   UpdatePhase = "reported"
	UpdateCancelled  UpdatePhase = "cancelled"
)

type UpdateView struct {
	Requested                p.UpdateSelection
	Previous                 []p.Result
	Kept                     []p.Result
	All                      bool
	Phase                    UpdatePhase
	Review                   p.Review
	Hidden                   p.UpdateSelection
	Results                  []p.Result
	Err, HistoryErr, ScanErr error
}

func (v UpdateView) Busy() bool {
	return v.Phase == UpdateChecking || v.Phase == UpdateShown || v.Phase == UpdateApplying || v.Phase == UpdateRefreshing
}

func (m SkillReadModel) AllUpdates() p.UpdateSelection {
	var all p.UpdateSelection
	for _, c := range m.Candidates() {
		all.Roots = append(all.Roots, c.Target.Checkout.Root)
	}
	for _, c := range m.Copies {
		if c.State == p.CopyUpdateAvailable {
			all.Originals = append(all.Originals, c.Dir)
		}
	}
	return all
}

func (m SkillReadModel) HiddenUpdates(s p.UpdateSelection) p.UpdateSelection {
	visible := map[p.RowID]bool{}
	if m.Query != "" {
		for _, g := range m.Library.Groups {
			for _, r := range g.Rows {
				visible[r.RowID] = true
			}
		}
	} else {
		projects := m.ActiveScope() == Projects
		for _, k := range m.Catalog.Skills {
			visible[k.RowID] = (k.Workspace != "") == projects
		}
	}
	return readmodel.HiddenUpdates(m.Catalog, s, visible, m.Query != "")
}

func (m SkillReadModel) AllUpdatesSelected() bool {
	all := m.AllUpdates()
	if len(all.Roots)+len(all.Originals) == 0 {
		return false
	}
	for _, root := range all.Roots {
		if !slices.Contains(m.SelectedUpdates.Roots, root) {
			return false
		}
	}
	for _, dir := range all.Originals {
		if !slices.Contains(m.SelectedUpdates.Originals, dir) {
			return false
		}
	}
	return true
}

func (a *App) ToggleSelectAllUpdates() {
	m := a.model.Peek()
	if a.exiting || a.inFlight != nil || m.Loading || len(m.PendingExposure) > 0 || m.CheckBlocked != "" {
		return
	}
	all := m.AllUpdates()
	if len(all.Roots)+len(all.Originals) == 0 {
		if len(m.SelectedUpdates.Roots)+len(m.SelectedUpdates.Originals) == 0 {
			return
		}
		m.SelectedUpdates = p.UpdateSelection{}
		a.model.Set(m)
		return
	}
	if m.AllUpdatesSelected() {
		m.SelectedUpdates = p.UpdateSelection{}
	} else {
		m.SelectedUpdates = p.UpdateSelection{Roots: slices.Clone(all.Roots), Originals: slices.Clone(all.Originals)}
	}
	a.model.Set(m)
}

func (a *App) ToggleUpdate(path p.CanonicalPath) {
	m := a.model.Peek()
	if a.exiting || a.inFlight != nil || m.Loading || len(m.PendingExposure) > 0 || m.CheckBlocked != "" {
		return
	}
	toggle := func(paths []p.CanonicalPath) []p.CanonicalPath {
		paths = slices.Clone(paths)
		if i := slices.Index(paths, path); i >= 0 {
			return slices.Delete(paths, i, i+1)
		}
		return append(paths, path)
	}
	all := m.AllUpdates()
	switch {
	case slices.Contains(all.Roots, path):
		m.SelectedUpdates.Roots = toggle(m.SelectedUpdates.Roots)
	case slices.Contains(all.Originals, path):
		m.SelectedUpdates.Originals = toggle(m.SelectedUpdates.Originals)
	default:
		return
	}
	a.model.Set(m)
}

func (m *SkillReadModel) retainUpdates(next Scan, view CheckView) {
	for _, c := range next.Catalog.Checkouts {
		if obs, ok := m.invalidUpdates[c.Root]; ok && obs == next.Records.Observations[c.Root] && view.ByRoot != nil {
			view.ByRoot[c.Root] = eligibility.Evaluate(c, view.ByRoot[c.Root].Facts, nil)
		}
	}
	old := m.SelectedUpdates
	if len(old.Roots)+len(old.Originals) == 0 {
		return
	}
	m.SelectedUpdates = p.UpdateSelection{}
	for _, c := range eligibility.Candidates(next.Outcome, next.Catalog, view.ByRoot) {
		root := c.Target.Checkout.Root
		if !slices.Contains(old.Roots, root) {
			continue
		}
		for _, prev := range m.Candidates() {
			if prev.Target == c.Target && slices.Equal(prev.Skills, c.Skills) && sameBindings(m.Catalog, next.Catalog, c.Skills) {
				m.SelectedUpdates.Roots = append(m.SelectedUpdates.Roots, root)
			}
		}
	}
	for _, c := range view.Copies {
		if c.State != p.CopyUpdateAvailable || !slices.Contains(old.Originals, c.Dir) || !slices.Contains(m.Copies, c) {
			continue
		}
		for _, o := range next.Records.Originals {
			if o.Path == c.Dir && o.Anchor != nil && slices.ContainsFunc(m.Records.Originals, func(prev p.Original) bool { return reflect.DeepEqual(prev, o) }) && sameBindings(m.Catalog, next.Catalog, []p.SkillID{{Source: p.SourceKey(c.Dir)}}) {
				m.SelectedUpdates.Originals = append(m.SelectedUpdates.Originals, c.Dir)
			}
		}
	}
}

func sameBindings(before, after p.Catalog, ids []p.SkillID) bool {
	for path, b := range before.Mappings {
		if slices.Contains(ids, b.Target) && (b.State != p.Valid || after.Mappings[path] != b) {
			return false
		}
	}
	for path, b := range after.Mappings {
		if slices.Contains(ids, b.Target) && before.Mappings[path] != b {
			return false
		}
	}
	return true
}

// 等待确认期间保留原上下文和槽。退出只等后台工作返回，不等待桌面队列。
func (a *App) updateWork(op *operation, work func()) {
	done := make(chan struct{})
	op.done = done
	run := func() { defer close(done); work() }
	if a.post == nil {
		run()
	} else {
		go run()
	}
}

func (a *App) publishUpdate(op *operation, change func(*SkillReadModel)) {
	publish := func() {
		if a.exiting || a.inFlight != op {
			return
		}
		m := a.model.Peek()
		change(&m)
		if !m.Updates.Busy() {
			op.cancel()
			a.inFlight = nil
		}
		if m.Updates.Phase == UpdateReported && m.Reader != nil && len(m.Updates.Results) > 0 {
			reader := m.Reader
			m.Reader = nil
			a.publish(m)
			if m.canResume(reader) {
				a.Read(reader.RowID, reader.File)
			}
			return
		}
		a.publish(m)
	}
	if a.post == nil {
		publish()
	} else {
		a.post(publish)
	}
}

// Runner 用 Cancel 消费未执行的计划。原页披露失效属于核对阻断，不能记为用户取消。
// Cancel 同步追加，期间始终独占操作槽。
func (a *App) recordUpdate(event p.UpdateEvent) error {
	if event.Outcome == p.UpdateCancelled && a.rejectingDisclosure {
		event.Outcome, event.FailureReason, event.Plan = p.UpdateFailed, p.PreconditionChanged, nil
	}
	return a.audit.RecordUpdate(event)
}

func (a *App) ReviewUpdates(s p.UpdateSelection) { a.reviewUpdates(s, nil, false, nil) }

// UpdateCheckout 仅消费已在原页披露的单个检出。核对后使用 Runner 的冻结计划。
func (a *App) UpdateCheckout(shown p.CheckoutPlan) {
	a.reviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{shown.Candidate.Target.Checkout.Root}}, &shown, false, nil)
}

func (a *App) reviewUpdates(s p.UpdateSelection, shown *p.CheckoutPlan, all bool, visible map[p.RowID]bool) {
	m := a.model.Peek()
	if a.exiting || a.inFlight != nil || m.Loading || len(m.PendingExposure) > 0 || m.CheckBlocked != "" || len(s.Roots)+len(s.Originals) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	op := &operation{ctx: ctx, cancel: cancel}
	a.inFlight = op
	s = p.UpdateSelection{Roots: slices.Clone(s.Roots), Originals: slices.Clone(s.Originals)}
	v := UpdateView{Phase: UpdateChecking, Requested: s, All: all}
	if visible == nil {
		v.Hidden = m.HiddenUpdates(s)
	} else {
		v.Hidden = readmodel.HiddenUpdates(m.Catalog, s, visible, m.Query != "")
	}
	if all {
		for _, copy := range m.Copies {
			if copy.State == p.CopyUpdateAvailable {
				continue
			}
			reason := copy.Reason
			if copy.State == p.CopyCurrent {
				reason = "已是最新。"
			}
			v.Kept = append(v.Kept, p.Result{Stage: p.UpdateReview, Outcome: p.UpdateSkipped, Path: copy.Dir, Reason: reason, Recovery: copy.Recovery})
		}
		for _, root := range m.Catalog.Checkouts {
			if assessment := m.ByRoot[root.Root]; assessment.State != p.UpdateAvailable {
				v.Kept = append(v.Kept, p.Result{Stage: p.UpdateReview, Outcome: p.UpdateSkipped, Path: root.Root, Reason: assessment.Name + "。" + assessment.Reason, Recovery: assessment.Recovery})
			}
		}
	}
	if m.Summary != nil && len(s.Roots)+len(s.Originals) == 1 {
		for _, r := range m.Updates.Results {
			if r.Outcome == p.UpdateFailed && (slices.Contains(s.Roots, r.Path) || slices.Contains(s.Originals, r.Path)) {
				v.Previous = slices.Concat(m.Updates.Results, m.Updates.Review.Excluded, m.Updates.Kept)
			}
		}
	}
	m.Summary, m.HistoryError = nil, nil
	m.Updates = v
	m.SelectedUpdates = p.UpdateSelection{}
	a.model.Set(m)
	a.updateWork(op, func() {
		var excluded []p.Result
		// 改指后只用用户核对前看到的身份，不能沿新链接读取目标。
		block := func(e p.UpdateEvent) {
			if slices.ContainsFunc(excluded, func(r p.Result) bool { return r.Path == e.Checkout }) {
				return
			}
			r := changedTarget(e.Checkout)
			if ctx.Err() == nil && e.Target.Source != "" {
				e.RunID = rand.Text()
				e.Phase, e.Outcome, e.FailureReason = p.UpdateTerminal, r.Outcome, r.FailureReason
				r.RunID = e.RunID
				r.HistoryErr = a.recordUpdate(e)
			}
			excluded = append(excluded, r)
		}
		s.Roots = slices.DeleteFunc(slices.Clone(s.Roots), func(root p.CanonicalPath) bool {
			actual, err := filepath.EvalSymlinks(string(root))
			if err == nil && p.CanonicalPath(actual) == root && slices.ContainsFunc(m.Catalog.Checkouts, func(c p.Checkout) bool { return c.Root == root }) {
				return false
			}
			event := p.UpdateEvent{Checkout: root}
			for _, c := range m.Candidates() {
				if c.Target.Checkout.Root == root {
					event.Target = c.Skills[0]
					event.Branch, event.Upstream = c.Target.Identity.Branch, c.Target.Identity.UpstreamRef
					break
				}
			}
			block(event)
			return true
		})
		bindings := make(map[p.CanonicalPath]p.ManagedSkill, len(s.Originals))
		s.Originals = slices.DeleteFunc(slices.Clone(s.Originals), func(dir p.CanonicalPath) bool {
			for _, r := range m.Records.Managed {
				if r.CheckoutRoot == dir && r.ID == (p.SkillID{Source: p.SourceKey(dir)}) && r.Upstream != nil {
					bindings[dir] = r
					return false
				}
			}
			event := p.UpdateEvent{Checkout: dir}
			for _, c := range m.Copies {
				if c.Dir == dir && c.Source.Source != "" {
					event.Target = p.SkillID{Source: p.SourceKey(dir)}
					event.Branch = strings.TrimPrefix(string(c.Source.Source), "github.com/")
					event.Upstream = path.Join(c.Source.RelativeDir, "SKILL.md")
					break
				}
			}
			block(event)
			return true
		})
		review, err := a.updates.Review(ctx, s)
		// 仅磁盘关联丢失时 Runner 无法写终态。沿用该项的运行标识和原关联。
		for i := range review.Excluded {
			r := &review.Excluded[i]
			if original, ok := bindings[r.Path]; ok && r.FailureReason == p.IdentityChanged && ctx.Err() == nil {
				r.HistoryErr = a.recordUpdate(p.UpdateEvent{
					RunID: r.RunID, Phase: p.UpdateTerminal, Outcome: r.Outcome, FailureReason: r.FailureReason,
					Target: original.ID, Checkout: r.Path, Branch: original.Upstream.Repository, Upstream: original.Upstream.File,
				})
			}
		}
		review.Excluded = append(review.Excluded, excluded...)
		auto := false
		if shown != nil && review.ID != "" && ctx.Err() == nil {
			if len(review.Roots) == 1 && reflect.DeepEqual(*shown, review.Roots[0]) {
				auto = true
			} else {
				a.rejectingDisclosure = true
				historyErr := a.updates.Cancel(review.ID)
				a.rejectingDisclosure = false
				result := changedTarget(shown.Candidate.Target.Checkout.Root)
				result.FailureReason = p.PreconditionChanged
				result.HistoryErr = historyErr
				review = p.Review{Excluded: []p.Result{result}}
			}
		}
		a.publishUpdate(op, func(m *SkillReadModel) {
			m.Updates.Review, m.Updates.Err = review, err
			m.Updates.Phase = UpdateReported
			if review.ID != "" {
				m.Updates.Phase = UpdateShown
				if auto {
					m.Updates.Phase = UpdateApplying
					m.Updates.Review.ID = ""
				}
			}
			for _, r := range review.Excluded {
				m.invalidateRoot(r.Path)
			}
		})
		if auto {
			a.applyUpdates(op, review.ID, m.CheckView)
		}
	})
}

func changedTarget(path p.CanonicalPath) p.Result {
	return p.Result{Path: path, Stage: p.UpdateReview, Outcome: p.UpdateFailed, FailureReason: p.IdentityChanged, Reason: "目录或披露范围已变化。", Recovery: "请重新扫描后核对原位置。"}
}

func (a *App) DismissUpdates() {
	m := a.model.Peek()
	if m.Updates.Phase == UpdateReported || m.Updates.Phase == UpdateCancelled {
		m.Updates = UpdateView{}
		a.model.Set(m)
	}
}

func (m *SkillReadModel) invalidateRoot(path p.CanonicalPath) {
	if v, ok := m.ByRoot[path]; ok {
		m.invalidUpdates = maps.Clone(m.invalidUpdates)
		if m.invalidUpdates == nil {
			m.invalidUpdates = make(map[p.CanonicalPath]p.Observation)
		}
		m.invalidUpdates[path] = m.Records.Observations[path]
		m.ByRoot = maps.Clone(m.ByRoot)
		m.ByRoot[path] = eligibility.Evaluate(p.Checkout{Root: path, Source: p.SourceKey(v.Facts.Identity.NormalizedRemoteURL)}, v.Facts, nil)
	}
}

func (a *App) CancelUpdates(id p.ReviewID) {
	m := a.model.Peek()
	if m.Updates.Phase != UpdateShown || m.Updates.Review.ID != id {
		return
	}
	m.Updates.HistoryErr = a.updates.Cancel(id)
	for _, plan := range m.Updates.Review.Roots {
		m.invalidateRoot(plan.Candidate.Target.Checkout.Root)
	}
	m.Updates.Phase = UpdateCancelled
	m.Updates.Review.ID = ""
	a.inFlight.cancel()
	a.inFlight = nil
	a.model.Set(m)
}

func (a *App) ConfirmUpdates(id p.ReviewID) {
	m := a.model.Peek()
	if m.Updates.Phase != UpdateShown || m.Updates.Review.ID != id {
		return
	}
	op := a.inFlight
	m.Updates.Phase = UpdateApplying
	m.Updates.Review.ID = ""
	a.model.Set(m)
	a.updateWork(op, func() { a.applyUpdates(op, id, m.CheckView) })
}

func (a *App) applyUpdates(op *operation, id p.ReviewID, previous CheckView) {
	err := a.updates.Apply(op.ctx, id, func(r p.Result) {
		a.publishUpdate(op, func(current *SkillReadModel) {
			v := &current.Updates
			v.Results = append(slices.Clip(v.Results), r)
			if len(v.Results) == len(v.Review.Roots)+len(v.Review.Originals) {
				v.Phase = UpdateRefreshing
			}
		})
	})
	if op.ctx.Err() != nil {
		return
	}
	next := a.scanForDisplay(op.ctx, a.registry.Load)
	view := a.inspect(op.ctx, next)
	view.reuseCheck(next, previous)
	a.publishUpdate(op, func(current *SkillReadModel) {
		current.retainUpdates(next, view)
		current.Scan, current.CheckView = next, view
		current.Updates.Phase, current.Updates.Err = UpdateReported, err
		for _, r := range current.Updates.Results {
			if r.Outcome == p.UpdateFailed {
				current.invalidateRoot(r.Path)
			}
		}
		if next.Blocked != nil {
			current.Updates.ScanErr = next.Blocked
		} else if next.Outcome != p.Complete || next.Projects.Outcome != p.Complete {
			current.Updates.ScanErr = errors.New("扫描不完整。请核对目录后重新扫描。")
		}
	})
}

// 保留正在阅读的实际目录。只有本轮成功换入的原件可以使用新目录身份。
func (m SkillReadModel) canResume(r *Selection) bool {
	for _, skill := range m.Catalog.Skills {
		if skill.RowID == r.RowID && skill.ID == r.ID && skill.Dir == r.Dir {
			return skill.DirectoryID == r.DirectoryID || slices.ContainsFunc(m.Updates.Results, func(result p.Result) bool {
				return result.Stage == p.UpdateReplace && result.Outcome == p.UpdateSuccess && result.Path == r.Dir
			})
		}
	}
	return slices.ContainsFunc(m.Catalog.Unattributed, func(row p.Row) bool {
		return row.RowID == r.RowID && row.Dir == r.Dir && row.DirectoryID == r.DirectoryID
	})
}

// 筛选只决定哪些目录需要额外标明，不能缩小全部更新的范围。
func (a *App) ReviewListUpdates(visible map[p.RowID]bool, all bool) {
	m := a.model.Peek()
	selection := m.SelectedUpdates
	if all {
		selection = m.AllUpdates()
	}
	a.reviewUpdates(selection, nil, all, visible)
}

// 普通检出只影响扫描已知的读者。受管入口需要 Projection 核实，先走原位确认。
func (m SkillReadModel) DisclosedCheckout(c p.Candidate) (p.CheckoutPlan, bool) {
	root := c.Target.Checkout.Root
	for _, managed := range m.Records.Managed {
		if managed.CheckoutRoot == root && slices.Contains(c.Skills, managed.ID) {
			return p.CheckoutPlan{}, false
		}
	}
	plan := p.CheckoutPlan{Candidate: c, Behind: m.ByRoot[root].Facts.Position.Behind, Impact: p.Impact{Operation: projection.UpdateExisting}}
	for _, e := range m.entries {
		if e.WorktreeRoot != root && e.Dir != root && (e.Projection == nil || e.Projection.CheckoutRoot != root) && !slices.Contains(c.Skills, m.Catalog.Mappings[e.Dir].Target) {
			continue
		}
		for _, host := range e.Hosts {
			plan.Readers = append(plan.Readers, p.Reach{Host: host, Path: e.AsFound, Kind: p.ReachReader})
		}
	}
	return plan, true
}
