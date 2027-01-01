package projection

import (
	"bytes"
	"cmp"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

var _ p.InspectIndex = (*Projection)(nil).InspectIndex

// suggestCLIAbove 是静态表超过后才提示改用查询的行数。只提示，不自动切换。
const suggestCLIAbove = 50

// InspectIndex 只读所选宿主的个人索引。按需主张来自同一配置目录的已提交登记。
func (s *Projection) InspectIndex(host p.Host, selected p.IndexMode) p.IndexHealth {
	records, err := registry.New(s.locations).Load()
	if err != nil {
		return p.IndexHealth{Host: host, Selected: selected, State: p.IndexFailed,
			Issues: []p.Issue{issue(s.locations.ConfigDir, err)}}
	}
	return s.inspectIndex(host, selected, records)
}

// indexed 返回该宿主已提交的按需主张和对应受管记录，按目录名排序。
func indexed(records p.Records, host p.Host) []p.ManagedSkill {
	var out []p.ManagedSkill
	for _, claim := range records.Claims {
		if claim.Host != host || claim.Level != p.Indexed {
			continue
		}
		if m, ok := managed(records, claim.ID); ok {
			out = append(out, m)
		}
	}
	slices.SortFunc(out, func(a, b p.ManagedSkill) int { return cmp.Compare(a.DirectorySlug, b.DirectorySlug) })
	return out
}

func (s *Projection) indexTarget(host p.Host, mode p.IndexMode) (p.InstallTarget, error) {
	root := s.hostRoot(host)
	if root == s.locations.Home {
		return p.InstallTarget{}, blocked(root, "无法确定该宿主的个人专属根。请选择已知宿主。")
	}
	profile := p.Profile{Host: host, Root: root}
	if host == p.Antigravity {
		profile.RulePath = filepath.Join(s.locations.Home, ".gemini/GEMINI.md")
	}
	return choice(p.Claim{Host: host, Level: p.Indexed}, p.Original{}, "", indexName, profile, string(mode)), nil
}

// entryMode 识别受管入口正文所属模式。修改过的正文返回空串。
func entryMode(body []byte) (p.IndexMode, bool) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		for _, previous := range []bool{false, true} {
			if bytes.Equal(body, indexEntry(string(mode), previous)) {
				return mode, previous
			}
		}
	}
	return "", false
}

