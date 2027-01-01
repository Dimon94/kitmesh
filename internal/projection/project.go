package projection

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.ApplyProject = (*Projection)(nil).ApplyProject

const (
	piConfigName   = "kitmesh-project-skills.json"
	piExtension    = "kitmesh-project-skills"
	piIndexName    = "kitmesh-project-index"
	codexOwned     = "[[skills.config]] # kitmesh-project-skills"
	codexBackup    = ".kitmesh-project-backup"
	codexNoBackup  = ".kitmesh-project-backup-missing"
	projectIndexes = "project-indexes"
)

// CodexConfigSnapshot 记录预览时 Codex 项目配置的原始状态，供确认前核对是否被外部改动。
type CodexConfigSnapshot struct {
	Path    string
	Existed bool
	Data    []byte
}

func (s CodexConfigSnapshot) Equal(other CodexConfigSnapshot) bool {
	return s.Path == other.Path && s.Existed == other.Existed && bytes.Equal(s.Data, other.Data)
}

// ReadCodexConfig 按与写入相同的普通文件规则读取 Codex 配置，拒绝符号链接或目录。
func (s *Projection) ReadCodexConfig() (CodexConfigSnapshot, error) {
	path := s.codexPath()
	data, existed, err := readOptional(path)
	if err != nil {
		return CodexConfigSnapshot{}, err
	}
	return CodexConfigSnapshot{Path: path, Existed: existed, Data: data}, nil
}

// PiConfigSnapshot 记录预览时 Pi 项目配置的原始状态，供确认前核对是否被外部改动。
type PiConfigSnapshot struct {
	Path    string
	Existed bool
	Data    []byte
}

func (s PiConfigSnapshot) Equal(other PiConfigSnapshot) bool {
	return s.Path == other.Path && s.Existed == other.Existed && bytes.Equal(s.Data, other.Data)
}

// ReadPiConfig 按与写入相同的普通文件规则读取 Pi 项目配置，拒绝符号链接或目录。
func (s *Projection) ReadPiConfig() (PiConfigSnapshot, error) {
	cfgPath, _, _ := s.piPaths()
	data, existed, err := readOptional(cfgPath)
	if err != nil {
		return PiConfigSnapshot{}, err
	}
	return PiConfigSnapshot{Path: cfgPath, Existed: existed, Data: data}, nil
}

// InspectProjectTarget 只读核对单个项目技能在 Pi 或 Codex 的本机配置、扩展与按需索引。
func (s *Projection) InspectProjectTarget(t p.InstallTarget) p.Readback {
	if t.Claim.Host == p.Pi {
		return s.readPi(t)
	}
	return s.readCodex(t)
}

type driftError struct{ err error }

func (e driftError) Error() string { return e.err.Error() }
func (e driftError) Unwrap() error { return e.err }

// ApplyProject 按已核准的项目档位调和本机宿主设置（ADR 0014），只写用户目录和应用支持目录，不写项目目录。
//
// approved.Scope.Workspace 是项目工作区，Scope.Host 取 Pi 或 Codex，Operation 为 ProjectLevel。
// 每个 Target.Path 是项目技能的规范目录，与 ProjectClaim.Path 相同；Target.Claim 给出宿主和目标档位。
// 工作区为空、任一目标不是该工作区供该宿主读取的实际项目入口，或不在 hostprofile.Support 内时，整批拒绝且零写入。写入后逐目标从磁盘重新读回。
// 调用方只在全部读回无 Issues 时经 registry.SetProjectExposure 与 Commit 保存。
func (s *Projection) ApplyProject(approved p.Impact, current p.Records) []p.Readback {
	out, _ := s.ApplyProjectChecked(approved, current, nil, nil)
	return out
}

