package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
)

// IndexActionPreview 披露一个宿主的索引目录、模式及跳过项。ID 为零时不可确认。
type IndexActionPreview struct {
	ID                  PreviewID
	Operation           p.Operation
	Host                p.Host
	CurrentMode         p.IndexMode
	TargetMode          p.IndexMode
	IndexPath           string
	Health              p.IndexHealth
	Skipped             []p.Skip
	WillMigrateRegistry bool
	MigrationPath       string
	Issues              []p.Issue
	RegistryUnknown     bool
}

type indexActionConfirmation struct {
	IndexActionPreview
	registry *registry.Registry
	records  p.Records
}

// IndexActionResult 分列偏好保存、索引写入与单次查询核实。手动核实只发布健康和查询结果。
type IndexActionResult struct {
	Operation         p.Operation
	Host              p.Host
	Saving, Verifying bool
	ModeSaved         bool
	WriteSucceeded    bool
	RegistryUnknown   bool
	RegistryReason    registry.Reason
	Health            p.IndexHealth
	Skipped           []p.Skip
	Issues            []p.Issue
	QueryResult       p.IndexQueryResult
	Err               error
}

func (r IndexActionResult) QueryMessage() string {
	switch r.QueryResult.Outcome {
	case p.Verified:
		return "已查到预期技能，正文可用"
	case p.Unchecked, p.NotApplicable:
		return ""
	default:
		if r.WriteSucceeded {
			return "已写入、查询未通过"
		}
		return "查询未通过"
	}
}

var errIndexActionBusy = errors.New("当前无法操作索引。请等待检查或其他操作完成后重试。")

func (a *App) indexActionBusy(m SkillReadModel) bool {
	return a.exiting || m.Loading || a.inFlight != nil || len(m.PendingExposure) != 0 || m.Reader != nil || m.ConfirmReset
}

// PreviewIndexMode 只读预览单宿主偏好切换。迁移路径是本次可能保留的登记原件。
func (a *App) PreviewIndexMode(host p.Host, mode p.IndexMode) *IndexActionPreview {
	return a.previewIndexAction(host, mode, p.SelectIndexMode)
}

// PreviewIndexRepair 只读预览单宿主修复，目标沿用已登记的模式。
func (a *App) PreviewIndexRepair(host p.Host) *IndexActionPreview {
	return a.previewIndexAction(host, "", p.RepairIndex)
}

func (a *App) previewIndexAction(host p.Host, mode p.IndexMode, operation p.Operation) *IndexActionPreview {
	m := a.model.Peek()
	if a.indexActionBusy(m) {
		return nil
	}
	reg := registry.New(a.locations)
	records, err := reg.Load()
	v := &IndexActionPreview{Operation: operation, Host: host, TargetMode: mode}
	a.indexActionConfirmation = nil
	if err != nil {
		v.RegistryUnknown = true
		_, problem := a.indexRegistryProblem(err)
		v.Issues = []p.Issue{problem}
	} else {
		v.CurrentMode = indexMode(records, host)
		if operation == p.RepairIndex {
			v.TargetMode = v.CurrentMode
		}
		proj := a.projector()
		v.IndexPath, v.Skipped, v.Issues = proj.PlanIndexAction(host, v.TargetMode, records)
		v.Health = proj.InspectIndex(host, v.CurrentMode)
		if len(v.Issues) == 0 {
			if operation == p.SelectIndexMode && records.IndexModes[host] != string(v.TargetMode) &&
				(records.SchemaVersion == 1 || records.SchemaVersion == 2) {
				v.WillMigrateRegistry = true
				v.MigrationPath = reg.MigrationPath(records.SchemaVersion)
			}
			a.nextPreview++
			v.ID = a.nextPreview
			confirmed := *v
			confirmed.Health.Issues = slices.Clone(v.Health.Issues)
			confirmed.Skipped = slices.Clone(v.Skipped)
			a.indexActionConfirmation = &indexActionConfirmation{IndexActionPreview: confirmed, registry: reg, records: records}
		}
	}
	m.IndexActionPreview, m.IndexActionResult = v, nil
	a.model.Set(m)
	return v
}

