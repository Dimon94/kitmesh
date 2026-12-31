package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type piTransition struct {
	seq      uint64
	from, to projection.PiConfigSnapshot
}

type ExposureConfirmKind int

const (
	ExposureChangeConfirm ExposureConfirmKind = iota
	ExposureTakeoverConfirm
)

type TakeoverCandidate struct {
	RowID          p.RowID
	ID             p.SkillID
	Original       p.Original
	Checkout       *p.Checkout
	Head           string
	Fingerprint    string
	Name           string
	Description    string
	SourceLabel    string
	Branch         string
	Retained       bool
	BindableCopies []p.Installation
}

type SharedReaderImpact struct {
	Workspace p.CanonicalPath
	AsFound   string
	Dir       p.CanonicalPath
	Hosts     []p.Host
	Added     []p.Host
	Removed   []p.Host
}

// ExposureConfirm 冻结一次改档或单项接管确认的事实与一次性凭据。
// Reading 为真时，项目事实尚未发布，ID 为零。读取发布后才可能取得可用凭据。
// 取消、读者或内容变化、确认完成后旧凭据失效。
type ExposureConfirm struct {
	ID                PreviewID
	Kind              ExposureConfirmKind
	Origin            string
	RowID             p.RowID
	SkillName         string
	Candidates        []TakeoverCandidate
	SelectedOriginal  p.CanonicalPath
	Profiles          []p.Profile
	BlockedHosts      []p.BlockedHost
	SelectedTargets   map[p.Host]p.ExposureLevel
	Items             []p.Selection
	ProjectUses       readmodel.ProjectUses
	Impact            p.Impact
	Exit              *ExitDisclosure
	Version           int
	MigrationPath     string
	SharedReaders     []SharedReaderImpact
	HasSharedReadable bool
	FirstGuidance     []p.InstallTarget
	ExitGuidance      []p.InstallTarget
	ExternalConflict  *p.Issue
	ConflictHost      p.Host
	MagpieHandoff     bool
	Unattributed      bool
	BindableCopies    []p.Installation
	Stale             bool
	StaleReason       string
	StaleReaders      []SharedReaderImpact
	Reading           bool
	Saving            bool
	Err               error

	exitManaged   p.ManagedSkill
	exits         []p.ExitScope
	codexConfig   *projection.CodexConfigSnapshot
	codexAfterSeq uint64
	piConfig      *projection.PiConfigSnapshot
	piAfterSeq    uint64
	records       p.Records
	takeoverItems []p.Registration
	fingerprint   string
}

type ExposureTargetOutcome struct {
	Target            p.InstallTarget
	Workspace         p.CanonicalPath
	Dir               p.CanonicalPath
	ID                p.SkillID
	Name              string
	Host              p.Host
	Level             p.ExposureLevel
	Readback          p.Readback
	Err               error
	SharedReadable    bool
	RuleApplied       bool
	AppliedProject    bool
	ProjectConfigPath string
	RegistryPending   bool
	RegistryPath      string
	MigrationPath     string
	Unverified        bool
	// ClaimSaved 只在非停用目标的档位已核实登记时为真。停用看 ExitReport.Stage。
	// 提交未知或未能核实登记时为假，由 Err 说明。改入按需也可在登记成功后出现实物错误。
	ClaimSaved bool
}

type ExposureOutcomeReport struct {
	Origin         string
	Kind           ExposureConfirmKind
	Outcomes       []ExposureTargetOutcome
	Exit           *ExitReport
	Rechecked      bool
	RecheckSummary []string
	Err            error
	UnlistedErr    error
	withdrew       bool
	project        bool
}

// MagpieManaged 判定个人目录是否来自 Magpie 旧库或受其关联记录管理。
func (m SkillReadModel) MagpieManaged(dir p.CanonicalPath) bool {
	if dir == "" {
		return false
	}
	if _, ok := m.evidence.Associations[dir]; ok {
		return true
	}
	if m.home == "" {
		return false
	}
	magpieRoot := filepath.Join(m.home, ".config", "magpie")
	rel, err := filepath.Rel(magpieRoot, string(dir))
	return err == nil && filepath.IsLocal(rel)
}

func collectSharedReaders(impact p.Impact) ([]SharedReaderImpact, bool) {
	type key struct {
		workspace p.CanonicalPath
		asFound   string
	}
	seen := map[key]int{}
	var out []SharedReaderImpact
	hasSharedReadable := false
	for _, t := range impact.Targets {
		for _, kept := range t.Preserved {
			if kept.Workspace == "" && kept.AsFound != t.Path {
				if slices.Contains(kept.Hosts, t.Claim.Host) || len(kept.Hosts) > 1 {
					hasSharedReadable = true
				}
			}
			k := key{kept.Workspace, kept.AsFound}
			if idx, ok := seen[k]; ok {
				for _, h := range kept.Hosts {
					if !slices.Contains(out[idx].Hosts, h) {
						out[idx].Hosts = append(out[idx].Hosts, h)
					}
				}
				continue
			}
			seen[k] = len(out)
			out = append(out, SharedReaderImpact{
				Workspace: kept.Workspace,
				AsFound:   kept.AsFound,
				Dir:       kept.Dir,
				Hosts:     slices.Clone(kept.Hosts),
			})
		}
	}
	return out, hasSharedReadable
}

func diffSharedReaders(before, after []SharedReaderImpact) ([]SharedReaderImpact, bool) {
	type key struct {
		workspace p.CanonicalPath
		asFound   string
	}
	oldMap := map[key][]p.Host{}
	for _, r := range before {
		oldMap[key{r.Workspace, r.AsFound}] = r.Hosts
	}
	newMap := map[key]SharedReaderImpact{}
	for _, r := range after {
		newMap[key{r.Workspace, r.AsFound}] = r
	}
	changed := false
	var diffs []SharedReaderImpact
	for k, cur := range newMap {
		prev := oldMap[k]
		var added, removed []p.Host
		for _, h := range cur.Hosts {
			if !slices.Contains(prev, h) {
				added = append(added, h)
			}
		}
		for _, h := range prev {
			if !slices.Contains(cur.Hosts, h) {
				removed = append(removed, h)
			}
		}
		if len(added) > 0 || len(removed) > 0 {
			changed = true
			cur.Added, cur.Removed = added, removed
		}
		diffs = append(diffs, cur)
	}
	for _, r := range before {
		k := key{r.Workspace, r.AsFound}
		if _, ok := newMap[k]; !ok {
			changed = true
			r.Removed = slices.Clone(r.Hosts)
			r.Hosts = nil
			diffs = append(diffs, r)
		}
	}
	return diffs, changed
}

func collectFirstGuidance(impact p.Impact) []p.InstallTarget {
	var out []p.InstallTarget
	seen := map[string]bool{}
	for _, t := range impact.Targets {
		if t.Claim.Level != p.Disabled && t.RulePath != "" && t.Work.AppendRule && !seen[t.RulePath] {
			seen[t.RulePath] = true
			out = append(out, t)
		}
	}
	return out
}

