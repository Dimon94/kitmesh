package audit

import (
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/Dimon94/kitmesh/internal/personal"
)

// Update 保留原检出和引用。受管副本沿用 Branch 存仓库、Upstream 存文件的旧约定。
type Update struct {
	Noop                            bool
	RunID                           string
	Checkout                        personal.CanonicalPath
	Branch, Upstream                string
	Plan                            *Plan
	FailureReason, Reason, Recovery string
}

type Plan struct {
	CurrentHeadSHA, TargetSHA string
	BehindCount               int
	AffectedSkills            []personal.SkillID
}

type updateTarget struct {
	Skill    mappingTarget          `json:"skillIdentity"`
	Checkout personal.CanonicalPath `json:"checkoutCanonicalPath"`
	Branch   string                 `json:"branchName"`
	Upstream string                 `json:"upstreamRefName"`
}

type updatePlan struct {
	updateTarget
	CurrentHeadSHA string          `json:"currentHeadSHA"`
	TargetSHA      string          `json:"targetSHA"`
	BehindCount    int             `json:"behindCount"`
	AffectedSkills []mappingTarget `json:"affectedSkills"`
}

var failureGuidance = map[string]struct{ reason, recovery string }{
	"lock-busy":            {"Git 锁被占用", "确认没有其他 Git 进程后重新发起更新。"},
	"identity-changed":     {"检出身份已变化", "重新扫描后重新检查。"},
	"fetch-failure":        {"远端获取失败", "在终端核对网络、凭据和远端分支后重新发起更新。"},
	"precondition-changed": {"更新前置条件已变化", "按当前检出状态处理后重新检查。"},
	"tip-changed":          {"远端目标已变化", "重新发起更新，核对新的计划。"},
	"ff-rejected":          {"快速前进被拒绝", "在终端处理分叉后重新检查。"},
	"command-failure":      {"Git 命令失败", "在终端核对 Git 失败原因和仓库状态后重新发起更新。"},
	"verification-failed":  {"更新验证失败", "在终端核对工作树状态后重新扫描。"},
	"interrupted-unknown":  {"更新结果未知", "重新扫描，按当前 Git 状态处理。"},
}

func (r storedRecord) updateItem(it Item) (Item, bool) {
	if r.Noop && r.Outcome != "success" || r.RunID == "" || r.UpdateTarget == nil && r.Plan == nil {
		return Item{}, false
	}
	target := r.UpdateTarget
	if r.Plan != nil {
		target = &r.Plan.updateTarget
	}
	id, ok := target.Skill.id()
	if !ok || !absolute(string(target.Checkout)) || target.Branch == "" || target.Upstream == "" {
		return Item{}, false
	}
	if t := r.UpdateTarget; r.Plan != nil && t != nil {
		explicit, ok := t.Skill.id()
		if !ok || explicit != id || t.Checkout != target.Checkout || t.Branch != target.Branch || t.Upstream != target.Upstream {
			return Item{}, false
		}
	}
	it.Target = id
	u := &Update{Noop: r.Noop, RunID: r.RunID, Checkout: target.Checkout, Branch: target.Branch, Upstream: target.Upstream, FailureReason: r.Failure}
	it.Update = u
	if r.Plan != nil {
		u.Plan = r.Plan.snapshot(id)
		if u.Plan == nil {
			return Item{}, false
		}
	}
	switch r.Phase {
	case "started":
		if r.Outcome != "" || r.Failure != "" || u.Plan == nil {
			return Item{}, false
		}
		it.Outcome = "interrupted-unknown"
		u.FailureReason = "interrupted-unknown"
	case "terminal":
		if r.Outcome == "success" || r.Outcome == "cancelled" {
			return it, u.Plan != nil && r.Failure == ""
		}
		if r.Outcome != "failed" {
			return Item{}, false
		}
	default:
		return Item{}, false
	}
	direction, ok := failureGuidance[u.FailureReason]
	u.Reason, u.Recovery = direction.reason, direction.recovery
	if r.Phase == "started" {
		u.Reason = "结果未知（已中断）"
	}
	return it, ok
}

