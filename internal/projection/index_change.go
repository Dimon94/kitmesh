package projection

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// IndexPlan 绑定一个个人宿主、完整旧表和已披露的目标。零值无写入权。
type IndexPlan struct {
	host      p.Host
	operation p.SurfaceOperation
	mode      p.IndexMode
	disk      personalIndex
	before    map[string]p.InstallTarget
	selected  map[string]indexCandidate
	rebuild   map[string]indexRow
	rule      rulePlan
}

type indexCandidate struct {
	target p.InstallTarget
	row    indexRow
	err    error
}

type IndexResult struct {
	Health      p.IndexHealth
	Index, Rule p.Verification
	Issues      []p.Issue
	Withdrawal  p.Withdrawal
}

func (plan IndexPlan) Change() p.IndexChange {
	after := plan.rowsAfter(maps.Keys(plan.selected))
	return p.IndexChange{Host: plan.host, Path: plan.disk.path,
		Before: indexSnapshot(plan.disk.mode, plan.disk.table.rows), After: indexSnapshot(plan.mode, after)}
}

func (plan IndexPlan) Issues() []p.Issue {
	var issues []p.Issue
	for _, path := range slices.Sorted(maps.Keys(plan.selected)) {
		if item := plan.selected[path]; item.err != nil {
			issues = append(issues, issue(path, item.err))
		}
	}
	if plan.rule.err != nil {
		issues = append(issues, issue(plan.rule.path, plan.rule.err))
	}
	return issues
}

func (plan IndexPlan) RuleImpact() (path, guidance, undo string) {
	return plan.rule.path, plan.rule.guidance, plan.rule.undo
}

func indexSnapshot(mode p.IndexMode, rows map[string]indexRow) p.IndexSnapshot {
	value := p.IndexSnapshot{Mode: mode}
	for _, path := range slices.Sorted(maps.Keys(rows)) {
		value.Rows = append(value.Rows, p.IndexRow(rows[path]))
	}
	return value
}

func (plan IndexPlan) exiting() bool {
	return plan.operation == p.DisableExposure || plan.operation == p.ReleaseManagement
}

func (s *Projection) indexedTargets(host p.Host, records p.Records, mode p.IndexMode) (map[string]p.InstallTarget, error) {
	profile, path, err := s.indexLocation(host)
	if err != nil {
		return nil, err
	}
	expected := make(map[string]p.InstallTarget)
	for _, claim := range records.Claims {
		if claim.Host != host || claim.Level != p.Indexed {
			continue
		}
		m, ok := managed(records, claim.ID)
		if !ok || !safeSlug(m.DirectorySlug) || !filepath.IsAbs(string(m.CheckoutRoot)) {
			return nil, blocked(path, "无法核实按需主张的接管位置。请重新读取登记。")
		}
		originalPath := p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(claim.ID.RelativeDir)))
		idx := slices.IndexFunc(records.Originals, func(o p.Original) bool { return o.Path == originalPath })
		var original p.Original
		if idx >= 0 {
			original = records.Originals[idx]
		}
		target := choice(claim, original, m.CheckoutRoot, m.DirectorySlug, profile, mode)
		body := filepath.Join(target.Path, "SKILL.md")
		if _, occupied := expected[body]; occupied {
			return nil, blocked(body, "多个按需主张使用同一入口。请核对登记。")
		}
		expected[body] = target
	}
	return expected, nil
}

func attributable(row indexRow, t p.InstallTarget) error {
	m, err := indexEntryOwner(row, t)
	if err != nil {
		return err
	}
	if !m.matches(t) {
		return blocked(row.Path, "旧行与已登记的身份或物理检出不符。请核对归属。")
	}
	return nil
}