func projectConfigPath(loc p.Locations, host p.Host) string {
	if host == p.Pi {
		return filepath.Join(loc.Home, ".pi", "agent", "kitmesh-project-skills.json")
	}
	return filepath.Join(loc.Home, ".codex", "config.toml")
}

func registryFilePath(loc p.Locations) string {
	return filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "registry.json")
}

func collectExitGuidance(impact p.Impact) []p.InstallTarget {
	var targets []p.InstallTarget
	for _, t := range impact.Targets {
		if t.Claim.Level == p.Disabled && t.Work.AppendRule {
			targets = append(targets, t)
		} else if t.Work.RemoveRulePath != "" {
			t.RulePath = t.Work.RemoveRulePath
			t.Guidance = t.Work.RemoveRuleText
			t.Undo = "保留个人正文，只撤回 KitMesh 受管段。"
			targets = append(targets, t)
		}
	}
	return targets
}

// PreviewExposurePlan 构建一次性确认计划。桌面项目预览先发布 Reading，
// 后台读取所选项目实际配置并替换当前预览。无事件循环时同步返回结果。
func (a *App) PreviewExposurePlan(origin string, items []p.Selection) *ExposureConfirm {
	if len(items) == 1 && items[0].Location.Workspace == "" && items[0].Level == p.Disabled {
		return a.previewHostExit(origin, items[0])
	}
	m := a.model.Peek()
	review, err := a.previewExposure(items)
	if v := m.Records.SchemaVersion; err == nil && len(review.Targets) > 0 && review.MigrationPath == "" && (v == 1 || v == 2) {
		review.MigrationPath = a.registry.MigrationPath(v)
	}
	readers, sharedReadable := collectSharedReaders(review.Impact)
	confirm := &ExposureConfirm{
		Kind:              ExposureChangeConfirm,
		Origin:            origin,
		Items:             slices.Clone(items),
		Impact:            review.Impact,
		Version:           m.Records.SchemaVersion,
		MigrationPath:     review.MigrationPath,
		SharedReaders:     readers,
		HasSharedReadable: sharedReadable,
		FirstGuidance:     collectFirstGuidance(review.Impact),
		ExitGuidance:      collectExitGuidance(review.Impact),
		Err:               err,
		exits:             review.exits,
		records:           m.Records,
	}
	if len(items) > 0 {
		confirm.RowID = items[0].Location.RowID
		confirm.SkillName = skillNameForLocation(m.Catalog, items[0].ID, items[0].Location.Dir, items[0].Location.Workspace)
	}
	publish := func(current SkillReadModel, ready *ExposureConfirm) {
		if ready.Err == nil && len(ready.Impact.Targets) > 0 {
			a.nextPreview++
			ready.ID = a.nextPreview
		}
		current.ExposurePreview = ready
		a.model.Set(current)
	}
	if err != nil || review.Operation != p.ProjectLevel {
		publish(m, confirm)
		return confirm
	}
	if a.post == nil {
		a.readProjectExposurePreview(m.Scan, confirm)
		publish(m, confirm)
		return confirm
	}

	confirm.Reading = true
	m.ExposurePreview = confirm
	a.model.Set(m)
	go func() {
		ready := *confirm
		ready.Reading = false
		a.readProjectExposurePreview(m.Scan, &ready)
		a.post(func() {
			current := a.model.Peek()
			if !a.exiting && current.ExposurePreview == confirm {
				publish(current, &ready)
			}
		})
	}()
	return confirm
}

func skillNameForLocation(c p.Catalog, id p.SkillID, dir, workspace p.CanonicalPath) string {
	for _, s := range c.Skills {
		if workspace != "" && s.Workspace == workspace && s.Dir == dir {
			return s.Name
		}
		if workspace == "" && s.Workspace == "" && (s.Dir == dir || (id.Source != "" && s.ID == id)) {
			return s.Name
		}
	}
	for _, r := range c.Unattributed {
		if r.Workspace == workspace && r.Dir == dir {
			return r.Name
		}
	}
	if dir != "" {
		return filepath.Base(string(dir))
	}
	return ""
}

// PreviewTakeover 为未接管个人技能打开行内接管预览。多份同名原件绝不代选。
func (a *App) PreviewTakeover(origin string, rowID p.RowID) *ExposureConfirm {
	m := a.model.Peek()
	confirm := &ExposureConfirm{
		Kind:   ExposureTakeoverConfirm,
		Origin: origin,
		RowID:  rowID,
	}
	for _, row := range m.Catalog.Unattributed {
		if row.RowID == rowID {
			confirm.SkillName = row.Name
			if m.MagpieManaged(row.Dir) {
				confirm.MagpieHandoff = true
			} else {
				confirm.Unattributed = true
				for _, copy := range m.Catalog.BindableCopies {
					if copy.RowID == rowID {
						confirm.BindableCopies = append(confirm.BindableCopies, copy)
					}
				}
			}
			m.ExposurePreview = confirm
			a.model.Set(m)
			return confirm
		}
	}
	var primary *p.Skill
	for i := range m.Catalog.Skills {
		if m.Catalog.Skills[i].RowID == rowID {
			primary = &m.Catalog.Skills[i]
			break
		}
	}
	if primary == nil {
		confirm.Err = errors.New("找不到所选技能原件。请重新扫描后选择。")
		m.ExposurePreview = confirm
		a.model.Set(m)
		return confirm
	}
	confirm.SkillName = primary.Name
	if m.MagpieManaged(primary.Dir) {
		confirm.MagpieHandoff = true
		m.ExposurePreview = confirm
		a.model.Set(m)
		return confirm
	}
	confirm.Profiles, confirm.BlockedHosts = hostprofile.InstallOptions(a.locations)
	confirm.Version = m.Records.SchemaVersion
	confirm.records = m.Records

	// 收集同一技能或同名未接管技能的所有候选原件；多份时默认不预选。
	seenDirs := map[p.CanonicalPath]bool{}
	addCandidate := func(skill p.Skill, dir p.CanonicalPath, checkout *p.Checkout) {
		if dir == "" || seenDirs[dir] || m.MagpieManaged(dir) {
			return
		}
		if slices.ContainsFunc(m.Records.Managed, func(ms p.ManagedSkill) bool { return ms.ID == skill.ID }) {
			return
		}
		o, err := discovery.OriginalAt(dir)
		if err != nil {
			return
		}
		seenDirs[dir] = true
		sourceLabel := filepath.Base(string(skill.ID.Source))
		branch := ""
		if checkout != nil {
			if facts, err := a.git.Inspect(context.Background(), *checkout); err == nil {
				branch = facts.Identity.Branch
			}
		} else {
			sourceLabel = "本机副本"
		}
		retained := len(readmodel.Retained(m.Catalog, m.Records.Originals, skill.RowID)) > 0
		fp := ""
		for _, e := range m.entries {
			if e.Dir == dir {
				fp = e.Fingerprint
				break
			}
		}
		confirm.Candidates = append(confirm.Candidates, TakeoverCandidate{
			RowID:       skill.RowID,
			ID:          skill.ID,
			Original:    o,
			Checkout:    checkout,
			Fingerprint: fp,
			Name:        skill.Name,
			Description: skill.Description,
			SourceLabel: sourceLabel,
			Branch:      branch,
			Retained:    retained,
		})
	}
	if len(primary.Checkouts) > 0 {
		for i := range primary.Checkouts {
			co := primary.Checkouts[i]
			dir := p.CanonicalPath(filepath.Join(string(co.Root), filepath.FromSlash(primary.ID.RelativeDir)))
			addCandidate(*primary, dir, &co)
		}
	} else {
		addCandidate(*primary, primary.Dir, nil)
	}
	for _, other := range m.Catalog.Skills {
		if other.Workspace != "" || other.RowID == primary.RowID {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(other.Name), strings.TrimSpace(primary.Name)) {
			continue
		}
		if len(other.Checkouts) > 0 {
			for i := range other.Checkouts {
				co := other.Checkouts[i]
				dir := p.CanonicalPath(filepath.Join(string(co.Root), filepath.FromSlash(other.ID.RelativeDir)))
				addCandidate(other, dir, &co)
			}
		} else {
			addCandidate(other, other.Dir, nil)
		}
	}
	if len(confirm.Candidates) == 1 {
		confirm.SelectedOriginal = confirm.Candidates[0].Original.Path
	}
	m.ExposurePreview = confirm
	a.model.Set(m)
	return confirm
}