func (p updatePlan) snapshot(target personal.SkillID) *Plan {
	if !fullSHA(p.CurrentHeadSHA) || !fullSHA(p.TargetSHA) || p.CurrentHeadSHA == p.TargetSHA || p.BehindCount <= 0 {
		return nil
	}
	plan := &Plan{CurrentHeadSHA: p.CurrentHeadSHA, TargetSHA: p.TargetSHA, BehindCount: p.BehindCount}
	seen := make(map[personal.SkillID]bool)
	for _, skill := range p.AffectedSkills {
		id, ok := skill.id()
		if !ok || id.Source != target.Source || seen[id] {
			return nil
		}
		seen[id] = true
		plan.AffectedSkills = append(plan.AffectedSkills, id)
	}
	if !seen[target] {
		return nil
	}
	return plan
}

func fullSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func absolute(s string) bool {
	return path.IsAbs(s) && path.Clean(s) == s || filepath.IsAbs(s) && filepath.Clean(s) == s
}

func (t mappingTarget) id() (personal.SkillID, bool) {
	if t.RelativeDir == nil || !validSource(string(t.Source)) {
		return personal.SkillID{}, false
	}
	dir := *t.RelativeDir
	if dir != "" && (dir == "." || dir == ".." || strings.HasPrefix(dir, "../") || path.IsAbs(dir) || path.Clean(dir) != dir) {
		return personal.SkillID{}, false
	}
	return personal.SkillID{Source: t.Source, RelativeDir: dir}, true
}

func validSource(s string) bool {
	if absolute(s) {
		return true
	}
	host, repo, ok := strings.Cut(s, "/")
	if !ok || host == "" || host == "." || host == ".." || repo == "" || path.Clean(s) != s ||
		host != strings.ToLower(host) || strings.Contains(s, "@") || strings.Contains(repo, ":") ||
		strings.IndexFunc(s, unicode.IsSpace) >= 0 || strings.HasSuffix(strings.ToLower(repo), ".git") {
		return false
	}
	if !strings.Contains(host, ":") {
		return true
	}
	u, err := url.Parse("https://" + host)
	if err != nil || u.Hostname() == "" || u.Host != host {
		return false
	}
	if u.Port() == "" {
		return strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]")
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	return err == nil && port != 0
}

var _ personal.RecordUpdate = (*Audit)(nil).RecordUpdate

// RecordUpdate 只追加调用方已发生的阶段。返回错误只表示历史未确认，不能据此重做更新。
func (a *Audit) RecordUpdate(event personal.UpdateEvent) error {
	skill := func(id personal.SkillID) mappingTarget {
		return mappingTarget{Source: id.Source, RelativeDir: new(id.RelativeDir)}
	}
	target := updateTarget{Skill: skill(event.Target), Checkout: event.Checkout, Branch: event.Branch, Upstream: event.Upstream}
	entry := record{Action: "update-run", Noop: event.Noop, RunID: event.RunID, Phase: string(event.Phase), Outcome: string(event.Outcome), Failure: string(event.FailureReason)}
	if plan := event.Plan; plan != nil {
		entry.Plan = &updatePlan{updateTarget: target, CurrentHeadSHA: plan.CurrentHeadSHA, TargetSHA: plan.TargetSHA, BehindCount: plan.BehindCount}
		for _, id := range plan.AffectedSkills {
			entry.Plan.AffectedSkills = append(entry.Plan.AffectedSkills, skill(id))
		}
	} else {
		entry.UpdateTarget = &target
	}
	if _, ok := (storedRecord{record: entry}).updateItem(Item{}); !ok {
		return invalidHistory
	}
	if err := a.append(entry); err != nil {
		return fmt.Errorf("更新历史未确认，请检查 %s 的内容和写入权限：%w", a.path, err)
	}
	return nil
}
