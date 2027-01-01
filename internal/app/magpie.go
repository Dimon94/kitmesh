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
	"strings"
	"time"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/takeover"
)

var _ p.MagpieApp[PreviewID, SkillReadModel] = (*App)(nil)

// MagpieProgress 只从当前账本读取。历史可定位备份，不能授权继续。
type MagpieProgress struct {
	p.Batch
	Details  takeover.BatchDetails
	Detected bool
	Err      error
}

type MagpiePane struct {
	Review  *MagpieReview
	Reading bool
	Working string
	Err     error
}

type MagpieReview struct {
	p.MagpieScope
	ID                      PreviewID
	OffHere                 int
	MissingChoice           string
	Version                 int
	MigrationPath, RulePath string
}

func (a *App) magpieProgress() MagpieProgress {
	b, err := a.magpie.Current()
	v := MagpieProgress{Batch: b, Err: err}
	if b.BatchID != "" {
		v.Details, v.Err = a.magpie.Details(b.BatchID)
	}
	_, err = os.Stat(filepath.Join(a.locations.Home, ".config", "magpie", "library.json"))
	v.Detected = err == nil
	return v
}

func (a *App) DismissMagpieNotice() {
	m := a.model.Peek()
	m.MagpieDismissed = true
	a.model.Set(m)
}

func (m SkillReadModel) CanOpenMagpie() bool {
	return m.Loaded && !m.Loading && m.Blocked == nil && m.Progress == nil && !m.Updates.Busy() &&
		m.Preview == nil && m.Reader == nil && m.Activity == nil && m.Inspection == nil &&
		m.IndexActionPreview == nil && m.ExposurePreview == nil && len(m.PendingExposure) == 0 && !m.ConfirmReset
}

func (a *App) ShowMagpieResult() {
	m := a.model.Peek()
	if !m.CanOpenMagpie() || m.Magpie.BatchID == "" && m.Magpie.Err == nil {
		return
	}
	m.MagpiePane = &MagpiePane{}
	a.model.Set(m)
}

// nil Hosts 表示首次打开，按原名单预选支持的宿主。显式空表表示全部取消。
func (a *App) PreviewMagpie(selection p.MagpieSelection) {
	m := a.model.Peek()
	if a.exiting || !m.CanOpenMagpie() {
		return
	}
	if m.Magpie.Err != nil || m.Magpie.Status == p.BatchInterrupted || m.Magpie.Status == p.BatchUndoing {
		a.ShowMagpieResult()
		return
	}
	selection.Sources = maps.Clone(selection.Sources)
	selection.Hosts = maps.Clone(selection.Hosts)
	for id, hosts := range selection.Hosts {
		selection.Hosts[id] = slices.Clone(hosts)
	}
	request := &MagpiePane{Reading: true}
	m.MagpiePane = request
	a.model.Set(m)
	read := func() {
		review, err := a.reviewMagpie(selection, m.Records.SchemaVersion)
		publish := func() {
			current := a.model.Peek()
			if a.exiting || current.MagpiePane != request {
				return
			}
			if err == nil && len(review.Impact.Targets) > 0 && review.MissingChoice == "" {
				a.nextPreview++
				review.ID = a.nextPreview
			}
			current.MagpiePane = &MagpiePane{Review: review, Err: err}
			a.model.Set(current)
		}
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
	}
	if a.post == nil {
		read()
	} else {
		a.previewReads.Go(read)
	}
}

func MagpieHosts(item p.MagpieItem) []p.Host {
	var hosts []p.Host
	for _, agent := range item.OriginalAgents {
		host := p.Host(strings.ToLower(agent))
		if host == "agy" {
			host = p.Antigravity
		}
		switch host {
		case p.Claude, p.Codex, p.Pi, p.Antigravity:
			if !slices.Contains(hosts, host) {
				hosts = append(hosts, host)
			}
		}
	}
	return hosts
}

func (a *App) reviewMagpie(selection p.MagpieSelection, version int) (*MagpieReview, error) {
	if err := a.registry.VerifyCurrent(); err != nil {
		return nil, err
	}
	if selection.Hosts == nil {
		list, err := a.magpie.Preview(selection)
		if err != nil {
			return nil, err
		}
		selection.Hosts = make(map[p.DistributionID][]p.Host)
		for _, item := range list.Items {
			if !item.OffHere {
				selection.Hosts[item.SkillName] = MagpieHosts(item)
			}
		}
	}
	scope, err := a.magpie.Preview(selection)
	if err != nil {
		return nil, err
	}
	r := &MagpieReview{MagpieScope: scope, Version: version}
	for _, item := range scope.Items {
		if item.OffHere {
			r.OffHere++
		}
		if item.GroupName != "" && len(item.RevokedHosts) > 0 && !slices.ContainsFunc(scope.Items, func(other p.MagpieItem) bool {
			return other.Group == item.Group && len(other.GroupHosts) > 0
		}) {
			r.MissingChoice = item.GroupName
		}
	}
	if len(scope.Impact.Targets) > 0 && (version == 1 || version == 2) {
		r.MigrationPath = a.registry.MigrationPath(version)
	}
	for _, target := range scope.Impact.Targets {
		if target.Claim.Host == p.Antigravity && target.Claim.Level == p.Indexed {
			for _, route := range hostprofile.Routes(a.locations.Home) {
				if route.Host == p.Antigravity {
					r.RulePath = route.RulePath
				}
			}
		}
	}
	return r, nil
}