// ApplyProjectChecked 与 ApplyProject 相同，但当 expectedCodex 非空时先核对 Codex 配置未被外部改动，
// wrapRename 可选地包裹最终核对与原子替换；仅在写入与全部读回均验证通过后返回本次写入后的精确配置快照。
func (s *Projection) ApplyProjectChecked(approved p.Impact, current p.Records, expectedCodex *CodexConfigSnapshot, wrapRename func(func() error) error) ([]p.Readback, *CodexConfigSnapshot) {
	host := approved.Scope.Host
	// 按已确认工作区的实际项目入口核对每个目标：同一工作区、同一规范目录、该宿主读取。
	// 空工作区匹配不到任何项目入口，因此不会落到个人能力表。
	entries := discovery.ScanProjects(s.locations.Home, current.ProjectRoots).Entries
	for _, t := range approved.Targets {
		if !slices.ContainsFunc(entries, func(e p.Entry) bool {
			return e.Workspace == approved.Scope.Workspace && string(e.Dir) == t.Path && slices.Contains(e.Hosts, host)
		}) {
			return rejectAll(approved.Targets, fmt.Sprintf("%s 不在已确认项目 %q 中供 %s 读取。请重新扫描后从该项目设置重新选择。", t.Path, approved.Scope.Workspace, host)), nil
		}
	}
	support := hostprofile.Support(p.Profile{Host: host}, approved.Scope)
	for _, t := range approved.Targets {
		if t.Claim.Host != host || !slices.Contains(support.Levels, t.Claim.Level) {
			reason := cmp.Or(support.Limit, fmt.Sprintf("项目中的 %s 不支持该档位，可选 %s。请改选后重试。", host, levelNames(support.Levels)))
			return rejectAll(approved.Targets, reason), nil
		}
	}
	if len(approved.Targets) == 0 {
		return nil, nil
	}
	var err error
	var written *CodexConfigSnapshot
	read := s.readCodex
	if host == p.Pi {
		_, err = s.applyPi(string(approved.Scope.Workspace), approved.Targets, nil, nil)
		read = s.readPi
	} else {
		written, err = s.applyCodex(approved.Targets, expectedCodex, wrapRename)
	}
	out := make([]p.Readback, 0, len(approved.Targets))
	var drifted driftError
	if errors.As(err, &drifted) {
		for _, t := range approved.Targets {
			out = append(out, p.Readback{
				Target: t,
				Entry:  p.VerificationFailed,
				Index:  p.NotApplicable,
				Rule:   p.NotApplicable,
				Issues: []p.Issue{issue(t.Path, err)},
			})
		}
		return out, nil
	}
	verified := err == nil
	for _, t := range approved.Targets {
		rb := read(t)
		if err != nil {
			rb.Issues = append(rb.Issues, issue(t.Path, err))
		}
		if len(rb.Issues) > 0 || rb.Entry != p.Verified {
			verified = false
		}
		out = append(out, rb)
	}
	if !verified {
		written = nil
	}
	return out, written
}

// ApplyPiProjectChecked 在写入任何 Pi 索引、扩展或配置前核对 Pi 配置快照，外改时零写入。
func (s *Projection) ApplyPiProjectChecked(approved p.Impact, current p.Records, expectedPi *PiConfigSnapshot, wrapRename func(func() error) error) ([]p.Readback, *PiConfigSnapshot) {
	host := approved.Scope.Host
	if host != p.Pi {
		return rejectAll(approved.Targets, "ApplyPiProjectChecked 仅适用于 Pi 项目配置。"), nil
	}
	entries := discovery.ScanProjects(s.locations.Home, current.ProjectRoots).Entries
	for _, t := range approved.Targets {
		if !slices.ContainsFunc(entries, func(e p.Entry) bool {
			return e.Workspace == approved.Scope.Workspace && string(e.Dir) == t.Path && slices.Contains(e.Hosts, host)
		}) {
			return rejectAll(approved.Targets, fmt.Sprintf("%s 不在已确认项目 %q 中供 %s 读取。请重新扫描后从该项目设置重新选择。", t.Path, approved.Scope.Workspace, host)), nil
		}
	}
	support := hostprofile.Support(p.Profile{Host: host}, approved.Scope)
	for _, t := range approved.Targets {
		if t.Claim.Host != host || !slices.Contains(support.Levels, t.Claim.Level) {
			reason := cmp.Or(support.Limit, fmt.Sprintf("项目中的 %s 不支持该档位，可选 %s。请改选后重试。", host, levelNames(support.Levels)))
			return rejectAll(approved.Targets, reason), nil
		}
	}
	if len(approved.Targets) == 0 {
		return nil, nil
	}
	written, err := s.applyPi(string(approved.Scope.Workspace), approved.Targets, expectedPi, wrapRename)
	var drifted driftError
	if errors.As(err, &drifted) {
		out := make([]p.Readback, 0, len(approved.Targets))
		for _, t := range approved.Targets {
			out = append(out, p.Readback{
				Target: t,
				Entry:  p.VerificationFailed,
				Index:  p.NotApplicable,
				Rule:   p.NotApplicable,
				Issues: []p.Issue{issue(t.Path, drifted.err)},
			})
		}
		return out, nil
	}
	out := make([]p.Readback, 0, len(approved.Targets))
	verified := err == nil
	for _, t := range approved.Targets {
		rb := s.readPi(t)
		if err != nil {
			rb.Issues = append(rb.Issues, issue(t.Path, err))
		}
		if len(rb.Issues) > 0 || rb.Entry != p.Verified {
			verified = false
		}
		out = append(out, rb)
	}
	if !verified {
		written = nil
	}
	return out, written
}

