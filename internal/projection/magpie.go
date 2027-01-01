package projection

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// MagpieSlot 由 Takeover 提供已确认的分发、选中原件及最新官方名单。
// Agents 为 nil 表示未知，空切片表示已核实无余项。Retained 保存保留链接的绝对路径和原链接文字。
type MagpieSlot struct {
	p.Distribution
	Host     p.Host
	Original p.Original
	Slug     string
	Agents   []string
	Retained map[string]string
	// 组内宿主原来由另一别名分发时，名单与保留项对应这一条原记录。
	Prior *p.Distribution
	// RestoredCopyDigest 由 Takeover 核实官方 Antigravity 实体副本的库位、标记和内容后提供。
	RestoredCopyDigest string
}

type DistributionState string

const (
	DistributionUnknown DistributionState = ""
	HandedOff           DistributionState = "handedOff"
	Distributing        DistributionState = "distributing"
)

func (a MagpieSlot) legacy() p.Distribution {
	if a.Prior != nil {
		return *a.Prior
	}
	return a.Distribution
}

func (a MagpieSlot) hosts() []p.Host {
	if a.GroupName != "" {
		return a.GroupHosts
	}
	return a.RevokedHosts
}

func (s *Projection) magpieTarget(a MagpieSlot, records p.Records) (p.InstallTarget, error) {
	root := s.hostRoot(a.Host)
	id := p.SkillID{Source: p.SourceKey(a.Original.Path)}
	c, ok := claimFor(records, id, a.Host)
	if !ok {
		c = p.Claim{ID: id, Host: a.Host, Level: a.DefaultLevel}
	}
	profile := p.Profile{Host: a.Host, Root: root}
	if a.Host == p.Antigravity {
		profile.RulePath = filepath.Join(s.locations.Home, ".gemini/GEMINI.md")
	}
	t := choice(c, a.Original, a.Original.Path, a.Slug, profile, records.IndexModes[a.Host])
	if !safeSlug(string(a.SkillName)) || !safeSlug(a.Slug) || a.Slug != string(a.SkillName) && a.Slug != a.GroupName || !slices.Contains(a.hosts(), a.Host) ||
		a.Original.Anchor == nil || a.RelocatedSourcePath != t.Root || a.ManagedSourceKey != "" && a.ManagedSourceKey != id.Source ||
		a.ManagedRelativePath != nil && *a.ManagedRelativePath != "" {
		return t, blocked(t.Path, "交接身份或宿主不在所选范围。请核对本批原件和宿主。")
	}
	if c.Level == p.Disabled {
		return t, blocked(t.Path, "该宿主的主张已停用。请保留原档位。")
	}
	return t, s.inspectTarget(t)
}

func legacyLink(path, raw string, source p.CanonicalPath) error {
	link, err := os.Readlink(path)
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if raw != "" && link != raw || !pathmatch.Directory(dir, string(source)) {
		return blocked(path, "原分发链接已改变。请核对链接文字和目标。")
	}
	_, err = readRegular(filepath.Join(dir, "SKILL.md"))
	return err
}

