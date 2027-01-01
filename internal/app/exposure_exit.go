package app

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type ExitAction string

const (
	ExitStopHost ExitAction = "stop-host"
	ExitStopAll  ExitAction = "stop-all"
	ExitRelease  ExitAction = "release"
)

type ExitStage string

const (
	ExitWithdraw ExitStage = "withdraw"
	ExitCommit   ExitStage = "commit"
	ExitReadback ExitStage = "readback"
	ExitComplete ExitStage = "complete"
)

type ExitStatus string

const (
	ExitRemoved   ExitStatus = "removed"
	ExitPreserved ExitStatus = "preserved"
	ExitMissing   ExitStatus = "missing"
	ExitFailed    ExitStatus = "failed"
	ExitNotRun    ExitStatus = "not-run"
)

type ExitItemKind string

const (
	ExitEntry         ExitItemKind = "entry"
	ExitIndex         ExitItemKind = "index"
	ExitRule          ExitItemKind = "rule"
	ExitOriginal      ExitItemKind = "original"
	ExitRegistry      ExitItemKind = "registry"
	ExitHandoff       ExitItemKind = "handoff"
	ExitAuthorization ExitItemKind = "authorization"
)

// ExitItem 每个读者各占一项。宿主为空的项属于原件或登记。
type ExitItem struct {
	Status     ExitStatus
	Kind       ExitItemKind
	Path       string
	IndexRow   string // 撤行时对应的技能入口，Path 仍指向索引表。
	FailedPath string
	Reason     string
	RawErr     string
	Host       p.Host
	Workspace  p.CanonicalPath
	Dir        p.CanonicalPath
}

type ExitDisclosure struct {
	Action     ExitAction
	ID         p.SkillID
	Original   p.CanonicalPath
	Hosts      []p.Host
	RecordOnly bool
	Items      []ExitItem
}

type ExitReport struct {
	Disclosure                     ExitDisclosure
	Stage                          ExitStage
	RegistryUnknown                bool
	Items                          []ExitItem
	MayRecreate                    bool
	RemovalAuthorizationMayPersist bool
	managed                        p.ManagedSkill
}

// PreviewExit 与改档共用确认槽。只有单停需要传入宿主。解除逐条披露随管理记录失效的旧链接移除授权，不操作旧链接。
func (a *App) PreviewExit(origin string, id p.SkillID, action ExitAction, host p.Host) *ExposureConfirm {
	m := a.model.Peek()
	if a.exiting || m.Loading || m.ExposureRechecking || m.Inspection != nil && m.Inspection.Loading ||
		m.Preview != nil && m.Preview.Saving || m.ExposurePreview != nil && m.ExposurePreview.Saving {
		return &ExposureConfirm{Origin: origin, Err: errors.New("当前正在读取或保存。请等待完成后重新选择。")}
	}
	confirm := a.prepareExitConfirmation(origin, id, action, host, m.Scan)
	m.Preview.discard()
	m.Preview = nil
	m.ExposurePreview = confirm
	a.model.Set(m)
	return confirm
}

func (a *App) prepareExitConfirmation(origin string, id p.SkillID, action ExitAction, host p.Host, scan Scan) *ExposureConfirm {
	confirm := a.reviewExit(origin, id, action, host, scan)
	if confirm.Err == nil {
		a.nextPreview++
		confirm.ID = a.nextPreview
	}
	return confirm
}

