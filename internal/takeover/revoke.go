package takeover

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type placement struct {
	entry  p.Installation
	agent  string
	link   string
	digest string
	issue  string
}

func (t *Takeover) personalRoots() p.PersonalRoots {
	return append(discovery.Roots(t.locations.Home), p.PersonalRoot{Path: filepath.Join(t.locations.Home, ".gemini/antigravity/skills"), Hosts: []p.Host{p.Antigravity}})
}

var retainedRoots = map[string]string{
	"cursor": ".cursor/skills", "copilot": ".copilot/skills", "hermes": ".hermes/skills",
	"droid": ".factory/skills", "opencode": ".config/opencode/skills", "grok": ".grok/skills",
	"alma": ".config/alma/skills",
}

func (t *Takeover) placements(lib magpieLibrary, row magpieSkill) []placement {
	byPath := make(map[string]placement)
	name := row.Name
	add := func(path, root, agent string, hosts []p.Host, workspace p.CanonicalPath, recorded bool) {
		f, exists := readPlacement(path)
		if !exists && !recorded {
			return
		}
		f.agent, f.entry.Root, f.entry.Hosts, f.entry.Workspace = agent, root, hosts, workspace
		byPath[path] = f
	}
	for _, root := range t.personalRoots() {
		var agent string
		if len(root.Hosts) == 1 {
			agent = string(root.Hosts[0])
		}
		add(filepath.Join(root.Path, name), root.Path, agent, root.Hosts, "", false)
	}
	for _, agent := range row.Agents {
		if rel := retainedRoots[strings.ToLower(agent)]; rel != "" {
			root := filepath.Join(t.locations.Home, rel)
			add(filepath.Join(root, name), root, agent, nil, "", false)
		}
	}
	for _, entry := range row.Home.Entries {
		path := entry.Path
		if filepath.IsAbs(path) && inside(t.locations.Home, path) && filepath.Base(path) == name {
			if _, known := byPath[path]; !known {
				add(path, filepath.Dir(path), entry.Agent, nil, "", false)
			}
		}
	}
	var projects func([]magpieProject)
	projects = func(rows []magpieProject) {
		for _, project := range rows {
			if filepath.IsAbs(project.Dir) {
				_, listed := project.Skills[name]
				for _, rel := range project.Placed {
					if filepath.IsLocal(rel) && filepath.Base(rel) == name {
						path := filepath.Join(project.Dir, rel)
						add(path, filepath.Dir(path), "", nil, p.CanonicalPath(project.Dir), true)
						listed = false
					}
				}
				if listed {
					byPath[project.Dir] = placement{entry: p.Installation{
						AsFound: project.Dir, Workspace: p.CanonicalPath(project.Dir),
					}}
				}
			}
			projects(project.Trees)
		}
	}
	projects(lib.Projects)
	out := make([]placement, 0, len(byPath))
	for _, path := range slices.Sorted(maps.Keys(byPath)) {
		out = append(out, byPath[path])
	}
	return out
}

func readers(routes []p.Profile, facts []placement) []p.Reach {
	var out []p.Reach
	for _, fact := range facts {
		if fact.entry.Workspace != "" {
			out = append(out, p.Reach{Path: fact.entry.AsFound, Kind: p.ReachCandidate})
		}
		for _, route := range routes {
			out = append(out, hostprofile.Readers(route, fact.entry)...)
		}
	}
	return out
}

func readPlacement(path string) (placement, bool) {
	f := placement{entry: p.Installation{AsFound: path}}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return f, false
	}
	if err != nil {
		f.issue = err.Error()
		return f, true
	}
	if info.Mode()&os.ModeSymlink != 0 {
		f.link, err = os.Readlink(path)
		if err != nil {
			f.issue = err.Error()
			return f, true
		}
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		f.issue = err.Error()
		return f, true
	}
	f.entry.Dir = p.CanonicalPath(target)
	f.digest, err = treeDigest(target)
	if err != nil {
		f.issue = err.Error()
	}
	return f, true
}

func preserved(facts []placement, revoked []p.Host) []placement {
	var out []placement
	for _, f := range facts {
		if f.entry.Workspace != "" || len(f.entry.Hosts) != 1 || !slices.Contains(revoked, f.entry.Hosts[0]) {
			out = append(out, f)
		}
	}
	return out
}

