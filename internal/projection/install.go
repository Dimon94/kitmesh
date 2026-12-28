package projection

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func (s *Projection) approvedTarget(t p.InstallTarget, records p.Records, profiles map[p.Host]p.Profile) error {
	profile, available := profiles[t.Claim.Host]
	m, hasRecord := managed(records, t.Claim.ID)
	c, hasClaim := claimFor(records, t.Claim.ID, t.Claim.Host)
	if !available {
		return blocked(s.hostRoot(t.Claim.Host), "宿主已不可用或专属根不可写。请重新检测并选择宿主。")
	}
	if records.SchemaVersion != 3 || !hasRecord || !hasClaim || c != t.Claim ||
		!safeSlug(m.DirectorySlug) || !pathmatch.Directory(string(m.CheckoutRoot), string(t.Root)) ||
		!slices.Contains(profile.Levels, c.Level) ||
		!slices.ContainsFunc(records.Originals, func(o p.Original) bool { return sameOriginal(o, t.Original) }) {
		return blocked(t.Path, "已确认目标与已提交登记不一致。请重新读取登记并确认原目标。")
	}
	want := choice(c, t.Original, t.Root, m.DirectorySlug, profile, records.IndexModes[c.Host])
	if !sameTarget(t, want) {
		return blocked(t.Path, "入口、索引或规则范围已变化。请按原目标重新确认。")
	}
	return outsideSources(t, records, p.Catalog{})
}

func sameTarget(t, want p.InstallTarget) bool {
	return t.Path == want.Path && t.IndexPath == want.IndexPath && t.IndexMode == want.IndexMode &&
		t.RulePath == want.RulePath && t.Guidance == want.Guidance && t.Undo == want.Undo
}

func fail(r *p.Readback, part *p.Verification, path string, err error) {
	*part = p.VerificationFailed
	r.Issues = append(r.Issues, issue(path, err))
}

func readback(t p.InstallTarget) p.Readback {
	r := p.Readback{Target: t}
	if t.RulePath == "" {
		r.Rule = p.NotApplicable
	}
	return r
}

// Install 只消费本轮通过预览、已明确确认且成功提交的目标。调用方持有确认和登记顺序。
func (s *Projection) Install(approved p.Impact, committed p.Records) []p.Readback {
	if len(approved.Targets) == 0 {
		return nil
	}
	profiles := s.profiles()
	scan := discovery.Scan(discovery.Roots(s.locations.Home), nil)
	origins := sources{make(map[p.CanonicalPath]p.ScanResult)}
	results := make([]p.Readback, len(approved.Targets))
	rows := make([]indexRow, len(results))
	byHost := make(map[p.Host][]int)
	hosts := []p.Host{}
	for i, t := range approved.Targets {
		r := readback(t)
		entry, err := s.installTarget(t, committed, profiles, scan, &origins)
		if err != nil {
			fail(&r, &r.Entry, t.Path, err)
		} else {
			r.Entry = p.Verified
			rows[i] = rowFor(t, entry)
			if _, ok := byHost[t.Claim.Host]; !ok {
				hosts = append(hosts, t.Claim.Host)
			}
			byHost[t.Claim.Host] = append(byHost[t.Claim.Host], i)
		}
		results[i] = r
	}
	for _, host := range hosts {
		group := byHost[host]
		t := results[group[0]].Target
		var wanted []indexRow
		writeIndex := false
		for _, i := range group {
			target := results[i].Target
			if target.Work.AddIndexRow {
				wanted = append(wanted, rows[i])
			}
			if target.Work.AddIndexRow || len(target.Work.IndexFiles) > 0 {
				t, writeIndex = target, true
			}
		}
		disk, err := s.checkedIndex(t, committed)
		if err == nil && writeIndex {
			disk, err = s.addIndexRows(t, wanted, disk)
		}
		ruleDone := false
		var ruleErr error
		for _, i := range group {
			r := &results[i]
			checkIndex(r, rows[i], disk, err)
			if r.Target.RulePath == "" {
				continue
			}
			if r.Index != p.Verified {
				checkRule(r, nil)
				continue
			}
			if !ruleDone {
				if r.Target.Work.AppendRule {
					ruleErr = updateRule(r.Target)
				} else {
					ruleErr = inspectRule(r.Target)
				}
				ruleDone = true
			}
			checkRule(r, ruleErr)
		}
	}
	return results
}

func (s *Projection) installTarget(t p.InstallTarget, records p.Records, profiles map[p.Host]p.Profile, scan p.ScanResult, origins *sources) (p.Entry, error) {
	if err := s.approvedTarget(t, records, profiles); err != nil {
		return p.Entry{}, err
	}
	entry, err := origins.entry(t.Original, t.Root, t.Claim.ID)
	if err != nil {
		return entry, err
	}
	if _, err := entrances(t, entry.Name, profiles[t.Claim.Host], scan, p.Catalog{}); err != nil {
		return entry, err
	}
	files, err := filesFor(t, entry)
	if err != nil {
		return entry, err
	}
	missing, err := files.inspect(t, true)
	if err != nil || len(missing) == 0 {
		return entry, err
	}
	for _, file := range missing {
		if !slices.Contains(t.Work.EntryFiles, file.path) {
			return entry, unconfirmedGap(file.path)
		}
	}
	if err := installEntry(t.Path, missing); err != nil {
		return entry, err
	}
	return entry, entryReadback(t, files)
}