// SelectTakeover 在行内接管预览中明确选定具体原件目录、目标宿主与档位，并计算冻结影响。
func (a *App) SelectTakeover(original p.CanonicalPath, targets map[p.Host]p.ExposureLevel) *ExposureConfirm {
	m := a.model.Peek()
	if m.ExposurePreview == nil || m.ExposurePreview.Kind != ExposureTakeoverConfirm || m.ExposurePreview.Saving {
		return nil
	}
	next := *m.ExposurePreview
	next.ID = 0
	next.SelectedOriginal = original
	next.SelectedTargets = maps.Clone(targets)
	next.Impact = p.Impact{}
	next.MigrationPath = ""
	next.SharedReaders = nil
	next.HasSharedReadable = false
	next.FirstGuidance = nil
	next.ExternalConflict = nil
	next.ConflictHost = ""
	next.Stale = false
	next.StaleReason = ""
	next.StaleReaders = nil
	next.Err = nil
	next.takeoverItems = nil
	next.fingerprint = ""

	if original == "" || len(targets) == 0 {
		m.ExposurePreview = &next
		a.model.Set(m)
		return &next
	}
	idx := slices.IndexFunc(next.Candidates, func(c TakeoverCandidate) bool { return c.Original.Path == original })
	if idx < 0 {
		next.Err = fmt.Errorf("所选原件 %s 不在当前候选列表中。请重新选择。", original)
		m.ExposurePreview = &next
		a.model.Set(m)
		return &next
	}
	cand := next.Candidates[idx]
	root := cand.Original.Path
	slug := filepath.Base(string(root))
	if cand.Checkout != nil {
		root = cand.Checkout.Root
		if cand.ID.RelativeDir == "" {
			slug = filepath.Base(string(cand.ID.Source))
		}
	}
	items := []p.Registration{{
		Original: cand.Original,
		Install: &p.FirstInstall{
			ID:      cand.ID,
			Root:    root,
			Slug:    slug,
			Targets: maps.Clone(targets),
		},
	}}
	impact, err := a.projector().PreviewInstallationContext(context.Background(), items, m.Catalog, m.Records)
	if err != nil {
		next.Err = err
		conflictHost := firstTargetHost(targets)
		next.ExternalConflict = &p.Issue{Path: string(original), Reason: err.Error()}
		next.ConflictHost = conflictHost
		m.ExposurePreview = &next
		a.model.Set(m)
		return &next
	}
	next.Impact = impact
	next.takeoverItems = items
	next.fingerprint = cand.Fingerprint
	next.records = m.Records
	next.Version = m.Records.SchemaVersion
	if len(impact.Targets) > 0 && (next.Version == 1 || next.Version == 2) {
		next.MigrationPath = a.registry.MigrationPath(next.Version)
	}
	next.SharedReaders, next.HasSharedReadable = collectSharedReaders(impact)
	next.FirstGuidance = collectFirstGuidance(impact)
	if len(impact.Targets) > 0 {
		a.nextPreview++
		next.ID = a.nextPreview
	}
	m.ExposurePreview = &next
	a.model.Set(m)
	return &next
}

func firstTargetHost(targets map[p.Host]p.ExposureLevel) p.Host {
	hosts := slices.Sorted(maps.Keys(targets))
	if len(hosts) == 0 {
		return p.Codex
	}
	return hosts[0]
}

