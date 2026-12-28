package projection

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

const isolatedPolicy = "policy:\n  allow_implicit_invocation: false\n"

type entryDisk struct {
	info  os.FileInfo
	link  string
	files map[string]indexFile
}

func readEntryDisk(path string) (entryDisk, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return entryDisk{}, nil
	}
	disk := entryDisk{info: info}
	if err != nil {
		return disk, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		disk.link, err = os.Readlink(path)
		return disk, err
	}
	if !info.IsDir() {
		return disk, blocked(path, "专属入口已被占用。请保留实物并处理占位。")
	}
	disk.files = make(map[string]indexFile)
	err = disk.readMembers(path, "")
	return disk, err
}

func (d entryDisk) readMembers(path, subdir string) error {
	members, err := os.ReadDir(filepath.Join(path, subdir))
	if err != nil {
		return err
	}
	for _, member := range members {
		name := filepath.Join(subdir, member.Name())
		full := filepath.Join(path, name)
		info, err := member.Info()
		if err != nil {
			return err
		}
		file := indexFile{info: info}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			file.link, err = os.Readlink(full)
		case name == "agents" && info.IsDir():
			err = d.readMembers(path, name)
		case info.Mode().IsRegular() && (name == markerName || name == "SKILL.md" || name == filepath.Join("agents", "openai.yaml")):
			file.data, err = readRegular(full)
		default:
			return blocked(full, "入口含非受管文件。请保留现有内容并核对归属。")
		}
		if err != nil {
			return err
		}
		d.files[name] = file
	}
	return nil
}

func (d entryDisk) equal(other entryDisk) bool {
	return sameIndexFile(d.info, other.info) && d.link == other.link &&
		maps.EqualFunc(d.files, other.files, func(a, b indexFile) bool {
			return sameIndexFile(a.info, b.info) && a.link == b.link && bytes.Equal(a.data, b.data)
		})
}

func (d entryDisk) verify(t p.InstallTarget, previous entryFiles, claimed, refresh bool) error {
	markerPath := filepath.Join(t.Path, markerName)
	m, err := decodeMarker(markerPath, d.files[markerName].data)
	if !claimed || err != nil || !m.matches(t) {
		return blocked(markerPath, "无法核实入口的接管关系、宿主、身份或物理原件。请保留实物并核对归属。")
	}
	body := d.files["SKILL.md"].data
	if m.BodyHash == "" {
		if refresh || !bytes.Equal(body, previous.files[1].data) {
			return blocked(markerPath, "缺少可信正文摘要。请核对受管正文后重新确认。")
		}
	} else if body == nil || bodyHash(body) != m.BodyHash {
		return blocked(filepath.Join(t.Path, "SKILL.md"), "受管正文缺失或已修改。请保留当前实物并重新核对。")
	}
	policy := filepath.Join("agents", "openai.yaml")
	for _, name := range slices.Sorted(maps.Keys(d.files)) {
		file := d.files[name]
		switch name {
		case markerName, "SKILL.md", "agents":
			if file.link == "" {
				continue
			}
		case policy:
			if string(file.data) == isolatedPolicy {
				continue
			}
		default:
			if file.link == filepath.Join(string(t.Original.Path), name) {
				continue
			}
		}
		return blocked(filepath.Join(t.Path, name), "资源或策略与受管入口不符。请保留实物并核对来源。")
	}
	return nil
}

func (d entryDisk) readback(t p.InstallTarget, desired entryFiles) error {
	if d.info == nil || d.link != "" {
		return blocked(t.Path, "缺少已核实的专属受管目录。请重查实际入口。")
	}
	if err := d.verify(t, desired, true, false); err != nil {
		return err
	}
	files := maps.Clone(d.files)
	delete(files, markerName)
	if !(entryDisk{files: files}).matchesCreated(t, desired) {
		return blocked(t.Path, "入口包含需要重新确认的资源或正文。请核对受管内容。")
	}
	for _, file := range desired.files[1:] {
		name, _ := filepath.Rel(t.Path, file.path)
		if _, found := d.files[name]; !found {
			return blocked(file.path, "受管入口缺少已确认产物。请恢复该位置后重新确认。")
		}
	}
	return nil
}

