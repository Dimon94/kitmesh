package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type codexTransition struct {
	seq      uint64
	from, to projection.CodexConfigSnapshot
}

// ExposureReview 按技能保留预览时的旧主张，供撤回时核对。
type ExposureReview struct {
	p.Impact
	Origin        string
	MigrationPath string
	version       uint64
	exits         []p.ExitScope
	records       p.Records
	codexConfig   *projection.CodexConfigSnapshot
	codexAfterSeq uint64
}

// PreviewExposure 接受已接管的个人原件，或同一工作区内按规范目录和宿主选择的项目入口。
func (a *App) PreviewExposure(items []p.Selection) (ExposureReview, error) {
	m := a.model.Peek()
	if len(items) > 0 && items[0].Location.Workspace != "" {
		workspace := items[0].Location.Workspace
		review := ExposureReview{Impact: p.Impact{Operation: p.ProjectLevel, Scope: p.SurfaceScope{Workspace: workspace}}}
		for _, item := range items {
			loc := item.Location
			support := hostprofile.Support(p.Profile{Host: item.Host}, p.SurfaceScope{Workspace: workspace, Host: item.Host})
			if loc.Workspace != workspace || !slices.Contains(m.InstalledHosts, item.Host) || !slices.Contains(support.Levels, item.Level) || !slices.ContainsFunc(m.Projects.Entries, func(e p.Entry) bool {
				return e.Workspace == workspace && e.Dir == loc.Dir && slices.Contains(e.Hosts, item.Host)
			}) {
				return ExposureReview{}, fmt.Errorf("%s 无法在 %s 中设置此项目档位。%s请重新扫描后再选择。", loc.Dir, item.Host, support.Limit)
			}
			review.Targets = append(review.Targets, p.InstallTarget{Path: string(loc.Dir), Claim: p.Claim{Host: item.Host, Level: item.Level}})
		}
		if slices.ContainsFunc(review.Targets, func(t p.InstallTarget) bool { return t.Claim.Host == p.Codex }) {
			a.codexReplaceMu.Lock()
			afterSeq := a.codexWriteSeq.Load()
			snap, err := a.projector().ReadCodexConfig()
			a.codexReplaceMu.Unlock()
			if err != nil {
				return ExposureReview{}, err
			}
			review.codexConfig = &snap
			review.codexAfterSeq = afterSeq
		}
		if v := m.Records.SchemaVersion; v == 1 || v == 2 {
			review.MigrationPath = a.registry.MigrationPath(v)
		}
		return review, nil
	}
	impact, err := a.projector().PreviewExposure(p.SelectionSet{Operation: p.PersonalLevel, Items: items}, m.Catalog, m.Records)
	review := ExposureReview{Impact: impact}
	for _, target := range impact.Targets {
		c := target.Claim
		if c.Level != p.Disabled {
			continue
		}
		i := slices.IndexFunc(review.exits, func(s p.ExitScope) bool { return s.ID == c.ID })
		if i < 0 {
			i = len(review.exits)
			review.exits = append(review.exits, p.ExitScope{Scope: impact.Scope, ID: c.ID})
		}
		exit := &review.exits[i]
		for _, old := range m.Records.Claims {
			if old.ID == c.ID && old.Host == c.Host {
				exit.Claims = append(exit.Claims, old)
				exit.Targets = append(exit.Targets, target)
				break
			}
		}
	}
	return review, err
}

type ExposureResult struct {
	Origin string
	Impact p.Impact
	Err    error
}

// 项目按规范目录互斥，个人按技能身份互斥。切换同一技能的宿主也要等待上一轮完成。
func (r *ExposureReview) Includes(id p.SkillID, dir p.CanonicalPath, project bool) bool {
	if (r.Operation == p.ProjectLevel) != project {
		return false
	}
	if !project && slices.ContainsFunc(r.exits, func(s p.ExitScope) bool { return s.ID == id }) {
		return true
	}
	return slices.ContainsFunc(r.Targets, func(t p.InstallTarget) bool {
		if project {
			return t.Path == string(dir)
		}
		return t.Claim.ID == id
	})
}

type exposureBatch struct {
	done       chan struct{}
	records    p.Records
	blocked    error
	codexChain []codexTransition
	piChain    []piTransition
}

