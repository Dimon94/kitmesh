package projection

import (
	"bytes"
	"cmp"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/go-text/typesetting/segmenter"
)

var _ p.InspectIndex = (*Projection)(nil).InspectIndex

type indexFile struct {
	info os.FileInfo
	data []byte
	link string
}

type personalIndex struct {
	path  string
	info  os.FileInfo
	files map[string]indexFile
	mode  p.IndexMode
	table indexDisk
}

type IndexTable struct {
	Path  string
	Mode  p.IndexMode
	Rows  []p.IndexRow
	Issue *p.Issue
}

type IndexInventory struct {
	p.IndexHealth
	Tables []IndexTable
}

func (s *Projection) indexLocation(host p.Host) (p.Profile, string, error) {
	profile := hostprofile.ProfileFor(s.locations.Home, host)
	if !filepath.IsAbs(profile.Root) {
		return profile, "", blocked(s.locations.Home, "请选择已支持的个人宿主。")
	}
	return profile, filepath.Join(profile.Root, indexName), nil
}

func (s *Projection) checkPersonalParents(path string) error {
	rel, err := filepath.Rel(s.locations.Home, filepath.Dir(path))
	if err != nil || !filepath.IsLocal(rel) {
		return blocked(path, "位置超出用户目录。请重新选择。")
	}
	dir := s.locations.Home
	if rel != "." {
		for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
			dir = filepath.Join(dir, part)
			if exists, err := directory(dir); err != nil || !exists {
				return err
			}
		}
	}
	return nil
}

func (s *Projection) readPersonalIndex(host p.Host, selected p.IndexMode) (personalIndex, error) {
	_, path, err := s.indexLocation(host)
	disk := personalIndex{path: path, files: make(map[string]indexFile)}
	if err != nil {
		return disk, err
	}
	if err := s.checkPersonalParents(path); err != nil {
		return disk, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return disk, nil
	}
	if err != nil {
		return disk, err
	}
	if !info.IsDir() {
		return disk, blocked(path, "索引位置已占用。请保留原件并移走占位。")
	}
	disk.info = info
	ownerPath := filepath.Join(path, markerName)
	owner, err := readMarker(ownerPath)
	if err != nil || owner != indexOwner(host) {
		return disk, blocked(ownerPath, "无法核实索引归属。请保留现有目录并核对标记。")
	}
	files, err := os.ReadDir(path)
	if err != nil {
		return disk, err
	}
	for _, item := range files {
		name := item.Name()
		filePath := filepath.Join(path, name)
		info, err := item.Info()
		if err != nil {
			return disk, err
		}
		file := indexFile{info: info}
		switch name {
		case markerName, "SKILL.md", "catalog.tsv", "index.json":
			file.data, err = readRegular(filePath)
		case searchLinkName:
			if info.Mode()&os.ModeSymlink != 0 {
				file.link, err = os.Readlink(filePath)
			}
		}
		if err != nil {
			return disk, err
		}
		disk.files[name] = file
	}
	entry := disk.files["SKILL.md"].data
	_, catalog := disk.files["catalog.tsv"]
	_, cli := disk.files["index.json"]
	switch {
	case catalog && cli:
		for _, mode := range []p.IndexMode{catalogMode, cliMode} {
			if matchingIndexEntry(entry, mode) {
				disk.mode = mode
			}
		}
		if disk.mode == "" {
			return disk, blocked(path, "目录同时包含两种索引表，入口模式未知。请核对归属。")
		}
	case catalog:
		disk.mode = catalogMode
	case cli:
		disk.mode = cliMode
	default:
		for _, mode := range []p.IndexMode{catalogMode, cliMode} {
			if matchingIndexEntry(entry, mode) {
				disk.mode = mode
			}
		}
	}
	name, _ := dataFiles(cmp.Or(disk.mode, selected))
	disk.table = indexDisk{file: filepath.Join(path, name), rows: make(map[string]indexRow), data: disk.files[name].data}
	return disk, nil
}

func matchingIndexEntry(body []byte, mode p.IndexMode) bool {
	return bytes.Equal(body, indexEntry(mode, false)) || bytes.Equal(body, indexEntry(mode, true))
}

