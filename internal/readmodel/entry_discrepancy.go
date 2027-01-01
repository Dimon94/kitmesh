package readmodel

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
)

type EntryDifference uint8

const (
	OldLinkReadable EntryDifference = iota + 1
	SharedEntryReadable
	IndexRowMissing
	EntryMissing
	BrokenSymlink
	Unreadable
	ContentMismatch
)

type EntryDiscrepancy struct {
	Kind  EntryDifference
	Host  p.Host
	Path  string
	Level p.ExposureLevel
}

// EntryDiscrepancies 只比较同一轮登记与个人扫描。按受管检出定位原件，不用同名技能或项目入口推断读者。
func EntryDiscrepancies(home string, records p.Records, entries []p.Entry) map[p.SkillID][]EntryDiscrepancy {
	out := map[p.SkillID][]EntryDiscrepancy{}
	if len(records.Managed) == 0 {
		return out
	}
	originals := map[p.CanonicalPath]p.Entry{}
	readers := map[p.CanonicalPath][]p.Entry{}
	for _, e := range entries {
		if e.Workspace != "" {
			continue
		}
		if e.Original {
			originals[e.Dir] = e
		} else if e.LinkTarget != "" || len(e.Hosts) > 1 {
			readers[e.Dir] = append(readers[e.Dir], e)
		}
	}
	levels := map[p.SkillID]map[p.Host]p.ExposureLevel{}
	for _, c := range records.Claims {
		if levels[c.ID] == nil {
			levels[c.ID] = map[p.Host]p.ExposureLevel{}
		}
		levels[c.ID][c.Host] = c.Level
	}
	routes := hostprofile.Routes(home)
	type table struct {
		path string
		rows map[string]bool
	}
	indexes := map[p.Host]table{}
	for _, m := range records.Managed {
		dir := p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir)))
		for _, e := range readers[dir] {
			for _, h := range e.Hosts {
				level := levels[m.ID][h]
				kind := OldLinkReadable
				if len(e.Hosts) > 1 {
					if level != p.Disabled {
						continue
					}
					kind = SharedEntryReadable
				} else if level != p.Unselected && level != p.Disabled {
					continue
				}
				out[m.ID] = append(out[m.ID], EntryDiscrepancy{kind, h, e.AsFound, level})
			}
		}
		for _, route := range routes {
			h := route.Host
			level := levels[m.ID][h]
			if level == p.Disabled || level == p.Unselected {
				continue
			}
			t := p.InstallTarget{Claim: p.Claim{ID: m.ID, Host: h, Level: level}, Root: m.CheckoutRoot, Path: filepath.Join(route.Root, m.DirectorySlug)}
			if kind, path := entryDifference(t, originals[dir]); kind != 0 {
				out[m.ID] = append(out[m.ID], EntryDiscrepancy{kind, h, path, level})
			}
			if level != p.Indexed {
				continue
			}
			index, ok := indexes[h]
			if !ok {
				path, rows, err := projection.IndexPaths(route.Root, records.IndexModes[h])
				if err == nil {
					index = table{path, rows}
				}
				indexes[h] = index
			}
			if index.rows != nil && !index.rows[filepath.Join(t.Path, "SKILL.md")] {
				out[m.ID] = append(out[m.ID], EntryDiscrepancy{IndexRowMissing, h, index.path, level})
			}
		}
	}
	return out
}

func entryDifference(t p.InstallTarget, original p.Entry) (EntryDifference, string) {
	body := filepath.Join(t.Path, "SKILL.md")
	if _, err := os.Stat(body); err != nil {
		// 子路径不存在也可能是祖先链接悬空。只在链接本身存在且目标不存在时报告断链。
		for path := body; path != filepath.Dir(path); path = filepath.Dir(path) {
			info, lookup := os.Lstat(path)
			if errors.Is(lookup, os.ErrNotExist) || errors.Is(lookup, os.ErrPermission) {
				continue
			}
			if lookup == nil && info.Mode().IsRegular() && path != body {
				return ContentMismatch, t.Path
			}
			if lookup == nil && info.Mode()&os.ModeSymlink != 0 {
				if _, targetErr := os.Stat(path); errors.Is(targetErr, os.ErrNotExist) {
					return BrokenSymlink, path
				}
			}
			if errors.Is(err, os.ErrNotExist) {
				return EntryMissing, t.Path
			}
			return Unreadable, path
		}
	}
	if original.Dir == "" {
		return 0, ""
	}
	matches, err := projection.MatchEntry(t, original)
	if err != nil {
		var disk *os.PathError
		if errors.As(err, &disk) {
			return Unreadable, disk.Path
		}
		return Unreadable, t.Path
	}
	if !matches {
		return ContentMismatch, t.Path
	}
	return 0, ""
}
