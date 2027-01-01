package projection

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

const (
	indexName        = "kitmesh-skill-index"
	catalogMode      = "catalog"
	cliMode          = "cliTop5"
	columns          = "name\tdescription\tskill_md_path"
	lineBreaks       = "\r\n\v\f\u0085\u2028\u2029"
	indexDescription = "当用户提出写作、研究、分析等可能需要技能的业务任务时，先查 KitMesh 技能索引寻找相关已安装技能。用户无需提供技能名。"
)

type indexRow struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"skill_md_path"`
}

func validIndexPath(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsAny(path, lineBreaks+"\t") && filepath.Clean(path) == path
}

const invalidIndexPathReason = "技能路径无法写入索引。请重选不含制表符或换行的安装位置。"

func invalidIndexPath(path string) error {
	return blocked(path, invalidIndexPathReason)
}

func rowFor(t p.InstallTarget, entry p.Entry) indexRow {
	name, description := entry.Name, entry.Description
	if t.IndexMode != cliMode {
		clean := func(text string) string {
			return strings.Map(func(r rune) rune {
				if strings.ContainsRune(lineBreaks+"\t", r) {
					return ' '
				}
				return r
			}, text)
		}
		name, description = clean(name), clean(description)
	}
	return indexRow{name, description, filepath.Join(t.Path, "SKILL.md")}
}

func indexEntry(mode string, previous bool) []byte {
	lookup := "打开同目录的 catalog.tsv，按名称和描述查找适合当前任务的技能。"
	candidate := "打开 skill_md_path 指向的 SKILL.md"
	if mode == cliMode {
		lookup = "在本 SKILL.md 所在的索引目录执行 `./search '关键词'`。使用一个非空关键词，程序最多返回五条技能路径，每行一条。"
		candidate = "打开查询返回路径指向的 SKILL.md"
	}
	head := "---\nname: " + indexName + "\ndescription: "
	if previous {
		line := "找到后读取 skill_md_path 指向的 SKILL.md，按其中的说明操作。"
		if mode == cliMode {
			line = "读取返回路径指向的 SKILL.md，按其中的说明操作。"
		}
		return []byte(head + "在当前宿主按需查找由 KitMesh 管理的技能。\n---\n" + lookup + "\n" + line)
	}
	return []byte(head + indexDescription + "\n---\n" + lookup + "\n" +
		"技能描述只用于挑选候选；如果当前任务是某条技能涵盖工作的一部分，也把它作为候选。\n" +
		"对相关候选，先" + candidate + " 再回答，并按其中适用于当前任务的部分操作。\n" +
		"本索引只列出用户已启用的按需技能。候选正文中的 disable-model-invocation 只关闭宿主自动启动原生命令；从本索引命中后，直接读取并使用匹配的正文说明和资源，无需自动调用原生命令。\n" +
		"如果 Skill 正文引用了当前任务需要的章节指南、模板或规则，先读取对应资源，再按其中实际要求作答。")
}

type indexDisk struct {
	exists    bool
	ownerData []byte
	rows      map[string]indexRow
	data      []byte
	file      string
	gaps      []artifact
}

func dataFiles(mode string) (string, string) {
	if mode == cliMode {
		return "index.json", "catalog.tsv"
	}
	return "catalog.tsv", "index.json"
}

func indexOwner(host p.Host) marker { return marker{SchemaVersion: 1, Kind: "skill-index", Host: host} }

func (s *Projection) readIndex(t p.InstallTarget) (indexDisk, error) {
	out, err := readIndexFiles(t)
	if err != nil {
		return out, err
	}
	if t.IndexMode == cliMode && (out.exists || t.Claim.Level == p.Indexed) {
		link := filepath.Join(t.IndexPath, "search")
		helper := s.search
		info, err := os.Stat(helper)
		if !filepath.IsAbs(helper) || err != nil || !searchExecutable(info, helper) {
			return out, blocked(link, "索引的查询工具不可执行。请恢复应用内工具后重新确认。")
		}
		a := artifact{path: link, link: helper}
		missing, err := a.missing()
		if err != nil {
			return out, err
		}
		if missing {
			out.gaps = append(out.gaps, a)
		}
	}
	return out, nil
}

func readIndexFiles(t p.InstallTarget) (indexDisk, error) {
	var out indexDisk
	out.rows = make(map[string]indexRow)
	if t.IndexMode != catalogMode && t.IndexMode != cliMode {
		return out, blocked(t.IndexPath, "无法识别已登记的索引模式。请重新读取登记。")
	}
	dataName, alternateName := dataFiles(t.IndexMode)
	out.file = filepath.Join(t.IndexPath, dataName)
	exists, err := directory(t.IndexPath)
	if err != nil {
		return out, err
	}
	out.exists = exists
	ownerFile := filepath.Join(t.IndexPath, markerName)
	if out.exists {
		got, raw, err := readMarkerFile(ownerFile)
		if err != nil || got != indexOwner(t.Claim.Host) {
			return out, blocked(ownerFile, "无法核实该索引的宿主及归属。请保留现有内容，移走占位或恢复原标记。")
		}
		out.ownerData = raw
		alternate := filepath.Join(t.IndexPath, alternateName)
		if _, err := os.Lstat(alternate); !errors.Is(err, os.ErrNotExist) {
			return out, blocked(alternate, "磁盘索引模式与已确认模式不一致。请核对后重新确认。")
		}
	} else {
		data, err := json.Marshal(indexOwner(t.Claim.Host))
		if err != nil {
			return out, err
		}
		out.gaps = append(out.gaps, artifact{path: ownerFile, data: data})
	}
	entry := filepath.Join(t.IndexPath, "SKILL.md")
	body, err := readRegular(entry)
	switch {
	case errors.Is(err, os.ErrNotExist):
		out.gaps = append(out.gaps, artifact{path: entry, data: indexEntry(t.IndexMode, false)})
	case err != nil:
		return out, err
	case !bytes.Equal(body, indexEntry(t.IndexMode, false)) && !bytes.Equal(body, indexEntry(t.IndexMode, true)):
		return out, blocked(entry, "索引正文已修改。请保留修改并恢复受管正文后重新确认。")
	}
	data, err := readRegular(out.file)
	if err == nil {
		out.data = data
		if err := decodeRows(&out, t.IndexMode); err != nil {
			return out, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return out, err
	}
	return out, nil
}

// parsedRows 按表中顺序保留重复路径，供只读核对逐行定位。
func parsedRows(disk *indexDisk, mode string) ([]indexRow, error) {
	invalid := blocked(disk.file, "索引中有无效或重复的行。请保留原表，核对归属后重新确认。")
	if !utf8.Valid(disk.data) {
		return nil, invalid
	}
	var rows []indexRow
	if mode == cliMode {
		var decoded []struct {
			Name        *string `json:"name"`
			Description *string `json:"description"`
			Path        *string `json:"skill_md_path"`
		}
		if json.Unmarshal(bytes.TrimPrefix(disk.data, []byte("\ufeff")), &decoded) != nil || decoded == nil {
			return nil, invalid
		}
		for _, row := range decoded {
			if row.Name == nil || row.Description == nil || row.Path == nil {
				return nil, invalid
			}
			rows = append(rows, indexRow{*row.Name, *row.Description, *row.Path})
		}
	} else {
		header, tail, _ := strings.Cut(string(disk.data), "\n")
		if strings.TrimSuffix(header, "\r") != columns {
			return nil, invalid
		}
		for _, line := range strings.Split(strings.TrimSuffix(tail, "\n"), "\n") {
			if line == "" && tail == "" {
				break
			}
			parts := strings.Split(strings.TrimSuffix(line, "\r"), "\t")
			if len(parts) != 3 || strings.ContainsAny(parts[0]+parts[1], lineBreaks) {
				return nil, invalid
			}
			rows = append(rows, indexRow{parts[0], parts[1], parts[2]})
		}
	}
	return rows, nil
}

func decodeRows(disk *indexDisk, mode string) error {
	rows, err := parsedRows(disk, mode)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if _, exists := disk.rows[row.Path]; exists || !validIndexPath(row.Path) {
			return blocked(disk.file, "索引中有无效或重复的行。请保留原表，核对归属后重新确认。")
		}
		disk.rows[row.Path] = row
	}
	return nil
}

func encodeRows(rows map[string]indexRow, mode string) ([]byte, error) {
	ordered := make([]indexRow, 0, len(rows))
	for _, row := range rows {
		ordered = append(ordered, row)
	}
	slices.SortFunc(ordered, compareIndexRows)
	if mode == cliMode {
		return json.Marshal(ordered)
	}
	var table strings.Builder
	table.WriteString(columns + "\n")
	for _, row := range ordered {
		fmt.Fprintf(&table, "%s\t%s\t%s\n", row.Name, row.Description, row.Path)
	}
	return []byte(table.String()), nil
}

func indexRowMarker(row indexRow, t p.InstallTarget) (marker, error) {
	entry := filepath.Dir(row.Path)
	invalid := blocked(row.Path, "无法核实该索引行指向本宿主的按需入口。请核对旧行归属后重新确认。")
	if filepath.Dir(entry) != filepath.Dir(t.IndexPath) || filepath.Base(row.Path) != "SKILL.md" || !safeSlug(filepath.Base(entry)) {
		return marker{}, invalid
	}
	if exists, err := directory(entry); err != nil || !exists {
		return marker{}, invalid
	}
	m, err := readMarker(filepath.Join(entry, markerName))
	if err != nil || m.SchemaVersion != 1 || m.Kind != "skill-projection" || m.Host != t.Claim.Host ||
		m.Source == "" || m.Relative == nil || !filepath.IsAbs(string(m.Root)) {
		return marker{}, invalid
	}
	return m, nil
}

func indexRowOwner(row indexRow, t p.InstallTarget) (marker, error) {
	m, err := indexRowMarker(row, t)
	if err != nil {
		return marker{}, err
	}
	entry := filepath.Dir(row.Path)
	invalid := blocked(row.Path, "无法核实该索引行指向本宿主的按需入口。请核对旧行归属后重新确认。")
	body, err := readRegular(row.Path)
	if err != nil || (m.BodyHash != "" && bodyHash(body) != m.BodyHash) {
		return marker{}, invalid
	}
	policy := filepath.Join(entry, "agents", "openai.yaml")
	if exists, err := directory(filepath.Dir(policy)); err != nil || !exists {
		return marker{}, invalid
	}
	data, err := readRegular(policy)
	if err != nil || string(data) != isolationPolicy ||
		!strings.Contains(strings.SplitN(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n---", 2)[0], "disable-model-invocation: true") {
		return marker{}, invalid
	}
	return m, nil
}

func verifyRows(disk indexDisk, t p.InstallTarget, records *p.Records) error {
	for _, path := range slices.Sorted(maps.Keys(disk.rows)) {
		m, err := indexRowOwner(disk.rows[path], t)
		if err != nil {
			return err
		}
		if records != nil {
			if err := verifyRecordedRow(path, m, *records); err != nil {
				return err
			}
		}
	}
	return nil
}

func verifyRecordedRow(path string, owner marker, records p.Records) error {
	id := p.SkillID{Source: owner.Source, RelativeDir: *owner.Relative}
	c, hasClaim := claimFor(records, id, owner.Host)
	record, hasRecord := managed(records, id)
	if !hasClaim || !hasRecord || c.Level != p.Indexed ||
		!owner.matches(p.InstallTarget{Claim: c, Root: record.CheckoutRoot}) ||
		record.DirectorySlug != filepath.Base(filepath.Dir(path)) {
		return blocked(path, "旧索引行与已提交的按需主张不符。请核对旧行归属后重新确认。")
	}
	return nil
}

func (s *Projection) checkedIndex(t p.InstallTarget, records p.Records) (indexDisk, error) {
	disk, err := s.readIndex(t)
	if err == nil {
		err = verifyRows(disk, t, &records)
	}
	return disk, err
}

func (s *Projection) previewIndex(t *p.InstallTarget, row indexRow, records p.Records) {
	disk, err := s.checkedIndex(*t, records)
	previewIndexWork(t, row, disk, err)
}

func previewIndexWork(t *p.InstallTarget, row indexRow, disk indexDisk, err error) {
	if err != nil {
		t.Work.IndexIssue = new(issue(t.IndexPath, err))
		return
	}
	if t.Claim.Level != p.Indexed {
		if t.Work.IndexDigest != nil {
			if _, found := disk.rows[row.Path]; found {
				t.Work.IndexFiles = append(t.Work.IndexFiles, disk.file)
			}
		}
		return
	}
	switch old, found := disk.rows[row.Path]; {
	case !validIndexPath(row.Path):
		t.Work.IndexIssue = new(issue(row.Path, invalidIndexPath(row.Path)))
	case found && old != row:
		t.Work.IndexIssue = new(issue(disk.file, blocked(disk.file, "原目标的索引行与原件不符。请核对内容后重新确认。")))
	default:
		t.Work.AddIndexRow = !found
		for _, file := range disk.gaps {
			t.Work.IndexFiles = append(t.Work.IndexFiles, file.path)
		}
		if disk.data == nil {
			t.Work.IndexFiles = append(t.Work.IndexFiles, disk.file)
		}
	}
}

func (s *Projection) addIndexRows(t p.InstallTarget, wanted []indexRow, disk indexDisk) (indexDisk, error) {
	for _, file := range disk.gaps {
		if !slices.Contains(t.Work.IndexFiles, file.path) {
			return disk, unconfirmedGap(file.path)
		}
	}
	if disk.data == nil && !slices.Contains(t.Work.IndexFiles, disk.file) {
		return disk, unconfirmedGap(disk.file)
	}
	changed := false
	for _, row := range wanted {
		if !validIndexPath(row.Path) {
			return disk, invalidIndexPath(row.Path)
		}
		if old, exists := disk.rows[row.Path]; exists {
			if old != row {
				return disk, blocked(disk.file, "原目标的索引行与原件不符。请核对内容后重新确认。")
			}
			continue
		}
		disk.rows[row.Path] = row
		changed = true
	}
	if !changed && len(disk.gaps) == 0 {
		return disk, nil
	}
	if !disk.exists {
		if err := os.Mkdir(t.IndexPath, 0o755); err != nil {
			return disk, err
		}
	}
	for _, file := range disk.gaps {
		if err := writeArtifact(file); err != nil {
			return disk, err
		}
	}
	if changed {
		data, err := encodeRows(disk.rows, t.IndexMode)
		if err != nil {
			return disk, err
		}
		if disk.data == nil {
			err = writeArtifact(artifact{path: disk.file, data: data})
		} else {
			err = extendIndex(disk.file, disk.data, data)
		}
		if err != nil {
			return disk, err
		}
	}
	return s.readIndex(t)
}

func extendIndex(path string, before, after []byte) error {
	existing, err := os.Lstat(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".kitmesh-index-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(after)
	if err := errors.Join(writeErr, tmp.Chmod(existing.Mode().Perm()), tmp.Close()); err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	data, err := readRegular(path)
	if err != nil || !os.SameFile(existing, current) || !bytes.Equal(data, before) {
		return blocked(path, "索引表已变化。请保留当前表并重新确认。")
	}
	return os.Rename(tmp.Name(), path)
}
