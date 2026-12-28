package projection

import (
	"cmp"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ p.PreviewExposure = (*Projection)(nil).PreviewExposure
	_ p.Reconcile       = (*Projection)(nil).Reconcile
	_ p.Withdraw        = (*Projection)(nil).Withdraw
)

type surfacePlan struct {
	impact       p.Impact
	approval     string
	exitApproval string
	records      p.Records
	catalog      p.Catalog
	entries      map[string]entryChange
	indexes      map[p.Host]surfaceIndex
	exit         *exitPlan
}

type entryChange struct {
	source  p.Entry
	before  entryDisk
	after   entryFiles
	readers []readerFact
}

type surfaceIndex struct {
	plan IndexPlan
	err  error
}

func approvalOf(value any) string {
	data, _ := json.Marshal(value)
	return bodyHash(data)
}

func (s *Projection) savePlan(plan *surfacePlan) p.Impact {
	plan.approval = approvalOf(plan.impact)
	if plan.impact.Exit != nil {
		plan.exitApproval = approvalOf(*plan.impact.Exit)
	}
	s.pending = plan
	return plan.impact
}

// PreviewExposure 只读个人目标。停用项可与启用项在一次披露中返回。
func (s *Projection) PreviewExposure(selection p.SelectionSet, catalog p.Catalog, records p.Records) (p.Impact, error) {
	s.surfaceMu.Lock()
	defer s.surfaceMu.Unlock()
	s.pending = nil
	if selection.Scope.Workspace != "" {
		return p.Impact{}, blocked(string(selection.Scope.Workspace), "请选择个人入口。")
	}
	plan := &surfacePlan{
		impact:  p.Impact{Scope: selection.Scope, Operation: selection.Operation},
		records: records, catalog: catalog, entries: make(map[string]entryChange), indexes: make(map[p.Host]surfaceIndex),
	}
	if selection.Operation == p.SelectIndexMode || selection.Operation == p.RepairIndex {
		if len(selection.Items) != 0 {
			return p.Impact{}, blocked(s.hostRoot(selection.Scope.Host), "索引操作只接受所选宿主。")
		}
		index, err := s.PreviewIndex(selection, nil, records)
		if err != nil {
			return p.Impact{}, err
		}
		if err := s.indexHostIssueIfUnavailable(selection.Scope.Host, s.profiles()); err != nil {
			return p.Impact{}, err
		}
		target := indexDisclosure(index)
		if err := outsideSources(target, records, catalog); err != nil {
			return p.Impact{}, err
		}
		plan.impact.Targets = []p.InstallTarget{target}
		plan.addIndex(selection.Scope.Host, index, nil)
		return s.savePlan(plan), nil
	}
	switch selection.Operation {
	case p.ChangeExposure, p.DisableExposure, p.ReleaseManagement:
	default:
		return p.Impact{}, blocked(s.locations.Home, "请选择有效的个人入口操作。")
	}
	profiles := s.profiles()
	scan := s.personalScan()
	origins := sources{make(map[p.CanonicalPath]p.ScanResult)}
	seen := make(map[string]bool)
	var exiting []p.InstallTarget
	for _, item := range selection.Items {
		if selection.Operation == p.ChangeExposure && item.Level == p.Unselected {
			continue
		}
		if item.Host == "" {
			item.Host = selection.Scope.Host
		}
		if selection.Scope.Host != "" && item.Host != selection.Scope.Host {
			return p.Impact{}, blocked(item.Entry.AsFound, "所选宿主超出确认范围。请重新选择。")
		}
		t, err := s.selectedTarget(item, selection.Operation, catalog, records)
		if err != nil {
			if selection.Operation != p.ChangeExposure || item.Level == p.Disabled {
				return p.Impact{}, err
			}
			plan.skip(p.InstallTarget{Claim: p.Claim{Host: item.Host, Level: item.Level},
				RowID: item.RowID, SelectedEntry: item.Entry, Path: item.Entry.AsFound}, err)
			continue
		}
		if selection.Operation == p.ReleaseManagement || t.Claim.Level == p.Disabled {
			exiting = append(exiting, t)
			continue
		}
		key := strings.ToLower(t.Path)
		if seen[key] {
			return p.Impact{}, blocked(t.Path, "同一入口被重复选择。请重新选择。")
		}
		seen[key] = true
		if err := s.indexHostIssueIfUnavailable(t.Claim.Host, profiles); err != nil {
			plan.skip(t, err)
			continue
		}
		change, err := s.prepareEntry(&t, item.Entry, catalog, records, scan, &origins, false)
		if err != nil {
			plan.skip(t, err)
			continue
		}
		plan.entries[t.Path] = change
		plan.impact.Targets = append(plan.impact.Targets, t)
	}
	if len(exiting) > 0 {
		if err := s.prepareExit(plan, exiting, profiles, scan, &origins); err != nil {
			return p.Impact{}, err
		}
	}
	plan.prepareIndexes(s)
	if len(plan.impact.Targets) == 0 && plan.exit == nil && len(plan.impact.Skipped) != 0 {
		return plan.impact, issueError(plan.impact.Skipped[0].Issues[0])
	}
	return s.savePlan(plan), nil
}