func (a *App) ConfirmExposure(review ExposureReview) error {
	m := a.model.Peek()
	if m.Loading || m.Blocked != nil || a.inFlight != nil || m.Progress != nil || a.exiting {
		return errors.New("当前无法更改档位。请等待扫描或检查结束后重试。")
	}
	for _, pending := range m.PendingExposure {
		for _, target := range pending.Targets {
			if review.Includes(target.Claim.ID, p.CanonicalPath(target.Path), pending.Operation == p.ProjectLevel) {
				return nil
			}
		}
	}
	previous := a.exposureTail
	batch := &exposureBatch{done: make(chan struct{})}
	a.exposureTail = batch
	a.exposureVersion++
	review.version = a.exposureVersion
	m.PendingExposure = append(slices.Clone(m.PendingExposure), &review)
	a.model.Set(m)
	// 上一轮投递后才开始下一轮。退出时可直接等队尾，不依赖主线程继续处理消息。
	run := func() error {
		defer close(batch.done)
		records := m.Records
		var err error
		var chain []codexTransition
		if previous != nil {
			<-previous.done
			// 共用宿主配置。上一批可能已写入但窗口尚未发布，须沿用该批的磁盘读回与已验证配置变更链。
			records, err, chain = previous.records, previous.blocked, previous.codexChain
		}
		batch.codexChain = chain
		var report *ExposureOutcomeReport
		if err == nil {
			if review.Operation == p.ProjectLevel {
				var nextChain []codexTransition
				nextChain, err = a.applyProject(review.Impact, records, review.codexConfig, review.codexAfterSeq, chain)
				if err == nil {
					batch.codexChain = nextChain
				}
			} else {
				execution := review
				execution.records = records
				var readbacks []p.Readback
				var withdrew bool
				readbacks, withdrew, err = a.writeExposure(execution)
				report = &ExposureOutcomeReport{withdrew: withdrew}
				for _, r := range readbacks {
					t := r.Target
					report.Outcomes = append(report.Outcomes, ExposureTargetOutcome{
						ID: t.Claim.ID, Host: t.Claim.Host, Level: t.Claim.Level, Target: t, Readback: r,
						Err: readbackError(r), RuleApplied: t.Work.AppendRule && r.Rule == p.Verified,
					})
				}
			}
		}
		ctx := context.Background()
		scan := a.scanForDisplay(ctx, a.registry.Load)
		batch.records, batch.blocked = scan.Records, scan.Blocked
		view := a.inspect(ctx, scan)
		err = errors.Join(err, scan.Blocked)
		usage := a.loadAfterExposure(review.Operation, report, records, &scan)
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
			current.Exposure = &ExposureResult{Origin: review.Origin, Impact: review.Impact, Err: err}
			a.publish(current)
			a.checkOnOpen()
		}
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
		return err
	}
	if a.post == nil {
		return run()
	}
	go run()
	return nil
}

func (a *App) applyExposure(review ExposureReview) ([]p.Readback, bool, error) {
	readbacks, withdrew, _ := a.applyPersonalTargets(context.Background(), review.Impact, review.exits, review.records)
	return readbacks, withdrew, exposureErrors(readbacks)
}

// applyPersonalTargets 按各槽阶段提交，发布新入口前须有已核实的登记。结果沿用披露顺序。
func (a *App) applyPersonalTargets(ctx context.Context, approved p.Impact, exits []p.ExitScope, records p.Records) ([]p.Readback, bool, error) {
	projector := a.projector()
	batch := projection.NewExitBatch(records, exits)
	batch.WatchIndex(approved.Targets)
	results := make([]p.Readback, len(approved.Targets))
	positions := make(map[string]int, len(results))
	for i, t := range approved.Targets {
		positions[t.Path] = i
	}
	var removed []string
	withdrew := false
	for _, exit := range exits {
		for i, t := range exit.Targets {
			one := p.ExitScope{Scope: exit.Scope, ID: exit.ID, Claims: exit.Claims[i : i+1], Targets: exit.Targets[i : i+1]}
			w, err := a.commitNextExit(projector, one, &batch)
			withdrew = withdrew || len(w.Removed) > 0
			r := p.Readback{Target: t, Entry: p.Verified, Index: p.NotApplicable, Rule: p.NotApplicable}
			if err == nil {
				removed = append(removed, w.Removed...)
			} else {
				r.Entry = p.VerificationFailed
				r.Issues = w.Failed
				if len(r.Issues) == 0 {
					reason, raw := registry.ErrorDetails(err)
					r.Issues = []p.Issue{{Path: registryFilePath(a.locations), Reason: reason, RawErr: raw}}
					r.RegistryUnknown = registry.CommitStateUnknown(err)
				}
			}
			results[positions[t.Path]] = r
		}
	}
	active := approved
	active.Targets = nil
	var normal []p.InstallTarget
	var claims []p.Claim
	for _, t := range approved.Targets {
		if t.Claim.Level == p.Disabled {
			continue
		}
		t.Preserved = slices.DeleteFunc(slices.Clone(t.Preserved), func(i p.Installation) bool {
			return i.Workspace == "" && slices.Contains(removed, i.AsFound)
		})
		if t.Work.IndexExit == nil {
			normal = append(normal, t)
			claims = append(claims, t.Claim)
			continue
		}
		var r p.Readback
		if err := a.registry.VerifyCurrent(); err != nil {
			r = a.claimSaveFailure(p.Readback{Target: t}, err)
		} else {
			var indexWritten bool
			r, indexWritten = projector.WithdrawIndexChange(ctx, t, &batch)
			withdrew = withdrew || indexWritten
			if len(r.Issues) == 0 {
				committed, err := a.registry.Commit(registry.SetExposure([]p.Claim{t.Claim}))
				if err == nil {
					batch.Records = committed
					r.ClaimSaved = true
					active.Targets = append(active.Targets, t)
				} else {
					r = a.claimSaveFailure(r, err)
				}
			}
		}
		results[positions[t.Path]] = r
	}
	var commitErr error
	if len(claims) > 0 {
		var committed p.Records
		committed, commitErr = a.registry.Commit(registry.SetExposure(claims))
		if errors.Is(commitErr, registry.ErrNoChange) {
			committed, commitErr = batch.Records, nil
		}
		if commitErr == nil {
			batch.Records = committed
			active.Targets = append(active.Targets, normal...)
		} else {
			for _, t := range normal {
				results[positions[t.Path]] = a.claimSaveFailure(p.Readback{Target: t}, commitErr)
			}
		}
	}
	for _, r := range projector.ReconcileBatch(ctx, active, batch.Records, &batch) {
		i := positions[r.Target.Path]
		results[i] = mergePersonalReadback(results[i], r)
	}
	return results, withdrew, commitErr
}

