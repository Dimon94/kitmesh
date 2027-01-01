package projection

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// PlanIndexAction 只读披露单宿主索引目录和无法收录的条目。
func (s *Projection) PlanIndexAction(host p.Host, mode p.IndexMode, records p.Records) (path string, skipped []p.Skip, issues []p.Issue) {
	t, err := s.indexActionTarget(host, mode)
	if err != nil {
		return t.IndexPath, nil, flatten(err)
	}
	_, rowErr := s.wantedRows(t, records)
	return t.IndexPath, indexSkips(host, rowErr), nil
}

// ApplyIndexAction 消费调用方已核实的登记。只调和该宿主的索引目录，写入错误和跳过项分别返回。
func (s *Projection) ApplyIndexAction(host p.Host, records p.Records) (skipped []p.Skip, issues []p.Issue) {
	mode := p.IndexMode(cmp.Or(records.IndexModes[host], catalogMode))
	t, err := s.indexActionTarget(host, mode)
	if err != nil {
		return nil, flatten(err)
	}
	rows, rowErr := s.wantedRows(t, records)
	skipped = indexSkips(host, rowErr)
	if err := s.writeIndexRows(t, rows, rowErr == nil, true); err != nil {
		if errors.Is(err, os.ErrPermission) {
			dir := t.IndexPath
			var path *os.PathError
			if errors.As(err, &path) && path.Op == "mkdir" {
				dir = filepath.Dir(path.Path)
			}
			return skipped, []p.Issue{{Path: dir, Reason: "无法写入索引。请恢复 " + dir + " 的写入权限。", RawErr: err.Error()}}
		}
		return skipped, flatten(err)
	}
	if len(rows) == 0 && len(skipped) != 0 {
		return skipped, []p.Issue{{Path: t.IndexPath, Reason: "没有可写入的按需条目。请处理跳过项后修复索引。"}}
	}
	return skipped, nil
}

func (s *Projection) indexActionTarget(host p.Host, mode p.IndexMode) (p.InstallTarget, error) {
	t, err := s.indexTarget(host, mode)
	if err != nil {
		return t, err
	}
	if mode != p.StaticIndex && mode != p.CLIIndex {
		return t, blocked(t.IndexPath, "无法识别所选索引模式。请重新选择。")
	}
	available, unavailable := hostprofile.InstallOptions(s.locations)
	if slices.ContainsFunc(available, func(profile p.Profile) bool { return profile.Host == host }) {
		t.RulePath = ""
		return t, nil
	}
	for _, denied := range unavailable {
		if denied.Host == host {
			return t, issueError(denied.Issue)
		}
	}
	return t, blocked(t.IndexPath, "未检测到该宿主程序。请恢复程序后重新选择。")
}

func indexSkips(host p.Host, err error) []p.Skip {
	if err == nil {
		return nil
	}
	var skips []p.Skip
	for _, problem := range flatten(err) {
		skips = append(skips, p.Skip{Host: host, Issue: problem})
	}
	return skips
}
