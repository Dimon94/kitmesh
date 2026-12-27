package eligibility

import (
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ p.Evaluate   = Evaluate
	_ p.Candidates = Candidates
)

func currentObservation(c p.Checkout, f p.Facts, last *p.Observation) *p.Observation {
	id := f.Identity
	if last == nil || id.CheckoutRoot != c.Root || id.NormalizedRemoteURL != string(c.Source) ||
		f.Upstream.NormalizedRemoteURL != id.NormalizedRemoteURL ||
		last.CheckoutRoot != id.CheckoutRoot ||
		last.NormalizedRemoteURL != id.NormalizedRemoteURL || last.Branch != id.Branch || last.UpstreamRef != id.UpstreamRef {
		return nil
	}
	// 原 v3 观察使用规范公共目录路径。新观察和本轮目标使用物理标识。
	if last.CommonDirID != id.CommonDirID && (f.CommonDir == "" || last.CommonDirID != string(f.CommonDir)) {
		return nil
	}
	if last.Succeeded && (f.TrackingSHA == "" || last.RemoteTipSHA != f.TrackingSHA) {
		return nil
	}
	return last
}

// Evaluate 保留实时事实。Last 只展示当前身份的失败或跟踪提交仍匹配的成功。
func Evaluate(c p.Checkout, facts p.Facts, last *p.Observation) p.Assessment {
	last = currentObservation(c, facts, last)
	result := func(state p.CheckoutState, name, reason, recovery string) p.Assessment {
		return p.Assessment{Facts: facts, Last: last, State: state, Name: name, Reason: reason, Recovery: recovery}
	}
	id, pos := facts.Identity, facts.Position
	switch {
	case facts.InspectionError != nil:
		return result(p.InspectionFailed, "检查失败", "无法读取此目录的 Git 状态。", "确认仓库可读后重新扫描。")
	case c.Source == p.SourceKey(c.Root) || id.NormalizedRemoteURL == "":
		return result(p.NoRemote, "仅本地来源", "此仓库没有可用的远程来源。", "配置 origin 后重新扫描。")
	case id.Branch == "":
		return result(p.Detached, "HEAD 已分离", "当前检出没有指向分支。", "切换到要维护的分支后重新扫描。")
	case id.UpstreamRef == "":
		return result(p.NoUpstream, "未配置上游", "当前分支没有跟踪上游分支。", "为当前分支配置上游后重新扫描。")
	case facts.Upstream.NormalizedRemoteURL != string(c.Source):
		return result(p.UpstreamMismatch, "上游来源不一致", "当前分支的上游与技能来源不一致。", "将上游改为此技能的来源后重新扫描。")
	case facts.SiblingConflict:
		return result(p.SiblingConflict, "检出冲突", "另一工作树也检出了当前分支。", "在另一工作树切换分支后重新扫描。")
	case last == nil:
		return result(p.CheckUnknown, "尚未检查", "当前检出没有匹配的检查结果。", "检查更新以获取上游版本。")
	case !last.Succeeded:
		return result(p.CheckUnknown, "上次检查失败", "上次未能取回上游版本。", "确认能访问上游后重新检查。")
	case pos == nil:
		return result(p.CheckUnknown, "位置未知", "无法比较本地与上游版本。", "重新检查更新。")
	case facts.Dirty:
		return result(p.Dirty, "工作树有改动", "有本地改动或未完成的 Git 操作。", "先保存改动并处理未完成的操作，再重新扫描。")
	case pos.Ahead > 0 && pos.Behind > 0:
		return result(p.Diverged, "本地与上游已分叉", "两边都有对方缺少的提交。", "手动处理分叉后重新检查。")
	case pos.Ahead > 0:
		return result(p.AheadOnly, "本地领先", "本地有上游尚未包含的提交。", "按需推送本地提交。")
	case pos.Behind > 0:
		return result(p.UpdateAvailable, "可更新", "本地只落后于上游，工作树干净。", "更新前核对目录和目标版本。")
	default:
		return result(p.UpToDate, "已是最新", "本地与上游版本一致。", "无需处理。")
	}
}

// Candidates 只列出已确认成员的物理检出。执行更新前仍须重查。
func Candidates(scan p.ScanOutcome, catalog p.Catalog, byRoot map[p.CanonicalPath]p.Assessment) []p.Candidate {
	if scan != p.Complete {
		return nil
	}
	members := make(map[p.Checkout][]p.SkillID)
	for _, skill := range catalog.Skills {
		for _, c := range skill.Checkouts {
			ids := members[c]
			if skill.ID.Source == c.Source && !slices.Contains(ids, skill.ID) {
				members[c] = append(ids, skill.ID)
			}
		}
	}
	var candidates []p.Candidate
	for _, c := range catalog.Checkouts {
		a := byRoot[c.Root]
		f := a.Facts
		if a.State != p.UpdateAvailable || len(members[c]) == 0 ||
			f.Identity.CheckoutRoot != c.Root || f.Identity.NormalizedRemoteURL != string(c.Source) {
			continue
		}
		candidates = append(candidates, p.Candidate{
			Target: p.Target{Checkout: c, Identity: f.Identity, Upstream: f.Upstream},
			Skills: members[c], Head: f.Head, Tip: f.TrackingSHA,
		})
		delete(members, c)
	}
	return candidates
}