// PreviewIndex 在入口改变前核对旧表。切换取所选模式，修复和档位操作沿用已登记模式。
func (s *Projection) PreviewIndex(selection p.SelectionSet, targets []p.InstallTarget, records p.Records) (IndexPlan, error) {
	host, op := selection.Scope.Host, selection.Operation
	profile, path, err := s.indexLocation(host)
	if err != nil {
		return IndexPlan{}, err
	}
	if selection.Scope.Workspace != "" {
		return IndexPlan{}, blocked(path, "请选择个人宿主索引。")
	}
	mode := cmp.Or(records.IndexModes[host], catalogMode)
	switch op {
	case p.SelectIndexMode:
		mode = selection.IndexMode
	case p.RepairIndex, p.ChangeExposure, p.DisableExposure, p.ReleaseManagement:
	default:
		return IndexPlan{}, blocked(path, "请选择明确的索引操作。")
	}
	if mode != catalogMode && mode != cliMode {
		return IndexPlan{}, blocked(path, "请选择可用的索引模式。")
	}
	plan := IndexPlan{host: host, operation: op, mode: mode, selected: make(map[string]indexCandidate)}
	plan.before, err = s.indexedTargets(host, records, mode)
	if err != nil {
		return IndexPlan{}, err
	}
	plan.disk, err = s.readPersonalIndex(host, mode)
	if err != nil {
		return IndexPlan{}, err
	}
	disk := &plan.disk
	if disk.info == nil {
		if op != p.DisableExposure && op != p.ReleaseManagement {
			for body, old := range plan.before {
				if op == p.ChangeExposure && slices.ContainsFunc(targets, func(t p.InstallTarget) bool {
					return filepath.Join(t.Path, "SKILL.md") == body && t.Claim.ID == old.Claim.ID && t.Root == old.Root
				}) {
					continue
				}
				return IndexPlan{}, blocked(path, "预期索引缺失。请核对原目录及全部消费者后重新确认。")
			}
		}
	} else {
		if err := plan.checkArtifacts(); err != nil {
			return IndexPlan{}, err
		}
		if disk.table.data == nil {
			if op != p.RepairIndex {
				return IndexPlan{}, blocked(disk.table.file, "索引表缺失。请先修复。")
			}
		} else if err := decodeRows(&disk.table, disk.mode); err != nil {
			if op != p.RepairIndex || !rebuildableTable(disk.table, disk.mode) {
				return IndexPlan{}, err
			}
		}
		_, alternate := dataFiles(disk.mode)
		if file, exists := disk.files[alternate]; disk.mode != "" && exists {
			if op != p.RepairIndex && op != p.SelectIndexMode {
				return IndexPlan{}, blocked(filepath.Join(path, alternate), "另一模式的索引表仍在。请核对后修复。")
			}
			other := indexDisk{file: filepath.Join(path, alternate), data: file.data, rows: make(map[string]indexRow)}
			otherMode := catalogMode
			if disk.mode == catalogMode {
				otherMode = cliMode
			}
			if err := decodeRows(&other, otherMode); err != nil {
				return IndexPlan{}, err
			}
			if !maps.EqualFunc(disk.table.rows, other.rows, func(a, b indexRow) bool {
				return singleLine(a.Name) == singleLine(b.Name) && singleLine(a.Description) == singleLine(b.Description)
			}) {
				return IndexPlan{}, blocked(other.file, "两种索引表的行不一致。请保留并核对归属。")
			}
		}
		for _, body := range slices.Sorted(maps.Keys(disk.table.rows)) {
			t, known := plan.before[body]
			if !known {
				return IndexPlan{}, blocked(body, "旧行不属于任何已登记的按需目标。请保留整表并核对归属。")
			}
			if err := attributable(disk.table.rows[body], t); err != nil {
				return IndexPlan{}, err
			}
		}
		if op == p.ChangeExposure {
			if disk.mode != mode || disk.files["SKILL.md"].info == nil {
				return IndexPlan{}, blocked(path, "磁盘索引入口或模式与已登记模式不一致。请先修复。")
			}
			if mode == cliMode {
				if err := s.inspectCommand(*disk); err != nil {
					return IndexPlan{}, err
				}
			}
		}
	}

	origins := sources{git: make(map[p.CanonicalPath]p.ScanResult)}
	if op == p.RepairIndex && disk.info != nil && (disk.table.data == nil || rebuildableTable(disk.table, disk.mode)) {
		plan.rebuild = make(map[string]indexRow, len(plan.before))
		for _, body := range slices.Sorted(maps.Keys(plan.before)) {
			t := plan.before[body]
			if _, err := indexRowOwner(indexRow{Path: body}, t); err != nil {
				return IndexPlan{}, err
			}
			item := indexRowForTarget(&origins, t, mode)
			if item.err != nil {
				return IndexPlan{}, item.err
			}
			if err := attributable(item.row, t); err != nil {
				return IndexPlan{}, err
			}
			plan.rebuild[body] = item.row
		}
	}

	if (op == p.SelectIndexMode || op == p.RepairIndex) && len(targets) != 0 {
		return IndexPlan{}, blocked(path, "索引模式和修复只接受所选宿主。")
	}
	for _, t := range targets {
		body := filepath.Join(t.Path, "SKILL.md")
		if t.Claim.Host != host || filepath.Dir(t.Path) != profile.Root || !safeSlug(filepath.Base(t.Path)) ||
			!sameTarget(t, choice(t.Claim, t.Original, t.Root, filepath.Base(t.Path), profile, mode)) {
			return IndexPlan{}, blocked(body, "索引目标超出本宿主或本次模式。请重新选择。")
		}
		if _, duplicate := plan.selected[body]; duplicate {
			return IndexPlan{}, blocked(body, "同一索引入口被重复选择。请重选。")
		}
		item := indexCandidate{target: t}
		if !plan.exiting() && t.Claim.Level == p.Indexed {
			item = indexRowForTarget(&origins, t, mode)
		}
		plan.selected[body] = item
	}
	if profile.RulePath != "" && (len(plan.before) != 0 || len(plan.rowsAfter(maps.Keys(plan.selected))) != 0) {
		rule := choice(p.Claim{Host: host, Level: p.Indexed}, p.Original{}, "", "", profile, mode)
		plan.rule = s.previewRule(rule)
	}
	return plan, nil
}

