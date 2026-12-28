package projection

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func (s *Projection) prepareRegistryOnly(plan *surfacePlan, m p.ManagedSkill, original p.Original, scan p.ScanResult) error {
	if err := s.verifyRegistryOnly(m, original, plan.records, plan.catalog, scan); err != nil {
		return err
	}
	scope := plan.impact.Exit
	scope.RegistryOnly = new(original)
	for _, claim := range plan.records.Claims {
		if claim.ID == m.ID {
			t, _ := s.recordTarget(plan.records, m, claim)
			scope.Targets = append(scope.Targets, t)
		}
	}
	for _, root := range discovery.Roots(s.locations.Home) {
		if len(root.Hosts) == 1 {
			host := root.Hosts[0]
			scope.Absent = append(scope.Absent, exitArtifact(host, p.ExitEntry, filepath.Join(root.Path, m.DirectorySlug), ""))
		}
		for _, problem := range scan.Issues {
			if problem.Path != root.Path && inside(root.Path, problem.Path) && lostLink(problem.Path, original.Path) {
				info, err := os.Lstat(problem.Path)
				if err != nil {
					return err
				}
				plan.exit.preserved[problem.Path] = info
				for _, host := range root.Hosts {
					scope.Preserve = appendArtifact(scope.Preserve, exitArtifact(host, p.ExitEntry, problem.Path, string(original.Path)))
				}
			}
		}
	}
	return nil
}

