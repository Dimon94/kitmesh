package projection

import (
	"cmp"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type readerFact struct {
	entry p.Entry
	info  os.FileInfo
}

func sameReaderFacts(a, b []readerFact) bool {
	return slices.EqualFunc(a, b, func(x, y readerFact) bool {
		return reflect.DeepEqual(x.entry, y.entry) && sameIndexFile(x.info, y.info)
	})
}

func (s *Projection) surfaceReaders(t p.InstallTarget, name string, scan p.ScanResult, catalog p.Catalog) ([]p.Installation, []readerFact, error) {
	matches := func(asFound string, dir p.CanonicalPath, named string, row p.RowID) bool {
		return dir == t.Original.Path || dir == p.CanonicalPath(t.Path) || row != "" && row == t.RowID ||
			name != "" && strings.EqualFold(named, name) || strings.EqualFold(filepath.Base(asFound), filepath.Base(t.Path))
	}
	var preserved []p.Installation
	var readers []readerFact
	for _, entry := range scan.Entries {
		if entry.AsFound == t.Path || !matches(entry.AsFound, entry.Dir, entry.Name, "") {
			continue
		}
		if s.magpie(entry.Dir) && entry.Dir == t.Original.Path {
			return nil, nil, blocked(entry.AsFound, "此入口由 Magpie 分发。请从交接入口处理。")
		}
		if entry.Dir == p.CanonicalPath(t.Path) || linksThrough(entry.AsFound, t.Path, entry.LinkTarget) {
			return nil, nil, blocked(entry.AsFound, "其他读者依赖此入口。请分离其入口后重新选择。")
		}
		preserved = append(preserved, p.Installation{Root: entry.Root, AsFound: entry.AsFound, Dir: entry.Dir,
			Name: entry.Name, InvocationName: entry.InvocationName, Hosts: entry.Hosts})
		info, err := os.Lstat(entry.AsFound)
		if err != nil {
			return nil, nil, err
		}
		if entry.Projection != nil {
			doc, err := discovery.ReadScannedText(entry.Dir, entry.DirectoryID, "SKILL.md")
			if err != nil {
				return nil, nil, err
			}
			entry.Fingerprint = bodyHash([]byte(doc.Text))
		}
		readers = append(readers, readerFact{entry, info})
	}
	for _, entry := range catalog.Installations {
		if entry.AsFound == t.Path && (entry.Workspace != "" || slices.ContainsFunc(entry.Hosts, func(host p.Host) bool {
			return host != t.Claim.Host
		})) {
			return nil, nil, blocked(t.Path, "此入口有其他读者。请保留独立入口并重新选择。")
		}
		if entry.Workspace != "" && matches(entry.AsFound, entry.Dir, entry.Name, entry.RowID) {
			info, err := os.Lstat(entry.AsFound)
			if err != nil {
				return nil, nil, err
			}
			if entry.Dir == p.CanonicalPath(t.Path) {
				return nil, nil, blocked(entry.AsFound, "项目入口依赖此入口。请分离其入口后重新选择。")
			}
			preserved = append(preserved, entry)
			readers = append(readers, readerFact{entry: p.Entry{AsFound: entry.AsFound, Dir: entry.Dir, Workspace: entry.Workspace, Hosts: entry.Hosts}, info: info})
		}
	}
	profile := hostprofile.ProfileFor(s.locations.Home, t.Claim.Host)
	for _, problem := range scan.Issues {
		if inside(t.Path, problem.Path) {
			continue
		}
		for _, root := range append([]p.PersonalRoot{{Path: profile.Root}}, profile.SharedRoots...) {
			if problem.Path == root.Path || inside(filepath.Join(root.Path, filepath.Base(t.Path)), problem.Path) {
				return nil, nil, issueError(problem)
			}
		}
	}
	slices.SortFunc(preserved, func(a, b p.Installation) int { return cmp.Compare(a.AsFound, b.AsFound) })
	slices.SortFunc(readers, func(a, b readerFact) int { return cmp.Compare(a.entry.AsFound, b.entry.AsFound) })
	return preserved, readers, nil
}

func linksThrough(path, target, link string) bool {
	seen := make(map[string]bool)
	for link != "" {
		if !filepath.IsAbs(link) {
			link = filepath.Join(filepath.Dir(path), link)
		}
		path = filepath.Clean(link)
		if seen[path] {
			return false
		}
		seen[path] = true
		if path == target {
			return true
		}
		link, _ = os.Readlink(path)
	}
	return false
}
