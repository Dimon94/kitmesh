package projection

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// ResidueRow 记录表文件、从 1 开始的数据行序号（不计表头）和表内实际路径。
type ResidueRow struct {
	File      string
	Row       int
	Path      string
	Ambiguous bool
}

// HostResidue 只列实物和检查缺口。缺口不能作为解除依据。
type HostResidue struct {
	Host        p.Host
	Entry, Rule string
	Rows        []ResidueRow
	Gaps        []p.Issue
}

// InspectResidue 按登记检出和相对目录定位原件。原件尚在时不报告残留。
// 失联时覆盖全部个人宿主，不受主张、安装状态或所选索引模式限制。
func (s *Projection) InspectResidue(records p.Records, m p.ManagedSkill) []HostResidue {
	source := filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir), "SKILL.md")
	if _, err := os.Stat(source); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return []HostResidue{{Gaps: []p.Issue{issue(source, err)}}}
	}
	return s.exitResidue(records, m, true)
}

// ExitResidue 核对所有个人宿主的入口、两种索引与独占指引，包括原件仍在时。
func (s *Projection) ExitResidue(records p.Records, m p.ManagedSkill) []HostResidue {
	return s.exitResidue(records, m, false)
}

// WithdrawnResidue 核对停用后所选宿主的残留。Entry 只列能确认归属的入口，归属不清的留在 Gaps。
// 链接和没有受管标记的目录不是 KitMesh 的入口，不算残留或缺口。
// 路径写法无效的索引行，规整后指向本技能的算残留，其余与本技能无关。
func (s *Projection) WithdrawnResidue(records p.Records, m p.ManagedSkill, host p.Host) HostResidue {
	all := s.ExitResidue(records, m)
	h := all[slices.IndexFunc(all, func(h HostResidue) bool { return h.Host == host })]
	h.Gaps = slices.DeleteFunc(h.Gaps, func(gap p.Issue) bool {
		if gap.Reason == invalidIndexPathReason {
			return true
		}
		if filepath.Base(gap.Path) == markerName {
			h.Entry = ""
			_, err := os.Lstat(gap.Path)
			return errors.Is(err, os.ErrNotExist)
		}
		info, err := os.Lstat(gap.Path)
		return filepath.Base(gap.Path) == m.DirectorySlug && err == nil && info.Mode()&os.ModeSymlink != 0
	})
	h.Rows = append(h.Rows, s.irregularRows(m, host)...)
	return h
}

// irregularRows 找出路径写法无效、规整后指向本技能的索引行。只供使用检查显示，不参与撤回和修复的归属判断。
func (s *Projection) irregularRows(m p.ManagedSkill, host p.Host) []ResidueRow {
	source := filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir), "SKILL.md")
	owned := []string{source}
	var dir string
	for _, profile := range hostprofile.Routes(s.locations.Home) {
		owned = append(owned, filepath.Join(profile.Root, m.DirectorySlug, "SKILL.md"))
		if profile.Host == host {
			dir = filepath.Join(profile.Root, indexName)
		}
	}
	var out []ResidueRow
	for _, mode := range presentModes(dir) {
		file, _ := dataFiles(string(mode))
		path := filepath.Join(dir, file)
		data, err := readRegular(path)
		if err != nil {
			continue // ExitResidue 已把整表读不到列为缺口。
		}
		rows, err := parsedRows(&indexDisk{file: path, data: data}, string(mode))
		if err != nil {
			continue // 同上。
		}
		for i, row := range rows {
			clean := filepath.Clean(row.Path)
			if validIndexPath(row.Path) || !slices.Contains(owned, clean) {
				continue
			}
			if _, err := os.Stat(clean); !errors.Is(err, os.ErrNotExist) {
				out = append(out, ResidueRow{File: path, Row: i + 1, Path: row.Path, Ambiguous: clean != source})
			}
		}
	}
	return out
}

func (s *Projection) exitResidue(records p.Records, m p.ManagedSkill, reportMissingIndex bool) []HostResidue {
	source := filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir), "SKILL.md")
	profiles := hostprofile.Routes(s.locations.Home)
	out := make([]HostResidue, len(profiles))
	// 一张表也可能指向另一宿主的入口，先核对全部目标的归属。
	owned := map[string]bool{source: true}
	for i, profile := range profiles {
		t := choice(p.Claim{ID: m.ID, Host: profile.Host, Level: p.Indexed}, p.Original{}, m.CheckoutRoot, m.DirectorySlug, profile, "")
		h := HostResidue{Host: profile.Host}
		if _, err := directory(profile.Root); err != nil {
			h.Gaps = append(h.Gaps, issue(profile.Root, err))
			out[i] = h
			continue
		}
		if exists, err := directory(t.Path); err != nil {
			h.Gaps = append(h.Gaps, issue(t.Path, err))
		} else if exists {
			h.Entry = t.Path
			ownerPath := filepath.Join(t.Path, markerName)
			if owner, err := readMarker(ownerPath); err != nil {
				h.Gaps = append(h.Gaps, issue(ownerPath, err))
			} else if !owner.matches(t) {
				h.Gaps = append(h.Gaps, p.Issue{Path: ownerPath, Reason: "入口归属有歧义。"})
			}
		}
		owned[filepath.Join(t.Path, "SKILL.md")] = len(h.Gaps) == 0 && h.Entry != ""
		if t.RulePath != "" && !slices.ContainsFunc(indexed(records, h.Host), func(other p.ManagedSkill) bool { return other.ID != m.ID }) {
			if _, found, err := ruleRead(t.RulePath, t.Guidance); err != nil {
				h.Gaps = append(h.Gaps, issue(t.RulePath, err))
			} else if found {
				h.Rule = t.RulePath
			}
		}
		out[i] = h
	}
	for i, profile := range profiles {
		out[i].collectRows(filepath.Join(profile.Root, indexName), owned, reportMissingIndex)
	}
	return out
}

func (h *HostResidue) collectRows(dir string, owned map[string]bool, reportMissingIndex bool) {
	exists, err := directory(dir)
	if err != nil {
		h.Gaps = append(h.Gaps, issue(dir, err))
		return
	}
	if !exists {
		if reportMissingIndex {
			h.Gaps = append(h.Gaps, issue(dir, os.ErrNotExist))
		}
		return
	}
	modes := presentModes(dir)
	if len(modes) == 0 {
		h.Gaps = append(h.Gaps, p.Issue{Path: dir, Reason: "索引缺少数据文件。请修复索引。"})
		return
	}
	for _, mode := range modes {
		file, _ := dataFiles(string(mode))
		path := filepath.Join(dir, file)
		data, err := readRegular(path)
		if err != nil {
			h.Gaps = append(h.Gaps, issue(path, err))
			continue
		}
		rows, err := parsedRows(&indexDisk{file: path, data: data}, string(mode))
		if err != nil {
			h.Gaps = append(h.Gaps, issue(path, err))
			continue
		}
		for i, row := range rows {
			if !validIndexPath(row.Path) {
				h.Gaps = append(h.Gaps, issue(path, invalidIndexPath(row.Path)))
				continue
			}
			if verified, related := owned[row.Path]; related {
				h.Rows = append(h.Rows, ResidueRow{File: path, Row: i + 1, Path: row.Path, Ambiguous: !verified})
			}
		}
	}
}