func (s *Projection) personalScan() p.ScanResult {
	return discovery.Scan(discovery.Roots(s.locations.Home), nil)
}

func (s *Projection) indexHostIssueIfUnavailable(host p.Host, profiles map[p.Host]p.Profile) error {
	if _, ok := profiles[host]; !ok {
		return s.indexHostIssue(host)
	}
	return nil
}

func originalPath(m p.ManagedSkill) p.CanonicalPath {
	return p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir)))
}

func originalFor(records p.Records, path p.CanonicalPath) (p.Original, bool) {
	i := slices.IndexFunc(records.Originals, func(o p.Original) bool { return o.Path == path })
	if i < 0 {
		return p.Original{}, false
	}
	return records.Originals[i], true
}

func (s *Projection) selectedTarget(item p.ExposureSelection, op p.SurfaceOperation, catalog p.Catalog, records p.Records) (p.InstallTarget, error) {
	entry := item.Entry
	if entry.Workspace != "" {
		return p.InstallTarget{}, blocked(entry.AsFound, "请选择实际个人入口。")
	}
	i := slices.IndexFunc(catalog.Skills, func(skill p.Skill) bool {
		return skill.RowID == item.RowID && skill.Workspace == ""
	})
	var skill p.Skill
	if i >= 0 {
		skill = catalog.Skills[i]
	} else if op == p.ReleaseManagement && entry.Dir != "" {
		for _, m := range records.Managed {
			if originalPath(m) == entry.Dir {
				if skill.ID.Source != "" {
					return p.InstallTarget{}, blocked(string(entry.Dir), "失联原件有多个接管锚点。请核对登记。")
				}
				skill.ID = m.ID
			}
		}
	}
	if skill.ID.Source == "" {
		return p.InstallTarget{}, blocked(entry.AsFound, "所选入口尚未归因。请先核实并绑定实际原件。")
	}
	m, owned := managed(records, skill.ID)
	_, exiting := claimFor(records, skill.ID, item.Host)
	if op == p.DisableExposure {
		item.Level = p.Disabled
	}
	if op == p.ReleaseManagement || item.Level == p.Disabled {
		if !owned || op != p.ReleaseManagement && item.Host != "" && !exiting {
			return p.InstallTarget{}, blocked(entry.AsFound, "所选入口没有可退出的接管关系或宿主主张。请查看使用位置。")
		}
	} else if !owned {
		root := entry.WorktreeRoot
		if root == "" && skill.ID == (p.SkillID{Source: p.SourceKey(entry.Dir)}) {
			root = entry.Dir
		}
		if root == "" || root != entry.Dir && !slices.Contains(skill.Checkouts, p.Checkout{Source: skill.ID.Source, Root: root}) {
			return p.InstallTarget{}, blocked(entry.AsFound, "无法核实所选原件的物理检出。请从实际原件重新选择。")
		}
		m = p.ManagedSkill{ID: skill.ID, CheckoutRoot: root, DirectorySlug: filepath.Base(string(entry.Dir))}
	}
	path := originalPath(m)
	if entry.Dir != path && (entry.Projection == nil || entry.Projection.ID != m.ID || entry.Projection.CheckoutRoot != m.CheckoutRoot) {
		return p.InstallTarget{}, blocked(entry.AsFound, "所选入口与接管记录的实际原件不一致。请重新选择。")
	}
	o, registered := originalFor(records, path)
	if !registered {
		found, err := discovery.OriginalAt(path)
		if err != nil {
			return p.InstallTarget{}, err
		}
		o = found
	}
	profile := hostprofile.ProfileFor(s.locations.Home, item.Host)
	if !safeSlug(m.DirectorySlug) || item.Host != "" && profile.Host == "" {
		return p.InstallTarget{}, blocked(entry.AsFound, "无法确定宿主或专属入口名称。请重新选择。")
	}
	c := p.Claim{ID: m.ID, Host: item.Host, Level: item.Level}
	if previous, existing := claimFor(records, c.ID, c.Host); existing && previous.Level == c.Level {
		c = previous
	}
	if item.Host != "" && op != p.ReleaseManagement {
		if reason := profile.Support(p.SurfaceScope{Host: c.Host}).Rejection(c.Level); reason != "" {
			return p.InstallTarget{}, blocked(entry.AsFound, reason)
		}
	}
	t := choice(c, o, m.CheckoutRoot, m.DirectorySlug, profile, records.IndexModes[c.Host])
	t.RowID, t.SelectedEntry = item.RowID, entry
	return t, nil
}