func placementDigest(facts []placement) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, f := range facts {
		enc.Encode(f.entry)
		enc.Encode([4]string{f.agent, f.link, f.digest, f.issue})
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (t *Takeover) ownedPlacement(row magpieSkill, path string, original p.CanonicalPath) (exists, owned bool) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return false, false
	} else if err != nil || t.exclusiveParent(path) != nil {
		return true, false
	}
	dir, err := filepath.EvalSymlinks(path)
	if err != nil {
		return true, false
	}
	if dir == string(original) {
		if _, err := os.Readlink(path); err == nil {
			return true, true
		}
		return true, row.Home.Dir != "" && canonical(row.Home.Dir) == dir &&
			slices.ContainsFunc(row.Home.Entries, func(entry magpieHomeEntry) bool { return canonical(entry.Path) == path })
	}
	// Magpie 为部分宿主发布带原库位标记的实体副本。只允许官方进程撤回。
	marker := filepath.Join(path, ".magpie-library")
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() {
		return true, false
	}
	data, err := os.ReadFile(marker)
	line, _, _ := strings.Cut(string(data), "\n")
	source, ok := strings.CutPrefix(line, "copied from ")
	source, end := strings.CutSuffix(source, " by magpie, and copied again when it changes")
	if err != nil || !ok || !end || !filepath.IsAbs(source) || canonical(source) != string(original) ||
		canonical(t.librarySlot(row.Name)) != string(original) {
		return true, false
	}
	digest, err := treeDigest(string(original))
	return true, err == nil && checkTree(dir, digest) == nil
}

func (t *Takeover) exclusiveParent(path string) error {
	dir := filepath.Dir(path)
	if !inside(t.locations.Home, dir) {
		return fmt.Errorf("%s：入口不在个人专属目录", path)
	}
	for part := dir; part != t.locations.Home; part = filepath.Dir(part) {
		info, err := os.Lstat(part)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s：专属父目录已改变或指向共享位置", part)
		}
	}
	return nil
}

