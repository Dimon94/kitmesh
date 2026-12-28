package readmodel

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
)

type SurfaceState string

const (
	SurfaceInstalled SurfaceState = "installed"
	SurfaceOriginal  SurfaceState = "original"
	SurfaceAttention SurfaceState = "attention"
	SurfaceDisabled  SurfaceState = "disabled"
	SurfaceCandidate SurfaceState = "candidate"
)

type SurfaceFilter struct {
	p.SurfaceScope
	Source string
	State  SurfaceState
}

type Inventory struct {
	Hosts     []SurfaceHost
	Locations []SurfaceLocation
	Indexes   []SurfaceIndexRow
	Issues    []p.Issue
}

type SurfaceHost struct {
	hostprofile.Status
	projection.IndexInventory
	Rule p.Readback
}

type SurfaceLocation struct {
	RowID              p.RowID
	Entry              p.Entry
	Scope              p.SurfaceScope
	Readback           p.Readback
	Readers            []p.Reach
	Expected           p.ExposureLevel
	Actual             p.ExposureLevel
	Mode               p.IndexMode
	ModeKnown          bool
	IndexEvidencePaths []string
	Command            string
	Limit              string
	Resources          []string
	Conflicts          []p.Issue
	Anchor             p.CanonicalPath
	RelatedPaths       []string
}

type SurfaceIndexRow struct {
	p.IndexRow
	Host  p.Host
	Mode  p.IndexMode
	Table string
}

type SurfaceReport struct {
	Locations []SurfaceLocation
	Indexes   []SurfaceIndexRow
}

func (l SurfaceLocation) Path() string {
	if l.Scope.Workspace == "" && l.Readback.Target.Path != "" {
		return l.Readback.Target.Path
	}
	return l.Entry.AsFound
}

func (l SurfaceLocation) Installed() bool {
	return l.Entry.Dir != "" && l.Entry.MarkdownID != ""
}

func (l SurfaceLocation) State() SurfaceState {
	switch {
	case len(l.Conflicts) != 0 || (len(l.Readback.Issues) != 0 && l.Limit == ""):
		return SurfaceAttention
	case l.Actual == p.Disabled:
		return SurfaceDisabled
	case l.Scope.Host == "":
		return SurfaceOriginal
	case !l.HasReader(l.Scope.Host):
		return SurfaceCandidate
	case l.Installed():
		return SurfaceInstalled
	default:
		return SurfaceAttention
	}
}

func (l SurfaceLocation) HasReader(host p.Host) bool {
	return slices.ContainsFunc(l.Readers, func(r p.Reach) bool { return r.Scope.Host == host && r.Candidate == nil })
}

func (l SurfaceLocation) BodyPaths() []string {
	paths := slices.Clone(l.RelatedPaths)
	if path := l.Path(); path != "" {
		paths = append(paths, filepath.Join(path, "SKILL.md"))
	}
	if l.Entry.Dir != "" {
		paths = append(paths, filepath.Join(string(l.Entry.Dir), "SKILL.md"))
	}
	if l.Anchor != "" {
		paths = append(paths, filepath.Join(string(l.Anchor), "SKILL.md"))
	}
	for _, alias := range l.Entry.Aliases {
		paths = append(paths, filepath.Join(alias, "SKILL.md"))
	}
	return paths
}

// Surface 先按行取完整位置，然后以完整路径关联索引。列表筛选不裁剪详情读者。
func Surface(inventory Inventory, row p.RowID) SurfaceReport {
	var report SurfaceReport
	targets := make(map[string]bool)
	physical := make(map[p.FileID]bool)
	if row != "" {
		for _, location := range inventory.Locations {
			if location.RowID == row && location.Entry.Dir != "" && location.Entry.DirectoryID != "" {
				physical[location.Entry.DirectoryID] = true
			}
		}
	}
	for _, location := range inventory.Locations {
		if location.RowID != row && !physical[location.Entry.DirectoryID] {
			continue
		}
		report.Locations = append(report.Locations, location)
		for _, path := range location.BodyPaths() {
			targets[path] = true
		}
	}
	for _, index := range inventory.Indexes {
		if targets[index.Path] {
			report.Indexes = append(report.Indexes, index)
		}
	}
	return report
}

func (inventory Inventory) Matches(skill p.Skill, filter SurfaceFilter) bool {
	if filter.Workspace != "" && filter.Workspace != skill.Workspace {
		return false
	}
	if filter.Source != "" {
		_, source := repository(skill)
		if !strings.EqualFold(filter.Source, source) && !strings.EqualFold(filter.Source, string(skill.ID.Source)) {
			return false
		}
	}
	if filter.Host == "" && filter.State == "" {
		return true
	}
	if filter.State == SurfaceOriginal && slices.ContainsFunc(inventory.Locations, func(l SurfaceLocation) bool {
		return l.RowID == skill.RowID && l.Scope.Host != "" && l.Installed()
	}) {
		return false
	}
	return slices.ContainsFunc(inventory.Locations, func(l SurfaceLocation) bool {
		return l.RowID == skill.RowID && (filter.Host == "" || l.Scope.Host == filter.Host) && l.matchesState(filter.State)
	})
}

func (l SurfaceLocation) matchesState(state SurfaceState) bool {
	switch state {
	case "":
		return true
	case SurfaceInstalled:
		return l.Actual != p.Disabled && l.Installed() && l.HasReader(l.Scope.Host)
	case SurfaceDisabled:
		return l.Actual == p.Disabled
	case SurfaceCandidate:
		return slices.ContainsFunc(l.Readers, func(r p.Reach) bool { return r.Scope.Host == l.Scope.Host && r.Candidate != nil })
	default:
		return l.State() == state
	}
}

// SurfaceConflicts 比较原生点名，不把同一个实物的别名误计为同名的第二份。
func SurfaceConflicts(locations []SurfaceLocation) {
	type invocation struct {
		host p.Host
		name string
	}
	groups := make(map[invocation][]int)
	for i, l := range locations {
		if !l.Installed() || l.Actual == p.Disabled || !l.HasReader(l.Scope.Host) {
			continue
		}
		name := strings.TrimSpace(l.Entry.InvocationName)
		if name == "" {
			name = filepath.Base(l.Entry.AsFound)
		}
		key := invocation{l.Scope.Host, strings.ToLower(name)}
		groups[key] = append(groups[key], i)
	}
	for _, group := range groups {
		for _, i := range group {
			l := &locations[i]
			for _, j := range group {
				other := locations[j]
				if other.Entry.DirectoryID == l.Entry.DirectoryID ||
					other.Scope.Workspace != l.Scope.Workspace && other.Scope.Workspace != "" && l.Scope.Workspace != "" {
					continue
				}
				reason := "另一份同名技能可共存。"
				if l.Scope.Host == p.Claude {
					reason = "同一范围有多份同名技能，点名目标有歧义。"
					if l.Scope.Workspace != other.Scope.Workspace {
						reason = "Claude Code 的个人同名入口可能遮蔽项目入口。"
					}
				}
				l.Conflicts = append(l.Conflicts, p.Issue{Path: other.Path(), Reason: reason})
			}
		}
	}
}
