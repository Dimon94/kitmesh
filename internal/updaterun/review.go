package updaterun

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/eligibility"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
)

var (
	_          p.ReviewUpdates = (*Runner)(nil).Review
	_          p.ApplyUpdates  = (*Runner)(nil).Apply
	_          p.CancelUpdates = (*Runner)(nil).Cancel
	errExpired                 = errors.New("本次更新范围已失效。请重新核对。")
)

// App 持有操作槽。Runner 只保留当前确认和本会话已失效的检查依据。
type Runner struct {
	l       p.Locations
	reg     *registry.Registry
	g       *git.Git
	proj    *projection.Projection
	record  p.RecordUpdate
	mu      sync.Mutex
	id      p.ReviewID
	pending []item
	invalid map[p.CanonicalPath]p.Observation
}

func New(l p.Locations, reg *registry.Registry, g *git.Git, proj *projection.Projection, record p.RecordUpdate) *Runner {
	return &Runner{l: l, reg: reg, g: g, proj: proj, record: record, invalid: make(map[p.CanonicalPath]p.Observation)}
}

type scope struct {
	records       p.Records
	catalog       p.Catalog
	scan          p.ScanResult
	evidence      p.LocalEvidence
	changedCopies map[p.CanonicalPath]p.Issue
}

func (r *Runner) scan(ctx context.Context, confirmedCopies map[p.CanonicalPath]bool) (scope, error) {
	var s scope
	if err := ctx.Err(); err != nil {
		return s, err
	}
	records, err := r.reg.Load()
	if err != nil {
		return s, err
	}
	s.records = records
	projects := discovery.ScanProjectsContext(ctx, r.l.Home, records.ProjectRoots)
	s.scan = projects.WithPersonal(discovery.ScanContext(ctx, discovery.Roots(r.l.Home), records.Originals))
	if err := ctx.Err(); err != nil {
		return s, err
	}
	if s.scan.Outcome != p.Complete {
		s.changedCopies = changedCopyIssues(s.scan.Issues, records.Originals, confirmedCopies)
		if projects.Outcome != p.Complete || len(s.changedCopies) == 0 || len(s.changedCopies) != len(s.scan.Issues) {
			return s, errors.New("扫描不完整。请核对目录后重新扫描。")
		}
		// 只在本轮执行范围内隔离失配原件，让其余已读位置独立归因。
		s.scan.Outcome, s.scan.Issues = p.Complete, nil
	}
	s.evidence = identity.ReadEvidenceContext(ctx, r.l, s.scan, records)
	s.catalog = identity.Resolve(s.scan, records, s.evidence)
	return s, ctx.Err()
}

// 执行时只隔离已确认原件的目录身份变化。其他扫描问题仍阻断。
func changedCopyIssues(issues []p.Issue, originals []p.Original, confirmed map[p.CanonicalPath]bool) map[p.CanonicalPath]p.Issue {
	changed := make(map[p.CanonicalPath]p.Issue)
	for _, o := range originals {
		if !confirmed[o.Path] || o.Anchor == nil {
			continue
		}
		found := o.AsFound
		if found == "" {
			found = string(o.Path)
		}
		i := slices.IndexFunc(issues, func(issue p.Issue) bool { return issue.Path == found })
		if i < 0 {
			continue
		}
		actual, err := discovery.OriginalAt(o.Path)
		if errors.Is(err, os.ErrNotExist) || err == nil && (actual.Path != o.Path || actual.Anchor == nil || *actual.Anchor != *o.Anchor) {
			changed[o.Path] = issues[i]
		}
	}
	return changed
}

type item struct {
	event       p.UpdateEvent
	root        *p.CheckoutPlan
	copy        *p.CopyPlan
	observation p.Observation
	mappings    map[p.CanonicalPath]p.SkillID
}

func (i item) impact() p.Impact {
	if i.root != nil {
		return i.root.Impact
	}
	return i.copy.Impact
}