// ConfirmExposurePlan 消费一次性 PreviewID 并接入 PendingExposure/exposureTail 串行队列执行。
// 重复点击、取消后或已失效的凭据零副作用；执行前使用独立只读 registry 核对漂移，不污染提交基线。
func (a *App) ConfirmExposurePlan(id PreviewID) error {
	m := a.model.Peek()
	if a.exiting || m.ExposurePreview == nil || m.ExposurePreview.ID == 0 || m.ExposurePreview.ID != id || m.ExposurePreview.Stale || m.ExposurePreview.Saving {
		return nil
	}
	if m.Loading || m.Blocked != nil || a.inFlight != nil || m.Progress != nil || m.Updates.Busy() {
		return errors.New("当前无法更改档位。请等待扫描或检查结束后重试。")
	}
	review := ExposureReview{
		Impact:        m.ExposurePreview.Impact,
		Origin:        m.ExposurePreview.Origin,
		MigrationPath: m.ExposurePreview.MigrationPath,
		exits:         m.ExposurePreview.exits,
		codexConfig:   m.ExposurePreview.codexConfig,
		codexAfterSeq: m.ExposurePreview.codexAfterSeq,
	}
	for _, pending := range m.PendingExposure {
		for _, exit := range pending.exits {
			if review.Includes(exit.ID, "", false) {
				return nil
			}
		}
		for _, target := range pending.Targets {
			if review.Includes(target.Claim.ID, p.CanonicalPath(target.Path), pending.Operation == p.ProjectLevel) {
				return nil
			}
		}
	}

	plan := *m.ExposurePreview
	plan.ID = 0
	plan.Saving = true
	previewSlot := &plan

	previous := a.exposureTail
	batch := &exposureBatch{done: make(chan struct{})}
	a.exposureTail = batch
	a.exposureVersion++
	review.version = a.exposureVersion
	m.PendingExposure = append(slices.Clone(m.PendingExposure), &review)
	m.ExposurePreview = previewSlot
	a.model.Set(m)

	run := func() error {
		defer close(batch.done)
		records := m.Records
		var prevErr error
		var chain []codexTransition
		var piChain []piTransition
		if previous != nil {
			<-previous.done
			records, prevErr, chain, piChain = previous.records, previous.blocked, previous.codexChain, previous.piChain
		}
		batch.codexChain = chain
		batch.piChain = piChain

		ctx := context.Background()
		var report *ExposureOutcomeReport
		var stale *ExposureConfirm
		if prevErr != nil {
			report = &ExposureOutcomeReport{Origin: plan.Origin, Kind: plan.Kind, Err: prevErr, UnlistedErr: prevErr}
		} else {
			var nextChain []codexTransition
			var nextPiChain []piTransition
			report, stale, nextChain, nextPiChain = a.executeExposurePlan(ctx, &plan, records, chain, piChain)
			if nextChain != nil {
				batch.codexChain = nextChain
			}
			if nextPiChain != nil {
				batch.piChain = nextPiChain
			}
		}

		// 执行完毕后再通过 a.registry.Load 刷新磁盘读回，供队列下一项和主线程发布使用。
		scan := a.scanForDisplay(ctx, a.registry.Load)
		batch.records, batch.blocked = scan.Records, scan.Blocked
		view := a.inspect(ctx, scan)
		if report != nil && report.Exit != nil {
			a.readExitResult(&plan, report, scan)
		} else if report != nil && scan.Blocked != nil {
			report.addUnlistedLoadFailure(scan.Blocked)
		}
		if report != nil {
			report.project = plan.Impact.Operation == p.ProjectLevel
		}
		usage := a.loadAfterExposure(plan.Impact.Operation, report, records, &scan)

		publish := func() {
			if a.exiting {
				return
			}
			current := a.model.Peek()
			current.PendingExposure = slices.DeleteFunc(slices.Clone(current.PendingExposure), func(v *ExposureReview) bool { return v == &review })
			if a.exposureTail == batch {
				a.exposureTail = nil
			}
			if review.version > a.publishedExposure {
				a.publishedExposure = review.version
				current.retainUpdates(scan, view)
				current.Scan, current.CheckView = scan, view
			}
			a.applyLoadUpdate(&current, usage)
			if stale != nil {
				current.ExposurePreview = stale
				a.publish(current)
				a.checkOnOpen()
				return
			}
			if current.ExposurePreview == previewSlot {
				current.ExposurePreview = nil
			}
			current.ExposureReport = report
			current.Exposure = &ExposureResult{Origin: plan.Origin, Impact: plan.Impact, Err: report.Err}
			a.publish(current)
			a.checkOnOpen()
		}
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
		if stale != nil {
			return errors.New(stale.StaleReason)
		}
		return report.Err
	}
	if a.post == nil {
		return run()
	}
	go run()
	return nil
}

func (a *App) loadAfterExposure(operation p.Operation, report *ExposureOutcomeReport, before p.Records, scan *Scan) loadUpdate {
	if report == nil || operation == p.ProjectLevel {
		return loadUpdate{}
	}
	wrote := report.withdrew || scan.Blocked == nil &&
		(!slices.Equal(before.Claims, scan.Records.Claims) || !reflect.DeepEqual(before.Managed, scan.Records.Managed))
	if exit := report.Exit; exit != nil {
		if exit.Disclosure.Action == ExitRelease && exit.Stage != ExitComplete {
			return loadUpdate{}
		}
		wrote = wrote || slices.ContainsFunc(exit.Items, func(item ExitItem) bool { return item.Status == ExitRemoved })
	}
	var previous []p.Claim
	for _, o := range report.Outcomes {
		r, work := o.Readback, o.Target.Work
		wrote = wrote || o.RuleApplied || len(r.EntryCompleted) > 0 ||
			r.Index == p.Verified && (work.IndexExit != nil || work.AddIndexRow || len(work.IndexFiles) > 0)
		if o.Err != nil {
			i := slices.IndexFunc(before.Claims, func(c p.Claim) bool { return c.ID == o.ID && c.Host == o.Host })
			if i >= 0 && before.Claims[i].Level != p.Disabled && before.Claims[i].Level != o.Level {
				previous = append(previous, before.Claims[i])
			}
		}
	}
	if !wrote {
		return loadUpdate{}
	}
	return a.readLoadHistory(context.Background(), scan, previous, false)
}

func (a *App) executeExposurePlan(ctx context.Context, plan *ExposureConfirm, records p.Records, chain []codexTransition, piChain []piTransition) (*ExposureOutcomeReport, *ExposureConfirm, []codexTransition, []piTransition) {
	// 预检使用独立只读 registry，绝不污染 a.registry 的提交基线。
	fresh := a.scan(ctx, registry.New(a.locations).Load)
	if fresh.Blocked != nil {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.StaleReason = "登记无法读取，未改动文件。" + fresh.Blocked.Error()
		return nil, &stale, nil, nil
	}
	if plan.Exit != nil {
		rep, stale := a.executeExit(plan, fresh, records)
		return rep, stale, nil, nil
	}
	if plan.Kind == ExposureTakeoverConfirm {
		rep, stale := a.executeTakeoverPlan(ctx, plan, fresh, records)
		return rep, stale, nil, nil
	}
	if plan.Impact.Operation == p.ProjectLevel {
		return a.executeProjectPlan(ctx, plan, fresh, records, chain, piChain)
	}
	rep, stale := a.executePersonalPlan(ctx, plan, fresh, records)
	return rep, stale, nil, nil
}

