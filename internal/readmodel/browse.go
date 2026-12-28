package readmodel

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.Browse[Library] = Browse

type Library struct {
	Groups                      []Group
	Count                       int
	projectGroups, projectCount int
}

// Layer 只裁剪展示分组，保留 Catalog 中各工作树和安装的实际身份。
func (lib Library) Layer(projects bool) Library {
	split := len(lib.Groups) - lib.projectGroups
	if projects {
		lib.Groups, lib.Count = lib.Groups[split:], lib.projectCount
		return lib
	}
	return Library{Groups: lib.Groups[:split], Count: lib.Count - lib.projectCount}
}

type Group struct {
	ID                  p.GroupID
	Workspace           p.CanonicalPath
	Label               string
	Expanded, Nested    bool
	Repositories, Count int
	Rows                []Entry
}

type Entry struct {
	p.Row
	Hosts          []p.Host
	BindableCopies []p.Installation
	Checkouts      []p.Checkout
}

// AutomaticProjects 按宿主记录的实际工作区计数，设置不受浏览代表和搜索条件影响。
func AutomaticProjects(catalog p.Catalog) []Group {
	counts := make(map[p.CanonicalPath]int)
	for _, skill := range catalog.Skills {
		counts[skill.Workspace]++
	}
	for _, row := range catalog.Unattributed {
		counts[row.Workspace]++
	}
	var groups []Group
	for _, path := range slices.Sorted(maps.Keys(catalog.Projects)) {
		if len(catalog.Projects[path].Hosts) > 0 {
			groups = append(groups, Group{Workspace: path, Count: counts[path]})
		}
	}
	return groups
}

func repository(skill p.Skill) (owner, label string) {
	source := string(skill.ID.Source)
	if skill.Upstream != nil {
		source = "github.com/" + skill.Upstream.Repository
	}
	if source == "" || filepath.IsAbs(source) {
		return "", "本机"
	}
	label = strings.TrimPrefix(source, "github.com/")
	owner, _, _ = strings.Cut(label, "/")
	if label == source {
		owner = source[:strings.LastIndex(source, "/")]
	}
	return owner, label
}

// Browse 按完整目录判定账号层级。搜索临时展开，折叠只影响可见行，不改变命中总数。
func Browse(catalog p.Catalog, query string, expanded []p.GroupID) Library {
	return BrowseSurface(catalog, query, expanded, Inventory{}, SurfaceFilter{})
}

func BrowseSurface(catalog p.Catalog, query string, expanded []p.GroupID, inventory Inventory, filter SurfaceFilter) Library {
	query = strings.ToLower(strings.TrimSpace(query))
	matches := func(s string) bool { return strings.Contains(strings.ToLower(s), query) }
	hosts := map[p.RowID][]p.Host{}
	for _, i := range catalog.Installations {
		for _, host := range i.Hosts {
			if !slices.Contains(hosts[i.RowID], host) {
				hosts[i.RowID] = append(hosts[i.RowID], host)
			}
		}
	}
	copies := make(map[p.RowID][]p.Installation)
	for _, i := range catalog.BindableCopies {
		copies[i.RowID] = append(copies[i.RowID], i)
	}
	checkouts := map[p.SkillID][]p.Checkout{}
	for _, skill := range catalog.Skills {
		for _, checkout := range skill.Checkouts {
			if !slices.Contains(checkouts[skill.ID], checkout) {
				checkouts[skill.ID] = append(checkouts[skill.ID], checkout)
			}
		}
	}
	projects := map[p.CanonicalPath][]Entry{}
	accounts := map[string]map[string][]Entry{}
	add := func(skill p.Skill) {
		entry := Entry{Row: skill.Row, Hosts: hosts[skill.RowID], BindableCopies: copies[skill.RowID], Checkouts: checkouts[skill.ID]}
		hit := matches(skill.Name) || matches(skill.Description)
		if path := skill.Workspace; path != "" {
			if (filter.Workspace == path || catalog.Projects[path].Representative == path) &&
				(hit || matches(filepath.Base(string(path)))) && inventory.Matches(skill, filter) {
				projects[path] = append(projects[path], entry)
			}
			return
		}
		owner, label := repository(skill)
		if accounts[owner] == nil {
			accounts[owner] = map[string][]Entry{}
		}
		rows := accounts[owner][label]
		if (hit || matches(label) || matches(string(skill.ID.Source))) && inventory.Matches(skill, filter) {
			rows = append(rows, entry)
		}
		accounts[owner][label] = rows
	}
	for _, s := range catalog.Skills {
		add(s)
	}
	for _, row := range catalog.Unattributed {
		add(p.Skill{Row: row})
	}
	group := func(prefix, label string) Group {
		id := p.GroupID(prefix + label)
		return Group{ID: id, Label: label, Expanded: query != "" || slices.Contains(expanded, id)}
	}
	setRows := func(g *Group, rows []Entry) {
		g.Count = len(rows)
		if g.Expanded {
			slices.SortStableFunc(rows, func(a, b Entry) int { return cmp.Compare(a.Name, b.Name) })
			g.Rows = rows
		}
	}
	var lib Library
	owners := slices.Sorted(maps.Keys(accounts))
	if len(owners) > 0 && owners[0] == "" {
		owners = append(owners[1:], "")
	}
	for _, owner := range owners {
		repos := accounts[owner]
		parent := group("owner:", owner)
		var children []Group
		for _, label := range slices.Sorted(maps.Keys(repos)) {
			rows := repos[label]
			if len(rows) == 0 {
				continue
			}
			g := group("repo:", label)
			g.Nested = len(repos) > 1
			setRows(&g, rows)
			parent.Count += g.Count
			children = append(children, g)
		}
		lib.Count += parent.Count
		if len(repos) > 1 && parent.Count > 0 {
			parent.Repositories = len(children)
			lib.Groups = append(lib.Groups, parent)
			if !parent.Expanded {
				continue
			}
		}
		lib.Groups = append(lib.Groups, children...)
	}
	paths := slices.Sorted(maps.Keys(projects))
	slices.SortStableFunc(paths, func(a, b p.CanonicalPath) int { return cmp.Compare(filepath.Base(string(a)), filepath.Base(string(b))) })
	for _, path := range paths {
		g := group("workspace:", string(path))
		g.Workspace, g.Label = path, filepath.Base(string(path))
		setRows(&g, projects[path])
		lib.Groups = append(lib.Groups, g)
		lib.projectCount += g.Count
	}
	lib.projectGroups = len(paths)
	lib.Count += lib.projectCount
	return lib
}
