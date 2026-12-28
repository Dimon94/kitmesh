package identity

import (
	"cmp"
	"net/url"
	"path/filepath"
	"slices"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.Resolve = Resolve

func sourceKey(tree p.Worktree) p.SourceKey {
	if tree.OriginUnreadable {
		return ""
	}
	raw := strings.TrimSpace(tree.Origin)
	local := p.SourceKey(tree.Root)
	if !strings.Contains(raw, "://") {
		user, rest, ok := strings.Cut(raw, "@")
		host, path, colon := strings.Cut(rest, ":")
		if !ok || !colon || user == "" || strings.HasPrefix(user, "-") || strings.ContainsAny(user+host, "/@ \t\n") || strings.HasPrefix(path, ":") {
			return local
		}
		raw = "ssh://" + host + "/" + path
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || strings.HasPrefix(u.Host, "-") {
		return local
	}
	switch u.Scheme {
	case "http", "https", "ssh", "git":
	default:
		return local
	}
	path := strings.Trim(u.EscapedPath(), "/")
	if strings.HasSuffix(strings.ToLower(path), ".git") {
		path = strings.TrimRight(path[:len(path)-4], "/")
	}
	if path == "" {
		return local
	}
	return p.SourceKey(strings.ToLower(u.Host) + "/" + path)
}

func skillID(e p.Entry, roots map[p.CanonicalPath]p.SourceKey) p.SkillID {
	root := e.WorktreeRoot
	if root == "" {
		// 本地原件沿用登记时的来源键，读取路径随磁盘拼写变化。
		return p.SkillID{Source: p.SourceKey(cmp.Or(e.Root, string(e.Dir)))}
	}
	id := p.SkillID{Source: roots[root]}
	if root != e.Dir {
		rel, _ := filepath.Rel(string(root), string(e.Dir))
		id.RelativeDir = filepath.ToSlash(rel)
	}
	return id
}

func personalRowID(id p.SkillID) p.RowID {
	return p.RowID("skill:" + url.QueryEscape(string(id.Source)) + ":" + url.QueryEscape(id.RelativeDir))
}

func row(e p.Entry, id p.RowID, evidence p.LocalEvidence) p.Row {
	r := p.Row{Workspace: e.Workspace, RowID: id, Dir: e.Dir, DirectoryID: e.DirectoryID, Name: e.Name, Description: e.Description}
	if link, ok := evidence.Associations[e.Dir]; ok {
		r.Upstream = &link
	}
	return r
}

// Resolve 只按本次扫描建立身份。上游关联和指纹只影响展示。
func Resolve(scan p.ScanResult, records p.Records, evidence p.LocalEvidence) p.Catalog {
	c := p.Catalog{Projects: scan.Projects, Magpie: slices.Clone(evidence.Magpie)}
	roots := make(map[p.CanonicalPath]p.SourceKey)
	sources := make(map[p.SourceKey]bool)
	for _, tree := range scan.Worktrees {
		if _, seen := roots[tree.Root]; seen {
			continue
		}
		key := sourceKey(tree)
		if key == "" {
			continue
		}
		roots[tree.Root], sources[key] = key, true
		c.Checkouts = append(c.Checkouts, p.Checkout{Root: tree.Root, Source: key})
	}
	entries := slices.Clone(scan.Entries)
	slices.SortFunc(entries, func(a, b p.Entry) int {
		return cmp.Or(cmp.Compare(a.Dir, b.Dir), cmp.Compare(a.AsFound, b.AsFound))
	})
	originals := make(map[p.CanonicalPath]p.Entry)
	for _, e := range entries {
		if e.Original {
			originals[e.Dir] = e
			if e.Root != "" && e.Root != string(e.Dir) {
				originals[p.CanonicalPath(e.Root)] = e
			}
		}
	}
	taken := make(map[p.CanonicalPath]p.Entry)
	for _, t := range evidence.Completed {
		if copy, visible := originals[t.Copy]; visible && skillID(copy, roots) == t.ID {
			taken[t.Original] = copy
		}
	}
	byDir := make(map[p.CanonicalPath]p.SkillID)
	index := make(map[p.SkillID]int)
	projectTargets := make(map[p.SkillID][]p.Checkout)
	for _, e := range entries {
		// 项目来源可以作为映射目标。个人聚合不能替换项目的实际阅读目录。
		if e.Workspace != "" {
			if e.WorktreeRoot != "" && e.Projection == nil {
				id := skillID(e, roots)
				if id.Source == "" {
					continue
				}
				checkout := p.Checkout{Source: id.Source, Root: e.WorktreeRoot}
				if !slices.Contains(projectTargets[id], checkout) {
					projectTargets[id] = append(projectTargets[id], checkout)
				}
			}
			continue
		}
		if _, seen := byDir[e.Dir]; seen || e.Projection != nil {
			continue
		}
		target, merged := taken[e.Dir]
		if !merged {
			target = e
		}
		if !target.Original && target.WorktreeRoot == "" {
			continue
		}
		id := skillID(target, roots)
		if id.Source == "" {
			continue
		}
		byDir[e.Dir], sources[id.Source] = id, true
		i, exists := index[id]
		if !exists {
			i = len(c.Skills)
			index[id] = i
			rowID := personalRowID(id)
			c.Skills = append(c.Skills, p.Skill{Row: row(target, rowID, evidence), ID: id})
		}
		if e.WorktreeRoot != "" {
			s := &c.Skills[i]
			s.Checkouts = append(s.Checkouts, p.Checkout{Source: roots[e.WorktreeRoot], Root: e.WorktreeRoot})
		}
	}
	for _, m := range records.Managed {
		if m.ID.Source == p.SourceKey(m.CheckoutRoot) && m.ID.RelativeDir == "" && !originals[m.CheckoutRoot].Original {
			continue
		}
		if i, ok := index[m.ID]; ok && m.Upstream != nil && c.Skills[i].Upstream == nil {
			saved := *m.Upstream
			c.Skills[i].Upstream = &saved
		}
	}
	for i := range c.Skills {
		s := &c.Skills[i]
		if candidates := evidence.History[s.Dir]; s.Upstream == nil && len(candidates) == 1 {
			link := candidates[0]
			s.Upstream = &link
		}
	}
	c.Mappings = validateMappings(scan, records.Mappings, byDir, sources, index, projectTargets)

	type projectLocation struct {
		workspace, dir p.CanonicalPath
	}
	// 同一项目行的映射来自实际复制安装。软链接可以先出现，但只贡献自己的原见入口。
	projectMapped := make(map[projectLocation]bool)
	for _, e := range entries {
		if e.Workspace != "" && c.Mappings[e.Dir].State == p.Valid {
			if _, known := byDir[e.Dir]; isCopy(e, known) {
				projectMapped[projectLocation{e.Workspace, e.Dir}] = true
			}
		}
	}
	type location struct {
		workspace p.CanonicalPath
		root      string
		dir       p.CanonicalPath
	}
	seen := make(map[location]bool)
	groups := make(map[p.RowID]bool)
	for _, e := range entries {
		loc := location{e.Workspace, e.Root, e.Dir}
		id, known := byDir[e.Dir]
		if seen[loc] || e.Original && known {
			continue
		}
		if !e.Original {
			seen[loc] = true
		}
		copyInstallation := isCopy(e, known)
		mapping, claimed := c.Mappings[e.Dir]
		if e.Workspace != "" && e.WorktreeRoot != "" {
			id = skillID(e, roots)
			known = id.Source != ""
		}
		if marker := e.Projection; marker != nil {
			id = marker.ID
			i, found := index[id]
			root := cmp.Or(originals[marker.CheckoutRoot].Dir, marker.CheckoutRoot)
			checkout := p.Checkout{Source: id.Source, Root: root}
			known = slices.Contains(projectTargets[id], checkout) || found && (id.RelativeDir == "" && c.Skills[i].Dir == root ||
				slices.Contains(c.Skills[i].Checkouts, checkout))
		} else if copyInstallation && mapping.State == p.Valid {
			id, known = mapping.Target, true
		}
		var rowID p.RowID
		if e.Workspace != "" {
			rowID = p.RowID("project:" + url.QueryEscape(string(e.Workspace)) + ":" + url.QueryEscape(string(e.Dir)))
			if !groups[rowID] {
				groups[rowID] = true
				target := row(e, rowID, evidence)
				if projectMapped[projectLocation{e.Workspace, e.Dir}] {
					id, known = mapping.Target, true
				}
				if known {
					checkouts := projectTargets[id]
					if e.WorktreeRoot != "" {
						checkouts = []p.Checkout{{Source: id.Source, Root: e.WorktreeRoot}}
					} else if i, ok := index[id]; ok {
						checkouts = c.Skills[i].Checkouts
					}
					c.Skills = append(c.Skills, p.Skill{Row: target, ID: id, Checkouts: checkouts})
				} else {
					c.Unattributed = append(c.Unattributed, target)
				}
			}
		} else if known {
			i, ok := index[id]
			if !ok {
				i = len(c.Skills)
				index[id] = i
				c.Skills = append(c.Skills, p.Skill{Row: row(e, personalRowID(id), evidence), ID: id, Checkouts: projectTargets[id]})
			}
			rowID = c.Skills[i].RowID
		} else {
			rowID = p.RowID("path:" + string(e.Dir))
			if e.Projection == nil && e.LinkTarget == "" && e.Fingerprint != "" {
				rowID = p.RowID("copy:" + e.Fingerprint)
			}
			if !groups[rowID] {
				groups[rowID] = true
				c.Unattributed = append(c.Unattributed, row(e, rowID, evidence))
			}
		}
		if e.Original || e.Workspace != "" && len(e.Hosts) == 0 {
			continue
		}
		install := p.Installation{Workspace: e.Workspace, RowID: rowID, Name: e.Name, Root: e.Root, AsFound: e.AsFound, Dir: e.Dir, Hosts: e.Hosts}
		c.Installations = append(c.Installations, install)
		if copyInstallation && !claimed {
			c.BindableCopies = append(c.BindableCopies, install)
		}
		if index, ok := evidence.MagpieLinks[e.AsFound]; ok {
			c.Magpie[index].Installations = append(c.Magpie[index].Installations, install)
		}
	}
	return c
}

func isCopy(e p.Entry, known bool) bool {
	return !known && !e.Original && e.WorktreeRoot == "" && e.LinkTarget == "" && e.Projection == nil &&
		(e.Workspace == "" || len(e.Hosts) > 0)
}

func validateMappings(scan p.ScanResult, claims map[p.CanonicalPath]p.SkillID, byDir map[p.CanonicalPath]p.SkillID, sources map[p.SourceKey]bool, index map[p.SkillID]int, projectTargets map[p.SkillID][]p.Checkout) map[p.CanonicalPath]p.MappingResult {
	mappings := make(map[p.CanonicalPath]p.MappingResult)
	copies := make(map[p.CanonicalPath]bool)
	for _, e := range scan.Entries {
		if _, known := byDir[e.Dir]; isCopy(e, known) {
			copies[e.Dir] = true
		}
	}
	for path, target := range claims {
		_, found := index[target]
		result := p.MappingResult{Target: target, State: p.Invalid}
		switch {
		case scan.Outcome != p.Complete:
			result.State = p.Unverified
		case !copies[path]:
			result.Reason = "安装已移除或不再是复制目录。请核对安装路径。"
		case !sources[target.Source]:
			result.Reason = "未找到目标来源。请恢复来源目录后重新扫描。"
		case !found && len(projectTargets[target]) == 0:
			result.Reason = "来源中没有目标技能。请核对相对路径后重新扫描。"
		default:
			result.State = p.Valid
		}
		mappings[path] = result
	}

	return mappings
}