func (a *App) executeTakeoverPlan(ctx context.Context, plan *ExposureConfirm, fresh Scan, baseline p.Records) (*ExposureOutcomeReport, *ExposureConfirm) {
	if baseline.SchemaVersion != fresh.Records.SchemaVersion {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.StaleReason = "本机记录在确认后已变化，上次确认已失效（未改动文件）。请重新检查后再确认。"
		return nil, &stale
	}
	if plan.fingerprint != "" {
		matched := false
		for _, e := range fresh.entries {
			if pathmatch.Directory(string(e.Dir), string(plan.SelectedOriginal)) && e.Fingerprint == plan.fingerprint {
				matched = true
				break
			}
		}
		if !matched {
			stale := *plan
			stale.Saving, stale.Stale, stale.ID = false, true, 0
			stale.StaleReason = fmt.Sprintf("原件 %s 在确认后已变化，上次确认已失效（未改动文件）。请重新检查后再确认。", plan.SelectedOriginal)
			return nil, &stale
		}
	}
	nowImpact, err := a.projector().PreviewInstallationContext(ctx, plan.takeoverItems, fresh.Catalog, fresh.Records)
	if err != nil {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.StaleReason = "目标位置在确认后已变化，上次确认已失效（未改动文件）。" + err.Error()
		stale.ExternalConflict = &p.Issue{Path: string(plan.SelectedOriginal), Reason: err.Error()}
		return nil, &stale
	}
	nowReaders, nowShared := collectSharedReaders(nowImpact)
	if diffs, changed := diffSharedReaders(plan.SharedReaders, nowReaders); changed {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.Impact = nowImpact
		stale.SharedReaders, stale.HasSharedReadable = nowReaders, nowShared
		stale.StaleReaders = diffs
		stale.StaleReason = "共享入口的使用方有变化，上次确认已失效（未改动文件）。请核对最新列表后重新确认。"
		return nil, &stale
	}
	if !sameImpactTargets(plan.Impact.Targets, nowImpact.Targets) {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.Impact = nowImpact
		stale.StaleReason = "安装影响在确认后已变化，上次确认已失效（未改动文件）。请重新检查后再确认。"
		return nil, &stale
	}
	committed, err := a.registry.Commit(registry.RegisterOriginals(plan.takeoverItems))
	report := &ExposureOutcomeReport{Origin: plan.Origin, Kind: ExposureTakeoverConfirm}
	if err != nil {
		report.Err = err
		for _, t := range plan.Impact.Targets {
			r := a.claimSaveFailure(p.Readback{Target: t}, err)
			report.Outcomes = append(report.Outcomes, ExposureTargetOutcome{
				Target:        t,
				Dir:           t.Original.Path,
				ID:            t.Claim.ID,
				Name:          cmp.Or(plan.SkillName, filepath.Base(string(t.Original.Path))),
				Host:          t.Claim.Host,
				Level:         t.Claim.Level,
				Readback:      r,
				Err:           err,
				MigrationPath: plan.MigrationPath,
				RegistryPath:  registryFilePath(a.locations),
				Unverified:    true,
			})
		}
		return report, nil
	}
	readbacks := a.projector().InstallContext(ctx, plan.Impact, committed)
	var errs []error
	for _, r := range readbacks {
		t := r.Target
		oErr := readbackError(r)
		if oErr != nil {
			errs = append(errs, oErr)
		}
		report.Outcomes = append(report.Outcomes, ExposureTargetOutcome{
			Target:         t,
			Dir:            t.Original.Path,
			ID:             t.Claim.ID,
			Name:           cmp.Or(plan.SkillName, filepath.Base(string(t.Original.Path))),
			Host:           t.Claim.Host,
			Level:          t.Claim.Level,
			Readback:       r,
			Err:            oErr,
			SharedReadable: targetHasSharedReader(t),
			RuleApplied:    t.RulePath != "" && t.Work.AppendRule && r.Rule == p.Verified,
			MigrationPath:  plan.MigrationPath,
			Unverified:     oErr != nil,
		})
	}
	report.Err = errors.Join(errs...)
	return report, nil
}

func (r *ExposureOutcomeReport) addUnlistedLoadFailure(err error) {
	reason, raw := registry.ErrorDetails(err)
	same := func(other error) bool {
		if other == nil {
			return false
		}
		otherReason, otherRaw := registry.ErrorDetails(other)
		return otherReason == reason && otherRaw == raw
	}
	if same(r.UnlistedErr) {
		return
	}
	var load *registry.LoadError
	errors.As(err, &load)
	for _, outcome := range r.Outcomes {
		if same(outcome.Err) {
			return
		}
		for _, issue := range outcome.Readback.Issues {
			if load != nil && issue.Path == load.Path && issue.Reason == reason && issue.RawErr == raw {
				return
			}
		}
	}
	r.Err = errors.Join(r.Err, err)
	r.UnlistedErr = errors.Join(r.UnlistedErr, err)
}

func (a *App) executePersonalPlan(ctx context.Context, plan *ExposureConfirm, fresh Scan, baseline p.Records) (*ExposureOutcomeReport, *ExposureConfirm) {
	if baseline.SchemaVersion != fresh.Records.SchemaVersion ||
		!reflect.DeepEqual(baseline.Claims, fresh.Records.Claims) ||
		!reflect.DeepEqual(baseline.Managed, fresh.Records.Managed) ||
		!maps.Equal(baseline.IndexModes, fresh.Records.IndexModes) {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.StaleReason = "本机记录在确认后已变化，上次确认已失效（未改动文件）。请重新检查后再确认。"
		return nil, &stale
	}
	nowImpact, err := a.projector().PreviewExposureContext(ctx, p.SelectionSet{Operation: p.PersonalLevel, Items: plan.Items}, fresh.Catalog, fresh.Records)
	if err != nil {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.StaleReason = "确认前核对失败，未改动文件。" + err.Error()
		return nil, &stale
	}
	nowReaders, nowShared := collectSharedReaders(nowImpact)
	if diffs, changed := diffSharedReaders(plan.SharedReaders, nowReaders); changed {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.Impact = nowImpact
		stale.ExitGuidance = collectExitGuidance(nowImpact)
		stale.SharedReaders, stale.HasSharedReadable = nowReaders, nowShared
		stale.StaleReaders = diffs
		stale.StaleReason = "共享入口的使用方有变化，上次确认已失效（未改动文件）。请核对最新列表后重新确认。"
		return nil, &stale
	}
	if !sameImpactTargets(plan.Impact.Targets, nowImpact.Targets) ||
		!slices.Equal(plan.Impact.Skipped, nowImpact.Skipped) ||
		!slices.Equal(plan.Impact.PreservedIndexRows, nowImpact.PreservedIndexRows) {
		stale := *plan
		stale.Saving, stale.Stale, stale.ID = false, true, 0
		stale.Impact = nowImpact
		stale.ExitGuidance = collectExitGuidance(nowImpact)
		stale.StaleReason = "入口或原件在确认后已变化，上次确认已失效（未改动文件）。请重新检查后再确认。"
		for _, previous := range plan.Impact.Targets {
			if previous.Work.IndexExit == nil {
				continue
			}
			i := slices.IndexFunc(nowImpact.Targets, func(t p.InstallTarget) bool { return t.Path == previous.Path })
			if i >= 0 && (!reflect.DeepEqual(previous.Work.IndexExit, nowImpact.Targets[i].Work.IndexExit) ||
				!equalIndexDigest(previous.Work.IndexDigest, nowImpact.Targets[i].Work.IndexDigest)) {
				stale.StaleReason = previous.IndexPath + " 在确认后已变化。旧确认已失效，未改动文件。请重新检查后再确认。"
				break
			}
		}
		return nil, &stale
	}

	report := &ExposureOutcomeReport{Origin: plan.Origin, Kind: ExposureChangeConfirm}
	readbacks, withdrew, commitErr := a.applyPersonalTargets(ctx, plan.Impact, plan.exits, fresh.Records)
	report.withdrew = withdrew
	var errs []error
	for i, r := range readbacks {
		t := plan.Impact.Targets[i]
		oErr := readbackError(r)
		if oErr != nil {
			errs = append(errs, oErr)
		}
		o := ExposureTargetOutcome{
			Target:         t,
			Dir:            t.Original.Path,
			ID:             t.Claim.ID,
			Name:           cmp.Or(skillNameForLocation(fresh.Catalog, t.Claim.ID, t.Original.Path, ""), plan.SkillName),
			Host:           t.Claim.Host,
			Level:          t.Claim.Level,
			Readback:       r,
			ClaimSaved:     r.ClaimSaved,
			Err:            oErr,
			SharedReadable: targetHasSharedReader(t),
			RuleApplied:    t.Claim.Level != p.Disabled && t.RulePath != "" && t.Work.AppendRule && r.Rule == p.Verified,
			MigrationPath:  plan.MigrationPath,
			Unverified:     oErr != nil,
		}
		if commitErr != nil && t.Claim.Level != p.Disabled {
			o.RegistryPath = registryFilePath(a.locations)
		}
		report.Outcomes = append(report.Outcomes, o)
	}
	report.Err = errors.Join(errs...)
	return report, nil
}

