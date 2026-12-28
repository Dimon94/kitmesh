package identity

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.ReadEvidence = ReadEvidence

type magpieSource struct {
	Kind, Repo, Path string
}

type journalEntry struct {
	Phase                                             string
	OriginalSourcePath, RelocatedSourcePath           p.CanonicalPath
	ManagedSourceKey                                  p.SourceKey
	ManagedRelativePath, GithubRepository, GithubFile string
}

func readJSON[T any](file string, issues *[]p.Issue) T {
	var result T
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return result
	}
	if err == nil {
		err = json.Unmarshal(data, &result)
	}
	if err != nil {
		*issues = append(*issues, p.Issue{Path: file, Reason: "无法读取本地来源记录，请核对文件格式和权限后重新扫描。" + err.Error()})
		var empty T
		return empty
	}
	return result
}

type scannedPaths map[p.CanonicalPath]bool

func (dirs scannedPaths) match(recorded p.CanonicalPath) p.CanonicalPath {
	if dirs[recorded] {
		return recorded
	}
	for dir := range dirs {
		if pathmatch.Directory(string(recorded), string(dir)) {
			return dir
		}
	}
	return recorded
}

func readMagpieLibrary(home string, dirs scannedPaths, e *p.LocalEvidence) {
	root := filepath.Join(home, ".config", "magpie")
	type manifest struct {
		Skills []struct {
			Name, Bundle   string
			Source, Shared *magpieSource
			Agents         []string
			OffHere        bool
		}
	}
	library := readJSON[manifest](filepath.Join(root, "library.json"), &e.Issues)
	e.Associations = make(map[p.CanonicalPath]p.Upstream)
	for _, skill := range library.Skills {
		if !filepath.IsLocal(skill.Name) {
			continue
		}
		dir := filepath.Join(root, "library", "skills", skill.Name)
		slot := dirs.match(p.CanonicalPath(dir))
		source := skill.Source
		if source == nil {
			source = skill.Shared
		}
		if source != nil && source.Kind == "github" && validRepository(source.Repo) {
			e.Associations[slot] = p.Upstream{Repository: source.Repo, File: path.Join(source.Path, "SKILL.md")}
		}
		if skill.Name == "." || filepath.Base(skill.Name) != skill.Name || skill.Bundle != "" {
			continue
		}
		item := p.MagpieSkill{Name: skill.Name, LibraryPath: string(slot), Agents: skill.Agents, OffHere: skill.OffHere}
		if actual, err := filepath.EvalSymlinks(dir); err == nil {
			item.Original = dirs.match(p.CanonicalPath(actual))
		}
		e.Magpie = append(e.Magpie, item)
	}
}

// ReadMagpie 供仅入库确认重读名单和实际原件，不重复扫描宿主。
func ReadMagpie(home string) []p.MagpieSkill {
	var evidence p.LocalEvidence
	readMagpieLibrary(home, nil, &evidence)
	return evidence.Magpie
}

func IsMagpieOriginal(skills []p.MagpieSkill, dir p.CanonicalPath) bool {
	for _, skill := range skills {
		if skill.Original != "" && pathmatch.Directory(string(skill.Original), string(dir)) {
			return true
		}
	}
	return false
}