// ConfirmMagpie 仅消费当前预览。Start 负责写前复核原件、读者、目标、用法和分发名单。
func (a *App) ConfirmMagpie(id PreviewID) {
	m := a.model.Peek()
	if id == 0 || m.MagpiePane == nil || m.MagpiePane.Review == nil || m.MagpiePane.Review.ID != id {
		return
	}
	review := m.MagpiePane.Review
	a.runMagpie("正在接管", func() (p.Batch, error) {
		if err := a.registry.VerifyCurrent(); err != nil {
			return p.Batch{}, err
		}
		batch, err := a.magpie.Start(review.MagpieScope)
		if err != nil && batch.BatchID == m.Magpie.BatchID {
			if now, readErr := a.magpie.Preview(review.Selection); readErr == nil {
				err = magpieDifference(err, review.MagpieScope, now)
			}
		}
		return batch, err
	})
}

func magpieDifference(err error, before, now p.MagpieScope) error {
	for _, item := range before.Items {
		i := slices.IndexFunc(now.Items, func(next p.MagpieItem) bool { return next.SkillName == item.SkillName })
		if i < 0 {
			return fmt.Errorf("%s 已不在原名单。%w", item.SkillName, err)
		}
		next := now.Items[i]
		switch {
		case next.OriginalSourcePath != item.OriginalSourcePath || next.OriginalContentSHA256 != item.OriginalContentSHA256:
			return fmt.Errorf("%s 的原件已变化（%s）。%w", item.SkillName, next.OriginalSourcePath, err)
		case !slices.Equal(next.Readers, item.Readers):
			return fmt.Errorf("%s 的读者已变化。%w", item.SkillName, err)
		case !slices.Equal(next.OriginalAgents, item.OriginalAgents):
			return fmt.Errorf("%s 的名单已从 %v 变为 %v。%w", item.SkillName, item.OriginalAgents, next.OriginalAgents, err)
		case !reflect.DeepEqual(next, item):
			return fmt.Errorf("%s 的目标或用法已变化。%w", item.SkillName, err)
		}
	}
	if len(now.Items) > len(before.Items) {
		return fmt.Errorf("分发记录从 %d 条增至 %d 条。%w", len(before.Items), len(now.Items), err)
	}
	return err
}

func (a *App) ResumeMagpie(id p.BatchID) {
	b := a.model.Peek().Magpie
	if b.BatchID == id && b.Status == p.BatchInterrupted {
		a.runMagpie("正在继续接管", func() (p.Batch, error) { return a.magpie.Resume(id) })
	}
}

func (a *App) UndoMagpie(id p.BatchID) {
	b := a.model.Peek().Magpie
	if id != "" && b.BatchID == id && b.Status != p.BatchUndone {
		a.runMagpie("正在恢复原分发", func() (p.Batch, error) { return a.magpie.Undo(id) })
	}
}

func (a *App) SelectMagpieSource(group p.GroupID, source p.CanonicalPath) {
	b := a.model.Peek().Magpie
	if b.Status != p.BatchCompleted || !slices.ContainsFunc(b.Skills, func(d p.Distribution) bool {
		return d.GroupName == string(group) && d.GroupName != "" && d.RelocatedSourcePath == source && len(d.GroupHosts) == 0 && d.Phase == p.PhaseCompleted
	}) {
		return
	}
	a.runMagpie("正在切换来源", func() (p.Batch, error) { return a.magpie.SelectSource(group, source) })
}

// 写操作共用检查和安装的槽。先消费预览，再投递任务，结束后重扫当前查询和分组。
func (a *App) runMagpie(label string, run func() (p.Batch, error)) {
	m := a.model.Peek()
	if a.exiting || a.inFlight != nil || !m.CanOpenMagpie() || m.Magpie.Err != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	op := &operation{cancel: cancel}
	a.inFlight = op
	m.Loading, m.MagpiePane = true, &MagpiePane{Working: label}
	a.model.Set(m)
	a.updateWork(op, func() {
		defer cancel()
		if a.post != nil {
			a.previewReads.Go(func() { a.followMagpie(ctx, op) })
		}
		before, err := a.magpie.Current()
		if err == nil && !reflect.DeepEqual(before, m.Magpie.Batch) {
			err = errors.New("接管进度已变化。请重新核对当前批次。")
		}
		if err == nil {
			_, err = run()
		}
		var history *takeover.HistoryError
		if errors.As(err, &history) {
			err = nil
		}
		publish := func() {
			if a.exiting {
				return
			}
			a.inFlight = nil
			current := a.model.Peek()
			current.Loading = false
			current.MagpiePane = &MagpiePane{Err: err}
			a.model.Set(current)
			a.Rescan()
		}
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
	})
}

func (a *App) followMagpie(ctx context.Context, op *operation) {
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			b, err := a.magpie.Current()
			if err != nil || b.BatchID == "" {
				continue
			}
			a.post(func() {
				if a.exiting || a.inFlight != op {
					return
				}
				m := a.model.Peek()
				m.Magpie.Batch = b
				a.model.Set(m)
			})
		}
	}
}

// OpenMagpieHistory 以备份目录和方向定位已追加记录，不从历史重建批次。
func (a *App) OpenMagpieHistory() {
	m := a.model.Peek()
	if m.Loading || m.Magpie.BatchID == "" || m.MagpiePane == nil {
		return
	}
	a.CancelPreview()
	a.OpenHistory()
	h := a.model.Peek().Activity
	if h == nil {
		return
	}
	for _, item := range h.Items {
		if t := item.Takeover; t != nil && t.BackupPath == m.Magpie.BackupDirectory && t.IsUndo == (m.Magpie.Status == p.BatchUndone) {
			a.SelectRecord(item.ID)
			return
		}
	}
}
