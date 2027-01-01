package takeover

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type Takeover struct {
	locations  p.Locations
	supportDir string
	cli        p.MagpieCLI
	registry   p.Registry
	projection *projection.Projection
	audit      *audit.Audit
	operation  sync.Mutex
}

// New 接入会话的 Registry 和 Projection。可传入同一个 Audit 追加操作记录。
func New(locations p.Locations, supportDir string, cli p.MagpieCLI, register p.Registry, project *projection.Projection, history ...*audit.Audit) *Takeover {
	if cli == nil {
		cli = MagpieCLI{Locations: locations}
	}
	if register == nil {
		register = registry.New(locations)
	}
	if project == nil {
		project = projection.New(locations, "")
	}
	var recorder *audit.Audit
	if len(history) > 0 {
		recorder = history[0]
	}
	if recorder == nil {
		recorder = audit.New(locations)
	}
	return &Takeover{locations: locations, supportDir: supportDir, cli: cli, registry: register, projection: project, audit: recorder}
}

func (t *Takeover) libraryRoot() string { return filepath.Join(magpieConfig(t.locations), "magpie") }

func (t *Takeover) librarySlot(name string) string {
	return filepath.Join(t.libraryRoot(), "library", "skills", name)
}

func (t *Takeover) records() (p.Records, error) { return t.registry.Load() }

func hostFor(agent string) p.Host {
	switch strings.ToLower(agent) {
	case "claude":
		return p.Claude
	case "codex":
		return p.Codex
	case "pi":
		return p.Pi
	case "agy", "antigravity":
		return p.Antigravity
	default:
		return ""
	}
}

func (t *Takeover) hostPaths(host p.Host, name string) []string {
	for _, r := range discovery.Roots(t.locations.Home) {
		if len(r.Hosts) == 1 && r.Hosts[0] == host {
			paths := []string{filepath.Join(r.Path, name)}
			if host == p.Antigravity {
				paths = append(paths, filepath.Join(t.locations.Home, ".gemini/antigravity/skills", name))
			}
			return paths
		}
	}
	return nil
}

func cloneSelection(s p.MagpieSelection) p.MagpieSelection {
	out := p.MagpieSelection{Hosts: make(map[p.DistributionID][]p.Host), Sources: make(map[p.GroupID]p.CanonicalPath)}
	for group, path := range s.Sources {
		key := p.GroupID(strings.ToLower(string(group)))
		if prior, ok := out.Sources[key]; ok && prior != path {
			path = ""
		}
		out.Sources[key] = path
	}
	for id, hosts := range s.Hosts {
		out.Hosts[id] = slices.Compact(slices.Sorted(slices.Values(hosts)))
	}
	return out
}

// Preview 只读取清单、原件和实际入口。以原分发名保留每个工具的原标识和排除原因。
func (t *Takeover) Preview(selection p.MagpieSelection) (p.MagpieScope, error) {
	library, err := t.library()
	if err != nil {
		return p.MagpieScope{}, err
	}
	records, err := t.records()
	if err != nil {
		return p.MagpieScope{}, err
	}
	scope := p.MagpieScope{Selection: cloneSelection(selection), BackupDirectory: filepath.Join(t.supportDir, "TakeoverBackups")}
	profiles, blocked := hostprofile.InstallOptions(t.locations)
	routes := hostprofile.Routes(t.locations.Home)
	projects := discovery.ScanProjects(t.locations.Home, records.ProjectRoots)
	for _, row := range library.Skills {
		item, targets, skipped := t.previewSkill(library, row, scope.Selection.Hosts[p.DistributionID(row.Name)], profiles, blocked, routes, records, projects.Entries)
		for _, entry := range projects.Entries {
			if entry.Dir != item.OriginalSourcePath && filepath.Base(entry.AsFound) != row.Name && !strings.EqualFold(entry.Name, string(item.Group)) {
				continue
			}
			if !slices.ContainsFunc(item.Readers, func(r p.Reach) bool { return r.Path == entry.AsFound }) {
				item.Readers = append(item.Readers, p.Reach{Path: entry.AsFound, Kind: p.ReachCandidate})
			}
			for i := range targets {
				kept := &targets[i].Preserved
				if !slices.ContainsFunc(*kept, func(p p.Installation) bool { return p.AsFound == entry.AsFound }) {
					*kept = append(*kept, p.Installation{Workspace: entry.Workspace, Root: entry.Root, AsFound: entry.AsFound, Dir: entry.Dir, Hosts: entry.Hosts})
				}
			}
		}
		scope.Items = append(scope.Items, item)
		scope.Impact.Targets = append(scope.Impact.Targets, targets...)
		scope.Impact.Skipped = append(scope.Impact.Skipped, skipped...)
	}
	groupItems(&scope)
	return scope, nil
}