func sameAgents(a, b []string) bool {
	// 清单中的顺序可能由官方进程重排，保留原拼写和数量。
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// Revoke 只写获准名单差集。回调保存 legacyRevoked 后再核实入口，且可模拟命令与保存之间的中断。
func (t *Takeover) Revoke(item p.MagpieItem, checkpoint func(p.Distribution) error) (p.Distribution, error) {
	return t.revoke(item, disclosure{}, checkpoint, t.verifyRevocation)
}

func (t *Takeover) revoke(item p.MagpieItem, approved disclosure, checkpoint func(p.Distribution) error,
	verify func(p.Distribution, magpieLibrary, magpieSkill, []placement) error) (p.Distribution, error) {
	d := item.Distribution
	if d.Phase != p.PhaseOriginalSecured && d.Phase != p.PhaseLegacyRevoked {
		return d, fmt.Errorf("%s：请先保全并核实原件", d.SkillName)
	}
	if err := validateDifference(d); err != nil {
		return d, err
	}
	if err := t.secured(d); err != nil {
		return d, err
	}
	lib, err := t.library()
	if err != nil {
		return d, err
	}
	row, exists := lib.skill(d.SkillName)
	already := revokedList(d, row, exists)
	if !exists {
		row = magpieSkill{Name: string(d.SkillName), Agents: d.RemainingAgents}
	}
	facts := t.placements(lib, row)
	kept := approved.kept(facts, d.RevokedHosts)
	if approved.Retained != "" && approved.Retained != placementDigest(kept) {
		return d, fmt.Errorf("%s：保留入口或项目已变化。请核对原位置", d.SkillName)
	}
	if !already {
		if approved.Placements != "" && approved.Placements != placementDigest(facts) {
			return d, fmt.Errorf("%s：原入口或读者已变化。请核对原位置", d.SkillName)
		}
		approved := slices.DeleteFunc(slices.Clone(item.Readers), func(r p.Reach) bool { return r.Kind == p.ReachCandidate })
		current := slices.DeleteFunc(readers(hostprofile.Routes(t.locations.Home), facts), func(r p.Reach) bool { return r.Kind == p.ReachCandidate })
		if item.Readers != nil && !slices.Equal(approved, current) {
			return d, fmt.Errorf("%s：分发读者已变化。请重新核对", d.SkillName)
		}
		if d.Phase == p.PhaseLegacyRevoked || row.OffHere || !exists || !sameAgents(row.Agents, d.OriginalAgents) {
			return d, fmt.Errorf("%s：旧分发名单已变化，无法判定停发。请重新核对", d.SkillName)
		}
		if err := t.checkBeforeRevoke(item, lib, row, kept); err != nil {
			return d, err
		}
		if d.WasRemovedFromMagpie {
			err = t.cli.Remove(string(d.SkillName))
		} else {
			err = t.cli.SetAgents(string(d.SkillName), d.RemainingAgents)
		}
		after, readErr := t.library()
		if readErr != nil {
			return d, errors.Join(err, readErr)
		}
		got, found := after.skill(d.SkillName)
		if !revokedList(d, got, found) {
			if found && sameAgents(got.Agents, d.OriginalAgents) {
				return d, errors.Join(err, fmt.Errorf("%s：仍在原宿主分发", d.SkillName))
			}
			return d, errors.Join(err, fmt.Errorf("%s：无法判定停发后的名单", d.SkillName))
		}
		lib = after
		if found {
			row = got
		} else {
			row = magpieSkill{Name: string(d.SkillName), Agents: d.RemainingAgents}
		}
	}
	if d.Phase != p.PhaseLegacyRevoked {
		d.Phase = p.PhaseLegacyRevoked
		if checkpoint != nil {
			if saveErr := checkpoint(d); saveErr != nil {
				return d, errors.Join(err, saveErr)
			}
		}
	}
	return d, errors.Join(err, verify(d, lib, row, kept))
}

func validateDifference(d p.Distribution) error {
	var cut, keep []string
	hosts := make(map[p.Host]bool)
	for _, a := range d.OriginalAgents {
		if host := hostFor(a); host != "" && slices.Contains(d.RevokedHosts, host) {
			cut = append(cut, a)
			hosts[host] = true
		} else {
			keep = append(keep, a)
		}
	}
	if !distributionName(string(d.SkillName)) || len(cut) == 0 || len(hosts) != len(d.RevokedHosts) || !slices.Equal(cut, d.RevokedAgentNames) ||
		!slices.Equal(keep, d.RemainingAgents) || d.WasRemovedFromMagpie != (len(keep) == 0) {
		return fmt.Errorf("%s：保存的停发范围与原名单差集不符", d.SkillName)
	}
	return nil
}

func revokedList(d p.Distribution, row magpieSkill, exists bool) bool {
	if d.WasRemovedFromMagpie {
		return !exists
	}
	return exists && !row.OffHere && sameAgents(row.Agents, d.RemainingAgents)
}

func (t *Takeover) checkBeforeRevoke(item p.MagpieItem, lib magpieLibrary, row magpieSkill, kept []placement) error {
	d := item.Distribution
	if err := checkTree(string(d.OriginalSourcePath), d.OriginalContentSHA256); err != nil {
		return err
	}
	for _, f := range kept {
		if f.issue != "" {
			return fmt.Errorf("%s：无法核实保留入口：%s", f.entry.AsFound, f.issue)
		}
	}
	records, err := t.records()
	if err != nil {
		return err
	}
	if d.WasRemovedFromMagpie && (lib.SharedSkills || len(kept) != 0 ||
		hasProjectDependency(discovery.ScanProjects(t.locations.Home, records.ProjectRoots).Entries, d.OriginalSourcePath)) {
		return fmt.Errorf("%s：旧库仍有保留入口或项目依赖", d.SkillName)
	}
	item.Claims = existingClaims(item, records)
	profiles, blocked := hostprofile.InstallOptions(t.locations)
	for _, host := range d.RevokedHosts {
		if path, why := t.eligible(item, row, host, profiles, blocked); why != "" {
			return fmt.Errorf("%s：%s", path, why)
		}
	}
	return nil
}

func (t *Takeover) verifyRevocation(d p.Distribution, lib magpieLibrary, row magpieSkill, kept []placement) error {
	if err := t.verifyRetained(d, kept, preserved(t.placements(lib, row), d.RevokedHosts)); err != nil {
		return err
	}
	return t.clearRevokedLinks(d, func(path string) bool { return t.verifiedProjection(d, path) })
}

func (t *Takeover) verifyRetained(d p.Distribution, kept, after []placement) error {
	if placementDigest(kept) != placementDigest(after) {
		return fmt.Errorf("%s：停发后保留入口或项目已变化。请核对原分发", d.SkillName)
	}
	for _, f := range after {
		if f.issue != "" {
			return fmt.Errorf("%s：保留入口无法核实：%s", f.entry.AsFound, f.issue)
		}
		if f.entry.Dir == d.OriginalSourcePath && f.digest != d.OriginalContentSHA256 {
			return fmt.Errorf("%s：保留入口的原件摘要不符", f.entry.AsFound)
		}
	}
	if !d.WasRemovedFromMagpie {
		if err := checkTree(string(d.OriginalSourcePath), d.OriginalContentSHA256); err != nil {
			return err
		}
	}
	return nil
}

func (t *Takeover) clearRevokedLinks(d p.Distribution, verified func(string) bool) error {
	var residual []string
	for _, host := range d.RevokedHosts {
		for _, path := range t.hostPaths(host, string(d.SkillName)) {
			_, err := os.Lstat(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if verified(path) {
				continue
			}
			if err != nil || !t.residualLink(d, path) {
				return fmt.Errorf("%s：旧入口仍存在或归属无法核实。请核对该位置", path)
			}
			residual = append(residual, path)
		}
	}
	for _, path := range residual {
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("%s：无法移除已核实的旧链接：%w", path, err)
		}
	}
	return nil
}

func (t *Takeover) residualLink(d p.Distribution, path string) bool {
	if d.WasRemovedFromMagpie || d.RelocatedSourcePath == "" || t.exclusiveParent(path) != nil {
		return false
	}
	slot := t.librarySlot(string(d.SkillName))
	// 仅删除直指本记录真实库位的旧软链接。
	if canonical(slot) != string(d.OriginalSourcePath) || canonical(filepath.Dir(slot)) != filepath.Dir(string(d.OriginalSourcePath)) {
		return false
	}
	target, err := os.Readlink(path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(path), target)
	}
	return filepath.Clean(target) == slot && checkCandidate(d, string(d.RelocatedSourcePath)) == nil
}