func indexRowForTarget(origins *sources, target p.InstallTarget, mode p.IndexMode) indexCandidate {
	item := indexCandidate{target: target}
	entry, err := origins.entry(target.Original, target.Root, target.Claim.ID)
	if err != nil {
		item.err = err
		return item
	}
	item.target.IndexMode = mode
	item.row = rowFor(item.target, entry)
	if !validIndexPath(item.row.Path) {
		item.err = invalidIndexPath(item.row.Path)
	}
	return item
}

func rebuildableTable(table indexDisk, mode p.IndexMode) bool {
	if mode == cliMode {
		return !json.Valid(bytes.TrimPrefix(table.data, []byte("\ufeff")))
	}
	return !bytes.HasPrefix(table.data, []byte(columns)) && !bytes.Contains(table.data, []byte("\n"))
}

func (plan IndexPlan) rowsAfter(paths func(func(string) bool)) map[string]indexRow {
	rows := maps.Clone(plan.disk.table.rows)
	if plan.rebuild != nil {
		rows = maps.Clone(plan.rebuild)
	}
	if rows == nil {
		rows = make(map[string]indexRow)
	}
	for body := range paths {
		item := plan.selected[body]
		if item.err != nil {
			continue
		}
		if plan.exiting() || item.target.Claim.Level != p.Indexed {
			delete(rows, body)
		} else {
			rows[body] = item.row
		}
	}
	if plan.mode == catalogMode {
		for path, row := range rows {
			row.Name, row.Description = singleLine(row.Name), singleLine(row.Description)
			rows[path] = row
		}
	}
	return rows
}

// ApplyIndex 接受成功提交的登记。success 只含本轮确认且核实完成的入口。
func (s *Projection) ApplyIndex(plan IndexPlan, committed p.Records, success []p.InstallTarget) IndexResult {
	return s.applyIndex(plan, committed, success, false)
}