// 返回给界面的切片不能修改待执行范围。
func disclosure(v p.Impact) p.Impact {
	v.Skipped = slices.Clone(v.Skipped)
	v.Targets = slices.Clone(v.Targets)
	for j := range v.Targets {
		t := &v.Targets[j]
		if t.Original.Anchor != nil {
			t.Original.Anchor = new(*t.Original.Anchor)
		}
		t.Preserved = slices.Clone(t.Preserved)
		for k := range t.Preserved {
			t.Preserved[k].Hosts = slices.Clone(t.Preserved[k].Hosts)
		}
		t.Work.EntryFiles = slices.Clone(t.Work.EntryFiles)
		t.Work.IndexFiles = slices.Clone(t.Work.IndexFiles)
		if t.Work.IndexIssue != nil {
			t.Work.IndexIssue = new(*t.Work.IndexIssue)
		}
		if t.Work.RuleIssue != nil {
			t.Work.RuleIssue = new(*t.Work.RuleIssue)
		}
	}
	return v
}

func (r *Runner) Review(ctx context.Context, selection p.UpdateSelection) (p.Review, error) {
	var out p.Review
	if !r.mu.TryLock() {
		return out, errExpired
	}
	defer r.mu.Unlock()
	if r.id != "" {
		return out, errExpired
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return out, errors.New("找不到 Git。请安装后重新扫描。")
	}
	s, err := r.scan(ctx, nil)
	if err != nil {
		return out, err
	}
	var pending []item
	for kind, paths := range [][]p.CanonicalPath{selection.Roots, selection.Originals} {
		seen := map[p.CanonicalPath]bool{}
		for _, path := range paths {
			if err := ctx.Err(); err != nil {
				return p.Review{}, err
			}
			if kind == 0 {
				if actual, err := filepath.EvalSymlinks(string(path)); err == nil {
					path = p.CanonicalPath(actual)
				}
			}
			if seen[path] {
				continue
			}
			seen[path] = true
			i := item{event: p.UpdateEvent{RunID: rand.Text(), Checkout: path}}
			var failure error
			if kind == 0 {
				failure = r.checkout(ctx, s, &i)
			} else {
				failure = r.original(ctx, s, &i)
			}
			if err := ctx.Err(); err != nil {
				return p.Review{}, err
			}
			if failure != nil {
				if errors.Is(failure, git.ErrUpToDate) {
					out.Excluded = append(out.Excluded, p.Result{RunID: i.event.RunID, Path: path, Stage: p.UpdateReview, Outcome: p.UpdateSkipped, Reason: "已是最新。"})
					continue
				}
				result := failed(i, p.UpdateReview, gitFailure(failure))
				if i.event.Target.Source != "" && i.event.Branch != "" && i.event.Upstream != "" {
					result.HistoryErr = r.terminal(i, p.UpdateFailed, result.FailureReason, false)
				}
				if kind == 0 {
					r.invalid[path] = s.records.Observations[path]
				}
				out.Excluded = append(out.Excluded, result)
				continue
			}
			i.mappings = s.bindings(i.event.Plan.AffectedSkills)
			pending = append(pending, i)
			if i.root != nil {
				v := *i.root
				v.Candidate.Skills = slices.Clone(v.Candidate.Skills)
				v.Readers = slices.Clone(v.Readers)
				v.Impact = disclosure(v.Impact)
				out.Roots = append(out.Roots, v)
			} else {
				v := *i.copy
				v.Readers = slices.Clone(v.Readers)
				v.Impact = disclosure(v.Impact)
				out.Originals = append(out.Originals, v)
			}
		}
	}
	if len(pending) > 0 {
		out.ID = p.ReviewID(rand.Text())
		r.id, r.pending = out.ID, pending
	}
	return out, nil
}