// CancelIndexAction 释放待确认的索引操作。
func (a *App) CancelIndexAction() {
	m := a.model.Peek()
	if m.IndexActionPreview != nil {
		a.clearIndexActionPreview(&m)
		a.model.Set(m)
	}
}

func (a *App) clearIndexActionPreview(m *SkillReadModel) {
	a.indexActionConfirmation = nil
	m.IndexActionPreview = nil
}

// ConfirmIndexAction 一次消费预览。偏好先提交，修复沿用原偏好。查询结果单独发布。
func (a *App) ConfirmIndexAction(id PreviewID) error {
	m := a.model.Peek()
	v := a.indexActionConfirmation
	if v == nil || id == 0 || v.ID != id {
		return nil
	}
	if a.indexActionBusy(m) {
		return errIndexActionBusy
	}
	result := IndexActionResult{Operation: v.Operation, Host: v.Host, Saving: true, Health: v.Health, Skipped: v.Skipped}
	return a.runIndexAction(m, result, func(ctx context.Context, result *IndexActionResult, verifying func(IndexActionResult)) *p.Records {
		records := v.records
		if v.Operation == p.SelectIndexMode {
			if v.WillMigrateRegistry {
				// 迁移会先保留原字节。已偏离披露的登记无需建立留存文件。
				if err := v.registry.VerifyCurrent(); err != nil {
					a.setIndexRegistryFailure(result, err)
					return nil
				}
			}
			var err error
			records, err = v.registry.Commit(registry.SetIndexMode(v.Host, v.TargetMode))
			if err != nil {
				if !errors.Is(err, registry.ErrNoChange) {
					a.setIndexRegistryFailure(result, err)
					return nil
				}
				records = v.records
			}
			result.ModeSaved = true
		}
		var updated *p.Records
		if result.ModeSaved {
			if _, err := a.registry.Load(); err != nil {
				a.setIndexRegistryFailure(result, err)
				return nil
			}
			updated = &records
		}
		if err := v.registry.VerifyCurrent(); err != nil {
			a.setIndexRegistryFailure(result, err)
		} else {
			proj := a.projector()
			result.Skipped, result.Issues = proj.ApplyIndexAction(v.Host, records)
			result.Err = indexIssuesError(result.Issues)
			result.WriteSucceeded = result.Err == nil
			if result.WriteSucceeded {
				if v.TargetMode == p.CLIIndex && slices.ContainsFunc(records.Claims, func(claim p.Claim) bool {
					return claim.Host == v.Host && claim.Level == p.Indexed
				}) {
					verifying(*result)
					result.QueryResult = proj.VerifyIndexQuery(ctx, v.Host)
				} else {
					result.QueryResult.Outcome = p.NotApplicable
				}
			}
			result.Health = proj.InspectIndex(v.Host, v.TargetMode)
		}
		return updated
	})
}

// RecheckIndexQuery 只读刷新一个宿主。只有显式核对 CLI 模式时才尝试真实查询。
func (a *App) RecheckIndexQuery(host p.Host) error {
	m := a.model.Peek()
	if a.indexActionBusy(m) {
		return errIndexActionBusy
	}
	if !slices.ContainsFunc(hostprofile.Routes(a.locations.Home), func(profile p.Profile) bool { return profile.Host == host }) {
		return fmt.Errorf("无法识别宿主 %q。请选择已知宿主。", host)
	}
	result := IndexActionResult{Host: host, Verifying: true}
	return a.runIndexAction(m, result, func(ctx context.Context, result *IndexActionResult, _ func(IndexActionResult)) *p.Records {
		records, err := registry.New(a.locations).Load()
		if err != nil {
			a.setIndexRegistryFailure(result, err)
			return nil
		}
		mode := indexMode(records, host)
		proj := a.projector()
		result.Health = proj.InspectIndex(host, mode)
		if mode == p.CLIIndex {
			result.QueryResult = proj.VerifyIndexQuery(ctx, host)
		} else {
			result.QueryResult.Outcome = p.NotApplicable
		}
		return nil
	})
}