func (plan *surfacePlan) skip(t p.InstallTarget, err error) {
	r := readback(t)
	r.Entry, r.Index = p.VerificationNotExecuted, p.VerificationNotExecuted
	r.Issues = []p.Issue{issue(t.Path, err)}
	plan.impact.Skipped = append(plan.impact.Skipped, r)
}

func (plan *surfacePlan) addIndex(host p.Host, index IndexPlan, err error) {
	plan.indexes[host] = surfaceIndex{index, err}
	if err == nil {
		change := index.Change()
		if i := slices.IndexFunc(plan.impact.IndexChanges, func(old p.IndexChange) bool {
			return old.Host == change.Host && old.Path == change.Path
		}); i >= 0 {
			exiting := plan.impact.IndexChanges[i]
			change.After.Rows = slices.DeleteFunc(change.After.Rows, func(row p.IndexRow) bool {
				return slices.ContainsFunc(exiting.Before.Rows, func(old p.IndexRow) bool { return old.Path == row.Path }) &&
					!slices.ContainsFunc(exiting.After.Rows, func(left p.IndexRow) bool { return left.Path == row.Path })
			})
			plan.impact.IndexChanges[i] = change
		} else {
			plan.impact.IndexChanges = append(plan.impact.IndexChanges, change)
		}
	}
}

func (plan *surfacePlan) prepareIndexes(s *Projection) {
	groups := make(map[p.Host][]p.InstallTarget)
	for _, t := range plan.impact.Targets {
		groups[t.Claim.Host] = append(groups[t.Claim.Host], t)
	}
	for _, host := range slices.Sorted(maps.Keys(groups)) {
		index, err := s.PreviewIndex(p.SelectionSet{Scope: p.SurfaceScope{Host: host}, Operation: p.ChangeExposure}, groups[host], plan.records)
		if err == nil {
			err = outsideSources(indexDisclosure(index), plan.records, plan.catalog)
		}
		plan.addIndex(host, index, err)
		for i := range plan.impact.Targets {
			t := &plan.impact.Targets[i]
			if t.Claim.Host != host {
				continue
			}
			if err != nil {
				t.Work.IndexIssue = new(issue(t.IndexPath, err))
			} else if candidate := index.selected[filepath.Join(t.Path, "SKILL.md")]; candidate.err != nil {
				t.Work.IndexIssue = new(issue(t.IndexPath, candidate.err))
			}
			if t.RulePath == "" && index.rule.path != "" && len(index.Change().After.Rows) == 0 {
				t.RulePath, t.Guidance, t.Undo = index.RuleImpact()
			}
			if t.RulePath != "" {
				t.Work.RuleIssue = indexDisclosure(index).Work.RuleIssue
			}
		}
	}
}