// Validate 由正式确认入口在首次写前调用。读者、名单、原件或资格变化须重新确认。
func (t *Takeover) Validate(approved p.MagpieScope) error {
	current, err := t.Preview(approved.Selection)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, approved) {
		return errors.New("Magpie 分发范围已变化。请重新预览并确认")
	}
	if len(current.Impact.Targets) == 0 {
		return errors.New("没有可交接的个人宿主。请查看排除原因")
	}
	return nil
}

func (t *Takeover) previewSkill(lib magpieLibrary, row magpieSkill, selected []p.Host, profiles []p.Profile, blocked []p.BlockedHost, routes []p.Profile, records p.Records, projects []p.Entry) (p.MagpieItem, []p.InstallTarget, []p.Skip) {
	d := p.Distribution{SkillName: p.DistributionID(row.Name), Phase: p.PhasePlanned, OriginalAgents: slices.Clone(row.Agents), DefaultLevel: p.Indexed}
	d.GitHubRepository = row.Source.Repo
	if row.Source.Kind == "github" && row.Source.Repo != "" {
		d.GitHubFile = filepath.ToSlash(filepath.Join(row.Source.Path, "SKILL.md"))
	}
	item := p.MagpieItem{Distribution: d, OffHere: row.OffHere}
	original, label, err := t.original(row)
	item.Original = original
	item.OriginalSourcePath = original.Path
	if err != nil {
		item.OriginalSourcePath = p.CanonicalPath(label)
		item.FailureReason = err.Error()
	} else {
		item.OriginalContentSHA256, err = treeDigest(string(original.Path))
		if err != nil {
			item.FailureReason = err.Error()
		}
		name, level := skillUsage(string(original.Path))
		item.Group = p.GroupID(strings.ToLower(originalName(d, name)))
		item.DefaultLevel = level
	}
	if row.Bundle != "" || lib.SkillRouter && row.Router != "direct" {
		item.FailureReason = "无法核实 Magpie 套件或路由的专属分发归属"
	}
	facts := t.placements(lib, row)
	item.Readers = readers(routes, facts)
	item.Claims = existingClaims(item, records)
	var targets []p.InstallTarget
	var skipped []p.Skip
	for _, host := range selected {
		path, why := t.eligible(item, row, host, profiles, blocked)
		if why != "" {
			skipped = append(skipped, skip(item, host, path, why))
			continue
		}
		claim := p.Claim{ID: p.SkillID{Source: p.SourceKey(original.Path)}, Host: host, Level: item.DefaultLevel}
		if i := slices.IndexFunc(item.Claims, func(c p.Claim) bool { return c.Host == host }); i >= 0 {
			claim = item.Claims[i]
		}
		item.RevokedHosts = append(item.RevokedHosts, host)
		targets = append(targets, p.InstallTarget{Claim: claim, Original: original, Root: original.Path, Path: path})
	}
	for _, agent := range row.Agents {
		if slices.Contains(item.RevokedHosts, hostFor(agent)) {
			item.RevokedAgentNames = append(item.RevokedAgentNames, agent)
		} else {
			item.RemainingAgents = append(item.RemainingAgents, agent)
		}
	}
	kept := preserved(facts, item.RevokedHosts)
	item.WasRemovedFromMagpie = len(targets) > 0 && len(item.RemainingAgents) == 0 && len(kept) == 0 && !lib.SharedSkills && !hasProjectDependency(projects, item.OriginalSourcePath)
	if len(targets) > 0 && len(item.RemainingAgents) == 0 && !item.WasRemovedFromMagpie {
		for _, target := range targets {
			skipped = append(skipped, skip(item, target.Claim.Host, target.Path, "共享入口或项目仍依赖原分发，请保留至少一个原工具"))
		}
		item.RemainingAgents, item.RevokedAgentNames, item.RevokedHosts = slices.Clone(row.Agents), nil, nil
		targets = nil
	}
	for i := range targets {
		targets[i].Work.EntryDigest = placementDigest(facts)
		for _, f := range kept {
			targets[i].Preserved = append(targets[i].Preserved, f.entry)
		}
	}
	if row.OffHere {
		skipped = append(skipped, skip(item, "", t.librarySlot(row.Name), "Magpie 已在本机停用"))
	}
	if len(selected) != 0 && len(targets) == 0 && item.FailureReason == "" && !row.OffHere {
		item.FailureReason = skipped[0].Issue.Detail()
	}
	return item, targets, skipped
}