func rejectAll(targets []p.InstallTarget, reason string) []p.Readback {
	out := make([]p.Readback, 0, len(targets))
	for _, t := range targets {
		out = append(out, p.Readback{Target: t, Entry: p.VerificationFailed, Index: p.NotApplicable, Rule: p.NotApplicable,
			Issues: []p.Issue{{Path: t.Path, Reason: reason}}})
	}
	return out
}

func levelNames(levels []p.ExposureLevel) string {
	names := make([]string, len(levels))
	for i, l := range levels {
		names[i] = string(l)
	}
	return strings.Join(names, "、")
}

type piConfig struct {
	Skills         map[string]p.ExposureLevel `json:"skills"`
	SkillMeta      map[string]piMeta          `json:"skillMeta"`
	ProjectIndexes map[string]piIndex         `json:"projectIndexes"`
}

type piMeta struct {
	Name        string `json:"name"`
	ProjectRoot string `json:"projectRoot"`
}

type piIndex struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	FilePath    string `json:"filePath"`
	BaseDir     string `json:"baseDir"`
}

type piRow struct{ name, description, file string }

func (s *Projection) piPaths() (config, extension, indexes string) {
	agent := filepath.Join(s.locations.Home, ".pi", "agent")
	return filepath.Join(agent, piConfigName), filepath.Join(agent, "extensions", piExtension, "index.ts"),
		filepath.Join(s.locations.ConfigDir, "com.dimon.kitmesh", projectIndexes, "pi")
}

func (s *Projection) applyPi(workspace string, targets []p.InstallTarget, expected *PiConfigSnapshot, wrapRename func(func() error) error) (*PiConfigSnapshot, error) {
	cfgPath, extPath, indexRoot := s.piPaths()
	before, existed, err := readOptional(cfgPath)
	if err != nil {
		return nil, err
	}
	if expected != nil && (existed != expected.Existed || !bytes.Equal(before, expected.Data)) {
		return nil, driftError{blocked(cfgPath, "文件在预览后已变化，未覆盖。请核对当前内容后重新确认。")}
	}
	old, err := parsePi(cfgPath, before, existed)
	if err != nil {
		return nil, err
	}

	// 以实际磁盘配置为未选基线，仅按 targets 更新或删除本次所选路径；不按全量登记重建未选项。
	next := piConfig{
		Skills:         maps.Clone(old.Skills),
		SkillMeta:      maps.Clone(old.SkillMeta),
		ProjectIndexes: maps.Clone(old.ProjectIndexes),
	}
	if next.Skills == nil {
		next.Skills = map[string]p.ExposureLevel{}
	}
	if next.SkillMeta == nil {
		next.SkillMeta = map[string]piMeta{}
	}
	if next.ProjectIndexes == nil {
		next.ProjectIndexes = map[string]piIndex{}
	}

	for _, t := range targets {
		file := filepath.Join(t.Path, "SKILL.md")
		if t.Claim.Level == p.Direct {
			delete(next.Skills, file)
			delete(next.SkillMeta, file)
			continue
		}
		name, _, metaErr := discovery.Metadata(file)
		if metaErr != nil {
			return nil, blocked(file, metaErr.Error())
		}
		name = cmp.Or(name, filepath.Base(t.Path))
		next.Skills[file] = t.Claim.Level
		next.SkillMeta[file] = piMeta{Name: name, ProjectRoot: workspace}
	}

	// 仅核对并更新当前受影响工作区（workspace）的按需索引；不生成、遍历或清理任何其他项目的索引。
	var workspaceRows []piRow
	for _, file := range slices.Sorted(maps.Keys(next.Skills)) {
		if next.Skills[file] != p.Indexed {
			continue
		}
		meta, hasMeta := next.SkillMeta[file]
		if !hasMeta || meta.ProjectRoot == "" {
			return nil, blocked(cfgPath, fmt.Sprintf("Pi 项目配置包含按需技能 %s 但缺少项目归属，无法安全合并。请核对或清理该条目后重试。", file))
		}
		if meta.ProjectRoot != workspace {
			continue
		}
		name, description, metaErr := discovery.Metadata(file)
		if metaErr != nil {
			return nil, blocked(file, fmt.Sprintf("无法读取按需技能以安全合并索引，未改动文件。请修复或移除该条目后重试。%v", metaErr))
		}
		name = cmp.Or(name, meta.Name, filepath.Base(filepath.Dir(file)))
		workspaceRows = append(workspaceRows, piRow{name, description, file})
	}

	wsIndexDir := filepath.Join(indexRoot, projectHash(workspace))
	if len(workspaceRows) > 0 {
		entry, err := writePiIndex(wsIndexDir, workspace, workspaceRows)
		if err != nil {
			return nil, err
		}
		next.ProjectIndexes[workspace] = entry
	} else {
		delete(next.ProjectIndexes, workspace)
	}

	if len(next.Skills) > 0 {
		if err := writeOwned(extPath, []byte(piExtensionSource)); err != nil {
			return nil, err
		}
	}
	writtenData, writtenExisted := slices.Clone(before), existed
	if len(next.Skills) > 0 || existed {
		data, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return nil, err
		}
		if data = append(data, '\n'); !bytes.Equal(data, before) {
			if err := replaceFileWithHook(cfgPath, before, existed, data, wrapRename); err != nil {
				return nil, err
			}
			writtenData, writtenExisted = data, true
		}
	}
	if len(workspaceRows) == 0 {
		if err := os.RemoveAll(wsIndexDir); err != nil {
			return nil, err
		}
	}
	return &PiConfigSnapshot{Path: cfgPath, Existed: writtenExisted, Data: writtenData}, nil
}