func (a *App) executeProjectPlan(ctx context.Context, plan *ExposureConfirm, fresh Scan, baseline p.Records, chain []codexTransition, piChain []piTransition) (*ExposureOutcomeReport, *ExposureConfirm, []codexTransition, []piTransition) {
	report := &ExposureOutcomeReport{Origin: plan.Origin, Kind: ExposureChangeConfirm}
	// 区分已核实的队列自身变更（baseline）与外部修改（fresh.Records != baseline）。
	recordsChanged := baseline.SchemaVersion != fresh.Records.SchemaVersion ||
		!reflect.DeepEqual(baseline.ProjectClaims, fresh.Records.ProjectClaims)
	driftTarget, configIssue, drift := a.projectPlanDrift(fresh, plan)
	if recordsChanged || drift != nil {
		var errs []error
		if recordsChanged {
			errs = append(errs, errors.New("项目记录在确认后已被外部修改，上次确认已失效（未改动文件）。请核对最新状态后重新选择。"))
		}
		if drift != nil {
			errs = append(errs, drift)
		}
		report.Err = errors.Join(errs...)
		for _, t := range plan.Impact.Targets {
			outcome := ExposureTargetOutcome{
				Target:            t,
				Workspace:         plan.Impact.Scope.Workspace,
				Dir:               p.CanonicalPath(t.Path),
				Name:              cmp.Or(skillNameForLocation(fresh.Catalog, p.SkillID{}, p.CanonicalPath(t.Path), plan.Impact.Scope.Workspace), plan.SkillName),
				Host:              t.Claim.Host,
				Level:             t.Claim.Level,
				Err:               report.Err,
				ProjectConfigPath: projectConfigPath(a.locations, t.Claim.Host),
				Unverified:        true,
			}
			if configIssue.Reason != "" {
				if projectUseTarget(plan.Impact.Scope.Workspace, t) == driftTarget {
					outcome.Readback = p.Readback{
						Target: t, Entry: p.VerificationFailed, Index: p.NotApplicable, Rule: p.NotApplicable,
						Issues: []p.Issue{configIssue},
					}
				} else {
					outcome.Err = errors.New("项目配置已变化，本次未执行。上次确认已失效，请重新选择。")
				}
			}
			report.Outcomes = append(report.Outcomes, outcome)
		}
		return report, nil, nil, nil
	}

	projector := a.projector()
	grouped := map[p.Host][]p.InstallTarget{}
	for _, t := range plan.Impact.Targets {
		grouped[t.Claim.Host] = append(grouped[t.Claim.Host], t)
	}
	var claims []p.ProjectClaim
	var appliedOutcomes []ExposureTargetOutcome
	var transition *codexTransition
	var piTrans *piTransition
	hosts := slices.Sorted(maps.Keys(grouped))
	// 先处理 Pi 预览已披露的解析失败，避免写入 Codex 后才报告。
	piBlocksMixed := len(hosts) > 1 && slices.ContainsFunc(grouped[p.Pi], func(t p.InstallTarget) bool {
		return plan.ProjectUses[projectUseTarget(plan.Impact.Scope.Workspace, t)].Malformed()
	})
	if piBlocksMixed {
		slices.Reverse(hosts)
	}
	for _, h := range hosts {
		sub := plan.Impact
		sub.Scope.Host, sub.Targets = h, grouped[h]
		var results []p.Readback
		if h == p.Pi {
			var expectedPi *projection.PiConfigSnapshot
			var piSeq uint64
			var wrapRename func(func() error) error
			if plan.piConfig != nil {
				cur := *plan.piConfig
				for _, step := range piChain {
					if step.seq > plan.piAfterSeq && cur.Equal(step.from) {
						cur = step.to
					}
				}
				expectedPi = &cur
				wrapRename = func(commit func() error) error {
					a.piReplaceMu.Lock()
					defer a.piReplaceMu.Unlock()
					if err := commit(); err != nil {
						return err
					}
					piSeq = a.piWriteSeq.Add(1)
					return nil
				}
			}
			var writtenPi *projection.PiConfigSnapshot
			results, writtenPi = projector.ApplyPiProjectChecked(sub, baseline, expectedPi, wrapRename)
			if err := exposureErrors(results); err != nil {
				report.Err = projectFailure(claims, err)
				for i := range appliedOutcomes {
					appliedOutcomes[i].RegistryPending = true
					appliedOutcomes[i].RegistryPath = registryFilePath(a.locations)
					appliedOutcomes[i].Unverified = true
					appliedOutcomes[i].Err = report.Err
				}
				for _, r := range results {
					t := r.Target
					appliedOutcomes = append(appliedOutcomes, ExposureTargetOutcome{
						Target:            t,
						Workspace:         plan.Impact.Scope.Workspace,
						Dir:               p.CanonicalPath(t.Path),
						Name:              cmp.Or(skillNameForLocation(fresh.Catalog, p.SkillID{}, p.CanonicalPath(t.Path), plan.Impact.Scope.Workspace), plan.SkillName),
						Host:              h,
						Level:             t.Claim.Level,
						Readback:          r,
						Err:               readbackError(r),
						ProjectConfigPath: projectConfigPath(a.locations, h),
						Unverified:        true,
					})
				}
				if piBlocksMixed {
					for _, t := range grouped[p.Codex] {
						appliedOutcomes = append(appliedOutcomes, ExposureTargetOutcome{
							Target:     t,
							Workspace:  sub.Scope.Workspace,
							Dir:        p.CanonicalPath(t.Path),
							Name:       cmp.Or(skillNameForLocation(fresh.Catalog, p.SkillID{}, p.CanonicalPath(t.Path), sub.Scope.Workspace), plan.SkillName),
							Host:       t.Claim.Host,
							Level:      t.Claim.Level,
							Err:        errors.New("Pi 项目配置不可解析，本次未执行 Codex。请修复 Pi 配置后重新选择。"),
							Unverified: true,
						})
					}
				}
				report.Outcomes = appliedOutcomes
				return report, nil, nil, nil
			}
			if expectedPi != nil && writtenPi != nil && piSeq > 0 {
				piTrans = &piTransition{seq: piSeq, from: *expectedPi, to: *writtenPi}
			}
		} else {
			var expected *projection.CodexConfigSnapshot
			var writeSeq uint64
			var wrapRename func(func() error) error
			if h == p.Codex && plan.codexConfig != nil {
				cur := *plan.codexConfig
				for _, step := range chain {
					if step.seq > plan.codexAfterSeq && cur.Equal(step.from) {
						cur = step.to
					}
				}
				expected = &cur
				wrapRename = func(commit func() error) error {
					a.codexReplaceMu.Lock()
					defer a.codexReplaceMu.Unlock()
					if err := commit(); err != nil {
						return err
					}
					writeSeq = a.codexWriteSeq.Add(1)
					return nil
				}
			}
			var written *projection.CodexConfigSnapshot
			results, written = projector.ApplyProjectChecked(sub, baseline, expected, wrapRename)
			if err := exposureErrors(results); err != nil {
				report.Err = projectFailure(claims, err)
				for i := range appliedOutcomes {
					appliedOutcomes[i].RegistryPending = true
					appliedOutcomes[i].RegistryPath = registryFilePath(a.locations)
					appliedOutcomes[i].Unverified = true
					appliedOutcomes[i].Err = report.Err
				}
				for _, r := range results {
					t := r.Target
					appliedOutcomes = append(appliedOutcomes, ExposureTargetOutcome{
						Target:            t,
						Workspace:         plan.Impact.Scope.Workspace,
						Dir:               p.CanonicalPath(t.Path),
						Name:              cmp.Or(skillNameForLocation(fresh.Catalog, p.SkillID{}, p.CanonicalPath(t.Path), plan.Impact.Scope.Workspace), plan.SkillName),
						Host:              h,
						Level:             t.Claim.Level,
						Readback:          r,
						Err:               readbackError(r),
						ProjectConfigPath: projectConfigPath(a.locations, h),
						Unverified:        true,
					})
				}
				report.Outcomes = appliedOutcomes
				return report, nil, nil, nil
			}
			if h == p.Codex && expected != nil && written != nil && writeSeq > 0 {
				transition = &codexTransition{seq: writeSeq, from: *expected, to: *written}
			}
		}
		for _, r := range results {
			t := r.Target
			claims = append(claims, p.ProjectClaim{Path: p.CanonicalPath(t.Path), Host: h, Level: t.Claim.Level})
			appliedOutcomes = append(appliedOutcomes, ExposureTargetOutcome{
				Target:            t,
				Workspace:         plan.Impact.Scope.Workspace,
				Dir:               p.CanonicalPath(t.Path),
				Name:              cmp.Or(skillNameForLocation(fresh.Catalog, p.SkillID{}, p.CanonicalPath(t.Path), plan.Impact.Scope.Workspace), plan.SkillName),
				Host:              h,
				Level:             t.Claim.Level,
				Readback:          r,
				AppliedProject:    true,
				ProjectConfigPath: projectConfigPath(a.locations, h),
				MigrationPath:     plan.MigrationPath,
			})
		}
	}
	if _, err := a.registry.Commit(registry.SetProjectExposure(claims)); err != nil && err != registry.ErrNoChange {
		report.Err = projectFailure(claims, err)
		regPath := registryFilePath(a.locations)
		for i := range appliedOutcomes {
			appliedOutcomes[i].RegistryPending = true
			appliedOutcomes[i].RegistryPath = regPath
			appliedOutcomes[i].Unverified = true
			appliedOutcomes[i].Err = err
			appliedOutcomes[i].Readback = a.claimSaveFailure(appliedOutcomes[i].Readback, err)
		}
		report.Outcomes = appliedOutcomes
		return report, nil, nil, nil
	}
	nextChain := slices.Clone(chain)
	if transition != nil {
		nextChain = append(nextChain, *transition)
	}
	nextPiChain := slices.Clone(piChain)
	if piTrans != nil {
		nextPiChain = append(nextPiChain, *piTrans)
	}
	report.Outcomes = appliedOutcomes
	return report, nil, nextChain, nextPiChain
}