func mergePersonalReadback(prior, r p.Readback) p.Readback {
	if prior.ClaimSaved {
		r.ClaimSaved, r.RegistryUnknown = true, false
	}
	if r.Entry == p.VerificationFailed && prior.Index == p.Verified && r.Index == p.NotApplicable {
		r.Index, r.Rule = prior.Index, prior.Rule
	}
	return r
}

func (a *App) claimSaveFailure(r p.Readback, err error) p.Readback {
	reason, raw := registry.ErrorDetails(err)
	r.RegistryUnknown = registry.CommitStateUnknown(err)
	if r.RegistryUnknown {
		reason = "登记状态未知。请重新读取后核对。" + reason
	} else if r.Index == p.Verified {
		reason = "旧索引行已撤回，新档位未保存。请重新读取并选择。" + reason
	}
	r.Issues = append(r.Issues, p.Issue{Path: registryFilePath(a.locations), Reason: reason, RawErr: raw})
	return r
}

func (a *App) commitNextExit(projector *projection.Projection, exit p.ExitScope, batch *projection.ExitBatch) (p.Withdrawal, error) {
	if err := a.registry.VerifyCurrent(); err != nil {
		return p.Withdrawal{}, err
	}
	w, candidate := projector.WithdrawNext(exit, batch)
	records, err := a.registry.Commit(registry.FinishExit(exit, w))
	switch {
	case err == nil:
		candidate.Records = records
	case errors.Is(err, registry.ErrNoChange):
		err = nil
	default:
		return w, err
	}
	*batch = candidate
	return w, nil
}

// ApplyProject 逐宿主绑定实际入口。整次确认的所有目标读回通过后，才一次提交项目登记。
func (a *App) applyProject(impact p.Impact, records p.Records, codexSnap *projection.CodexConfigSnapshot, afterSeq uint64, chain []codexTransition) ([]codexTransition, error) {
	projector := a.projector()
	grouped := map[p.Host][]p.InstallTarget{}
	for _, t := range impact.Targets {
		h := t.Claim.Host
		grouped[h] = append(grouped[h], t)
	}
	var claims []p.ProjectClaim
	var transition *codexTransition
	for _, h := range slices.Sorted(maps.Keys(grouped)) {
		impact.Scope.Host, impact.Targets = h, grouped[h]
		var expected *projection.CodexConfigSnapshot
		var writeSeq uint64
		var wrapRename func(func() error) error
		if h == p.Codex && codexSnap != nil {
			cur := *codexSnap
			for _, step := range chain {
				if step.seq > afterSeq && cur.Equal(step.from) {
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
		results, written := projector.ApplyProjectChecked(impact, records, expected, wrapRename)
		if err := exposureErrors(results); err != nil {
			return nil, projectFailure(claims, err)
		}
		if len(results) != len(impact.Targets) {
			return nil, projectFailure(claims, fmt.Errorf("%s 的项目入口读回不完整。请重新扫描。", h))
		}
		if h == p.Codex && expected != nil && written != nil && writeSeq > 0 {
			transition = &codexTransition{seq: writeSeq, from: *expected, to: *written}
		}
		for _, result := range results {
			t := result.Target
			claims = append(claims, p.ProjectClaim{Path: p.CanonicalPath(t.Path), Host: h, Level: t.Claim.Level})
		}
	}
	_, err := a.registry.Commit(registry.SetProjectExposure(claims))
	if err != nil && err != registry.ErrNoChange {
		return nil, projectFailure(claims, err)
	}
	nextChain := slices.Clone(chain)
	if transition != nil {
		nextChain = append(nextChain, *transition)
	}
	return nextChain, nil
}

func projectFailure(applied []p.ProjectClaim, err error) error {
	for _, c := range applied {
		err = fmt.Errorf("%s 已应用本机设置（%s），请核对登记。%w", c.Host, c.Path, err)
	}
	return err
}

func exposureErrors(results []p.Readback) error {
	var failures []error
	for _, r := range results {
		for _, issue := range r.Issues {
			failures = append(failures, fmt.Errorf("%s　%s", issue.Path, issue.Detail()))
		}
		if len(r.Issues) == 0 && !Installed(r) {
			failures = append(failures, fmt.Errorf("%s 未能核实宿主入口。请重新扫描。", r.Target.Path))
		}
	}
	return errors.Join(failures...)
}