// WithdrawIndex 在撤回入口及提交退出登记之前执行。旧登记用于复核全体消费者。
func (s *Projection) WithdrawIndex(plan IndexPlan, current p.Records) IndexResult {
	var targets []p.InstallTarget
	for _, body := range slices.Sorted(maps.Keys(plan.selected)) {
		targets = append(targets, plan.selected[body].target)
	}
	result := s.applyIndex(plan, current, targets, true)
	index := p.WithdrawalItem{Host: plan.host, Kind: p.ExitIndex, Path: plan.disk.path, Issues: result.Issues}
	indexRemoved := plan.disk.info != nil && result.Health.State == p.IndexNotGenerated ||
		len(plan.disk.table.rows) != len(plan.Change().After.Rows)
	index.State = withdrawalState(result.Index, indexRemoved, plan.disk.info != nil)
	result.Withdrawal.Items = append(result.Withdrawal.Items, index)
	if plan.rule.path != "" {
		rule := p.WithdrawalItem{Host: plan.host, Kind: p.ExitRule, Path: plan.rule.path}
		rule.State = withdrawalState(result.Rule, plan.rule.segment != nil, plan.rule.segment != nil)
		if result.Rule == p.VerificationFailed {
			rule.Issues = result.Issues
		}
		result.Withdrawal.Items = append(result.Withdrawal.Items, rule)
	}
	return result
}

func withdrawalState(check p.Verification, removed, present bool) p.WithdrawalState {
	switch check {
	case p.VerificationFailed:
		return p.WithdrawalFailed
	case p.Verified:
		if removed {
			return p.WithdrawalRemoved
		}
		if !present {
			return p.WithdrawalAbsent
		}
		return p.WithdrawalPreserved
	case p.NotApplicable:
		return p.WithdrawalPreserved
	default:
		return p.WithdrawalNotExecuted
	}
}

