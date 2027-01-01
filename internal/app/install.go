package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type PreviewID uint64

type InstallReview struct {
	ID            PreviewID
	Impact        p.Impact
	Originals     []p.CanonicalPath
	Version       int
	MigrationPath string
}

type InstallResult struct {
	Originals       []p.CanonicalPath
	Readbacks       []p.Readback
	PreferenceError error
}

func Installed(r p.Readback) bool {
	return len(r.Issues) == 0 && r.Entry == p.Verified && (r.Index == p.Verified || r.Index == p.NotApplicable) && (r.Rule == p.Verified || r.Rule == p.NotApplicable)
}

// SelectInstall 的 nil 目标表示尚未决定，非 nil 空集合才是明确的仅入库。
func (a *App) SelectInstall(ids []p.SkillID, targets map[p.Host]p.ExposureLevel) {
	m := a.model.Peek()
	if m.Loading || len(m.PendingExposure) > 0 || m.Blocked != nil || m.Preview == nil || len(m.Preview.Candidates) == 0 || m.Preview.Result != nil || a.exiting {
		return
	}
	v := *m.Preview
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.Selected, v.Targets = slices.Clone(ids), maps.Clone(targets)
	v.Review, v.Err, v.Reviewing = nil, nil, false
	m.Preview = &v
	if len(ids) == 0 || targets == nil {
		a.model.Set(m)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.Reviewing, v.cancel = true, cancel
	a.previewReads.Add(1)
	a.model.Set(m)
	run := func() {
		next := v
		next.Profiles, next.BlockedHosts = hostprofile.InstallOptions(a.locations)
		next.Review, next.Err = a.reviewInstall(ctx, &next, m.Scan)
		next.Reviewing, next.cancel = false, nil
		cancel()
		// 退出只等复核回收 Git，不等桌面处理回调。
		a.previewReads.Done()
		publish := func() {
			current := a.model.Peek()
			if a.exiting || current.Preview != &v {
				return
			}
			if next.Review != nil {
				a.nextPreview++
				next.Review.ID = a.nextPreview
			}
			current.Preview = &next
			a.model.Set(current)
		}
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
	}
	if a.post == nil {
		run()
	} else {
		go run()
	}
}

// entryName 返回受管入口的目录名。已登记的沿用原名，仓库根技能取来源名，其余取原件目录名。
func entryName(original p.CanonicalPath, id p.SkillID, checkout bool, records p.Records) string {
	for _, managed := range records.Managed {
		if managed.ID == id {
			return managed.DirectorySlug
		}
	}
	if checkout && id.RelativeDir == "" {
		return filepath.Base(string(id.Source))
	}
	return filepath.Base(string(original))
}

func (v *SourcePreview) registrations(records p.Records) ([]p.Registration, error) {
	remaining := make(map[p.SkillID]bool, len(v.Selected))
	for _, id := range v.Selected {
		remaining[id] = true
	}
	var items []p.Registration
	for _, c := range v.Candidates {
		if !remaining[c.ID] {
			continue
		}
		delete(remaining, c.ID)
		item := p.Registration{Original: c.Original}
		if len(v.Targets) > 0 {
			root := c.Original.Path
			if c.Checkout != nil {
				root = c.Checkout.Root
			}
			slug := entryName(c.Original.Path, c.ID, c.Checkout != nil, records)
			item.Install = &p.FirstInstall{ID: c.ID, Root: root, Slug: slug, Targets: v.Targets}
		}
		items = append(items, item)
	}
	if len(items) != len(v.Selected) {
		return nil, errors.New("所选技能重复或不在当前列表。请重新选择。")
	}
	if target := v.Retry; target != nil {
		if len(items) != 1 || len(v.Targets) != 1 || v.Targets[target.Claim.Host] != target.Claim.Level || v.Selected[0] != target.Claim.ID || !slices.Contains(records.Claims, target.Claim) {
			return nil, fmt.Errorf("只能补齐 %s 的原档位。请重新核对安装位置。", target.Path)
		}
	}
	return items, nil
}

func (a *App) reviewInstall(ctx context.Context, v *SourcePreview, scan Scan) (*InstallReview, error) {
	items, err := v.registrations(scan.Records)
	if err != nil {
		return nil, err
	}
	impact, err := a.projector().PreviewInstallationContext(ctx, items, scan.Catalog, scan.Records)
	if err != nil {
		return nil, err
	}
	review := &InstallReview{Impact: impact, Version: scan.Records.SchemaVersion}
	if len(impact.Targets) > 0 && (review.Version == 1 || review.Version == 2) {
		review.MigrationPath = a.registry.MigrationPath(review.Version)
	}
	for _, item := range items {
		path := item.Original.Path
		if v.Destination != "" {
			rel, err := filepath.Rel(string(v.digest.CheckoutRoot), string(path))
			if err != nil {
				return nil, err
			}
			path = p.CanonicalPath(filepath.Join(string(v.Destination), rel))
		}
		review.Originals = append(review.Originals, path)
	}
	// 披露保留后的绝对路径。落位后必须用真实原件重建整份影响再比较。
	for i := range impact.Targets {
		target := &impact.Targets[i]
		if v.Destination != "" {
			target.Root = v.Destination
			target.Original.Path = p.CanonicalPath(filepath.Join(string(v.Destination), target.Claim.ID.RelativeDir))
			target.Original.AsFound = string(target.Original.Path)
		}
		if v.Retry != nil && !sameRepair(*target, *v.Retry) {
			return nil, fmt.Errorf("%s 的原件或安装位置已变化。请核对原目标。", v.Retry.Path)
		}
	}
	return review, nil
}

func sameRepair(a, b p.InstallTarget) bool {
	a.Preserved, b.Preserved = nil, nil
	a.Work, b.Work = p.InstallWork{}, p.InstallWork{}
	return reflect.DeepEqual(a, b)
}

// RetryInstall 只接收本次未完成的目标。重新读取实际行，偏好不能增加目标。
func (a *App) RetryInstall(index int) {
	m := a.model.Peek()
	if m.Preview == nil || m.Preview.Result == nil || index < 0 || index >= len(m.Preview.Result.Readbacks) {
		return
	}
	r := m.Preview.Result.Readbacks[index]
	if Installed(r) {
		return
	}
	for _, skill := range m.Catalog.Skills {
		if skill.Workspace == "" && skill.ID == r.Target.Claim.ID {
			a.readPreview(string(r.Target.Original.Path), &skill.RowID, &r.Target)
			return
		}
	}
	a.readPreview(string(r.Target.Original.Path), new(p.RowID), &r.Target)
}

// ConfirmInstall 在投递后台任务前消费 ID。检查与安装共享同一个运行槽。
func (a *App) ConfirmInstall(id PreviewID) {
	m := a.model.Peek()
	if a.exiting || a.inFlight != nil || m.Loading || len(m.PendingExposure) > 0 || m.Blocked != nil || m.Preview == nil || m.Preview.Review == nil || m.Preview.Review.ID != id {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	op := &operation{cancel: cancel, done: make(chan struct{})}
	a.inFlight = op
	saving := *m.Preview
	plan := *saving.Review
	saving.Review, saving.Saving = nil, true
	m.Preview, m.Loading = &saving, true
	a.model.Set(m)
	run := func() {
		defer close(op.done)
		defer cancel()
		next := saving
		next.Saving = false
		blocked := a.install(ctx, &next, plan, m.Scan)
		publish := func() {
			if a.exiting {
				return
			}
			a.inFlight = nil
			current := a.model.Peek()
			current.Loading, current.Preview = false, &next
			if blocked {
				current.Blocked, current.Preview = next.Err, nil
			}
			a.model.Set(current)
			if next.Result != nil {
				a.afterScan = append(a.afterScan, func() {
					latest := a.model.Peek()
					if latest.CheckBlocked == "" {
						latest.Summary, latest.HistoryError, latest.Copies, latest.Errors = current.Summary, current.HistoryError, current.Copies, current.Errors
						a.model.Set(latest)
					}
				})
				a.Rescan()
			}
		}
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
	}
	if a.post == nil {
		run()
	} else {
		go run()
	}
}

func (a *App) install(ctx context.Context, v *SourcePreview, plan InstallReview, scan Scan) bool {
	plan.ID = 0
	if len(v.Targets) > 0 {
		scan.Catalog = a.scan(ctx, func() (p.Records, error) { return scan.Records, nil }).Catalog
	}
	err := a.verifySelection(ctx, v, &plan, scan)
	if err == nil && v.stage != nil {
		checkout, retainErr := v.stage.Retain()
		err = retainErr
		if err == nil {
			v.stage = nil
			v.Destination = ""
			v.digest.CheckoutRoot = checkout.Root
			v.Candidates = slices.Clone(v.Candidates)
			for i := range v.Candidates {
				c := &v.Candidates[i]
				c.Checkout = &checkout
				c.Original.Path = p.CanonicalPath(filepath.Join(string(checkout.Root), c.ID.RelativeDir))
				c.Original.AsFound = string(c.Original.Path)
			}
			err = a.verifySelection(ctx, v, &plan, scan)
			if err != nil {
				err = fmt.Errorf("仓库已保留在 %s。%w", checkout.Root, err)
			}
		}
	}
	if err != nil {
		v.discard()
		*v = SourcePreview{Input: v.Input, Retained: v.Retained, Err: fmt.Errorf("%w 请重新预览后选择。", err)}
		return false
	}
	items, err := v.registrations(scan.Records)
	if err != nil {
		v.Err = err
		return false
	}
	records, err := a.registry.Commit(registry.RegisterOriginals(items))
	if err != nil {
		v.Err = err
		if v.digest.CheckoutRoot != "" {
			v.Err = fmt.Errorf("仓库已保留在 %s。%w", v.digest.CheckoutRoot, err)
		}
		if !a.registry.Ready() {
			return true
		}
		var failure *registry.CommitError
		return plan.MigrationPath != "" && errors.As(err, &failure)
	}
	result := &InstallResult{Originals: plan.Originals}
	if len(plan.Impact.Targets) > 0 {
		result.Readbacks = a.projector().InstallContext(ctx, plan.Impact, records)
		result.PreferenceError = rememberHosts(a.locations, v.Targets)
	}
	*v = SourcePreview{Result: result}
	return false
}

// 每份预览只含一个仓库或一组本机目录。每次按根读取 Git 一次，逐条对照内容与实际目录。
func (a *App) verifySelection(ctx context.Context, v *SourcePreview, plan *InstallReview, scan Scan) error {
	fresh := SourcePreview{Input: v.Input}
	if root := v.digest.CheckoutRoot; root != "" {
		checkout := p.Checkout{Root: root, Source: p.SourceKey(v.digest.NormalizedRemoteURL)}
		facts, err := a.git.Inspect(ctx, checkout)
		if err != nil {
			return fmt.Errorf("无法核对 %s。%w", root, err)
		}
		if facts.Dirty || facts.Identity != v.digest {
			return fmt.Errorf("%s 的仓库、分支或文件已变化。", root)
		}
		if err := fresh.collect(ctx, discovery.ScanSourceContext(ctx, root), &checkout, facts, "", ""); err != nil {
			return err
		}
		if !os.SameFile(fresh.rootInfo, v.rootInfo) {
			return fmt.Errorf("%s 的实际目录已更换。", root)
		}
	} else if err := a.readSource(ctx, &fresh); err != nil {
		return err
	}
	v.Candidates = slices.Clone(v.Candidates)
	for i, c := range v.Candidates {
		if !slices.Contains(v.Selected, c.ID) {
			continue
		}
		j := slices.IndexFunc(fresh.Candidates, func(now p.SourceCandidate) bool { return now.ID == c.ID })
		if j < 0 || c.Fingerprint == "" || !reflect.DeepEqual(c, fresh.Candidates[j]) {
			return fmt.Errorf("%s 的来源、版本或内容已变化。", c.Original.Path)
		}
		v.Candidates[i] = fresh.Candidates[j]
	}
	current, err := a.reviewInstall(ctx, v, scan)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, plan) {
		return fmt.Errorf("%s 的登记或安装影响已变化。", v.Input)
	}
	*plan = *current
	return ctx.Err()
}
