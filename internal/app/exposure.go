package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type fileSnapshot struct {
	path    string
	existed bool
	data    []byte
}

func snapshotFile(path string) (*fileSnapshot, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return &fileSnapshot{path: path}, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return &fileSnapshot{path: path, existed: true, data: data}, nil
}

// ExposureReview 按技能保留预览时的旧主张，供撤回时核对。
type ExposureReview struct {
	p.Impact
	Origin        string
	MigrationPath string
	version       uint64
	exits         []p.ExitScope
	codexConfig   *fileSnapshot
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
			cfgPath := filepath.Join(a.locations.Home, ".codex", "config.toml")
			snap, err := snapshotFile(cfgPath)
			if err != nil {
				return ExposureReview{}, fmt.Errorf("%s 无法读取：%w", cfgPath, err)
			}
			review.codexConfig = snap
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
	return slices.ContainsFunc(r.Targets, func(t p.InstallTarget) bool {
		if project {
			return t.Path == string(dir)
		}
		return t.Claim.ID == id
	})
}

type exposureBatch struct {
	done    chan struct{}
	records p.Records
	blocked error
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
		if previous != nil {
			<-previous.done
			// 共用宿主配置。上一批可能已写入但窗口尚未发布，须沿用该批的磁盘读回。
			records, err = previous.records, previous.blocked
		}
		if err == nil {
			if review.Operation == p.ProjectLevel {
				err = a.applyProject(review.Impact, records, review.codexConfig)
			} else {
				err = a.writeExposure(review)
			}
		}
		ctx := context.Background()
		scan := a.scan(ctx, a.registry.Load)
		batch.records, batch.blocked = scan.Records, scan.Blocked
		view := a.inspect(ctx, scan)
		err = errors.Join(err, scan.Blocked)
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

func (a *App) applyExposure(review ExposureReview) error {
	// 一次菜单操作只选一个档位。停用先撤回入口，核实后才写登记。
	if len(review.exits) > 0 {
		projector := a.projector()
		for _, exit := range review.exits {
			if _, err := a.registry.Commit(registry.FinishExit(exit, projector.Withdraw(exit))); err != nil {
				return err
			}
		}
		return nil
	}
	impact := review.Impact
	claims := make([]p.Claim, len(impact.Targets))
	for i, t := range impact.Targets {
		claims[i] = t.Claim
	}
	records, err := a.registry.Commit(registry.SetExposure(claims))
	if err != nil {
		return err
	}
	return exposureErrors(a.projector().Reconcile(impact, records))
}

// ApplyProject 逐宿主绑定实际入口。整次确认的所有目标读回通过后，才一次提交项目登记。
func (a *App) applyProject(impact p.Impact, records p.Records, codexSnap *fileSnapshot) error {
	projector := a.projector()
	grouped := map[p.Host][]p.InstallTarget{}
	for _, t := range impact.Targets {
		h := t.Claim.Host
		grouped[h] = append(grouped[h], t)
	}
	var claims []p.ProjectClaim
	for _, h := range slices.Sorted(maps.Keys(grouped)) {
		if h == p.Codex && codexSnap != nil {
			now, err := snapshotFile(codexSnap.path)
			if err != nil {
				return projectFailure(claims, err)
			}
			if now == nil || now.existed != codexSnap.existed || !bytes.Equal(now.data, codexSnap.data) {
				return projectFailure(claims, fmt.Errorf("%s 在预览后已变化，未覆盖。请核对当前内容后重新确认。", codexSnap.path))
			}
		}
		impact.Scope.Host, impact.Targets = h, grouped[h]
		results := projector.ApplyProject(impact, records)
		if err := exposureErrors(results); err != nil {
			return projectFailure(claims, err)
		}
		if len(results) != len(impact.Targets) {
			return projectFailure(claims, fmt.Errorf("%s 的项目入口读回不完整。请重新扫描。", h))
		}
		for _, result := range results {
			t := result.Target
			claims = append(claims, p.ProjectClaim{Path: p.CanonicalPath(t.Path), Host: h, Level: t.Claim.Level})
		}
	}
	_, err := a.registry.Commit(registry.SetProjectExposure(claims))
	if err != nil {
		return projectFailure(claims, err)
	}
	return nil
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
			failures = append(failures, fmt.Errorf("%s　%s", issue.Path, issue.Reason))
		}
		if len(r.Issues) == 0 && !Installed(r) {
			failures = append(failures, fmt.Errorf("%s 未能核实宿主入口。请重新扫描。", r.Target.Path))
		}
	}
	return errors.Join(failures...)
}