func magpieSlot(path string) (string, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

func readMagpie(home string, dirs scannedPaths, entries []p.Entry, e *p.LocalEvidence) {
	readMagpieLibrary(home, dirs, e)
	slots := make(map[string]int)
	for i, skill := range e.Magpie {
		slot, err := magpieSlot(skill.LibraryPath)
		if err != nil {
			continue
		}
		if _, duplicate := slots[slot]; duplicate {
			slots[slot] = -1
		} else {
			slots[slot] = i
		}
	}
	if len(slots) == 0 {
		return
	}
	e.MagpieLinks = make(map[string]int)
	for _, entry := range entries {
		if entry.LinkTarget == "" || entry.Projection != nil || len(entry.Hosts) == 0 {
			continue
		}
		// 扫描项可能沿用父目录的链接目标。只读取入口本身的链接。
		target, err := os.Readlink(entry.AsFound)
		if err != nil {
			continue
		}
		if !filepath.IsAbs(target) {
			parent, err := filepath.EvalSymlinks(filepath.Dir(entry.AsFound))
			if err != nil {
				continue
			}
			target = filepath.Join(parent, target)
		}
		target, err = magpieSlot(target)
		if err != nil {
			continue
		}
		index, found := slots[target]
		if !found && pathmatch.Directory(target, string(entry.Dir)) {
			index, found = slots[string(entry.Dir)]
		}
		if found && index >= 0 && pathmatch.Directory(string(e.Magpie[index].Original), string(entry.Dir)) {
			e.MagpieLinks[entry.AsFound] = index
		}
	}
}

func validRepository(name string) bool {
	owner, repo, ok := strings.Cut(name, "/")
	return ok && owner != "" && repo != "" && !strings.Contains(repo, "/") && !strings.ContainsAny(name, ":\\ \t\n")
}

// ReadEvidence 只读取登记副本的正文。进度和旧库里的路径只用于关联，不能扩大读取范围。
func ReadEvidence(locations p.Locations, scan p.ScanResult, records p.Records) p.LocalEvidence {
	return ReadEvidenceContext(context.Background(), locations, scan, records)
}

func ReadEvidenceContext(ctx context.Context, locations p.Locations, scan p.ScanResult, records p.Records) p.LocalEvidence {
	app := filepath.Join(locations.ConfigDir, "com.dimon.kitmesh")
	e := p.LocalEvidence{History: make(map[p.CanonicalPath][]p.Upstream)}
	journal := readJSON[struct{ Skills []journalEntry }](filepath.Join(app, "magpie-takeover-journal.json"), &e.Issues)
	roots := make(map[p.CanonicalPath]p.SourceKey)
	for _, tree := range scan.Worktrees {
		roots[tree.Root] = sourceKey(tree)
	}
	dirs := make(scannedPaths, len(scan.Entries))
	originals := make(map[p.CanonicalPath]p.SkillID)
	for _, entry := range scan.Entries {
		dirs[entry.Dir] = true
		if entry.Original {
			originals[entry.Dir] = skillID(entry, roots)
		}
	}
	readMagpie(locations.Home, dirs, scan.Entries, &e)
	copies := make(map[p.CanonicalPath]bool)
	for _, item := range journal.Skills {
		copyDir, original := item.RelocatedSourcePath, item.OriginalSourcePath
		if item.Phase != "completed" || copyDir == "" || original == "" {
			continue
		}
		id := p.SkillID{Source: item.ManagedSourceKey, RelativeDir: item.ManagedRelativePath}
		if id.Source == "" {
			id.Source = p.SourceKey(copyDir)
		}
		copyDir, original = dirs.match(copyDir), dirs.match(original)
		e.Completed = append(e.Completed, p.Takeover{Original: original, Copy: copyDir, ID: id})
		if originals[copyDir] != id {
			continue
		}
		copies[copyDir] = true
		link := e.Associations[original]
		if item.GithubRepository != "" {
			link = p.Upstream{Repository: item.GithubRepository, File: item.GithubFile}
		}
		if validRepository(link.Repository) && link.File != "" {
			e.Associations[copyDir] = link
		}
	}
	for _, m := range records.Managed {
		dir := dirs.match(m.CheckoutRoot)
		if m.ID.Source != p.SourceKey(m.CheckoutRoot) || m.ID.RelativeDir != "" || originals[dir] != m.ID {
			continue
		}
		if m.Upstream != nil {
			e.Associations[dir] = *m.Upstream
		}
		if filepath.Dir(string(m.CheckoutRoot)) == filepath.Join(app, "TakeoverSources") {
			copies[dir] = true
		}
	}
	bodies := make(map[p.CanonicalPath]string)
	for _, entry := range scan.Entries {
		if !entry.Original || !copies[entry.Dir] {
			continue
		}
		dir := string(entry.Dir)
		hash, err := blobID(dir)
		if err != nil {
			e.Issues = append(e.Issues, p.Issue{Path: filepath.Join(dir, "SKILL.md"), Reason: err.Error()})
			continue
		}
		bodies[entry.Dir] = hash
	}
	if len(bodies) > 0 {
		readHistory(ctx, filepath.Join(app, "GitHubHistory"), scan.Worktrees, bodies, &e)
	}
	return e
}
