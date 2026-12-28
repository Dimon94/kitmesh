package app

import (
	"cmp"
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

type surfaceRoute struct {
	workspace p.CanonicalPath
	path      string
}

func (a *App) inventory(ctx context.Context, scan Scan) readmodel.Inventory {
	projector := a.projector()
	var inventory readmodel.Inventory
	inventory.Issues = append(slices.Clone(scan.Issues), scan.Projects.Issues...)
	profiles := make(map[p.Host]p.Profile)
	indexes := make(map[p.Host]projection.IndexInventory)
	var records *p.Records
	if scan.Blocked == nil {
		records = &scan.Records
	}
	for _, status := range hostprofile.Inspect(a.locations) {
		host := status.Profile.Host
		index := projector.InspectIndexInventory(host, records)
		rule := projector.InspectDiscoveryRule(host)
		profiles[host], indexes[host] = status.Profile, index
		inventory.Hosts = append(inventory.Hosts, readmodel.SurfaceHost{Status: status, IndexInventory: index, Rule: rule})
		for _, table := range index.Tables {
			for _, row := range table.Rows {
				inventory.Indexes = append(inventory.Indexes, readmodel.SurfaceIndexRow{
					IndexRow: row, Host: host, Mode: table.Mode, Table: table.Path,
				})
			}
		}
	}

	entries := make(map[surfaceRoute]p.Entry)
	projectRows := make(map[surfaceRoute]p.RowID)
	rows := make(map[p.CanonicalPath]p.RowID)
	originals := make(map[p.CanonicalPath]p.Entry)
	for _, entry := range scan.entries {
		entries[surfaceRoute{entry.Workspace, entry.AsFound}] = entry
	}
	for _, skill := range scan.Catalog.Skills {
		if skill.Workspace == "" {
			rows[skill.Dir] = skill.RowID
			for _, checkout := range skill.Checkouts {
				dir := p.CanonicalPath(filepath.Join(string(checkout.Root), filepath.FromSlash(skill.ID.RelativeDir)))
				rows[dir] = skill.RowID
			}
		} else {
			projectRows[surfaceRoute{skill.Workspace, string(skill.Dir)}] = skill.RowID
		}
	}
	for _, row := range scan.Catalog.Unattributed {
		if row.Workspace != "" {
			projectRows[surfaceRoute{row.Workspace, string(row.Dir)}] = row.RowID
		}
	}
	for _, entry := range scan.entries {
		if entry.Original {
			originals[entry.Dir] = entry
			inventory.Locations = append(inventory.Locations, readmodel.SurfaceLocation{RowID: rows[entry.Dir], Entry: entry})
		} else if entry.Workspace != "" && len(entry.Hosts) == 0 {
			row := projectRows[surfaceRoute{entry.Workspace, string(entry.Dir)}]
			inventory.Locations = append(inventory.Locations, readmodel.SurfaceLocation{
				RowID: row, Entry: entry, Scope: p.SurfaceScope{Workspace: entry.Workspace},
			})
		}
	}
	anchors := make(map[p.SkillID]p.CanonicalPath)
	expectedPaths := make(map[p.CanonicalPath][]string)
	for _, managed := range scan.Records.Managed {
		anchor := p.CanonicalPath(filepath.Join(string(managed.CheckoutRoot), filepath.FromSlash(managed.ID.RelativeDir)))
		anchors[managed.ID] = anchor
		for _, host := range inventory.Hosts {
			expectedPaths[anchor] = append(expectedPaths[anchor], filepath.Join(host.Profile.Root, managed.DirectorySlug, "SKILL.md"))
		}
	}
	managedPaths := make(map[string]p.Claim)
	for _, claim := range scan.Records.Claims {
		if ctx.Err() != nil {
			return inventory
		}
		back := projector.InspectDistribution(claim.ID, claim.Host, scan.Records)
		path := back.Target.Path
		anchor := anchors[claim.ID]
		loc := readmodel.SurfaceLocation{
			RowID: rows[anchor], Scope: p.SurfaceScope{Host: claim.Host}, Anchor: anchor,
			Readback: back, Expected: claim.Level, RelatedPaths: expectedPaths[anchor],
		}
		bindPersonalIndex(&loc, indexes[claim.Host])
		if entry := entries[surfaceRoute{path: path}]; entry.Projection != nil &&
			entry.Projection.ID == claim.ID && entry.Projection.Host == claim.Host {
			loc.Entry = entry
			managedPaths[path] = claim
			loc.Readers = profiles[claim.Host].Readers(p.Installation{
				Root: entry.Root, AsFound: entry.AsFound, Dir: entry.Dir, Hosts: entry.Hosts,
			})
			loc.Command = profiles[claim.Host].NativeCommand(entry.InvocationName)
			loc.Resources = resourcePaths(entry.Dir)
		} else if entry.Dir != "" {
			loc.Conflicts = append(loc.Conflicts, p.Issue{Path: entry.AsFound, Reason: "此位置另有入口。请核对实际占位。"})
		}
		if back.Entry == p.Verified {
			loc.Actual = claim.Level
		}
		if loc.Entry.Dir == "" {
			if entry, found := originals[anchor]; found {
				loc.Entry.DirectoryID, loc.Entry.MarkdownID = entry.DirectoryID, entry.MarkdownID
				loc.Command = profiles[claim.Host].NativeCommand(entry.InvocationName)
			}
		}
		inventory.Locations = append(inventory.Locations, loc)
	}
	readInstallations(ctx, projector, &inventory, scan, entries, profiles, indexes, managedPaths)

	for _, original := range scan.Records.Originals {
		if _, found := originals[original.Path]; !found {
			inventory.Locations = append(inventory.Locations, readmodel.SurfaceLocation{
				Anchor: original.Path, Entry: p.Entry{AsFound: cmp.Or(original.AsFound, string(original.Path))},
				RelatedPaths: expectedPaths[original.Path],
				Conflicts:    []p.Issue{{Path: string(original.Path), Reason: "登记原件未能核实。请检查原件、链接和索引。"}},
			})
		}
	}
	readmodel.SurfaceConflicts(inventory.Locations)
	return inventory
}

func readInstallations(
	ctx context.Context, projector *projection.Projection, inventory *readmodel.Inventory, scan Scan,
	entries map[surfaceRoute]p.Entry, profiles map[p.Host]p.Profile, indexes map[p.Host]projection.IndexInventory, managed map[string]p.Claim,
) {
	claims := make(map[p.Host]map[p.CanonicalPath]p.ExposureLevel)
	for _, claim := range scan.Records.ProjectClaims {
		if claims[claim.Host] == nil {
			claims[claim.Host] = make(map[p.CanonicalPath]p.ExposureLevel)
		}
		claims[claim.Host][claim.Path] = claim.Level
	}
	for _, install := range scan.Catalog.Installations {
		if ctx.Err() != nil {
			return
		}
		entry := entries[surfaceRoute{install.Workspace, install.AsFound}]
		if entry.Dir == "" {
			continue
		}
		var readers []p.Reach
		for _, status := range inventory.Hosts {
			readers = append(readers, status.Profile.Readers(install)...)
		}
		resources := resourcePaths(entry.Dir)
		for _, host := range install.Hosts {
			if claim, exists := managed[entry.AsFound]; exists && claim.Host == host && entry.Workspace == "" {
				continue
			}
			scope := p.SurfaceScope{Host: host, Workspace: entry.Workspace}
			profile := profiles[host]
			loc := readmodel.SurfaceLocation{
				RowID: install.RowID, Entry: entry, Scope: scope, Readers: readers, Resources: resources,
			}
			if entry.Workspace != "" {
				provided := claims[host]
				loc.Expected = provided[entry.Dir]
				if slices.Contains(profile.ProjectSupport(scope, install).Levels, p.Direct) {
					loc.Actual, loc.Readback = projector.InspectProject(scope, entry)
					loc.ModeKnown = loc.Readback.Entry == p.Verified &&
						(loc.Readback.Index == p.NotApplicable || loc.Readback.Index == p.Verified)
					if loc.ModeKnown {
						loc.Mode = loc.Readback.Target.IndexMode
						if loc.Mode == p.IndexCatalog {
							loc.IndexEvidencePaths = []string{filepath.Join(loc.Readback.Target.IndexPath, "catalog.tsv")}
						}
					}
					loc.Command = profile.ProjectCommand(scope, install)
				} else {
					loc.Limit = profile.ProjectSupport(scope, install).Rejection(p.Direct)
				}
			} else {
				loc.Command = profile.NativeCommand(install.InvocationName)
				bindPersonalIndex(&loc, indexes[host])
			}
			inventory.Locations = append(inventory.Locations, loc)
		}
	}
	for _, claim := range scan.Records.ProjectClaims {
		if !slices.ContainsFunc(inventory.Locations, func(loc readmodel.SurfaceLocation) bool {
			return loc.Scope.Workspace != "" && loc.Scope.Host == claim.Host && loc.Entry.Dir == claim.Path
		}) {
			inventory.Locations = append(inventory.Locations, readmodel.SurfaceLocation{
				Scope: p.SurfaceScope{Host: claim.Host}, Anchor: claim.Path, Expected: claim.Level,
				Entry:     p.Entry{AsFound: string(claim.Path)},
				Conflicts: []p.Issue{{Path: string(claim.Path), Reason: "项目主张的实际工作区或入口未能核实。"}},
			})
		}
	}
}

func bindPersonalIndex(loc *readmodel.SurfaceLocation, index projection.IndexInventory) {
	loc.Mode = index.ActualMode
	loc.ModeKnown = loc.Mode != "" || index.State == p.IndexNotGenerated
	if loc.Mode == p.IndexCLITop5 && index.Command == p.Verified {
		loc.IndexEvidencePaths = []string{index.CommandPath}
	}
	if loc.Mode == p.IndexCatalog {
		for _, table := range index.Tables {
			if table.Mode == p.IndexCatalog && table.Issue == nil {
				loc.IndexEvidencePaths = []string{table.Path}
			}
		}
	}
}

func resourcePaths(dir p.CanonicalPath) []string {
	files, _ := os.ReadDir(string(dir))
	var paths []string
	for _, file := range files {
		if file.Name() != "SKILL.md" && file.Name() != ".git" && file.Name() != ".kitmesh-managed.json" {
			paths = append(paths, filepath.Join(string(dir), file.Name()))
		}
	}
	return paths
}

type SurfaceSelection struct {
	RowID         p.RowID
	Location      *readmodel.SurfaceLocation
	Session       *readmodel.SessionReport
	Request       *projection.RequestEvidence
	EvidenceError error
}

func (m SkillReadModel) Workspaces() []p.CanonicalPath {
	return slices.Sorted(maps.Keys(m.Catalog.Projects))
}

func (m SkillReadModel) Surface(row p.RowID) readmodel.SurfaceReport {
	return readmodel.Surface(m.Inventory, row)
}

func (a *App) FilterSurface(filter readmodel.SurfaceFilter) {
	m := a.model.Peek()
	filter.Source = strings.TrimSpace(filter.Source)
	if m.Loading || m.Reader != nil || m.Filter == filter {
		return
	}
	m.Filter, m.SurfaceView = filter, nil
	if filter.Workspace != "" {
		m.Scope = Projects
	}
	a.publish(m)
}

func (a *App) InspectSurface(scope p.SurfaceScope) {
	filter := a.model.Peek().Filter
	filter.SurfaceScope = scope
	a.FilterSurface(filter)
}

func (a *App) OpenSurface(row p.RowID) {
	m := a.model.Peek()
	if !m.Loading {
		m.SurfaceView = &SurfaceSelection{RowID: row}
		a.model.Set(m)
	}
}

func (a *App) CloseSurface() {
	m := a.model.Peek()
	if m.SurfaceView != nil {
		m.SurfaceView = nil
		a.model.Set(m)
	}
}

func (a *App) OpenSurfaceReview(row p.RowID, scope p.SurfaceScope, path string) {
	m := a.model.Peek()
	if m.Loading {
		return
	}
	for _, loc := range m.Surface(row).Locations {
		if loc.Scope == scope && path == loc.Path() {
			a.openSurfaceReview(m, row, loc)
			return
		}
	}
}

func (a *App) ReviewInstallation(target p.InstallTarget) {
	m := a.model.Peek()
	if m.Loading {
		return
	}
	for _, loc := range m.Inventory.Locations {
		if loc.Readback.Target.Claim.ID == target.Claim.ID && loc.Scope.Host == target.Claim.Host && loc.Path() == target.Path {
			a.openSurfaceReview(m, loc.RowID, loc)
			return
		}
	}
}

func (a *App) openSurfaceReview(m SkillReadModel, row p.RowID, loc readmodel.SurfaceLocation) {
	report := m.Inventory.ReviewSession(loc, readmodel.SessionRuntime{}, nil, a.now())
	m.SurfaceView = &SurfaceSelection{RowID: row, Location: &loc, Session: &report}
	a.model.Set(m)
}

func (a *App) CloseSurfaceReview() {
	if view := a.model.Peek().SurfaceView; view != nil {
		a.OpenSurface(view.RowID)
	}
}