// RecheckExposure 只读按新实物与登记逐项核对，作废旧确认、不自动重跑上次操作。
func (a *App) RecheckExposure() {
	m := a.model.Peek()
	if m.Loading || m.ExposureRechecking || len(m.PendingExposure) > 0 || a.exiting || (m.ExposurePreview != nil && m.ExposurePreview.Saving) {
		return
	}
	project := false
	if m.ExposurePreview != nil {
		project = m.ExposurePreview.Impact.Operation == p.ProjectLevel
	} else if m.ExposureReport != nil {
		project = m.ExposureReport.project || slices.ContainsFunc(m.ExposureReport.Outcomes, func(o ExposureTargetOutcome) bool { return o.Workspace != "" })
	} else if m.Exposure != nil {
		project = m.Exposure.Impact.Operation == p.ProjectLevel
	}
	async := project && a.post != nil
	if async {
		m.ExposureRechecking = true
		a.model.Set(m)
	}
	read := func() {
		ctx := context.Background()
		scan := a.scan(ctx, a.registry.Load)
		if project && scan.Blocked == nil {
			scan.projectUses = a.readProjectUses(scan, p.SurfaceScope{}, nil)
		} else if scan.Blocked == nil {
			scan.projectUses = m.projectUses
		}
		view := a.inspect(ctx, scan)
		var latest *ExposureOutcomeReport
		if m.ExposureReport != nil {
			rep := *m.ExposureReport
			rep.Rechecked = true
			rep.RecheckSummary = nil
			if rep.Exit != nil {
				a.recheckExit(&rep, scan)
			} else if scan.Blocked != nil {
				rep.RecheckSummary = append(rep.RecheckSummary, "无法读取本机记录，状态未知："+scan.Blocked.Error())
			} else {
				for _, o := range rep.Outcomes {
					rep.RecheckSummary = append(rep.RecheckSummary, a.recheckOutcome(o, scan))
				}
			}
			latest = &rep
		}
		publish := func() {
			if a.exiting {
				return
			}
			current := a.model.Peek()
			current.ExposureRechecking = false
			if current.Loading || current.ExposurePreview != m.ExposurePreview || current.ExposureReport != m.ExposureReport || project && current.projectUses != m.projectUses {
				a.model.Set(current)
				return
			}
			current.retainUpdates(scan, view)
			current.Scan, current.CheckView = scan, view
			publishCheck := func() {
				a.publish(current)
				if !project {
					a.refreshRecheckedLoad(scan.Blocked != nil)
				}
			}
			if current.ExposurePreview != nil {
				prev := *current.ExposurePreview
				prev.Stale, prev.StaleReason, prev.StaleReaders, prev.ID = false, "", nil, 0
				if scan.Blocked != nil {
					prev.Err = scan.Blocked
					current.ExposurePreview = &prev
				} else if prev.Exit != nil {
					host := p.Host("")
					if prev.Exit.Action == ExitStopHost && len(prev.Exit.Hosts) != 0 {
						host = prev.Exit.Hosts[0]
					}
					current.ExposurePreview = a.prepareExitConfirmation(prev.Origin, prev.Exit.ID, prev.Exit.Action, host, scan)
				} else {
					current.ExposurePreview = nil
					publishCheck()
					switch {
					case prev.Kind == ExposureChangeConfirm && prev.Impact.Operation != p.ProjectLevel:
						a.PreviewExposurePlan(prev.Origin, prev.Items)
					case prev.Kind == ExposureTakeoverConfirm:
						rebuilt := a.PreviewTakeover(prev.Origin, prev.RowID)
						if rebuilt != nil && prev.SelectedOriginal != "" && len(prev.SelectedTargets) > 0 {
							a.SelectTakeover(prev.SelectedOriginal, prev.SelectedTargets)
						}
					}
					return
				}
			}
			current.ExposureReport = latest
			publishCheck()
		}
		if async {
			a.post(publish)
		} else {
			publish()
		}
	}
	if async {
		go read()
		return
	}
	read()
}