func (s *Projection) applyIndex(plan IndexPlan, records p.Records, success []p.InstallTarget, withdrawing bool) IndexResult {
	result := IndexResult{Index: p.VerificationNotExecuted, Rule: p.NotApplicable}
	if plan.host == p.Antigravity && plan.rule.path != "" {
		result.Rule = p.VerificationNotExecuted
	}
	failIndex := func(err error) IndexResult {
		result.Index = p.VerificationFailed
		result.Issues = append(result.Issues, issue(plan.disk.path, err))
		if plan.host != "" {
			result.Health = s.InspectExpectedIndex(plan.host, records)
		}
		return result
	}
	if plan.host == "" || plan.exiting() != withdrawing || records.SchemaVersion != 3 ||
		cmp.Or(records.IndexModes[plan.host], catalogMode) != plan.mode {
		return failIndex(blocked(plan.disk.path, "本轮索引操作没有匹配的确认与登记。请重新读取后确认。"))
	}
	profiles := s.profiles()
	if _, ok := profiles[plan.host]; !ok {
		return failIndex(s.indexHostIssue(plan.host))
	}
	current, err := s.readPersonalIndex(plan.host, plan.mode)
	if err != nil {
		return failIndex(err)
	}
	if !samePersonalIndex(plan.disk, current) {
		return failIndex(blocked(current.path, "索引在确认后已变化。请保留现有内容并重新确认。"))
	}
	expected, err := s.indexedTargets(plan.host, records, plan.mode)
	if err != nil {
		return failIndex(err)
	}
	accepted := make(map[string]bool)
	for _, t := range success {
		body := filepath.Join(t.Path, "SKILL.md")
		item, ok := plan.selected[body]
		if !ok || item.target.Claim != t.Claim || item.target.Root != t.Root || !sameTarget(item.target, t) {
			return failIndex(blocked(body, "入口超出本次确认。请重新选择。"))
		}
		if err := s.approvedTarget(t, records, profiles); err != nil {
			return failIndex(err)
		}
		if item.err != nil {
			result.Issues = append(result.Issues, issue(body, item.err))
			continue
		}
		if withdrawing {
			if row, exists := plan.disk.table.rows[body]; exists {
				if err := attributable(row, t); err != nil {
					return failIndex(err)
				}
			}
		} else if t.Claim.Level == p.Indexed {
			m, err := indexRowOwner(item.row, t)
			if err != nil || !m.matches(t) {
				result.Issues = append(result.Issues, issue(body, blocked(body, "按需入口未通过核实。请重查入口。")))
				continue
			}
		}
		accepted[body] = true
	}
	for _, body := range slices.Sorted(maps.Keys(plan.before)) {
		if _, selected := plan.selected[body]; selected {
			continue
		}
		old := plan.before[body]
		t, ok := expected[body]
		if !ok || t.Claim != old.Claim || t.Root != old.Root {
			return failIndex(blocked(body, "未选索引消费者的登记已变化。请重新确认。"))
		}
	}
	for body := range expected {
		if _, selected := plan.selected[body]; selected {
			continue
		}
		if _, known := plan.before[body]; !known {
			return failIndex(blocked(body, "新增未披露的索引消费者。请重新确认。"))
		}
	}
	for _, body := range slices.Sorted(maps.Keys(plan.disk.table.rows)) {
		if !accepted[body] {
			if err := attributable(plan.disk.table.rows[body], plan.before[body]); err != nil {
				return failIndex(err)
			}
		}
	}
	if plan.rebuild != nil {
		for body, row := range plan.rebuild {
			t := expected[body]
			if err := attributable(row, t); err != nil {
				return failIndex(err)
			}
			if _, err := indexRowOwner(row, t); err != nil {
				return failIndex(err)
			}
		}
		if len(expected) != len(plan.rebuild) {
			return failIndex(blocked(current.path, "修复期望已变化。请重新核实完整目标。"))
		}
	}

	if plan.operation == p.ChangeExposure && len(accepted) == 0 {
		result.Health = s.inspectIndex(plan.host, plan.mode, expected)
		if len(result.Issues) != 0 {
			result.Index = p.VerificationFailed
		}
		return result
	}
	rows := plan.rowsAfter(maps.Keys(accepted))
	if withdrawing {
		for body := range accepted {
			delete(expected, body)
		}
	}
	if len(rows) != 0 && plan.mode == cliMode {
		if err := s.checkSearch(); err != nil {
			return failIndex(err)
		}
	}
	if len(rows) == 0 && len(expected) != 0 {
		return failIndex(blocked(current.path, "仍有按需消费者，缺少已核实行。请核对入口后修复。"))
	}
	if len(rows) == 0 {
		if link := current.files[searchLinkName].link; plan.exiting() && link != "" && link != s.search {
			return failIndex(blocked(filepath.Join(current.path, searchLinkName), "查询链接指向其他工具。请先核对归属。"))
		}
		for name := range current.files {
			switch name {
			case markerName, "catalog.tsv", "index.json", "SKILL.md", searchLinkName:
			default:
				return failIndex(blocked(filepath.Join(current.path, name), "索引内有未知产物。请保留原件并核对归属。"))
			}
		}
	}
	if plan.rule.path != "" && len(expected) == 0 && len(rows) == 0 {
		if err := s.applyRule(plan.rule, false); err != nil {
			result.Rule = p.VerificationFailed
			result.Issues = append(result.Issues, issue(plan.rule.path, err))
			result.Health = s.InspectExpectedIndex(plan.host, records)
			return result
		}
		result.Rule = p.Verified
	}
	if err := s.persistIndex(plan, rows); err != nil {
		return failIndex(err)
	}
	result.Health = s.inspectIndex(plan.host, plan.mode, expected)
	if result.Health.State == p.IndexUnavailable {
		result.Issues = append(result.Issues, result.Health.Issues...)
	}
	result.Index = p.Verified
	if len(result.Issues) != 0 {
		result.Index = p.VerificationFailed
	}
	if withdrawing && len(expected) != 0 {
		result.Rule = p.NotApplicable
	}
	if plan.rule.path != "" && len(expected) != 0 && !withdrawing && result.Health.ActualMode == plan.mode && result.Health.OnDemandTokens != nil {
		result.Rule = p.Verified
		if err := s.applyRule(plan.rule, true); err != nil {
			result.Rule = p.VerificationFailed
			result.Issues = append(result.Issues, issue(plan.rule.path, err))
		}
	}
	return result
}