func (a *App) reviewExit(origin string, id p.SkillID, action ExitAction, host p.Host, scan Scan) *ExposureConfirm {
	d := &ExitDisclosure{Action: action, ID: id}
	plan := &ExposureConfirm{Origin: origin, Exit: d, Kind: ExposureChangeConfirm, records: scan.Records}
	if scan.Blocked != nil {
		plan.Err = scan.Blocked
		return plan
	}
	i := slices.IndexFunc(scan.Records.Managed, func(m p.ManagedSkill) bool { return m.ID == id })
	if i < 0 || (action != ExitStopHost && action != ExitStopAll && action != ExitRelease) {
		plan.Err = errors.New("没有此技能的接管记录或退出选择。请重新选择。")
		return plan
	}
	m := scan.Records.Managed[i]
	plan.exitManaged = m
	d.Original = p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(id.RelativeDir)))
	plan.SelectedOriginal = d.Original
	plan.SkillName = skillNameForLocation(scan.Catalog, id, d.Original, "")
	scope := p.ExitScope{ID: id, Release: action == ExitRelease}
	for _, c := range scan.Records.Claims {
		if c.ID == id && (action != ExitStopHost || c.Host == host) {
			scope.Claims = append(scope.Claims, c)
			d.Hosts = append(d.Hosts, c.Host)
		}
	}
	fail := func(kind ExitItemKind, host p.Host, path, reason string) {
		d.Items = append(d.Items, ExitItem{Status: ExitFailed, Kind: kind, Host: host, Path: path, Reason: reason, Dir: d.Original})
	}
	if !scope.Release && len(scope.Claims) == 0 {
		fail(ExitRegistry, host, registryFilePath(a.locations), "没有选中的宿主主张。请重新选择。")
	}
	source := filepath.Join(string(d.Original), "SKILL.md")
	info, sourceErr := os.Stat(source)
	lost := errors.Is(sourceErr, os.ErrNotExist)
	if !lost && (sourceErr != nil || !info.Mode().IsRegular()) {
		fail(ExitOriginal, "", source, "无法核实原件。请恢复文件和读取权限后重查。")
	}
	proj := a.projector()
	switch {
	case lost && !scope.Release:
		fail(ExitOriginal, "", source, "原件失联。请恢复原文件后重查。")
	case lost:
		if err := registry.CheckLostExit(scan.Records, scope, m); err != nil {
			fail(ExitRegistry, "", registryFilePath(a.locations), err.Error())
		}
		for _, residue := range proj.ExitResidue(scan.Records, m) {
			if residue.Entry != "" {
				fail(ExitEntry, residue.Host, residue.Entry, "仍有宿主入口。请处理后重查。")
			}
			for _, r := range residue.Rows {
				fail(ExitIndex, residue.Host, r.File, fmt.Sprintf("索引第 %d 行仍指向 %s。请处理后重查。", r.Row, r.Path))
			}
			if residue.Rule != "" {
				fail(ExitRule, residue.Host, residue.Rule, "独占指引仍在。请处理后重查。")
			}
			for _, issue := range residue.Gaps {
				fail(exitIssueKind(issue.Path), residue.Host, issue.Path, issue.Reason)
				d.Items[len(d.Items)-1].RawErr = issue.RawErr
			}
		}
	case sourceErr == nil && info.Mode().IsRegular():
		contents, err := os.ReadFile(source)
		if err != nil {
			fail(ExitOriginal, "", source, "无法读取原件。请恢复权限后重查。")
		} else {
			plan.fingerprint = fmt.Sprintf("%x", sha256.Sum256(contents))
		}
		o := p.Original{RegisteredRoot: p.RegisteredRoot{Path: d.Original}}
		if filepath.IsAbs(string(id.Source)) {
			actual, err := discovery.OriginalAt(d.Original)
			if err != nil || actual.Anchor == nil || !slices.ContainsFunc(scan.Records.Originals, func(o p.Original) bool {
				return o.Path == d.Original && o.Anchor != nil && *o.Anchor == *actual.Anchor
			}) {
				fail(ExitOriginal, "", string(d.Original), "本机原件与登记的目录身份不符。请恢复原件后重新选择。")
			} else {
				o.Anchor = actual.Anchor
				plan.fingerprint += fmt.Sprintf(":%v", *actual.Anchor)
			}
		}
		plan.Impact = proj.PreviewPersonalExit(scope, scan.Records, m, o)
		for _, skip := range plan.Impact.Skipped {
			if skip.Reason != "" {
				fail(exitIssueKind(skip.Path), skip.Host, skip.Path, skip.Reason)
				d.Items[len(d.Items)-1].RawErr = skip.RawErr
			} else {
				d.Items = append(d.Items, ExitItem{Kind: ExitEntry, Host: skip.Host, Path: skip.Path, Dir: d.Original, Status: ExitMissing})
			}
		}
		for _, t := range plan.Impact.Targets {
			item := ExitItem{Kind: ExitEntry, Host: t.Claim.Host, Path: t.Path, Dir: d.Original, Status: ExitMissing}
			if len(t.Work.EntryFiles) != 0 {
				item.Status = ExitNotRun
			}
			d.Items = append(d.Items, item)
			for _, table := range t.Work.IndexFiles {
				d.Items = append(d.Items, ExitItem{Host: t.Claim.Host, Dir: d.Original, Path: table, Kind: ExitIndex, Status: ExitNotRun,
					IndexRow: filepath.Join(t.Path, "SKILL.md")})
			}
			switch {
			case t.Work.AppendRule:
				item.Path, item.Kind, item.Status = t.RulePath, ExitRule, ExitNotRun
				d.Items = append(d.Items, item)
			case t.Work.RuleIssue != nil:
				item.Path, item.Kind, item.Status, item.Reason = t.RulePath, ExitRule, ExitPreserved, t.Work.RuleIssue.Reason
				item.RawErr = t.Work.RuleIssue.RawErr
				d.Items = append(d.Items, item)
			}
		}
	}
	if h := m.Handoff; scope.Release && h != nil {
		// 接管可复用同一个路径。预检核实过的投影可撤回；仅返回目录本身表示没有受管标记。
		owned := slices.ContainsFunc(plan.Impact.Targets, func(t p.InstallTarget) bool {
			return t.Path == h.EntryPath && len(t.Work.EntryFiles) != 0 && !slices.Contains(t.Work.EntryFiles, t.Path)
		})
		if !owned {
			if issue := registry.HandoffEntryIssue(h.EntryPath); issue != nil {
				fail(ExitHandoff, h.Host, issue.Path, issue.Reason)
				d.Items[len(d.Items)-1].RawErr = issue.RawErr
			}
		}
	}
	d.RecordOnly = scope.Release && lost && len(d.Items) == 0
	var kept []SharedReaderImpact
	for _, entry := range scan.entries {
		if entry.Projection != nil && entry.Projection.ID == id && entry.Workspace == "" {
			// 专属受管入口不是旁路读者。未选宿主的受管入口照常保留。
			if scope.Release || slices.ContainsFunc(scope.Claims, func(c p.Claim) bool { return slices.Contains(entry.Hosts, c.Host) }) {
				continue
			}
		} else if entry.Dir != d.Original && !slices.ContainsFunc(scan.Catalog.Installations, func(in p.Installation) bool {
			return in.AsFound == entry.AsFound && in.Workspace == entry.Workspace &&
				slices.ContainsFunc(scan.Catalog.Skills, func(skill p.Skill) bool { return skill.RowID == in.RowID && skill.ID == id })
		}) {
			continue
		}
		if entry.AsFound == string(d.Original) && len(entry.Hosts) == 0 {
			continue
		}
		kept = append(kept, SharedReaderImpact{Workspace: entry.Workspace, AsFound: entry.AsFound, Dir: entry.Dir, Hosts: slices.Clone(entry.Hosts)})
		for _, reader := range entry.Hosts {
			d.Items = append(d.Items, ExitItem{Status: ExitPreserved, Kind: ExitEntry, Host: reader, Path: entry.AsFound, Workspace: entry.Workspace, Dir: entry.Dir})
		}
	}
	plan.SharedReaders = kept
	plan.HasSharedReadable = slices.ContainsFunc(kept, func(r SharedReaderImpact) bool {
		return r.Workspace == "" && (action != ExitStopHost || slices.Contains(r.Hosts, host))
	})
	for _, item := range d.Items {
		if item.Status == ExitFailed {
			plan.Err = errors.Join(plan.Err, fmt.Errorf("%s：%s", item.Path, item.Reason+item.RawErr))
		}
	}
	status := ExitPreserved
	if lost {
		status = ExitMissing
	}
	d.Items = append(d.Items, ExitItem{Kind: ExitOriginal, Status: status, Dir: d.Original, Path: string(d.Original)})
	reg := ExitItem{Kind: ExitRegistry, Status: ExitPreserved, Path: registryFilePath(a.locations), Dir: d.Original}
	if scope.Release {
		reg.Status = ExitNotRun
		for _, link := range m.SharedLinks {
			d.Items = append(d.Items, ExitItem{Kind: ExitAuthorization, Status: ExitNotRun, Path: link.Path, Dir: d.Original})
		}
	}
	d.Items = append(d.Items, reg)
	for i := range plan.Impact.Targets {
		t := &plan.Impact.Targets[i]
		for _, r := range kept {
			t.Preserved = append(t.Preserved, p.Installation{Workspace: r.Workspace, AsFound: r.AsFound, Dir: r.Dir, Hosts: r.Hosts})
		}
	}
	scope.Targets = plan.Impact.Targets
	plan.exits = []p.ExitScope{scope}
	return plan
}

