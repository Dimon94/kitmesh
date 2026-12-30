package projection

import (
	"bytes"
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type indexBatchScope struct {
	host p.Host
	dir  string
}

func indexScopeOf(t p.InstallTarget) indexBatchScope {
	return indexBatchScope{host: t.Claim.Host, dir: t.IndexPath}
}

// readBatchIndex 核对保留行属于本宿主登记的槽。其他槽的手改正文不授予写入权，也不阻止保留原行。
func (s *Projection) readBatchIndex(t p.InstallTarget, records p.Records, departing map[string]indexRow) (indexDisk, exitIndexCut, error) {
	disk, err := s.readIndex(t)
	var cut exitIndexCut
	if err != nil {
		return disk, cut, err
	}
	withdrawal, withdrawing := departing[filepath.Join(t.Path, "SKILL.md")]
	for _, path := range slices.Sorted(maps.Keys(disk.rows)) {
		row := disk.rows[path]
		entry := filepath.Dir(path)
		if want, selected := departing[path]; withdrawing && selected {
			if exists, err := directory(entry); err == nil && !exists {
				verified, err := selectedIndexCut(t, disk, want)
				if err != nil {
					return disk, cut, err
				}
				if path == withdrawal.Path {
					cut = verified
				}
				continue
			}
		}
		owner, err := indexRowMarker(row, t)
		if err != nil {
			if withdrawing && slices.ContainsFunc(indexed(records, t.Claim.Host), func(m p.ManagedSkill) bool {
				return path == filepath.Join(filepath.Dir(t.IndexPath), m.DirectorySlug, "SKILL.md")
			}) {
				if exists, statErr := directory(entry); statErr == nil && !exists {
					return disk, cut, blocked(disk.file, fmt.Sprintf("“%s”的入口文件夹已缺失（%s）。请把它选入本批改档，或删去索引中指向 %s 的行后重新选择。", row.Name, entry, path))
				}
			}
			return disk, cut, err
		}
		if err := verifyRecordedRow(path, owner, records); err != nil {
			return disk, cut, err
		}
	}
	if withdrawing && cut.digest == "" {
		cut, err = selectedIndexCut(t, disk, withdrawal)
	}
	return disk, cut, err
}

func (s *Projection) discloseBatchIndex(impact *p.Impact) {
	seen := make(map[string]bool)
	for _, t := range impact.Targets {
		name, alternate := dataFiles(t.IndexMode)
		for _, file := range []string{name, alternate} {
			path := filepath.Join(t.IndexPath, file)
			if seen[path] {
				continue
			}
			seen[path] = true
			mode := catalogMode
			if file == "index.json" {
				mode = cliMode
			}
			disk, err := readExitIndex(path, mode)
			if err != nil {
				continue
			}
			for _, rowPath := range slices.Sorted(maps.Keys(disk.rows)) {
				if slices.ContainsFunc(impact.Targets, func(target p.InstallTarget) bool {
					return target.IndexPath == t.IndexPath && target.Claim.Level != p.Indexed && filepath.Join(target.Path, "SKILL.md") == rowPath
				}) {
					continue
				}
				row := disk.rows[rowPath]
				impact.PreservedIndexRows = append(impact.PreservedIndexRows, p.PreservedIndexRow{
					Host: t.Claim.Host, TablePath: path, SkillPath: row.Path, Name: row.Name,
				})
			}
		}
	}
}

// syncBatchIndex 只变更入口复核通过的选中行。保留行不靠重扫正文重建，也不重编码原字节。
func (s *Projection) syncBatchIndex(host p.Host, rows []indexRow, results []p.Readback, batch *ExitBatch) p.IndexHealth {
	health := p.IndexHealth{State: p.IndexHealthy, Command: p.Verified}
	var selected []int
	for i, r := range results {
		if r.Target.Claim.Host == host && r.Target.Claim.Level == p.Indexed && r.Entry != p.VerificationFailed {
			selected = append(selected, i)
		}
	}
	if len(selected) == 0 {
		return health
	}
	t := results[selected[0]].Target
	if err := s.addBatchIndex(t, selected, rows, results, batch); err != nil {
		health.State = p.IndexFailed
		health.Issues = flatten(err)
	}
	return health
}

func (s *Projection) addBatchIndex(t p.InstallTarget, selected []int, rows []indexRow, results []p.Readback, batch *ExitBatch) error {
	disk, err := s.readIndex(t)
	if err != nil {
		return err
	}
	if err := batch.track(disk.file, disk.data, "批量改档期间索引表已变化。请重新核对并选择。"); err != nil {
		return err
	}
	before := disk.data
	var allowedFiles []string
	appendRule := false
	for _, i := range selected {
		target, row := results[i].Target, rows[i]
		if !validIndexPath(row.Path) {
			return invalidIndexPath(row.Path)
		}
		switch old, found := disk.rows[row.Path]; {
		case !found:
			disk.data, err = insertIndexRow(disk, t.IndexMode, row)
			if err != nil {
				return err
			}
			disk.rows[row.Path] = row
		case old != row:
			return blocked(disk.file, "已选索引行与确认的原件不符。请核对索引后重新选择。")
		}
		allowedFiles = append(allowedFiles, target.Work.IndexFiles...)
		appendRule = appendRule || target.Work.AppendRule
	}
	for _, gap := range disk.gaps {
		if !slices.Contains(allowedFiles, gap.path) {
			return unconfirmedGap(gap.path)
		}
	}
	if before == nil && !slices.Contains(allowedFiles, disk.file) {
		return unconfirmedGap(disk.file)
	}
	if !disk.exists {
		if err := os.Mkdir(t.IndexPath, 0o755); err != nil {
			return err
		}
	}
	for _, gap := range disk.gaps {
		if err := writeArtifact(gap); err != nil {
			return err
		}
	}
	if err := putFile(disk.file, before, disk.data); err != nil {
		return err
	}
	if appendRule && t.RulePath != "" {
		return updateRule(t)
	}
	return nil
}

// insertIndexRow 保持原行和空白字节，按既有目录名顺序插入新行。
func insertIndexRow(disk indexDisk, mode string, row indexRow) ([]byte, error) {
	if disk.data == nil {
		return encodeRows(map[string]indexRow{row.Path: row}, mode)
	}
	rows, err := parsedRows(&disk, mode)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(rows, func(existing indexRow) bool { return compareIndexRows(row, existing) < 0 })
	data := disk.data
	if mode != cliMode {
		pos := len(data)
		if i >= 0 {
			pos = bytes.IndexByte(data, '\n') + 1
			for range i {
				pos += bytes.IndexByte(data[pos:], '\n') + 1
			}
		}
		encoded := []byte(row.Name + "\t" + row.Description + "\t" + row.Path + "\n")
		if pos == len(data) && data[pos-1] != '\n' {
			encoded = append([]byte("\n"), encoded...)
		}
		return slices.Concat(data[:pos], encoded, data[pos:]), nil
	}
	encoded, err := json.Marshal(row)
	if err != nil {
		return nil, err
	}
	if i < 0 {
		pos := bytes.LastIndexByte(data, ']')
		if len(rows) != 0 {
			encoded = append([]byte(","), encoded...)
		}
		return slices.Concat(data[:pos], encoded, data[pos:]), nil
	}
	bom := len(data) - len(bytes.TrimPrefix(data, []byte("\ufeff")))
	dec := jsontext.NewDecoder(bytes.NewReader(data[bom:]))
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	for j := range i + 1 {
		value, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		if j == i {
			pos := int(dec.InputOffset()) + bom - len(value)
			return slices.Concat(data[:pos], encoded, []byte(","), data[pos:]), nil
		}
	}
	return nil, blocked(disk.file, "无法定位插入索引行的位置。请重新核对索引。")
}

func compareIndexRows(a, b indexRow) int {
	return cmp.Or(cmp.Compare(filepath.Base(filepath.Dir(a.Path)), filepath.Base(filepath.Dir(b.Path))), cmp.Compare(a.Path, b.Path))
}