func hasProjectDependency(entries []p.Entry, original p.CanonicalPath) bool {
	return original != "" && slices.ContainsFunc(entries, func(entry p.Entry) bool {
		return entry.Workspace != "" && entry.Dir == original
	})
}

func skip(item p.MagpieItem, host p.Host, path, why string) p.Skip {
	return p.Skip{Location: p.Location{Dir: item.OriginalSourcePath}, Host: host, Unchanged: true, Issue: p.Issue{Path: path, Reason: why}}
}

func (t *Takeover) eligible(item p.MagpieItem, row magpieSkill, host p.Host, profiles []p.Profile, blocked []p.BlockedHost) (string, string) {
	paths := t.hostPaths(host, row.Name)
	if len(paths) == 0 {
		return t.librarySlot(row.Name), "不支持的个人宿主"
	}
	path := paths[0]
	if item.OffHere {
		return path, "Magpie 已在本机停用"
	}
	if slices.ContainsFunc(item.Claims, func(c p.Claim) bool { return c.Host == host && c.Level == p.Disabled }) {
		return path, "该宿主的可见性主张已停用"
	}
	if !slices.ContainsFunc(row.Agents, func(a string) bool { return hostFor(a) == host }) {
		return path, "原名单未分发给该宿主"
	}
	if i := slices.IndexFunc(blocked, func(b p.BlockedHost) bool { return b.Host == host }); i >= 0 {
		return blocked[i].Path, blocked[i].Detail()
	}
	i := slices.IndexFunc(profiles, func(p p.Profile) bool { return p.Host == host })
	if i < 0 {
		return path, "此宿主未安装或无法执行"
	}
	if item.FailureReason != "" {
		return string(item.OriginalSourcePath), item.FailureReason
	}
	if !slices.Contains(hostprofile.Support(profiles[i], p.SurfaceScope{}).Levels, item.DefaultLevel) {
		return path, "该宿主不支持原用法"
	}
	found := false
	for _, entry := range paths {
		exists, known := t.ownedPlacement(row, entry, item.OriginalSourcePath)
		if exists && !known {
			return entry, "无法核实旧入口的 Magpie 分发归属"
		}
		found = found || known
	}
	if !found {
		return path, "未找到可核实的 Magpie 专属入口"
	}
	return path, ""
}