func exitIssueKind(path string) ExitItemKind {
	switch {
	case strings.Contains(path, string(filepath.Separator)+"kitmesh-skill-index"):
		return ExitIndex
	case filepath.Base(path) == "GEMINI.md":
		return ExitRule
	default:
		return ExitEntry
	}
}

func (a *App) executeExit(plan *ExposureConfirm, fresh Scan, baseline p.Records) (*ExposureOutcomeReport, *ExposureConfirm) {
	host := p.Host("")
	if plan.Exit.Action == ExitStopHost {
		host = plan.Exit.Hosts[0]
	}
	now := a.reviewExit(plan.Origin, plan.Exit.ID, plan.Exit.Action, host, fresh)
	if now.Err != nil || baseline.SchemaVersion != fresh.Records.SchemaVersion ||
		!reflect.DeepEqual(baseline.Claims, fresh.Records.Claims) ||
		!reflect.DeepEqual(baseline.Managed, fresh.Records.Managed) || !maps.Equal(baseline.IndexModes, fresh.Records.IndexModes) ||
		now.fingerprint != plan.fingerprint || !reflect.DeepEqual(now.Exit, plan.Exit) ||
		!reflect.DeepEqual(now.exitManaged, plan.exitManaged) ||
		!reflect.DeepEqual(now.exits, plan.exits) {
		stale := *now
		stale.Stale = true
		stale.StaleReason = "退出范围或实物已变化，旧确认已失效。请重新检查后选择。"
		if now.Err != nil {
			stale.StaleReason += now.Err.Error()
		}
		return nil, &stale
	}
	report := a.withdrawExit(plan)
	return report, nil
}

func (a *App) previewHostExit(origin string, item p.Selection) *ExposureConfirm {
	m := a.model.Peek()
	if !slices.ContainsFunc(m.Catalog.Skills, func(s p.Skill) bool {
		return s.ID == item.ID && s.RowID == item.Location.RowID && s.Dir == item.Location.Dir &&
			s.DirectoryID == item.Location.DirectoryID && s.Dir == item.Original.Path && s.Workspace == ""
	}) || !slices.ContainsFunc(m.Records.Managed, func(managed p.ManagedSkill) bool {
		return managed.ID == item.ID && p.CanonicalPath(filepath.Join(string(managed.CheckoutRoot), filepath.FromSlash(item.ID.RelativeDir))) == item.Original.Path
	}) {
		confirm := &ExposureConfirm{Origin: origin, Err: errors.New("所选行不是当前受管原件。请重新扫描后选择。")}
		m.ExposurePreview = confirm
		a.model.Set(m)
		return confirm
	}
	return a.PreviewExit(origin, item.ID, ExitStopHost, item.Host)
}