func (s *Projection) inspectIndex(host p.Host, selected p.IndexMode, records p.Records) p.IndexHealth {
	h := p.IndexHealth{Host: host, Selected: selected, Command: p.NotApplicable}
	if selected == p.CLIIndex {
		h.Command = p.VerificationFailed
	}
	failed := func(path string, err error) p.IndexHealth {
		h.Issues = append(h.Issues, issue(path, err))
		h.State = cmp.Or(h.State, p.IndexFailed)
		return h
	}
	t, err := s.indexTarget(host, selected)
	if err != nil {
		return failed(s.locations.Home, err)
	}
	if file, _ := dataFiles(string(cmp.Or(selected, p.StaticIndex))); file != "" {
		h.TablePath = filepath.Join(t.IndexPath, file)
	}
	want := indexed(records, host)
	exists, err := directory(t.IndexPath)
	if err != nil {
		h.Protected = true
		return failed(t.IndexPath, err)
	}
	if !exists {
		if len(want) == 0 {
			if selected == p.CLIIndex {
				h.Command = p.Unchecked
			}
			h.TablePath = ""
			h.State, h.Rows, h.FirstTurn, h.OnDemand = p.IndexNotGenerated, p.Count{Known: true}, p.Count{Known: true}, p.Count{Known: true}
			return h
		}
		h.State = p.IndexUnavailable
		return failed(t.IndexPath, blocked(t.IndexPath, "已有按需技能，但索引目录缺失。请修复索引。"))
	}
	_, ownErr := s.checkOwned(t, true)
	if ownErr != nil {
		h.Protected = true
	}
	ownerFile := filepath.Join(t.IndexPath, markerName)
	if got, err := readMarker(ownerFile); err != nil || got != indexOwner(host) {
		return failed(ownerFile, blocked(ownerFile, "无法核实该索引的宿主及归属。请保留现有内容，移走占位或恢复原标记。"))
	}
	entry := filepath.Join(t.IndexPath, "SKILL.md")
	raw, entryErr := readRegular(entry)
	mode, _ := entryMode(raw)
	head, body, _ := bytes.Cut(raw, []byte("\n---\n"))
	// 正文损坏时，仍可按已知的受管文件头估算首轮开销。
	for _, previous := range []bool{false, true} {
		known, _, _ := bytes.Cut(indexEntry(catalogMode, previous), []byte("\n---\n"))
		if body != nil && bytes.Equal(head, known) {
			_, description, _ := bytes.Cut(head, []byte("description: "))
			h.FirstTurn = p.Count{Value: loadreport.StartupTokens(indexName, string(description)), Known: true}
			break
		}
	}
	present := presentModes(t.IndexPath)
	switch len(present) {
	case 0:
		h.Actual = mode
		if mode == p.CLIIndex {
			h.Command = p.VerificationFailed
		}
		file, _ := dataFiles(string(cmp.Or(mode, selected)))
		return failed(filepath.Join(t.IndexPath, file), blocked(filepath.Join(t.IndexPath, file), "索引缺少数据文件。请修复索引。"))
	case 2:
		h.State = p.IndexMismatch
		return failed(t.IndexPath, blocked(t.IndexPath, "索引目录同时有两种模式的数据。请修复或明确切换模式。"))
	}
	h.Actual = present[0]
	if h.Actual == p.CLIIndex {
		h.Command = p.VerificationFailed
	}
	disk := indexDisk{rows: make(map[string]indexRow)}
	file, _ := dataFiles(string(h.Actual))
	disk.file = filepath.Join(t.IndexPath, file)
	h.TablePath = disk.file
	if disk.data, err = readRegular(disk.file); err == nil {
		err = decodeRows(&disk, string(h.Actual))
	}
	if err != nil {
		return failed(disk.file, err)
	}
	h.Rows = p.Count{Value: len(disk.rows), Known: true}
	if entryErr != nil {
		return failed(entry, entryErr)
	}
	if mode != h.Actual {
		return failed(entry, blocked(entry, "索引正文已修改或与数据模式不符。请修复索引。"))
	}
	t.IndexMode = string(h.Actual)
	for _, path := range slices.Sorted(maps.Keys(disk.rows)) {
		if _, err := indexRowOwner(disk.rows[path], t); err != nil {
			h.Issues = append(h.Issues, issue(path, err))
		}
	}
	for _, m := range want {
		path := filepath.Join(filepath.Dir(t.IndexPath), m.DirectorySlug, "SKILL.md")
		if _, ok := disk.rows[path]; !ok {
			h.Issues = append(h.Issues, issue(path, blocked(path, "按需技能缺少索引行。请修复索引。")))
		}
	}
	// 按需只计正文及整张静态表或最长五条输出（每条含换行）。
	readCount := utf8.RuneCount(disk.data)
	missing := false
	if h.Actual == p.CLIIndex {
		readCount = longestFive(disk.rows)
		link := filepath.Join(t.IndexPath, "search")
		if err = s.searchToolError(); err != nil {
			h.ToolUnavailable = selected == p.CLIIndex
		} else {
			missing, err = s.searchLink(link)
		}
		if err != nil {
			h.Issues = append(h.Issues, issue(link, err))
		} else {
			h.Command = p.Verified
		}
	}
	if !missing {
		h.OnDemand = p.Count{Value: (utf8.RuneCount(body) + readCount + 3) / 4, Known: true}
	}
	if ownErr != nil && len(h.Issues) == 0 {
		h.Issues = append(h.Issues, issue(t.IndexPath, ownErr))
	}
	switch {
	case len(h.Issues) != 0:
		h.State = p.IndexFailed
	case h.Actual != selected:
		h.State = p.IndexMismatch
		h.Issues = append(h.Issues, p.Issue{Path: t.IndexPath, Reason: "盘面索引模式与所选模式不一致。请修复索引或明确切回原模式。"})
	default:
		h.State = p.IndexHealthy
		h.SuggestCLI = h.Actual == p.StaticIndex && len(disk.rows) > suggestCLIAbove
		if t.RulePath != "" && len(want) != 0 {
			if err := inspectRule(t); err != nil {
				h.Issues = append(h.Issues, issue(t.RulePath, err))
			}
		}
	}
	return h
}

func (s *Projection) searchToolError() error {
	info, err := os.Lstat(s.search)
	if !filepath.IsAbs(s.search) || err != nil || !searchExecutable(info, s.search) {
		return blocked(s.search, "应用内查询工具缺失或不可执行。"+reinstallIndexTool)
	}
	return nil
}

func (s *Projection) searchLink(link string) (bool, error) {
	target, err := os.Readlink(link)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return true, blocked(link, "索引缺少查询链接。请修复索引。")
	case err != nil:
		if info, statErr := os.Lstat(link); statErr == nil && info.Mode()&os.ModeSymlink == 0 {
			return false, blocked(link, "查询入口被占用。请移走占位后重新修复。")
		}
		return false, err
	case target != s.search:
		return false, blocked(link, "查询链接指向了其他位置。请点「修复索引」。")
	default:
		return false, nil
	}
}

// longestFive 是 CLI 查询最多返回的五条路径，按最长估算按需开销。
func longestFive(rows map[string]indexRow) int {
	paths := slices.Collect(maps.Keys(rows))
	slices.SortFunc(paths, func(a, b string) int { return cmp.Compare(len([]rune(b)), len([]rune(a))) })
	var count int
	for _, path := range paths[:min(5, len(paths))] {
		count += utf8.RuneCountInString(path) + 1
	}
	return count
}

func presentModes(dir string) []p.IndexMode {
	var present []p.IndexMode
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		file, _ := dataFiles(string(mode))
		if _, err := os.Lstat(filepath.Join(dir, file)); !errors.Is(err, os.ErrNotExist) {
			present = append(present, mode)
		}
	}
	return present
}