func changed(reason string) *git.UpdateError {
	return &git.UpdateError{FailureReason: p.PreconditionChanged, Reason: reason, Recovery: "请重新扫描并检查原位置。"}
}
func (r *Runner) checkout(ctx context.Context, s scope, i *item) error {
	path := i.event.Checkout
	var c p.Checkout
	for _, v := range s.catalog.Checkouts {
		if v.Root == path {
			c = v
			break
		}
	}
	if c.Root == "" {
		return changed("未找到可归因的检出。")
	}
	f, err := r.g.Inspect(ctx, c)
	if err != nil {
		return changed("无法读取检出状态。")
	}
	i.event.Branch, i.event.Upstream = f.Identity.Branch, f.Identity.UpstreamRef
	i.observation = s.records.Observations[path]
	a := eligibility.Evaluate(c, f, &i.observation)
	members := s.members(c)
	if len(members) == 0 {
		return changed("未找到已归因的成员。")
	}
	i.event.Target = members[0]
	if previous, ok := r.invalid[path]; ok && previous == i.observation {
		return changed("上次核对已失效。请重新检查。")
	}
	if a.Last == nil || !a.Last.Succeeded {
		return changed(a.Reason)
	}
	t := p.Target{Checkout: c, Identity: f.Identity, Upstream: f.Upstream}
	if err := r.g.Fetch(ctx, t); err != nil {
		return &git.UpdateError{FailureReason: p.FetchFailure, Reason: "无法取回指定上游。", Recovery: "核对上游和访问权限后重新检查。"}
	}
	now, err := r.g.Inspect(ctx, c)
	if err != nil || now.Identity != t.Identity || now.Upstream != t.Upstream {
		return changed("检出身份或上游已变化。")
	}
	current := i.observation
	current.RemoteTipSHA = now.TrackingSHA
	a = eligibility.Evaluate(c, now, &current)
	if a.State == p.UpToDate {
		return git.ErrUpToDate
	}
	candidates := eligibility.Candidates(s.scan.Outcome, s.catalog, map[p.CanonicalPath]p.Assessment{path: a})
	if len(candidates) != 1 {
		return &git.UpdateError{FailureReason: p.PreconditionChanged, Reason: a.Name + "。" + a.Reason, Recovery: a.Recovery}
	}
	candidate := candidates[0]
	if err := r.g.CheckMembers(ctx, candidate); err != nil {
		return err
	}
	impact, readers, err := r.exposure(ctx, s, path, candidate.Skills)
	if err != nil {
		return changed(err.Error())
	}
	i.root = &p.CheckoutPlan{Candidate: candidate, Behind: now.Position.Behind, Impact: impact, Readers: readers}
	i.event.Plan = &p.UpdatePlan{CurrentHeadSHA: candidate.Head, TargetSHA: candidate.Tip, BehindCount: i.root.Behind, AffectedSkills: candidate.Skills}
	return nil
}

func (s scope) members(c p.Checkout) []p.SkillID {
	var ids []p.SkillID
	for _, skill := range s.catalog.Skills {
		if slices.Contains(skill.Checkouts, c) && skill.ID.Source == c.Source && !slices.Contains(ids, skill.ID) {
			ids = append(ids, skill.ID)
		}
	}
	return ids
}

func (s scope) managed(path p.CanonicalPath) (p.ManagedSkill, p.DirectoryAnchor, bool) {
	for _, m := range s.records.Managed {
		if m.CheckoutRoot != path || m.ID != (p.SkillID{Source: p.SourceKey(path)}) {
			continue
		}
		for _, o := range s.records.Originals {
			if o.Path == path && o.Anchor != nil {
				return m, *o.Anchor, true
			}
		}
	}
	return p.ManagedSkill{}, p.DirectoryAnchor{}, false
}