func (a *App) runIndexAction(m SkillReadModel, result IndexActionResult, work func(context.Context, *IndexActionResult, func(IndexActionResult)) *p.Records) error {
	ctx, cancel := context.WithCancel(context.Background())
	op := &operation{cancel: cancel, done: make(chan struct{})}
	a.inFlight = op
	initial := result
	a.clearIndexActionPreview(&m)
	m.IndexActionResult, m.Loading = &initial, true
	a.model.Set(m)
	post := func(publish func()) {
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
	}
	run := func() error {
		defer close(op.done)
		defer cancel()
		records := work(ctx, &result, func(stage IndexActionResult) {
			stage.Saving, stage.Verifying = false, true
			post(func() {
				if a.inFlight == op && !a.exiting {
					m := a.model.Peek()
					m.IndexActionResult = &stage
					a.model.Set(m)
				}
			})
		})
		var differences map[p.SkillID][]readmodel.EntryDiscrepancy
		if result.WriteSucceeded {
			current := m.Records
			if records != nil {
				current = *records
			}
			differences = readmodel.EntryDiscrepancies(m.home, current, m.entries)
		}
		result.Saving, result.Verifying = false, false
		post(func() {
			if a.inFlight != op || a.exiting {
				return
			}
			a.inFlight = nil
			m := a.model.Peek()
			m.IndexActionResult, m.Loading = &result, false
			if records != nil {
				m.Records = *records
			}
			if differences != nil {
				m.EntryDiscrepancies = differences
			}
			m.Inspection = inspectionWithIndexHealth(m.Inspection, result.Health)
			a.model.Set(m)
			a.checkOnOpen()
		})
		return result.Err
	}
	if a.post == nil {
		return run()
	}
	go run()
	return nil
}

func inspectionWithIndexHealth(current *Inspection, health p.IndexHealth) *Inspection {
	if current == nil || current.Loading || health.Host == "" {
		return current
	}
	update := func(indexes []p.IndexHealth) []p.IndexHealth {
		if i := slices.IndexFunc(indexes, func(h p.IndexHealth) bool { return h.Host == health.Host }); i >= 0 {
			indexes = slices.Clone(indexes)
			indexes[i] = health
		}
		return indexes
	}
	next := *current
	next.Report.Indexes = update(next.Report.Indexes)
	next.facts.Indexes = update(next.facts.Indexes)
	return &next
}

func (a *App) indexRegistryProblem(err error) (registry.Reason, p.Issue) {
	path := registryFilePath(a.locations)
	var reason registry.Reason
	var load *registry.LoadError
	var commit *registry.CommitError
	switch {
	case errors.As(err, &load):
		path, reason = load.Path, load.Reason
	case errors.As(err, &commit):
		reason = commit.Reason
	}
	message, raw := registry.ErrorDetails(err)
	return reason, p.Issue{Path: path, Reason: message, RawErr: raw}
}

func (a *App) setIndexRegistryFailure(result *IndexActionResult, err error) {
	reason, problem := a.indexRegistryProblem(err)
	var load *registry.LoadError
	result.RegistryReason = reason
	result.RegistryUnknown = registry.CommitStateUnknown(err) || errors.As(err, &load)
	result.Issues = append(result.Issues, problem)
	result.Err = errors.Join(result.Err, err)
	if result.RegistryUnknown {
		result.Health = p.IndexHealth{Host: result.Host, State: p.IndexFailed, Issues: []p.Issue{problem}}
	}
}

func indexIssuesError(issues []p.Issue) error {
	var err error
	for _, problem := range issues {
		err = errors.Join(err, fmt.Errorf("%s：%s", problem.Path, problem.Detail()))
	}
	return err
}