func sameSource(a, b p.Entry) bool {
	return a.Dir == b.Dir && a.DirectoryID == b.DirectoryID && a.MarkdownID == b.MarkdownID &&
		a.WorktreeRoot == b.WorktreeRoot && (b.Fingerprint == "" || a.Fingerprint == b.Fingerprint)
}

func (s *Projection) prepareEntry(t *p.InstallTarget, selected p.Entry, catalog p.Catalog, records p.Records, scan p.ScanResult, origins *sources, refresh bool) (entryChange, error) {
	var change entryChange
	if err := outsideSources(*t, records, catalog); err != nil {
		return change, err
	}
	if err := s.inspectTarget(*t); err != nil {
		return change, err
	}
	source, err := origins.entry(t.Original, t.Root, t.Claim.ID)
	if err != nil {
		return change, err
	}
	if source.Fingerprint == "" || selected.Dir == source.Dir && !sameSource(source, selected) {
		return change, changedEntry(string(t.Original.Path))
	}
	if s.magpie(source.Dir) || s.magpie(selected.Dir) {
		return change, blocked(selected.AsFound, "此入口指向 Magpie 分发库。请从交接入口处理。")
	}
	change.source = source
	var preserved []p.Installation
	preserved, change.readers, err = s.surfaceReaders(*t, source.Name, scan, catalog)
	if err != nil {
		return change, err
	}
	t.Preserved = preserved
	t.Candidates = sourceCandidates(catalog, *t)
	change.before, err = readEntryDisk(t.Path)
	if err != nil {
		return change, err
	}
	if selected.Dir != "" && selected.Dir != source.Dir {
		if err := s.checkSelectedProjection(*t, source, selected, scan); err != nil {
			return change, err
		}
	}
	if refresh && (change.before.info == nil || change.before.link != "") {
		return change, blocked(t.Path, "限定刷新只处理已存在的受管入口。请另行确认安装。")
	}
	change.after, err = filesFor(*t, source)
	if err != nil || change.before.info == nil {
		return change, err
	}
	if change.before.link != "" {
		return change, s.verifyOldLink(*t, source, change.before.link)
	}
	prior, claimed := claimFor(records, t.Claim.ID, t.Claim.Host)
	previous := change.after
	if claimed && prior.Level != p.Disabled && prior.Level != t.Claim.Level {
		old := *t
		old.Claim = prior
		previous, err = filesFor(old, source)
		if err != nil {
			return change, err
		}
	}
	return change, change.before.verify(*t, previous, claimed, refresh)
}

func changedEntry(path string) error {
	return blocked(path, "入口、正文、资源或读者在确认后变化。请保留现有内容并重新预览。")
}

func (s *Projection) magpie(path p.CanonicalPath) bool {
	return path != "" && inside(filepath.Join(s.locations.Home, ".config", "magpie", "library", "skills"), string(path))
}

func (s *Projection) checkSelectedProjection(t p.InstallTarget, source, selected p.Entry, scan p.ScanResult) error {
	for _, entry := range scan.Entries {
		if entry.AsFound == selected.AsFound && sameSource(entry, selected) && entry.Projection != nil &&
			entry.Projection.ID == t.Claim.ID && entry.Projection.CheckoutRoot == t.Root {
			return nil
		}
	}
	return changedEntry(cmp.Or(selected.AsFound, string(source.Dir)))
}

func sourceCandidates(catalog p.Catalog, t p.InstallTarget) []p.SourceCandidate {
	var out []p.SourceCandidate
	for _, checkout := range catalog.Checkouts {
		if checkout.Source == t.Claim.ID.Source && checkout.Root != t.Root {
			out = append(out, p.SourceCandidate{ID: t.Claim.ID, Checkout: new(checkout),
				Original: p.Original{RegisteredRoot: p.RegisteredRoot{Path: originalPath(p.ManagedSkill{ID: t.Claim.ID, CheckoutRoot: checkout.Root})}}})
		}
	}
	return out
}

func approvalIssue(home string) error {
	return blocked(home, "本轮确认已失效。请重查实物并重新选择。")
}