func (s *Projection) indexHostIssue(host p.Host) error {
	for _, status := range hostprofile.Inspect(s.locations) {
		if status.Profile.Host == host {
			for _, candidate := range []p.Issue{status.ProgramIssue, status.RootIssue} {
				if candidate.Reason != "" {
					return issueError(candidate)
				}
			}
		}
	}
	return blocked(s.hostRoot(host), "宿主不可用。请重新检测程序与专属根。")
}

func samePersonalIndex(a, b personalIndex) bool {
	if a.path != b.path || !sameIndexFile(a.info, b.info) || len(a.files) != len(b.files) {
		return false
	}
	for name, before := range a.files {
		after := b.files[name]
		if !sameIndexFile(before.info, after.info) || !bytes.Equal(before.data, after.data) || before.link != after.link {
			return false
		}
	}
	return true
}

func sameIndexFile(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() &&
		a.ModTime() == b.ModTime() && sameChangeTime(a, b)
}

func (plan IndexPlan) checkArtifacts() error {
	disk := plan.disk
	for _, name := range slices.Sorted(maps.Keys(disk.files)) {
		file := disk.files[name]
		switch name {
		case markerName, "catalog.tsv", "index.json":
		case "SKILL.md":
			if !matchingIndexEntry(file.data, disk.mode) {
				return blocked(filepath.Join(disk.path, name), "索引正文已修改。请保留原文并核对归属。")
			}
		case searchLinkName:
			if file.link == "" {
				return blocked(filepath.Join(disk.path, name), "查询链接位置有其他文件。请保留并移走占位。")
			}
		}
	}
	return nil
}

func (s *Projection) persistIndex(plan IndexPlan, rows map[string]indexRow) error {
	disk := plan.disk
	if len(rows) == 0 {
		if disk.info == nil {
			return nil
		}
		for _, name := range slices.Sorted(maps.Keys(disk.files)) {
			if err := os.Remove(filepath.Join(disk.path, name)); err != nil {
				return err
			}
		}
		return os.Remove(disk.path)
	}

	name, alternate := dataFiles(plan.mode)
	data, err := encodeRows(rows, plan.mode)
	if err != nil {
		return err
	}
	if disk.info == nil {
		if err := os.Mkdir(disk.path, 0o755); err != nil {
			return err
		}
		owner, err := json.Marshal(indexOwner(plan.host))
		if err != nil {
			return err
		}
		if err := writeArtifact(artifact{path: filepath.Join(disk.path, markerName), data: owner}); err != nil {
			return err
		}
	}
	if plan.mode == cliMode {
		link := disk.files[searchLinkName].link
		path := filepath.Join(disk.path, searchLinkName)
		if link != s.search {
			if link != "" {
				if plan.operation != p.RepairIndex && plan.operation != p.SelectIndexMode {
					return blocked(path, "查询链接已改指。请先修复索引。")
				}
				if err := os.Remove(path); err != nil {
					return err
				}
			}
			if err := writeArtifact(artifact{path: path, link: s.search}); err != nil {
				return blocked(path, "无法创建查询链接。请检查链接权限或切回静态表。"+err.Error())
			}
		}
	} else if _, found := disk.files[searchLinkName]; found {
		if err := os.Remove(filepath.Join(disk.path, searchLinkName)); err != nil {
			return err
		}
	}
	if disk.mode != plan.mode || disk.table.data == nil || plan.rebuild != nil || !maps.Equal(disk.table.rows, rows) {
		if err := putIndexFile(disk, name, data); err != nil {
			return err
		}
	}
	if !matchingIndexEntry(disk.files["SKILL.md"].data, plan.mode) {
		if err := putIndexFile(disk, "SKILL.md", indexEntry(plan.mode, false)); err != nil {
			return err
		}
	}
	if _, exists := disk.files[alternate]; exists {
		return os.Remove(filepath.Join(disk.path, alternate))
	}
	return nil
}

func putIndexFile(disk personalIndex, name string, data []byte) error {
	path := filepath.Join(disk.path, name)
	before, exists := disk.files[name]
	if !exists {
		return writeArtifact(artifact{path: path, data: data})
	}
	if bytes.Equal(before.data, data) {
		return nil
	}
	return extendIndex(path, before.data, data)
}
