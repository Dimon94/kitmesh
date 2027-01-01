package projection

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// UpdateExisting 只刷新既有入口。缺件、停用和未授权的索引行保持原状。
const UpdateExisting p.Operation = "update-existing"

func (x *exposureRun) previewUpdate(set p.SelectionSet, catalog p.Catalog, records p.Records) p.Impact {
	out := p.Impact{Operation: UpdateExisting}
	for _, item := range set.Items {
		t, err := x.updateTarget(item, catalog, records)
		if err != nil {
			out.Skipped = append(out.Skipped, p.Skip{Location: item.Location, Host: item.Host, Issue: issue(t.Path, err)})
			continue
		}
		out.Targets = append(out.Targets, t)
	}
	return out
}

func (x *exposureRun) updateTarget(item p.Selection, catalog p.Catalog, records p.Records) (p.InstallTarget, error) {
	m, ok := managed(records, item.ID)
	claim, has := claimFor(records, item.ID, item.Host)
	o, found := originalIn(records, m)
	profile, available := x.profiles[item.Host]
	var t p.InstallTarget
	if !ok || m.CheckoutRoot != item.Location.Root || !has {
		return t, blocked("", "无法核实入口，保留原状。")
	}
	if claim.Level == p.Disabled || !found || !available {
		path := filepath.Join(x.s.hostRoot(item.Host), m.DirectorySlug)
		if claim.Level == p.Disabled {
			if !slices.ContainsFunc(x.scan.Entries, func(e p.Entry) bool { return e.AsFound == path }) {
				path = ""
			}
			return t, blocked(path, "已停用。")
		}
		return t, blocked(path, "无法核实入口，保留原状。")
	}
	t = choice(claim, o, m.CheckoutRoot, m.DirectorySlug, profile, records.IndexModes[item.Host])
	entry, err := x.origins.entry(o, t.Root, item.ID)
	if err != nil {
		return t, err
	}
	if t.Preserved, err = entrances(t, entry.Name, x.profiles, x.scan, catalog, true); err != nil {
		return t, err
	}
	files, err := filesFor(t, entry)
	if err != nil {
		return t, err
	}
	if err = entryReadback(t, files); err != nil {
		return t, err
	}
	t.Work.EntryFiles = entryPlan{write: files.files}.paths()
	t.Work.EntryDigest, err = existingDigest(t)
	if err == nil && claim.Level == p.Indexed {
		x.s.previewIndex(&t, rowFor(t, entry), records)
	}
	return t, err
}

// 只绑定宿主文件和链接本身。原件内容会随快进或副本换入而变化。
func existingDigest(t p.InstallTarget) (string, error) {
	disk, err := existingEntry(t)
	return disk.digest(), err
}

func existingEntry(t p.InstallTarget) (entryPlan, error) {
	disk, err := entryDirectories(t.Path)
	if err != nil {
		return disk, err
	}
	if disk.directory == "" {
		return disk, blocked(t.Path, "入口缺失或已改指，保留原状。")
	}
	for _, path := range t.Work.EntryFiles {
		a := artifact{path: path}
		var err error
		if info, e := os.Lstat(path); e != nil {
			return disk, e
		} else if info.Mode()&os.ModeSymlink != 0 {
			a.link, err = os.Readlink(path)
		} else {
			a.data, err = readRegular(path)
		}
		if err != nil {
			return disk, err
		}
		disk.write = append(disk.write, a)
	}
	return disk, nil
}

func updatePlan(t p.InstallTarget, files entryFiles) (entryPlan, error) {
	disk, err := existingEntry(t)
	plan := entryPlan{directory: disk.directory, agents: disk.agents, before: make(map[string]artifact)}
	if err != nil || disk.digest() != t.Work.EntryDigest {
		return plan, blocked(t.Path, "入口在确认后已变化。请保留修改并重新核对。")
	}
	if err := inspectEntryNames(t.Path, expectedPaths(disk.write), false); err != nil {
		return plan, err
	}
	for _, a := range disk.write {
		plan.before[a.path] = a
	}
	old, err := readMarker(filepath.Join(t.Path, markerName))
	if err != nil || !old.matches(t) {
		return plan, blocked(t.Path, "无法确认入口归属，保留原状。")
	}
	if old.BodyHash != files.owner.BodyHash {
		if old.BodyHash == "" {
			return plan, entryReadback(t, files)
		}
		plan.write = append(plan.write, files.files[1])
	}
	for _, a := range files.files[2:] {
		missing, err := a.missing()
		if err != nil {
			return plan, err
		}
		if missing {
			plan.write = append(plan.write, a)
		}
	}
	for _, path := range t.Work.EntryFiles {
		if !slices.ContainsFunc(files.files, func(a artifact) bool { return a.path == path }) {
			plan.remove = append(plan.remove, path)
		}
	}
	if old.BodyHash != files.owner.BodyHash {
		plan.write = append(plan.write, files.files[0])
	}
	return plan, nil
}

// 保留整表中其他已核实行。无法归属的行阻止写表，不改变入口结果。
func (x *exposureRun) refreshRows(host p.Host, records p.Records, rows []indexRow, results []p.Readback) {
	var selected []int
	for i := range results {
		b := &results[i]
		t := b.Target
		if t.Claim.Host != host {
			continue
		}
		if b.Entry != p.Verified {
			fail(b, &b.Index, t.IndexPath, blocked(t.Path, "入口未完成，索引保持原状。"))
			continue
		}
		if t.Claim.Level != p.Indexed {
			b.Index = p.NotApplicable
			continue
		}
		if t.RulePath != "" {
			checkRule(b, inspectRule(t))
		}
		if t.Work.IndexIssue != nil || t.Work.AddIndexRow || len(t.Work.IndexFiles) > 0 {
			fail(b, &b.Index, t.IndexPath, blocked(t.IndexPath, "原索引行缺失或未核实。请核对索引。"))
			continue
		}
		selected = append(selected, i)
	}
	if len(selected) == 0 {
		return
	}
	t := results[selected[0]].Target
	disk, err := x.s.checkedIndex(t, records)
	changed := false
	if err == nil && len(disk.gaps) == 0 {
		for _, i := range selected {
			row := rows[i]
			old, ok := disk.rows[row.Path]
			if !ok || old == row {
				continue
			}
			if !slices.ContainsFunc(x.scan.Entries, func(e p.Entry) bool {
				return e.AsFound == results[i].Target.Path && rowFor(results[i].Target, e) == old
			}) {
				continue
			}
			disk.rows[row.Path] = row
			changed = true
		}
	}
	if changed {
		var data []byte
		data, err = encodeRows(disk.rows, t.IndexMode)
		if err == nil && !bytes.Equal(data, disk.data) {
			err = x.origins.ctx.Err()
			if err == nil {
				err = extendIndex(disk.file, disk.data, data)
			}
		}
		if err == nil {
			disk, err = x.s.readIndex(t)
		}
	}
	for _, i := range selected {
		checkIndex(&results[i], rows[i], disk, err)
	}
}
