package projection

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func (s *Projection) indexWithdrawal(t p.InstallTarget, disk indexDisk) (p.IndexWithdrawal, error) {
	var plan p.IndexWithdrawal
	if !disk.exists {
		return plan, nil
	}
	id, err := discovery.DirectoryID(t.IndexPath)
	if err != nil {
		return plan, issueError{Path: t.IndexPath, Reason: "无法核实索引目录。请重新检查后确认。", RawErr: err.Error()}
	}
	plan.Directory = id
	var parts []string
	for _, leaf := range []string{markerName, "SKILL.md", "search"} {
		path := filepath.Join(t.IndexPath, leaf)
		var signature string
		if leaf == "search" {
			if t.IndexMode != cliMode {
				continue
			}
			signature, err = os.Readlink(path)
			if err == nil && signature != s.search {
				return plan, blocked(path, "查询链接不再归 KitMesh 所有。请重新核对。")
			}
		} else {
			var data []byte
			data, err = readRegular(path)
			signature = exitFileDigest(data)
		}
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return plan, err
		}
		plan.Artifacts = append(plan.Artifacts, path)
		parts = append(parts, path, signature)
	}
	if disk.data != nil {
		plan.Artifacts = append(plan.Artifacts, disk.file)
	}
	slices.Sort(plan.Artifacts)
	plan.Digest = bodyHash([]byte(strings.Join(parts, "\x00")))
	return plan, nil
}

func selectedIndexCut(t p.InstallTarget, disk indexDisk, row indexRow) (exitIndexCut, error) {
	cut, err := exitIndexRow(disk, t.IndexMode, row.Path)
	if err != nil || cut.digest == "" {
		return cut, err
	}
	got := disk.rows[row.Path]
	if t.IndexMode == cliMode {
		err = json.Unmarshal(cut.row, &got, json.RejectUnknownMembers(true))
	}
	if err != nil || got != row {
		unit := "行"
		if t.IndexMode == cliMode {
			unit = "项"
		}
		return exitIndexCut{}, blocked(disk.file, fmt.Sprintf("第 %d %s（%s）与受管原件不符。请核对并删去该行后重新选择。", cut.position, unit, row.Path))
	}
	return cut, nil
}

// WithdrawIndexChange 在仍持有按需登记时核对新入口计划，并只撤回获准的旧索引产物。
func (s *Projection) WithdrawIndexChange(ctx context.Context, t p.InstallTarget, batch *ExitBatch) (p.Readback, bool) {
	r := readback(t)
	r.Rule = p.NotApplicable
	if t.Work.IndexIssue != nil {
		r.Index = p.VerificationFailed
		r.Issues = append(r.Issues, *t.Work.IndexIssue)
		return r, false
	}
	if err := s.stable(batch.Records); err != nil {
		fail(&r, &r.Entry, t.Path, err)
		return r, false
	}
	x := s.runContext(ctx)
	row, _, err := x.reconcileEntry(t, batch.Records, false, p.Indexed)
	if err != nil {
		fail(&r, &r.Entry, t.Path, err)
		return r, false
	}
	departing := map[string]indexRow{row.Path: row}
	for _, peer := range batch.indexExits[indexScopeOf(t)] {
		if peer.Path == t.Path {
			continue
		}
		if _, err := x.committedTarget(peer, batch.Records, p.Indexed); err != nil {
			continue
		}
		if entry, err := x.origins.entry(peer.Original, peer.Root, peer.Claim.ID); err == nil {
			want := rowFor(peer, entry)
			departing[want.Path] = want
		}
	}
	written := s.withdrawIndexChange(t, batch, &r, departing)
	return r, written
}

func (s *Projection) withdrawIndexChange(t p.InstallTarget, batch *ExitBatch, r *p.Readback, departing map[string]indexRow) bool {
	disk, cut, err := s.readBatchIndex(t, batch.Records, departing)
	if err != nil {
		fail(r, &r.Index, t.IndexPath, err)
		return false
	}
	if err := batch.track(disk.file, disk.data, "待撤索引表已变化。请重新核对并选择。"); err != nil {
		fail(r, &r.Index, disk.file, err)
		return false
	}
	now, err := s.indexWithdrawal(t, disk)
	if err != nil {
		fail(r, &r.Index, t.IndexPath, err)
		return false
	}
	want := *t.Work.IndexExit
	now.Retire = want.Retire
	if !reflect.DeepEqual(want, now) {
		fail(r, &r.Index, t.IndexPath, blocked(t.IndexPath, "索引目录、归属或待撤产物在确认后已变化。请重新核对。"))
		return false
	}
	retire := want.Retire && !indexConsumersRemain(batch.Records, t.Claim.Host, []p.Claim{t.Claim})
	var artifacts []string
	if retire && disk.exists {
		artifacts, err = s.indexWithdrawalPaths(t)
		if err != nil {
			fail(r, &r.Index, t.IndexPath, err)
			return false
		}
		slices.Sort(artifacts)
		if !slices.Equal(artifacts, want.Artifacts) {
			fail(r, &r.Index, t.IndexPath, blocked(t.IndexPath, "索引目录包含未披露的产物。请重新核对。"))
			return false
		}
	}
	var rule exitRuleCut
	if retire {
		if t.Work.RuleIssue != nil {
			r.Rule = p.VerificationFailed
			r.Issues = append(r.Issues, *t.Work.RuleIssue)
			return false
		}
		if t.Work.RemoveRulePath != "" {
			rule, err = planRuleRemoval(t.Work.RemoveRulePath, t.Work.RemoveRuleText)
			if err == nil {
				err = batch.track(t.Work.RemoveRulePath, rule.before, "个人指引在确认后已变化。请重新核对。")
			}
			if err != nil {
				fail(r, &r.Rule, t.Work.RemoveRulePath, err)
				return false
			}
		}
	}
	written := false
	if cut.digest != "" {
		if err := extendIndex(cut.path, cut.before, cut.after); err != nil {
			fail(r, &r.Index, cut.path, err)
			return false
		}
		batch.files[disk.file] = exitFileDigest(cut.after)
		written = true
	}
	r.Index = p.Verified
	if rule.path != "" {
		if err := applyRuleRemoval(rule.path, rule.before, rule.start, rule.end, rule.removeFile); err != nil {
			fail(r, &r.Rule, rule.path, err)
			return written
		}
		r.Rule = p.Verified
	}
	if retire && disk.exists {
		if err := withdrawIndex(t.IndexPath, artifacts); err != nil {
			fail(r, &r.Index, t.IndexPath, err)
			return written
		}
		batch.files[disk.file] = ""
	}
	return written
}