func parsePi(path string, data []byte, existed bool) (piConfig, error) {
	var cfg piConfig
	if !existed {
		return cfg, nil
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		reason := "Pi 项目配置不可解析。请修复或移走该文件后重试。"
		if len(data) == 0 {
			reason = "Pi 项目配置不可解析，文件为空。请修复或移走该文件后重试。"
		}
		return cfg, issueError{Path: path, Reason: reason, RawErr: err.Error()}
	}
	return cfg, nil
}

func projectHash(root string) string {
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:8])
}

func writePiIndex(dir, root string, rows []piRow) (piIndex, error) {
	slices.SortFunc(rows, func(a, b piRow) int { return cmp.Compare(a.file, b.file) })
	catalog := filepath.Join(dir, "catalog.tsv")
	var b strings.Builder
	b.WriteString("name\tdescription\tskill_md_path\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "%s\t%s\t%s\n", tsvCell(r.name), tsvCell(r.description), tsvCell(r.file))
	}
	if err := writeOwned(catalog, []byte(b.String())); err != nil {
		return piIndex{}, err
	}
	description := fmt.Sprintf("On-demand index for %s project skills (%d skills). Read catalog.tsv to find matching project skills.",
		filepath.Base(root), len(rows))
	skill := filepath.Join(dir, "SKILL.md")
	text := fmt.Sprintf("---\nname: %s\ndescription: %s\n---\n\nRead `%s` to search project skills by name and description, then read the matched `skill_md_path` directly.\n",
		piIndexName, strconv.Quote(description), catalog)
	if err := writeOwned(skill, []byte(text)); err != nil {
		return piIndex{}, err
	}
	return piIndex{Name: piIndexName, Description: description, FilePath: skill, BaseDir: dir}, nil
}

func tsvCell(s string) string {
	return strings.NewReplacer("\t", " ", "\r", " ", "\n", " ").Replace(s)
}

