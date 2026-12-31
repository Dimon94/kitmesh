package projection

import (
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// ClaimTargets 只读登记，为每个个人主张给出当前应在的入口，供 InspectInstallation 逐项读回。
// 宿主不可用或找不到受管原件的主张不生成目标，改为 Issue，其他宿主照常核对。
func (s *Projection) ClaimTargets(records p.Records) ([]p.InstallTarget, []p.Issue) {
	profiles := s.profiles()
	var targets []p.InstallTarget
	var issues []p.Issue
	for _, claim := range records.Claims {
		m, owned := managed(records, claim.ID)
		original, found := originalIn(records, m)
		if !owned || !found {
			issues = append(issues, p.Issue{Path: string(claim.ID.Source) + "/" + claim.ID.RelativeDir, Reason: "找不到该主张的受管原件。请重新扫描或恢复原件后再核对。"})
			continue
		}
		profile, ok := profiles[claim.Host]
		if !ok {
			issues = append(issues, p.Issue{Path: s.hostRoot(claim.Host), Reason: "宿主当前不可用，无法读回 " + string(claim.Host) + " 入口。恢复宿主后点「重查」。"})
			continue
		}
		targets = append(targets, choice(claim, original, m.CheckoutRoot, m.DirectorySlug, profile, records.IndexModes[claim.Host]))
	}
	return targets, issues
}