// 已登记的受管入口与适用产物由同一 Projection 核实。
func (t *Takeover) verifiedProjection(d p.Distribution, path string) bool {
	records, err := t.records()
	if err != nil {
		return false
	}
	targets, _ := t.projection.ClaimTargets(records)
	for _, target := range targets {
		if target.Path != path || d.ManagedRelativePath == nil || target.Claim.ID.Source != d.ManagedSourceKey ||
			target.Claim.ID.RelativeDir != *d.ManagedRelativePath {
			continue
		}
		r := t.projection.InspectInstallation(target)
		if r.Entry == p.Verified && (r.Index == p.Verified || r.Index == p.NotApplicable) &&
			(r.Rule == p.Verified || r.Rule == p.NotApplicable) {
			return true
		}
	}
	return false
}

// Restore 恢复本记录的原名单。调用方先由 Projection 暂存受管入口。
func (t *Takeover) Restore(d p.Distribution) error {
	if err := validateDifference(d); err != nil {
		return err
	}
	if err := t.secured(d); err != nil {
		return err
	}
	lib, err := t.library()
	if err != nil {
		return err
	}
	row, exists := lib.skill(d.SkillName)
	if exists && !row.OffHere && sameAgents(row.Agents, d.OriginalAgents) {
		return t.verifyRestored(d, row)
	}
	var partialOriginal p.CanonicalPath
	switch {
	case !d.WasRemovedFromMagpie:
		if !exists {
			return fmt.Errorf("%s：找不到保留的原分发记录", d.SkillName)
		}
		if row.OffHere || !sameAgents(row.Agents, d.RemainingAgents) {
			return fmt.Errorf("%s：当前名单已变，无法安全恢复原分发", d.SkillName)
		}
		if err := checkTree(string(d.OriginalSourcePath), d.OriginalContentSHA256); err != nil {
			return err
		}
		partialOriginal = d.OriginalSourcePath
	case exists:
		if row.OffHere || len(row.Agents) == 0 {
			return fmt.Errorf("%s：库中名单无法核实为部分恢复", d.SkillName)
		}
		remaining := slices.Clone(d.OriginalAgents)
		for _, agent := range row.Agents {
			i := slices.Index(remaining, agent)
			if i < 0 {
				return fmt.Errorf("%s：库中名单包含原名单之外的工具 %s", d.SkillName, agent)
			}
			remaining = slices.Delete(remaining, i, i+1)
		}
		slot := canonical(filepath.Dir(t.librarySlot(row.Name)))
		original := filepath.Join(slot, row.Name)
		if err := checkTree(original, d.OriginalContentSHA256); err != nil {
			return err
		}
		partialOriginal = p.CanonicalPath(original)
	}
	for _, host := range d.RevokedHosts {
		for _, path := range t.hostPaths(host, string(d.SkillName)) {
			if partialOriginal != "" {
				exists, owned := t.ownedPlacement(row, path, partialOriginal)
				if !exists || owned {
					continue
				}
			} else if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("%s：原入口已有文件或无法读取，已保留现场", path)
		}
	}
	if !exists {
		if err := t.restoreRemoved(d); err != nil {
			return err
		}
	}
	kept := preserved(t.placements(lib, row), d.RevokedHosts)
	commandErr := t.cli.SetAgents(string(d.SkillName), d.OriginalAgents)
	lib, err = t.library()
	if err != nil {
		return errors.Join(commandErr, err)
	}
	row, exists = lib.skill(d.SkillName)
	if !exists || row.OffHere || !sameAgents(row.Agents, d.OriginalAgents) {
		return errors.Join(commandErr, fmt.Errorf("%s：原名单尚未恢复", d.SkillName))
	}
	after := preserved(t.placements(lib, row), d.RevokedHosts)
	if !d.WasRemovedFromMagpie && placementDigest(kept) != placementDigest(after) {
		return errors.Join(commandErr, fmt.Errorf("%s：恢复后保留入口已变化", d.SkillName))
	}
	return errors.Join(commandErr, t.verifyRestored(d, row))
}