func unconfirmedGap(path string) error {
	return blocked(path, "此位置新增缺项。请重新预览后确认。")
}

func entryReadback(t p.InstallTarget, files entryFiles) error {
	missing, err := files.inspect(t, true)
	if err == nil && len(missing) != 0 {
		return blocked(missing[0].path, "受管入口缺少已确认产物。请恢复该位置后重新确认原目标。")
	}
	return err
}

func checkIndex(r *p.Readback, row indexRow, disk indexDisk, err error) {
	if err != nil {
		fail(r, &r.Index, r.Target.IndexPath, err)
		return
	}
	got, found := disk.rows[row.Path]
	if r.Target.Claim.Level != p.Indexed {
		if found {
			fail(r, &r.Index, disk.file, blocked(disk.file, "非按需入口仍在索引中。请核对索引及原档位。"))
		} else {
			r.Index = p.NotApplicable
		}
		return
	}
	switch {
	case !validIndexPath(row.Path):
		err = invalidIndexPath(row.Path)
	case len(disk.gaps) != 0:
		err = blocked(disk.gaps[0].path, "缺少索引产物。请恢复后重新确认原目标。")
	case !found || got != row:
		err = blocked(disk.file, "缺少已确认原件的唯一按需索引行。请核对数据后重新确认原目标。")
	}
	if err != nil {
		fail(r, &r.Index, r.Target.IndexPath, err)
	} else {
		r.Index = p.Verified
	}
}

func updateRule(t p.InstallTarget) error {
	before, found, err := ruleRead(t.RulePath, t.Guidance)
	if err != nil || found {
		return err
	}
	if err := appendRule(t.RulePath, t.Guidance, before); err != nil {
		return err
	}
	return inspectRule(t)
}

func inspectRule(t p.InstallTarget) error {
	_, found, err := ruleRead(t.RulePath, t.Guidance)
	if err == nil && !found {
		return blocked(t.RulePath, "缺少已确认的短指引。请恢复规则位置后重新确认。")
	}
	return err
}

func checkRule(r *p.Readback, err error) {
	if r.Index != p.Verified {
		err = blocked(r.Target.RulePath, "索引尚不可用，无法核实个人指引。请先恢复索引。")
	}
	if err != nil {
		fail(r, &r.Rule, r.Target.RulePath, err)
	} else {
		r.Rule = p.Verified
	}
}

func (s *Projection) inspectTarget(t p.InstallTarget) error {
	profile := hostprofile.ProfileFor(s.locations.Home, t.Claim.Host)
	root := profile.Root
	if !filepath.IsAbs(root) || !safeSlug(filepath.Base(t.Path)) || profile.Support(p.SurfaceScope{Host: t.Claim.Host}).Rejection(t.Claim.Level) != "" {
		return blocked(t.Path, "安装目标不是已知宿主的启用入口。请选择有效目标。")
	}
	want := choice(t.Claim, t.Original, t.Root, filepath.Base(t.Path), profile, t.IndexMode)
	if !sameTarget(t, want) {
		return blocked(t.Path, "安装位置超出本宿主范围。请选择已确认目标。")
	}
	rel, err := filepath.Rel(s.locations.Home, root)
	if err != nil || !filepath.IsLocal(rel) {
		return blocked(root, "无法核实专属根。请检查用户主目录。")
	}
	dir := s.locations.Home
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		dir = filepath.Join(dir, part)
		if exists, err := directory(dir); err != nil || !exists {
			return err
		}
	}
	return nil
}

// InspectInstallation 只读取磁盘。读回不启动宿主，也不要求宿主进程仍可用。
func (s *Projection) InspectInstallation(t p.InstallTarget) p.Readback {
	t = entryTarget(t)
	r := readback(t)
	if err := s.inspectTarget(t); err != nil {
		fail(&r, &r.Entry, t.Path, err)
		return r
	}
	if t.Claim.Level == p.Disabled {
		disk, err := readEntryDisk(t.Path)
		if err == nil && disk.info != nil {
			err = blocked(t.Path, "停用目标仍有入口。请核对实物归属。")
		}
		if err != nil {
			fail(&r, &r.Entry, t.Path, err)
		} else {
			r.Entry = p.Verified
		}
		var index indexDisk
		index, err = s.readIndex(t)
		if err == nil && index.exists && index.data == nil {
			err = blocked(index.file, "索引表缺失，无法核实停用后无该目标行。请核对索引。")
		}
		if err == nil {
			err = verifyRows(index, t, nil)
		}
		checkIndex(&r, indexRow{Path: filepath.Join(t.Path, "SKILL.md")}, index, err)
		return r
	}
	origins := sources{make(map[p.CanonicalPath]p.ScanResult)}
	entry, err := origins.entry(t.Original, t.Root, t.Claim.ID)
	if err == nil {
		var files entryFiles
		files, err = filesFor(t, entry)
		if err == nil {
			var disk entryDisk
			disk, err = readEntryDisk(t.Path)
			if err == nil {
				err = disk.readback(t, files)
			}
		}
	}
	if err != nil {
		fail(&r, &r.Entry, t.Path, err)
	} else {
		r.Entry = p.Verified
	}
	disk, err := s.readIndex(t)
	if err == nil {
		err = verifyRows(disk, t, nil)
	}
	checkIndex(&r, rowFor(t, entry), disk, err)
	if t.RulePath != "" {
		if r.Index == p.Verified {
			err = inspectRule(t)
		}
		checkRule(&r, err)
	}
	return r
}
