package projection

import (
	"errors"
	"os"
	"path/filepath"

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

// MatchEntry 只核对本轮扫描的原件与专属入口。内容或归属不符返回 false，磁盘读取失败保留原始错误。
func MatchEntry(t p.InstallTarget, original p.Entry) (bool, error) {
	files, err := filesFor(t, original)
	if err != nil {
		return false, err
	}
	got, err := readMarker(filepath.Join(t.Path, markerName))
	if err == nil && got.matches(t) {
		var missing []artifact
		missing, err = files.inspectOwned(t, got, "")
		if err == nil {
			return len(missing) == 0, nil
		}
	}
	var mismatch issueError
	if errors.Is(err, os.ErrNotExist) || errors.As(err, &mismatch) {
		return false, nil
	}
	return false, err
}

// IndexPaths 按登记模式读取表中实际的 SKILL.md 路径。表缺失时按空表处理，读不到或格式错误时不能推断缺行。
func IndexPaths(root, mode string) (string, map[string]bool, error) {
	file, _ := dataFiles(mode)
	path := filepath.Join(root, indexName, file)
	data, err := readRegular(path)
	paths := map[string]bool{}
	if errors.Is(err, os.ErrNotExist) {
		return path, paths, nil
	}
	if err != nil {
		return path, nil, err
	}
	rows, err := parsedRows(&indexDisk{file: path, data: data}, mode)
	if err != nil {
		return path, nil, err
	}
	for _, row := range rows {
		paths[row.Path] = true
	}
	return path, paths, nil
}