func (s *Projection) inspectCommand(disk personalIndex) error {
	path := filepath.Join(disk.path, searchLinkName)
	link, exists := disk.files[searchLinkName]
	if !exists {
		return blocked(path, "缺少查询链接。请修复所选宿主的索引。")
	}
	if link.link != s.search || link.link == "" {
		return blocked(path, "查询链接未指向应用内工具。请修复链接或移走占位。")
	}
	return s.checkSearch()
}

func (s *Projection) checkSearch() error {
	info, err := os.Stat(s.search)
	if !filepath.IsAbs(s.search) || err != nil || !searchExecutable(info, s.search) {
		return blocked(s.search, "应用内查询工具不可执行。请恢复应用内工具或切回静态表。")
	}
	return nil
}

func estimateIndexText(text string) int {
	var seg segmenter.Segmenter
	seg.Init([]rune(text))
	count := 0
	for it := seg.GraphemeIterator(); it.Next(); {
		count++
	}
	return count
}

func onDemandEstimate(disk personalIndex, body string) int {
	_, instructions, _ := strings.Cut(body, "\n---\n")
	count := estimateIndexText(instructions)
	if disk.mode == catalogMode {
		count += estimateIndexText(string(disk.table.data))
	} else {
		lengths := make([]int, 0, len(disk.table.rows))
		for path := range disk.table.rows {
			lengths = append(lengths, estimateIndexText(path)+1)
		}
		slices.Sort(lengths)
		for _, length := range lengths[max(0, len(lengths)-5):] {
			count += length
		}
	}
	return p.EstimateTokens(count)
}

func indexEntryEstimate(entry string) *int {
	_, metadata, ok := strings.Cut(entry, "---\nname: "+indexName+"\ndescription: ")
	description, _, found := strings.Cut(metadata, "\n---\n")
	if !ok || !found || description == "" || strings.ContainsAny(description, lineBreaks) {
		return nil
	}
	return new(p.EstimateTokens(estimateIndexText(indexName + "\n" + description)))
}

// InspectIndex 只核对现存产物。已知登记期望时用 InspectExpectedIndex。
func (s *Projection) InspectIndex(host p.Host, selected p.IndexMode) p.IndexHealth {
	return s.inspectIndex(host, selected, nil)
}

// InspectExpectedIndex 用同一宿主的已提交按需主张区分缺失索引和零消费者。
func (s *Projection) InspectExpectedIndex(host p.Host, records p.Records) p.IndexHealth {
	return s.inspectIndexInventory(host, &records, false).IndexHealth
}

func (s *Projection) inspectIndex(host p.Host, selected p.IndexMode, expected map[string]p.InstallTarget) p.IndexHealth {
	selected = cmp.Or(selected, catalogMode)
	disk, err := s.readPersonalIndex(host, selected)
	return s.indexHealth(host, selected, expected, disk, err)
}

// InspectIndexInventory 逐表返回完整目标路径，即使同时有两种模式或其中一张表损坏。
func (s *Projection) InspectIndexInventory(host p.Host, records *p.Records) IndexInventory {
	return s.inspectIndexInventory(host, records, true)
}

func (s *Projection) inspectIndexInventory(host p.Host, records *p.Records, tables bool) IndexInventory {
	mode := catalogMode
	var expected map[string]p.InstallTarget
	var expectationErr error
	if records != nil {
		mode = cmp.Or(records.IndexModes[host], catalogMode)
		expected, expectationErr = s.indexedTargets(host, *records, mode)
	}
	disk, err := s.readPersonalIndex(host, mode)
	result := IndexInventory{IndexHealth: s.indexHealth(host, mode, expected, disk, err)}
	if records == nil {
		result.SelectedMode = ""
	}
	if expectationErr != nil {
		result.State = p.IndexUnavailable
		result.Issues = append(result.Issues, issue(result.Path, expectationErr))
	}
	if tables {
		for _, actual := range []p.IndexMode{catalogMode, cliMode} {
			name, _ := dataFiles(actual)
			file, ok := disk.files[name]
			if !ok {
				continue
			}
			table := IndexTable{Mode: actual, Path: filepath.Join(disk.path, name)}
			parsed := indexDisk{file: table.Path, data: file.data, rows: make(map[string]indexRow)}
			if err := decodeRows(&parsed, actual); err != nil {
				table.Issue = new(issue(table.Path, err))
			} else {
				for _, path := range slices.Sorted(maps.Keys(parsed.rows)) {
					row := parsed.rows[path]
					table.Rows = append(table.Rows, p.IndexRow{Name: row.Name, Description: row.Description, Path: row.Path})
				}
			}
			result.Tables = append(result.Tables, table)
		}
	}
	return result
}