func existingClaims(item p.MagpieItem, records p.Records) []p.Claim {
	var claims []p.Claim
	for _, c := range records.Claims {
		matches := filepath.Join(string(c.ID.Source), filepath.FromSlash(c.ID.RelativeDir)) == string(item.OriginalSourcePath)
		for _, m := range records.Managed {
			if m.ID != c.ID {
				continue
			}
			matches = matches || m.Handoff != nil && strings.EqualFold(m.Handoff.Distributor, "magpie") && m.Handoff.EntryID == string(item.SkillName)
			matches = matches || item.GitHubRepository != "" && m.Upstream != nil && m.Upstream.Repository == item.GitHubRepository && m.Upstream.File == item.GitHubFile
		}
		if matches {
			claims = append(claims, c)
		}
	}
	return claims
}

func groupItems(scope *p.MagpieScope) {
	items := scope.Items
	hosts := make(map[p.GroupID][]p.Host)
	groups := make(map[p.GroupID][]p.MagpieOption)
	for _, item := range items {
		if item.Group != "" {
			hosts[item.Group] = append(hosts[item.Group], item.RevokedHosts...)
			groups[item.Group] = append(groups[item.Group], p.MagpieOption{Name: item.SkillName, Path: item.OriginalSourcePath, Directory: item.Original.Anchor, Repository: item.GitHubRepository, File: item.GitHubFile})
		}
	}
	for i := range items {
		item := &items[i]
		name, alias := repositoryName(item.Distribution)
		if candidates := groups[item.Group]; len(candidates) > 1 || alias && strings.EqualFold(name, string(item.Group)) {
			item.GroupName, item.Options = string(item.Group), candidates
			if !distributionName(item.GroupName) {
				continue
			}
			choice, explicit := scope.Selection.Sources[item.Group]
			if len(item.RevokedHosts) > 0 && (choice == item.OriginalSourcePath || !explicit && len(candidates) == 1) {
				item.GroupHosts = slices.Compact(slices.Sorted(slices.Values(hosts[item.Group])))
			}
			for n := range scope.Impact.Targets {
				target := &scope.Impact.Targets[n]
				if target.Original.Path == item.OriginalSourcePath {
					target.Path = filepath.Join(filepath.Dir(target.Path), item.GroupName)
				}
			}
		}
	}
}

func skillUsage(dir string) (string, p.ExposureLevel) {
	path := filepath.Join(dir, "SKILL.md")
	name, _, _ := discovery.Metadata(path)
	data, err := os.ReadFile(path)
	if err != nil {
		return name, p.Indexed
	}
	lines := strings.Split(string(data), "\n")
	if strings.TrimSpace(lines[0]) != "---" {
		return name, p.Indexed
	}
	indent := -1
	for _, line := range lines[1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			break
		}
		key, value, found := strings.Cut(trimmed, ":")
		if !found || strings.HasPrefix(trimmed, "#") {
			continue
		}
		width := len(line) - len(strings.TrimLeft(line, " "))
		if indent < 0 {
			indent = width
		}
		if width == indent && strings.EqualFold(strings.Trim(strings.TrimSpace(key), "'\""), "disable-model-invocation") {
			value, _, _ = strings.Cut(value, " #")
			switch strings.ToLower(strings.Trim(strings.TrimSpace(value), "'\"")) {
			case "true", "yes":
				return name, p.ManualOnly
			}
		}
	}
	return name, p.Indexed
}

func (t *Takeover) original(row magpieSkill) (p.Original, string, error) {
	label := t.librarySlot(row.Name)
	for _, path := range []string{label, row.Home.Dir} {
		if !filepath.IsAbs(path) {
			continue
		}
		body := filepath.Join(path, "SKILL.md")
		if info, err := os.Lstat(body); err == nil && info.Mode().IsRegular() {
			original, err := discovery.OriginalAt(p.CanonicalPath(path))
			return original, path, err
		} else if !errors.Is(err, os.ErrNotExist) {
			return p.Original{}, path, fmt.Errorf("%s：无法核实原文件 %s", row.Name, body)
		}
	}
	return p.Original{}, label, fmt.Errorf("%s：找不到原文件 %s", row.Name, filepath.Join(label, "SKILL.md"))
}