func (s *Projection) readPi(t p.InstallTarget) p.Readback {
	rb := p.Readback{Target: t, Index: p.NotApplicable, Rule: p.NotApplicable, Entry: p.VerificationFailed}
	cfgPath, extPath, _ := s.piPaths()
	file := filepath.Join(t.Path, "SKILL.md")
	data, existed, err := readOptional(cfgPath)
	if err != nil {
		rb.Issues = append(rb.Issues, issue(cfgPath, err))
		return rb
	}
	cfg, err := parsePi(cfgPath, data, existed)
	if err != nil {
		rb.Issues = append(rb.Issues, issue(cfgPath, err))
		return rb
	}
	if t.Claim.Level == p.Direct {
		if _, ok := cfg.Skills[file]; ok {
			rb.Issues = append(rb.Issues, p.Issue{Path: cfgPath, Reason: "Pi 项目配置仍限制该技能。请重新应用。"})
		} else {
			rb.Entry = p.Verified
		}
		return rb
	}
	switch gap := piExtensionGap(extPath); {
	case gap != (p.Issue{}):
		rb.Issues = append(rb.Issues, gap)
	case cfg.Skills[file] != t.Claim.Level:
		rb.Issues = append(rb.Issues, p.Issue{Path: cfgPath, Reason: "Pi 项目配置未记下该档位。请重新应用。"})
	default:
		rb.Entry = p.Verified
	}
	if t.Claim.Level != p.Indexed {
		return rb
	}
	rb.Index = p.VerificationFailed
	entry := cfg.ProjectIndexes[cfg.SkillMeta[file].ProjectRoot]
	rows, gap := piIndexRows(cfgPath, entry)
	switch {
	case gap != (p.Issue{}):
		rb.Issues = append(rb.Issues, gap)
	case !piIndexContains(rows, file):
		rb.Issues = append(rb.Issues, p.Issue{Path: filepath.Join(entry.BaseDir, "catalog.tsv"), Reason: "项目索引缺少该技能。请重新应用。"})
	default:
		rb.Index = p.Verified
	}
	return rb
}

func (s *Projection) codexPath() string {
	return filepath.Join(s.locations.Home, ".codex", "config.toml")
}

func (s *Projection) applyCodex(targets []p.InstallTarget, expected *CodexConfigSnapshot, wrapRename func(func() error) error) (*CodexConfigSnapshot, error) {
	path := s.codexPath()
	before, existed, err := readOptional(path)
	if err != nil {
		return nil, err
	}
	if expected != nil && (existed != expected.Existed || !bytes.Equal(before, expected.Data)) {
		return nil, driftError{blocked(path, "文件在预览后已变化，未覆盖。请核对当前内容后重新确认。")}
	}
	levels, err := parseCodexProjectConfig(path, before)
	if err != nil {
		return nil, err
	}
	disabled, restore := make(map[string]bool), make(map[string]bool)
	for _, t := range targets {
		file := filepath.Join(t.Path, "SKILL.md")
		if gap := levels[file].Gap; gap != (p.Issue{}) {
			gap.Reason += "。请核对后重新选择。"
			return nil, issueError(gap)
		}
		if t.Claim.Level == p.Direct {
			restore[file] = true
		} else {
			disabled[file] = true
		}
	}
	after := mergeCodex(string(before), disabled, restore)
	if strings.TrimSuffix(after, "\n") == strings.TrimSuffix(string(before), "\n") {
		return &CodexConfigSnapshot{Path: path, Existed: existed, Data: slices.Clone(before)}, nil
	}
	data := []byte(after)
	merged, err := parseCodexProjectConfig(path, data)
	if err != nil {
		return nil, blocked(path, "无法安全合并 Codex 项目配置。请核对 skills.config 的写法后重新选择。")
	}
	for _, t := range targets {
		config := merged[filepath.Join(t.Path, "SKILL.md")]
		if config.Gap != (p.Issue{}) || cmp.Or(config.Level, p.Direct) != t.Claim.Level {
			return nil, blocked(path, "Codex 合并结果与目标档位不符。请核对 "+t.Path+" 的 skills.config 条目后重新选择。")
		}
	}
	if err := codexBackupOnce(path, before, existed); err != nil {
		return nil, err
	}
	if err := replaceFileWithHook(path, before, existed, data, wrapRename); err != nil {
		return nil, err
	}
	return &CodexConfigSnapshot{Path: path, Existed: true, Data: data}, nil
}