func (s *Projection) indexHealth(host p.Host, selected p.IndexMode, expected map[string]p.InstallTarget, disk personalIndex, err error) p.IndexHealth {
	h := p.IndexHealth{Host: host, Path: disk.path, SelectedMode: selected, ActualMode: disk.mode, Command: p.NotApplicable}
	report := func(path string, err error) {
		h.Issues = append(h.Issues, issue(path, err))
	}
	if selected == cliMode || disk.mode == cliMode {
		h.CommandPath = filepath.Join(disk.path, searchLinkName)
		h.Command = p.VerificationFailed
	}
	h.State = p.IndexUnavailable
	switch {
	case err != nil:
		report(disk.path, err)
	case selected != catalogMode && selected != cliMode:
		report(disk.path, blocked(disk.path, "无法识别所选索引模式。请重新读取登记。"))
	case disk.info == nil:
		if len(expected) != 0 {
			report(disk.path, blocked(disk.path, "已登记按需技能的索引目录缺失。请核对原入口及目录。"))
		} else {
			h.State, h.Command = p.IndexNotGenerated, p.NotApplicable
			h.RowCount, h.StartupTokens, h.OnDemandTokens = new(0), new(0), new(0)
		}
	default:
		bodyPath := filepath.Join(disk.path, "SKILL.md")
		body := disk.files["SKILL.md"].data
		entryOK := disk.mode != "" && matchingIndexEntry(body, disk.mode)
		h.StartupTokens = indexEntryEstimate(string(body))
		if !entryOK {
			report(bodyPath, blocked(bodyPath, "索引入口缺失或内容不符。请核对受管入口。"))
		}
		_, alternate := dataFiles(disk.mode)
		if disk.files[alternate].info != nil {
			report(filepath.Join(disk.path, alternate), blocked(filepath.Join(disk.path, alternate), "另一模式的索引表仍在。请核对后修复。"))
		}
		if disk.mode != selected && disk.mode != "" {
			report(disk.path, blocked(disk.path, "磁盘模式与所选模式不一致。请核对后修复或切回。"))
		}
		var dataErr error
		if disk.table.data == nil {
			dataErr = blocked(disk.table.file, "缺少索引表。请修复所选宿主的索引。")
		} else {
			dataErr = decodeRows(&disk.table, disk.mode)
		}
		if dataErr != nil {
			report(disk.table.file, dataErr)
		} else {
			h.RowCount = new(len(disk.table.rows))
			if expected != nil {
				for _, path := range slices.Sorted(maps.Keys(disk.table.rows)) {
					t, known := expected[path]
					if !known {
						report(path, blocked(path, "索引行没有对应的按需主张。请核对归属。"))
					} else if err := attributable(disk.table.rows[path], t); err != nil {
						report(path, err)
					}
				}
				for _, path := range slices.Sorted(maps.Keys(expected)) {
					if _, found := disk.table.rows[path]; !found {
						report(path, blocked(path, "按需入口缺少索引行。请核对已授权目标。"))
					}
				}
			}
		}

		if disk.mode == cliMode {
			if err := s.inspectCommand(disk); err != nil {
				report(h.CommandPath, err)
			} else {
				h.Command = p.Verified
			}
		}
		if dataErr == nil && entryOK && (disk.mode == catalogMode || h.Command == p.Verified) {
			h.OnDemandTokens = new(onDemandEstimate(disk, string(body)))
		}
		if len(h.Issues) == 0 {
			h.State = p.IndexReady
		}
	}
	return h
}

// SuggestCLI 只根据可读的静态盘面给出建议。
func SuggestCLI(health p.IndexHealth) bool {
	return health.ActualMode == catalogMode && health.RowCount != nil && *health.RowCount > 50
}