func (a *App) recheckOutcome(o ExposureTargetOutcome, scan Scan) string {
	if o.Workspace != "" {
		use, found := scan.ProjectUse(o.Workspace, o.Dir, o.Host)
		if !found || use.Level == p.Unselected {
			return fmt.Sprintf("%s · %s 状态未知（%s %s）。", o.Name, o.Host, use.Gap.Path, cmp.Or(use.Gap.Reason, "未找到该项目入口"))
		}
		if use.Level == o.Level && use.Expected() == o.Level {
			return fmt.Sprintf("%s · %s 磁盘设置与本机记录均已为「%s」，无需重复执行。", o.Name, o.Host, o.Level)
		}
		return fmt.Sprintf("%s · %s 本机实际配置为「%s」，登记或默认用法为「%s」。", o.Name, o.Host, use.Level, use.Expected())
	}
	records := scan.Records

	// 个人目标：结合最新登记与只读实物检查。
	regLevel := p.Unselected
	for _, c := range records.Claims {
		if c.ID == o.ID && c.Host == o.Host {
			regLevel = c.Level
			break
		}
	}
	if o.Level == p.Disabled {
		_, statErr := os.Lstat(o.Target.Path)
		switch {
		case errors.Is(statErr, os.ErrNotExist) && regLevel == p.Disabled:
			return fmt.Sprintf("%s · %s 入口已撤回且记录已停用，无需重复执行。", o.Name, o.Host)
		case statErr != nil && !errors.Is(statErr, os.ErrNotExist):
			return fmt.Sprintf("%s · %s 状态未知，无法核实入口（%s：%v）；请检查后重新选择。", o.Name, o.Host, o.Target.Path, statErr)
		default:
			return fmt.Sprintf("%s · %s 入口仍存在或记录未停用（%s）；请按当前实际状态重新选择。", o.Name, o.Host, o.Target.Path)
		}
	}
	rb := a.projector().InspectInstallation(o.Target)
	if regLevel == o.Level && Installed(rb) {
		return fmt.Sprintf("%s · %s 入口、索引与记录均已核实一致，无需重复执行。", o.Name, o.Host)
	}
	if len(rb.Issues) > 0 {
		return fmt.Sprintf("%s · %s 磁盘状态与记录不一致或缺失（%s：%s）；请按当前实际状态重新选择。", o.Name, o.Host, rb.Issues[0].Path, rb.Issues[0].Detail())
	}
	return fmt.Sprintf("%s · %s 入口或记录缺失/未核实（%s）；请按当前实际状态重新选择。", o.Name, o.Host, o.Target.Path)
}

func sameImpactTargets(a, b []p.InstallTarget) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Claim != y.Claim || x.Path != y.Path || x.IndexPath != y.IndexPath || x.IndexMode != y.IndexMode ||
			x.RulePath != y.RulePath || x.Guidance != y.Guidance || x.Undo != y.Undo ||
			!equalIndexDigest(x.Work.IndexDigest, y.Work.IndexDigest) ||
			!reflect.DeepEqual(x.Work.IndexExit, y.Work.IndexExit) ||
			!reflect.DeepEqual(x.Work.ExitIssue, y.Work.ExitIssue) ||
			x.Work.OriginalDigest != y.Work.OriginalDigest || x.Work.RemoveRulePath != y.Work.RemoveRulePath ||
			x.Work.RemoveRuleText != y.Work.RemoveRuleText || x.Work.RemoveRuleDigest != y.Work.RemoveRuleDigest ||
			x.Work.EntryDigest != y.Work.EntryDigest || x.Work.ExitDigest != y.Work.ExitDigest || !slices.Equal(x.Work.EntryFiles, y.Work.EntryFiles) ||
			x.Work.IndexDigest != nil && (!slices.Equal(x.Work.IndexFiles, y.Work.IndexFiles) ||
				!reflect.DeepEqual(x.Work.IndexIssue, y.Work.IndexIssue) || !reflect.DeepEqual(x.Work.RuleIssue, y.Work.RuleIssue)) ||
			x.Work.AddIndexRow != y.Work.AddIndexRow || x.Work.AppendRule != y.Work.AppendRule || x.Work.KeepExitRule != y.Work.KeepExitRule {
			return false
		}
	}
	return true
}

func equalIndexDigest(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func targetHasSharedReader(t p.InstallTarget) bool {
	for _, kept := range t.Preserved {
		if kept.Workspace == "" && kept.AsFound != t.Path && (slices.Contains(kept.Hosts, t.Claim.Host) || len(kept.Hosts) > 1) {
			return true
		}
	}
	return false
}

func readbackError(r p.Readback) error {
	var failures []error
	for _, issue := range r.Issues {
		failures = append(failures, fmt.Errorf("%s　%s", issue.Path, issue.Detail()))
	}
	if len(r.Issues) == 0 && !Installed(r) {
		failures = append(failures, fmt.Errorf("%s 未能核实宿主入口。请重新扫描。", r.Target.Path))
	}
	return errors.Join(failures...)
}