func (r *Runner) original(ctx context.Context, s scope, i *item) error {
	path := i.event.Checkout
	m, anchor, ok := s.managed(path)
	if ok && m.Upstream == nil {
		copies := identity.CompareCopies([]p.ManagedSkill{m}, s.evidence, p.History{})
		if len(copies) == 1 && copies[0].State == p.CopyAmbiguous {
			return &git.UpdateError{FailureReason: p.PreconditionChanged, Reason: copies[0].Reason, Recovery: copies[0].Recovery}
		}
	}
	if !ok || m.Upstream == nil {
		return &git.UpdateError{FailureReason: p.IdentityChanged, Reason: "此目录没有已核实的接管关联。", Recovery: "请重新扫描并检查原位置。"}
	}
	i.event.Target, i.event.Branch, i.event.Upstream = m.ID, m.Upstream.Repository, m.Upstream.File
	actual, err := discovery.OriginalAt(path)
	if err != nil || actual.Anchor == nil || *actual.Anchor != anchor {
		return changed("原件目录身份已变化。")
	}
	h, err := r.g.History(ctx, m.Upstream.Repository)
	if err != nil {
		return &git.UpdateError{FailureReason: p.FetchFailure, Reason: "无法取回副本历史。", Recovery: "核对仓库后重新检查。"}
	}
	copies := identity.CompareCopies([]p.ManagedSkill{m}, s.evidence, h)
	if len(copies) != 1 {
		return changed("无法确认副本来源。")
	}
	a := copies[0]
	if a.State == p.CopyCurrent {
		return git.ErrUpToDate
	}
	if a.State != p.CopyUpdateAvailable {
		return &git.UpdateError{FailureReason: p.PreconditionChanged, Reason: a.Reason, Recovery: a.Recovery}
	}
	impact, readers, err := r.exposure(ctx, s, path, []p.SkillID{m.ID})
	if err != nil {
		return changed(err.Error())
	}
	i.copy = &p.CopyPlan{Copy: a, Anchor: anchor, Upstream: *m.Upstream, Impact: impact, Readers: readers}
	i.event.Plan = &p.UpdatePlan{CurrentHeadSHA: a.Base.Commit, TargetSHA: a.Tip.Commit, BehindCount: 1, AffectedSkills: []p.SkillID{m.ID}}
	return nil
}

// 同一安装从根技能改绑到同根子技能时，路径、读者和成员集合都可能不变。
func (s scope) bindings(ids []p.SkillID) map[p.CanonicalPath]p.SkillID {
	out := make(map[p.CanonicalPath]p.SkillID)
	for dir, m := range s.catalog.Mappings {
		if slices.Contains(ids, m.Target) {
			out[dir] = m.Target
		}
	}
	return out
}

func (r *Runner) exposure(ctx context.Context, s scope, path p.CanonicalPath, ids []p.SkillID) (p.Impact, []p.Reach, error) {
	var readers []p.Reach
	for dir, mapping := range s.catalog.Mappings {
		if slices.Contains(ids, mapping.Target) && mapping.State != p.Valid {
			return p.Impact{}, nil, fmt.Errorf("%s 的来源映射未核实。", dir)
		}
	}
	for _, entry := range s.scan.Entries {
		if entry.WorktreeRoot != path && entry.Dir != path && (entry.Projection == nil || entry.Projection.CheckoutRoot != path) && !slices.Contains(ids, s.catalog.Mappings[entry.Dir].Target) {
			continue
		}
		for _, host := range entry.Hosts {
			readers = append(readers, p.Reach{Host: host, Path: entry.AsFound, Kind: p.ReachReader})
		}
	}
	set := p.SelectionSet{Operation: projection.UpdateExisting}
	for _, claim := range s.records.Claims {
		if !slices.Contains(ids, claim.ID) {
			continue
		}
		for _, m := range s.records.Managed {
			if m.ID == claim.ID && m.CheckoutRoot == path {
				set.Items = append(set.Items, p.Selection{ID: m.ID, Host: claim.Host, Level: claim.Level, Location: p.Location{Root: path}})
			}
		}
	}
	if len(set.Items) == 0 {
		return p.Impact{Operation: set.Operation}, readers, nil
	}
	impact, err := r.proj.PreviewExposureContext(ctx, set, s.catalog, s.records)
	return impact, readers, err
}