// restoreRemoved 只清理由本轮新建且仍与备份及原目录身份相符的暂存。
func (t *Takeover) restoreRemoved(d p.Distribution) error {
	name := string(d.SkillName)
	slot := t.librarySlot(name)
	if _, err := os.Lstat(slot); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s：原库位已被占用，已保留现场", slot)
	}
	path := t.hostPaths(d.RevokedHosts[0], name)[0]
	if err := t.createRestoreParent(filepath.Dir(path)); err != nil {
		return err
	}
	stage, err := stageCopy(d.BackupSourcePath, path, d.OriginalContentSHA256)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	dir, err := os.Open(stage)
	if err != nil {
		return err
	}
	identity, err := dir.Stat()
	dir.Close()
	if err != nil {
		return err
	}
	if err := publishCopy(stage, path); err != nil {
		return err
	}
	commandErr := t.cli.TakeOver(name)
	if commandErr == nil {
		return nil
	}
	lib, err := t.library()
	if err != nil {
		return errors.Join(commandErr, err)
	}
	if _, exists := lib.skill(d.SkillName); exists {
		return commandErr
	}
	current, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return commandErr
	}
	if err != nil || !os.SameFile(identity, current) || t.exclusiveParent(path) != nil ||
		checkTree(path, d.OriginalContentSHA256) != nil {
		return errors.Join(commandErr, fmt.Errorf("%s：无法核实为本轮恢复暂存，已保留现场", path))
	}
	return errors.Join(commandErr, os.RemoveAll(path))
}

func (t *Takeover) createRestoreParent(dir string) error {
	rel, err := filepath.Rel(t.locations.Home, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("%s：原入口不在个人专属目录", dir)
	}
	base := t.locations.Home
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		base = filepath.Join(base, part)
		info, err := os.Lstat(base)
		if errors.Is(err, os.ErrNotExist) {
			if err := os.Mkdir(base, 0755); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if !info.IsDir() {
			return fmt.Errorf("%s：原入口的父目录已变化", base)
		}
	}
	return nil
}

func (t *Takeover) verifyRestored(d p.Distribution, row magpieSkill) error {
	original, path, err := t.original(row)
	if err != nil {
		return err
	}
	if err := checkTree(string(original.Path), d.OriginalContentSHA256); err != nil {
		return err
	}
	if !d.WasRemovedFromMagpie && original.Path != d.OriginalSourcePath {
		return fmt.Errorf("%s：原分发路径已变化。请核对保留的原件", path)
	}
	for _, host := range d.RevokedHosts {
		paths := t.hostPaths(host, row.Name)
		var verified bool
		for _, entry := range paths {
			exists, known := t.ownedPlacement(row, entry, original.Path)
			if exists && !known {
				return fmt.Errorf("%s：无法核实为恢复的原入口。请保留现场", entry)
			}
			verified = verified || known
		}
		if !verified {
			return fmt.Errorf("%s：恢复名单后仍无法核实入口 %s", path, paths[0])
		}
	}
	return nil
}