// codexBackupOnce 首次写入前保留单槽备份。原文件不存在时只留空标记，供恢复时删除整份配置。
func codexBackupOnce(path string, before []byte, existed bool) error {
	for _, name := range []string{path + codexBackup, path + codexNoBackup} {
		if _, err := os.Lstat(name); err == nil || !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	name, data := path+codexBackup, before
	if !existed {
		name, data = path+codexNoBackup, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeArtifact(artifact{path: name, data: data})
}

// mergeCodex 按 SKILL.md 绝对路径合并 [[skills.config]]。停用项写 enabled = false；
// 恢复时只删除内容与 KitMesh 写入完全一致的自有段，其他段只改 enabled。其余行原样保留。
func mergeCodex(text string, disabled, restore map[string]bool) string {
	var lines []string
	if text != "" {
		lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	}
	handled := make(map[string]bool)
	var out []string
	for i := 0; i < len(lines); {
		if !codexHeader(lines[i]) {
			out = append(out, lines[i])
			i++
			continue
		}
		end := codexBlockEnd(lines, i)
		block := lines[i:end]
		i = end
		path, ok := codexBlockPath(block)
		switch {
		case ok && disabled[path]:
			handled[path] = true
			out = append(out, setEnabled(block, "false")...)
		case ok && restore[path] && slices.Equal(trimBlank(block), codexEntry(path)):
			tail := block[len(trimBlank(block)):]
			if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) == "" {
				out = out[:n-1]
			} else if n == 0 {
				tail = nil
			}
			out = append(out, tail...)
		case ok && restore[path]:
			out = append(out, setEnabled(block, "true")...)
		default:
			out = append(out, block...)
		}
	}
	for _, path := range slices.Sorted(maps.Keys(disabled)) {
		if handled[path] {
			continue
		}
		if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) != "" {
			out = append(out, "")
		}
		out = append(out, codexEntry(path)...)
	}
	if len(out) == 0 {
		return ""
	}
	if text == "" || strings.HasSuffix(text, "\n") {
		out = append(out, "")
	}
	return strings.Join(out, "\n")
}

func codexEntry(path string) []string {
	return []string{codexOwned, "path = " + strconv.Quote(path), "enabled = false"}
}

func codexHeader(line string) bool {
	head, _, _ := strings.Cut(strings.TrimSpace(line), "#")
	return strings.TrimSpace(head) == "[[skills.config]]"
}

func codexBlockEnd(lines []string, start int) int {
	end := start + 1
	for end < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[end]), "[") {
		end++
	}
	return end
}

func trimBlank(block []string) []string {
	n := len(block)
	for n > 1 && strings.TrimSpace(block[n-1]) == "" {
		n--
	}
	return block[:n]
}

func codexKey(line string) (string, string, bool) {
	key, value, ok := strings.Cut(line, "=")
	if !ok || strings.HasPrefix(strings.TrimSpace(line), "#") {
		return "", "", false
	}
	return strings.Trim(strings.TrimSpace(key), `"'`), strings.TrimSpace(value), true
}

func codexBlockPath(block []string) (string, bool) {
	for _, line := range block[1:] {
		key, value, ok := codexKey(line)
		if !ok || key != "path" {
			continue
		}
		if strings.HasPrefix(value, "'") {
			literal, _, found := strings.Cut(value[1:], "'")
			return literal, found
		}
		quoted, err := strconv.QuotedPrefix(value)
		if err != nil {
			return "", false
		}
		path, err := strconv.Unquote(quoted)
		return path, err == nil
	}
	return "", false
}

func setEnabled(block []string, value string) []string {
	out := slices.Clone(block)
	for i := 1; i < len(out); i++ {
		if key, _, ok := codexKey(out[i]); ok && key == "enabled" {
			// 只替换等号后的布尔值，键、空白与行尾注释原样保留。
			eq := strings.Index(out[i], "=") + 1
			rest := strings.TrimLeft(out[i][eq:], " \t")
			start := len(out[i]) - len(rest)
			end := strings.IndexAny(rest, " \t#\r")
			if end < 0 {
				end = len(rest)
			}
			out[i] = out[i][:start] + value + rest[end:]
			return out
		}
	}
	return slices.Insert(out, 1, "enabled = "+value)
}

func (s *Projection) readCodex(t p.InstallTarget) p.Readback {
	rb := p.Readback{Target: t, Index: p.NotApplicable, Rule: p.NotApplicable, Entry: p.VerificationFailed}
	target := ProjectTarget{SurfaceScope: p.SurfaceScope{Host: p.Codex}, Dir: p.CanonicalPath(t.Path)}
	config := s.codexProjectReader(nil)(target, "")
	switch {
	case config.Gap != (p.Issue{}):
		rb.Issues = append(rb.Issues, config.Gap)
	case config.Level == t.Claim.Level:
		rb.Entry = p.Verified
	default:
		rb.Issues = append(rb.Issues, p.Issue{Path: s.codexPath(), Reason: "Codex 配置未体现该档位。请重新应用。"})
	}
	return rb
}