// InspectMagpie 只读。名单与入口相互矛盾时不得据阶段名继续安装或放回。
func (s *Projection) InspectMagpie(a MagpieSlot) (DistributionState, error) {
	if a.Prior != nil {
		if a.GroupName == "" || a.Prior.GroupName != a.GroupName || !slices.Contains(a.Prior.RevokedHosts, a.Host) {
			return DistributionUnknown, blocked(s.hostRoot(a.Host), "原分发与所选同名组不符。请核对交接记录。")
		}
		a.Distribution = *a.Prior
		a.GroupName = ""
	}
	path := filepath.Join(s.hostRoot(a.Host), string(a.SkillName))
	if s.hostRoot(a.Host) == s.locations.Home || !safeSlug(string(a.SkillName)) || !slices.Contains(a.hosts(), a.Host) || len(a.OriginalAgents) == 0 || len(a.RevokedAgentNames) == 0 || a.Agents == nil || !filepath.IsAbs(string(a.OriginalSourcePath)) {
		return DistributionUnknown, blocked(path, "无法核实原分发范围。请重新读取名单。")
	}
	remaining := slices.DeleteFunc(slices.Clone(a.OriginalAgents), func(name string) bool { return slices.Contains(a.RevokedAgentNames, name) })
	if !slices.Equal(remaining, a.RemainingAgents) {
		return DistributionUnknown, blocked(path, "余下名单与选择不符。请核对本批停发范围。")
	}
	for _, agent := range a.RevokedAgentNames {
		if !slices.Contains(a.OriginalAgents, agent) {
			return DistributionUnknown, blocked(path, "停发范围与原名单不符。请重新读取分发记录。")
		}
	}
	for kept, raw := range a.Retained {
		if err := legacyLink(kept, raw, a.OriginalSourcePath); err != nil {
			return DistributionUnknown, err
		}
	}
	info, err := os.Lstat(path)
	old := err == nil && info.Mode()&os.ModeSymlink != 0
	if old {
		if err := legacyLink(path, "", a.OriginalSourcePath); err != nil {
			return DistributionUnknown, err
		}
	} else if err == nil && info.IsDir() && a.Host == p.Antigravity && a.RestoredCopyDigest != "" {
		if _, err := readRegular(filepath.Join(path, ".magpie-library")); err != nil {
			return DistributionUnknown, err
		}
		digest, err := discovery.TargetDigest(p.CanonicalPath(path))
		if err != nil {
			return DistributionUnknown, err
		}
		if digest != a.RestoredCopyDigest {
			return DistributionUnknown, blocked(path, "官方恢复的实体副本已变化。请核对原入口。")
		}
		old = true
	} else if err == nil {
		m, e := readMarker(filepath.Join(path, markerName))
		if !info.IsDir() || e != nil || path != filepath.Join(s.hostRoot(a.Host), a.Slug) ||
			!m.matches(p.InstallTarget{Root: a.Original.Path, Claim: p.Claim{ID: p.SkillID{Source: p.SourceKey(a.Original.Path)}, Host: a.Host}}) {
			return DistributionUnknown, blocked(path, "无法核实原入口归属。请保留现场并核对标记。")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return DistributionUnknown, err
	}
	if old || len(a.Retained) > 0 {
		digest, e := discovery.TargetDigest(a.OriginalSourcePath)
		if e != nil {
			return DistributionUnknown, e
		}
		if digest != a.OriginalContentSHA256 {
			return DistributionUnknown, blocked(string(a.OriginalSourcePath), "原分发内容与确认时不符。请核对正文和资源。")
		}
	}
	if slices.Equal(a.Agents, a.RemainingAgents) && !old {
		return HandedOff, nil
	}
	if old && (slices.Equal(a.Agents, a.OriginalAgents) || slices.Equal(a.Agents, a.RemainingAgents)) {
		return Distributing, nil
	}
	return DistributionUnknown, blocked(path, "名单和原入口不一致。请重新核对原分发和保留项。")
}

// PreviewMagpie 也供旧投影补登记前取得 InspectInstallation 的只读目标。
func (s *Projection) PreviewMagpie(a MagpieSlot, records p.Records) (p.InstallTarget, error) {
	t, _, err := s.previewMagpie(a, records, s.run())
	return t, err
}

func (s *Projection) previewMagpie(a MagpieSlot, records p.Records, x *exposureRun) (p.InstallTarget, p.Entry, error) {
	t, err := s.magpieTarget(a, records)
	if err != nil {
		return t, p.Entry{}, err
	}
	state, err := s.InspectMagpie(a)
	if err != nil {
		return t, p.Entry{}, err
	}
	if state != HandedOff {
		return t, p.Entry{}, blocked(filepath.Join(s.hostRoot(a.Host), string(a.legacy().SkillName)), "原入口仍在分发。请先核实停发。")
	}

	profile, ok := x.profiles[a.Host]
	for _, bad := range x.unavailable {
		if bad.Host == a.Host {
			return t, p.Entry{}, issueError(bad.Issue)
		}
	}
	if !ok {
		return t, p.Entry{}, blocked(t.Path, "宿主未安装或专属根不可写。请检查宿主和权限。")
	}
	entry, err := x.origins.entry(t.Original, t.Root, t.Claim.ID)
	if err != nil {
		return t, p.Entry{}, err
	}
	if entry.Fingerprint == "" || entry.Fingerprint != a.OriginalContentSHA256 {
		return t, p.Entry{}, blocked(string(t.Root), "选中副本与确认的内容不符。请核对正文和资源。")
	}
	for _, other := range x.scan.Entries {
		if other.Projection != nil && other.Projection.ID != t.Claim.ID && strings.EqualFold(filepath.Base(other.AsFound), a.Slug) && slices.Contains(a.hosts(), other.Projection.Host) {
			return t, p.Entry{}, blocked(other.AsFound, "同名入口仍由其他来源管理。请核对原入口后再切换。")
		}
	}
	// 只有本次核实过的共享旧库链接可保留。普通改档仍只接受同一原件。
	reader := t
	reader.Original.Path = a.legacy().OriginalSourcePath
	t.Preserved, err = entrances(reader, entry.Name, profile, x.scan, p.Catalog{}, true)
	if err != nil {
		return t, p.Entry{}, err
	}
	for _, kept := range t.Preserved {
		if slices.Contains(kept.Hosts, a.Host) && a.Retained[kept.AsFound] == "" {
			return t, p.Entry{}, blocked(kept.AsFound, "共享入口未列入保留范围。请重新核对读者。")
		}
	}
	files, err := filesFor(t, entry)
	if err != nil {
		return t, p.Entry{}, err
	}
	missing, err := files.inspect(t, true)
	if err != nil {
		return t, p.Entry{}, err
	}
	if err := inspectEntryNames(t.Path, expectedPaths(files.files), true); err != nil {
		return t, p.Entry{}, err
	}
	for _, file := range missing {
		t.Work.EntryFiles = append(t.Work.EntryFiles, file.path)
	}
	s.previewIndex(&t, rowFor(t, entry), records)
	if t.RulePath != "" {
		_, found, e := ruleRead(t.RulePath, t.Guidance)
		if e != nil {
			t.Work.RuleIssue = new(issue(t.RulePath, e))
		} else {
			t.Work.AppendRule = !found
		}
	}
	return t, entry, nil
}

// ReconcileMagpie 按本次已选槽补缺。只追加本行，避免重建同宿主的其他行。
func (s *Projection) ReconcileMagpie(a MagpieSlot, committed p.Records) p.Readback {
	x := s.run()
	t, entry, err := s.previewMagpie(a, committed, x)
	r := readback(t)
	if unstable := s.stable(committed); unstable != nil {
		err = unstable
		r.RegistryUnknown = true
	} else if c, ok := claimFor(committed, t.Claim.ID, a.Host); ok && c == t.Claim && c.Level != p.Disabled {
		r.ClaimSaved = true
	}
	if err == nil {
		err = s.approvedTarget(t, committed, x.profiles)
	}
	if err == nil {
		for _, other := range committed.Managed {
			if other.ID != t.Claim.ID && strings.EqualFold(other.DirectorySlug, a.Slug) && slices.ContainsFunc(committed.Claims, func(c p.Claim) bool { return c.ID == other.ID && c.Level != p.Disabled }) {
				err = blocked(t.Path, "同名组已有其他生效版本。请重新选择来源。")
				break
			}
		}
	}
	if err != nil {
		fail(&r, &r.Entry, t.Path, err)
		return r
	}
	if err := installMissing(t, entry); err != nil {
		fail(&r, &r.Entry, t.Path, err)
		return r
	}
	r.Entry = p.Verified
	rows := []indexRow{rowFor(t, entry)}
	results := []p.Readback{r}
	s.installIndex([]int{0}, results, rows, committed)
	return results[0]
}