func (s *Projection) verifyRegistryOnly(m p.ManagedSkill, original p.Original, records p.Records, catalog p.Catalog, scan p.ScanResult) error {
	missing := blocked(string(original.Path), "失联原件尚未证明全停且无待撤产物、歧义或交接。请核对登记和各宿主入口。")
	if records.SchemaVersion != 3 || original.Path != originalPath(m) || len(m.SharedLinks) != 0 || !safeSlug(m.DirectorySlug) ||
		!filepath.IsAbs(string(original.Path)) {
		return missing
	}
	if m.Handoff != nil {
		if m.Handoff.StoppedAt.IsZero() {
			return missing
		}
		if _, err := os.Lstat(m.Handoff.EntryPath); !errors.Is(err, os.ErrNotExist) {
			return blocked(m.Handoff.EntryPath, "外部交接入口仍在或不可核实。请先核对分发状态。")
		}
	}
	if _, err := os.Lstat(string(original.Path)); !errors.Is(err, os.ErrNotExist) {
		return missing
	}
	for dir := filepath.Dir(string(original.Path)); filepath.Dir(dir) != dir; dir = filepath.Dir(dir) {
		if exists, err := directory(dir); err != nil {
			return err
		} else if exists {
			actual, err := filepath.EvalSymlinks(dir)
			if err != nil || actual != dir {
				return missing
			}
			break
		}
	}
	if original.AsFound != "" && original.AsFound != string(original.Path) {
		if _, err := os.Lstat(original.AsFound); !errors.Is(err, os.ErrNotExist) {
			return missing
		}
	}
	anchors, claims := 0, 0
	for _, o := range records.Originals {
		if o.Path == original.Path || original.Anchor != nil && reflect.DeepEqual(o.Anchor, original.Anchor) {
			anchors++
			if !reflect.DeepEqual(o, original) {
				return missing
			}
		}
	}
	for _, claim := range records.Claims {
		if claim.ID == m.ID {
			if claim.Level != p.Disabled {
				return missing
			}
			claims++
		}
	}
	if anchors != 1 || claims == 0 || slices.ContainsFunc(catalog.Checkouts, func(candidate p.Checkout) bool {
		return candidate.Source == m.ID.Source && candidate.Root != m.CheckoutRoot
	}) {
		return missing
	}
	for _, root := range discovery.Roots(s.locations.Home) {
		if len(root.Hosts) == 1 {
			if err := s.checkExitResidue(m, root.Hosts[0], records, scan, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Projection) checkExitResidue(m p.ManagedSkill, host p.Host, records p.Records, scan p.ScanResult, missing bool) error {
	profile := hostprofile.ProfileFor(s.locations.Home, host)
	if err := s.checkPersonalParents(filepath.Join(profile.Root, "SKILL.md")); err != nil {
		return err
	}
	path := filepath.Join(profile.Root, m.DirectorySlug)
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if missing || err != nil || !slices.ContainsFunc(scan.Entries, func(e p.Entry) bool {
			return e.AsFound == path && (e.Projection == nil || e.Projection.ID != m.ID)
		}) {
			return blocked(path, "此位置仍有待核实入口。请核对归属后重新选择。")
		}
	}
	related := map[string]bool{filepath.Join(string(originalPath(m)), "SKILL.md"): true}
	for _, root := range discovery.Roots(s.locations.Home) {
		if len(root.Hosts) == 1 {
			related[filepath.Join(root.Path, m.DirectorySlug, "SKILL.md")] = true
		}
	}
	for _, entry := range scan.Entries {
		if (missing || entry.Root == profile.Root) &&
			(entry.Projection != nil && entry.Projection.ID == m.ID || missing && entry.Dir == originalPath(m)) {
			return blocked(entry.AsFound, "仍有相关入口。请核对实际驻留位置后重新选择。")
		}
	}
	for _, problem := range scan.Issues {
		if missing && lostLink(problem.Path, originalPath(m)) {
			continue
		}
		if inside(profile.Root, problem.Path) ||
			missing && slices.ContainsFunc(profile.SharedRoots, func(root p.PersonalRoot) bool { return inside(root.Path, problem.Path) }) {
			return issueError(problem)
		}
	}

	mode := exitMode(records, host)
	disk, err := s.readPersonalIndex(host, mode)
	if err != nil {
		return err
	}
	expected, err := s.indexedTargets(host, records, mode)
	if err != nil {
		return err
	}
	rows := 0
	for _, mode := range []p.IndexMode{p.IndexCatalog, p.IndexCLITop5} {
		name, _ := dataFiles(mode)
		f, found := disk.files[name]
		if !found {
			continue
		}
		table := indexDisk{file: filepath.Join(disk.path, name), data: f.data, rows: make(map[string]indexRow)}
		if err := decodeRows(&table, mode); err != nil {
			return err
		}
		if mode == disk.mode {
			rows = len(table.rows)
		}
		for _, row := range table.rows {
			if related[row.Path] {
				return blocked(row.Path, "索引仍引用此原件或受管入口。请核对两种表后重新选择。")
			}
			t, known := expected[row.Path]
			if !known {
				return blocked(row.Path, "索引行归属未知。请保留整表并核对实际入口。")
			}
			if err := attributable(row, t); err != nil {
				return err
			}
		}
	}
	if disk.info != nil && disk.table.data == nil {
		return blocked(disk.path, "索引表缺失，无法确认没有残留行。请核对后重新选择。")
	}
	if profile.RulePath != "" {
		t := choice(p.Claim{Host: host, Level: p.Indexed}, p.Original{}, "", "", profile, mode)
		rule := s.previewRule(t)
		if rule.err != nil {
			return rule.err
		}
		if rule.segment != nil && (rows == 0 || rows != len(expected) || s.InspectExpectedIndex(host, records).State != p.IndexReady) {
			return blocked(rule.path, "个人指引仍在，且无法核实其剩余消费者。请核对后重新选择。")
		}
	}
	return nil
}

func (s *Projection) checkUnclaimed(m p.ManagedSkill, targets []p.InstallTarget, records p.Records, scan p.ScanResult) error {
	for _, root := range discovery.Roots(s.locations.Home) {
		if len(root.Hosts) != 1 {
			continue
		}
		host := root.Hosts[0]
		if slices.ContainsFunc(targets, func(t p.InstallTarget) bool { return t.Claim.ID == m.ID && t.Claim.Host == host }) {
			continue
		}
		if err := s.checkExitResidue(m, host, records, scan, false); err != nil {
			return err
		}
	}
	return nil
}

func exitMode(records p.Records, host p.Host) p.IndexMode {
	mode := records.IndexModes[host]
	if mode == "" {
		return catalogMode
	}
	return mode
}

func lostLink(path string, original p.CanonicalPath) bool {
	link, err := os.Readlink(path)
	if err != nil {
		return false
	}
	if !filepath.IsAbs(link) {
		link = filepath.Join(filepath.Dir(path), link)
	}
	return filepath.Clean(link) == string(original)
}