// readOptional 只读取普通文件。缺失返回 existed=false；链接或目录拒绝替换，避免写穿到他处。
func readOptional(path string) (data []byte, existed bool, err error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, true, blocked(path, "该位置不是普通文件，KitMesh 不替换它。请改回普通文件后重试。")
	}
	data, err = os.ReadFile(path)
	return data, true, err
}

// writeOwned 写入 KitMesh 独占的文件，内容相同时不写。
func writeOwned(path string, data []byte) error {
	before, existed, err := readOptional(path)
	if err != nil || (existed && bytes.Equal(before, data)) {
		return err
	}
	return replaceFile(path, before, existed, data)
}

// replaceFile 经同目录临时文件原子替换。替换前复核原字节，读取后被改动则拒写。
func replaceFile(path string, before []byte, existed bool, data []byte) error {
	return replaceFileWithHook(path, before, existed, data, nil)
}

func replaceFileWithHook(path string, before []byte, existed bool, data []byte, wrapRename func(func() error) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	perm := os.FileMode(0o644)
	if info, err := os.Lstat(path); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".kitmesh-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	if err := errors.Join(writeErr, tmp.Chmod(perm), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	commit := func() error {
		now, still, err := readOptional(path)
		if err != nil {
			return err
		}
		if still != existed || !bytes.Equal(now, before) {
			return driftError{blocked(path, "文件在 KitMesh 读取后已变化，未覆盖。请检查当前内容后重新确认。")}
		}
		return os.Rename(tmp.Name(), path)
	}
	if wrapRename != nil {
		return wrapRename(commit)
	}
	return commit()
}

// piExtensionSource 的首轮过滤、索引注入和停用拦截只作用于当前工作区。
const piExtensionSource = `// KitMesh managed Pi extension for project-scoped skill exposure (schema v1).
import fs from "node:fs";
import path from "node:path";

export default function (pi: any) {
  const agentDir = process.env.PI_CODING_AGENT_DIR || path.join(process.env.HOME || "", ".pi", "agent");
  const cfgPath = path.join(agentDir, "kitmesh-project-skills.json");

  function loadCfg(): any {
    try {
      return JSON.parse(fs.readFileSync(cfgPath, "utf8"));
    } catch {
      return { skills: {}, skillMeta: {}, projectIndexes: {} };
    }
  }

  function real(p: string): string {
    try {
      return fs.realpathSync(p);
    } catch {
      return path.resolve(p);
    }
  }
  function inside(cwd: string, root: string): boolean {
    if (typeof cwd !== "string" || typeof root !== "string" || !cwd.trim() || !root.trim()) return false;
    const r = real(root);
    return cwd === r || cwd.startsWith(r.endsWith(path.sep) ? r : r + path.sep);
  }

  pi.on("before_agent_start", async (event: any, ctx: any) => {
    const cfg = loadCfg();
    const opts = event.systemPromptOptions;
    if (!opts || !Array.isArray(opts.skills)) return;
    const cwd = real(opts.cwd || ctx.cwd || process.cwd());
    const hidden = new Set<string>();
    for (const [skillPath, level] of Object.entries(cfg.skills || {})) {
      if (level === "indexed" || level === "manualOnly" || level === "disabled") {
        const meta = (cfg.skillMeta || {})[skillPath];
        if (meta && inside(cwd, meta.projectRoot)) hidden.add(real(skillPath));
      }
    }
    opts.skills = opts.skills.filter((s: any) => !hidden.has(real(s.filePath || "")));
    for (const [projRoot, idxSkill] of Object.entries(cfg.projectIndexes || {})) {
      if (inside(cwd, projRoot)) opts.skills.push(idxSkill);
    }
  });

  pi.on("input", async (event: any, ctx: any) => {
    const text = (event.text || "").trim();
    if (!text.startsWith("/skill:")) return { action: "continue" };
    const name = text.slice("/skill:".length).split(/\s+/)[0];
    const cfg = loadCfg();
    const cwd = real(ctx.cwd || process.cwd());
    for (const [skillPath, level] of Object.entries(cfg.skills || {})) {
      if (level !== "disabled") continue;
      const meta = (cfg.skillMeta || {})[skillPath];
      if (meta && meta.name === name && inside(cwd, meta.projectRoot)) return { action: "handled" };
    }
    return { action: "continue" };
  });
}
`