func (d entryDisk) install(t p.InstallTarget, desired entryFiles) error {
	if d.info == nil || d.link != "" {
		return installEntry(t.Path, desired.files)
	}
	wanted := make(map[string]bool, len(desired.files))
	for _, file := range desired.files {
		name, _ := filepath.Rel(t.Path, file.path)
		wanted[name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(d.files)) {
		if name != "agents" && !wanted[name] {
			if err := os.Remove(filepath.Join(t.Path, name)); err != nil {
				return err
			}
		}
	}
	for _, file := range desired.files[1:] {
		if err := d.put(t.Path, file); err != nil {
			return err
		}
	}
	if !slices.ContainsFunc(desired.files, func(a artifact) bool { return filepath.Dir(a.path) == filepath.Join(t.Path, "agents") }) &&
		d.files["agents"].info != nil {
		if err := os.Remove(filepath.Join(t.Path, "agents")); err != nil {
			return err
		}
	}
	return d.put(t.Path, desired.files[0])
}

func (d entryDisk) put(root string, file artifact) error {
	name, _ := filepath.Rel(root, file.path)
	old, exists := d.files[name]
	if !exists {
		if err := os.MkdirAll(filepath.Dir(file.path), 0o755); err != nil {
			return err
		}
		return writeArtifact(file)
	}
	if old.link == file.link && (file.link != "" || bytes.Equal(old.data, file.data)) {
		return nil
	}
	return extendIndex(file.path, old.data, file.data)
}

func (d entryDisk) remove(path string) error {
	for _, name := range slices.Backward(slices.Sorted(maps.Keys(d.files))) {
		if err := os.Remove(filepath.Join(path, name)); err != nil {
			return err
		}
	}
	return os.Remove(path)
}

func (d entryDisk) matchesCreated(t p.InstallTarget, desired entryFiles) bool {
	if d.link != "" {
		return false
	}
	for name, actual := range d.files {
		if name == "agents" {
			continue
		}
		if !slices.ContainsFunc(desired.files, func(file artifact) bool {
			return file.path == filepath.Join(t.Path, name) && file.link == actual.link && bytes.Equal(file.data, actual.data)
		}) {
			return false
		}
	}
	return true
}

func (s *Projection) verifyOldLink(t p.InstallTarget, source p.Entry, link string) error {
	resolved, err := filepath.EvalSymlinks(t.Path)
	raw := link
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(filepath.Dir(t.Path), raw)
	}
	if err != nil || s.magpie(p.CanonicalPath(raw)) || !pathmatch.Directory(resolved, string(source.Dir)) {
		return blocked(t.Path, "旧入口与已选物理原件不符。请保留现有链接并核对来源。")
	}
	return nil
}

type entryReplacement struct {
	saved   string
	written entryDisk
}

func (s *Projection) applyEntry(t p.InstallTarget, change entryChange, index surfaceIndex) (entryReplacement, error) {
	var replacement entryReplacement
	if change.before.link != "" {
		if t.Claim.Level == p.Indexed {
			if index.err != nil {
				return entryReplacement{}, index.err
			}
			if index.plan.rule.err != nil {
				return entryReplacement{}, index.plan.rule.err
			}
			if candidate := index.plan.selected[filepath.Join(t.Path, "SKILL.md")]; candidate.err != nil {
				return entryReplacement{}, candidate.err
			}
		}
		dir, err := os.MkdirTemp(filepath.Dir(t.Path), ".kitmesh-replace-")
		if err != nil {
			return entryReplacement{}, err
		}
		replacement.saved = filepath.Join(dir, "entrance")
		if err := os.Rename(t.Path, replacement.saved); err != nil {
			_ = os.Remove(dir)
			return entryReplacement{}, err
		}
	}
	err := change.before.install(t, change.after)
	if err == nil {
		replacement.written, err = readEntryDisk(t.Path)
		if err == nil {
			err = replacement.written.readback(t, change.after)
		}
	}
	if replacement.saved != "" {
		if err != nil {
			r := readback(t)
			finishReplacement(&r, replacement, change.after)
			if len(r.Issues) != 0 {
				return entryReplacement{}, issueError(r.Issues[0])
			}
		}
	}
	return replacement, err
}

func finishReplacement(r *p.Readback, replacement entryReplacement, desired entryFiles) {
	t, saved := r.Target, replacement.saved
	if r.Entry == p.Verified && (r.Index == p.Verified || r.Index == p.NotApplicable) &&
		(r.Rule == p.Verified || r.Rule == p.NotApplicable) {
		if err := os.Remove(saved); err != nil {
			fail(r, &r.Entry, saved, err)
			return
		}
	} else {
		disk, err := readEntryDisk(t.Path)
		if err == nil && disk.info != nil {
			if !disk.matchesCreated(t, desired) || replacement.written.info != nil && !disk.equal(replacement.written) {
				err = changedEntry(t.Path)
			} else {
				err = disk.remove(t.Path)
			}
		}
		if err == nil {
			err = os.Rename(saved, t.Path)
		}
		if err != nil {
			fail(r, &r.Entry, saved, err)
			return
		}
		r.Entry = p.VerificationFailed
		if r.Index == p.Verified && t.Claim.Level == p.Indexed {
			fail(r, &r.Index, t.IndexPath, blocked(t.IndexPath, "旧入口已保留，索引行的受管入口尚未完成。请核对规则与索引后重新选择。"))
		}
	}
	if err := os.Remove(filepath.Dir(saved)); err != nil {
		fail(r, &r.Entry, saved, err)
	}
}
