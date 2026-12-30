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

type driftError struct{ err error }

func (e driftError) Error() string { return e.err.Error() }
func (e driftError) Unwrap() error { return e.err }

// ApplyProject 按已核准的项目档位调和本机宿主设置（ADR 0014），只写用户目录和应用支持目录，不写项目目录。
//
// approved.Scope.Workspace 是项目工作区，Scope.Host 取 Pi 或 Codex，Operation 为 ProjectLevel。
// 每个 Target.Path 是项目技能的规范目录，与 ProjectClaim.Path 相同；Target.Claim 给出宿主和目标档位。
// current 是本批提交前的登记。宿主配置跨项目共用，因此按 current.ProjectClaims 叠加本批得到完整期望。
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
	desired := make(map[string]p.ExposureLevel)
	for _, c := range current.ProjectClaims {
		if c.Host == host {
			desired[string(c.Path)] = c.Level
		}
	}
	for _, t := range approved.Targets {
		if t.Claim.Level == p.Direct {
			delete(desired, t.Path)
		} else {
			desired[t.Path] = t.Claim.Level
		}
	}
	var err error
	var written *CodexConfigSnapshot
	read := s.readCodex
	if host == p.Pi {
		err = s.applyPi(string(approved.Scope.Workspace), approved.Targets, desired)
		read = s.readPi
	} else {
		written, err = s.applyCodex(approved.Targets, desired, expectedCodex, wrapRename)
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

func (s *Projection) applyPi(workspace string, targets []p.InstallTarget, desired map[string]p.ExposureLevel) error {
	cfgPath, extPath, indexRoot := s.piPaths()
	before, existed, err := readOptional(cfgPath)
	if err != nil {
		return err
	}
	old, err := parsePi(cfgPath, before)
	if err != nil {
		return err
	}
	roots := make(map[string]string)
	for file, meta := range old.SkillMeta {
		roots[filepath.Dir(file)] = meta.ProjectRoot
	}
	for _, t := range targets {
		roots[t.Path] = workspace
	}
	next := piConfig{Skills: map[string]p.ExposureLevel{}, SkillMeta: map[string]piMeta{}, ProjectIndexes: map[string]piIndex{}}
	indexed := make(map[string][]piRow)
	for _, dir := range slices.Sorted(maps.Keys(desired)) {
		file := filepath.Join(dir, "SKILL.md")
		root, ok := roots[dir]
		if !ok {
			return blocked(file, "Pi 项目配置缺少该技能所属的项目。请在该项目中重新设置档位。")
		}
		name, description, err := discovery.Metadata(file)
		if err != nil {
			return blocked(file, err.Error())
		}
		name = cmp.Or(name, filepath.Base(dir))
		next.Skills[file] = desired[dir]
		next.SkillMeta[file] = piMeta{Name: name, ProjectRoot: root}
		if desired[dir] == p.Indexed {
			indexed[root] = append(indexed[root], piRow{name, description, file})
		}
	}
	keep := make(map[string]bool)
	for root, rows := range indexed {
		dir := filepath.Join(indexRoot, projectHash(root))
		keep[filepath.Base(dir)] = true
		entry, err := writePiIndex(dir, root, rows)
		if err != nil {
			return err
		}
		next.ProjectIndexes[root] = entry
	}
	if len(desired) > 0 {
		if err := writeOwned(extPath, []byte(piExtensionSource)); err != nil {
			return err
		}
	}
	if len(desired) > 0 || existed {
		data, err := json.MarshalIndent(next, "", "  ")
		if err != nil {
			return err
		}
		if data = append(data, '\n'); !bytes.Equal(data, before) {
			if err := replaceFile(cfgPath, before, existed, data); err != nil {
				return err
			}
		}
	}
	stale, err := os.ReadDir(indexRoot)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, e := range stale {
		if !keep[e.Name()] {
			if err := os.RemoveAll(filepath.Join(indexRoot, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func parsePi(path string, data []byte) (piConfig, error) {
	var cfg piConfig
	if len(data) > 0 && json.Unmarshal(data, &cfg) != nil {
		return cfg, blocked(path, "Pi 项目配置不可解析。请修复或移走该文件后重试。")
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
	data, _, err := readOptional(cfgPath)
	if err != nil {
		rb.Issues = append(rb.Issues, issue(cfgPath, err))
		return rb
	}
	cfg, err := parsePi(cfgPath, data)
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
	ext, _, err := readOptional(extPath)
	switch {
	case err != nil:
		rb.Issues = append(rb.Issues, issue(extPath, err))
	case string(ext) != piExtensionSource:
		rb.Issues = append(rb.Issues, p.Issue{Path: extPath, Reason: "Pi 扩展缺失或已变化。请重新应用。"})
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
	catalog := filepath.Join(entry.BaseDir, "catalog.tsv")
	rows, _, err := readOptional(catalog)
	switch {
	case entry.BaseDir == "":
		rb.Issues = append(rb.Issues, p.Issue{Path: cfgPath, Reason: "Pi 项目配置缺少该项目的索引。请重新应用。"})
	case err != nil:
		rb.Issues = append(rb.Issues, issue(catalog, err))
	case !strings.Contains(string(rows), "\t"+tsvCell(file)+"\n"):
		rb.Issues = append(rb.Issues, p.Issue{Path: catalog, Reason: "项目索引缺少该技能。请重新应用。"})
	default:
		rb.Index = p.Verified
	}
	return rb
}

func (s *Projection) codexPath() string {
	return filepath.Join(s.locations.Home, ".codex", "config.toml")
}

func (s *Projection) applyCodex(targets []p.InstallTarget, desired map[string]p.ExposureLevel, expected *CodexConfigSnapshot, wrapRename func(func() error) error) (*CodexConfigSnapshot, error) {
	path := s.codexPath()
	before, existed, err := readOptional(path)
	if err != nil {
		return nil, err
	}
	if expected != nil && (existed != expected.Existed || !bytes.Equal(before, expected.Data)) {
		return nil, driftError{blocked(path, "文件在预览后已变化，未覆盖。请核对当前内容后重新确认。")}
	}
	disabled := make(map[string]bool)
	for dir := range desired {
		disabled[filepath.Join(dir, "SKILL.md")] = true
	}
	restore := make(map[string]bool)
	for _, t := range targets {
		if t.Claim.Level == p.Direct {
			restore[filepath.Join(t.Path, "SKILL.md")] = true
		}
	}
	after := mergeCodex(string(before), disabled, restore)
	if strings.TrimSuffix(after, "\n") == strings.TrimSuffix(string(before), "\n") {
		return &CodexConfigSnapshot{Path: path, Existed: existed, Data: slices.Clone(before)}, nil
	}
	if err := codexBackupOnce(path, before, existed); err != nil {
		return nil, err
	}
	if err := replaceFileWithHook(path, before, existed, []byte(after), wrapRename); err != nil {
		return nil, err
	}
	return &CodexConfigSnapshot{Path: path, Existed: true, Data: []byte(after)}, nil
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

func codexEnabled(block []string) bool {
	enabled := true
	for _, line := range block[1:] {
		if key, value, ok := codexKey(line); ok && key == "enabled" {
			head, _, _ := strings.Cut(value, "#")
			enabled = strings.TrimSpace(head) != "false"
		}
	}
	return enabled
}

func (s *Projection) readCodex(t p.InstallTarget) p.Readback {
	rb := p.Readback{Target: t, Index: p.NotApplicable, Rule: p.NotApplicable, Entry: p.VerificationFailed}
	path := s.codexPath()
	data, _, err := readOptional(path)
	if err != nil {
		rb.Issues = append(rb.Issues, issue(path, err))
		return rb
	}
	file := filepath.Join(t.Path, "SKILL.md")
	enabled := true
	if data != nil {
		lines := strings.Split(string(data), "\n")
		for i := 0; i < len(lines); i++ {
			if !codexHeader(lines[i]) {
				continue
			}
			block := lines[i:codexBlockEnd(lines, i)]
			if got, ok := codexBlockPath(block); ok && got == file {
				enabled = codexEnabled(block)
			}
		}
	}
	if enabled == (t.Claim.Level == p.Direct) {
		rb.Entry = p.Verified
	} else {
		rb.Issues = append(rb.Issues, p.Issue{Path: path, Reason: "Codex 配置未体现该档位。请重新应用。"})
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

// piExtensionSource 是用户级 Pi 扩展，只注册 before_agent_start 与 input 两个钩子。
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
    const r = real(root);
    return cwd === r || cwd.startsWith(r + path.sep);
  }

  pi.on("before_agent_start", async (event: any, ctx: any) => {
    const cfg = loadCfg();
    const opts = event.systemPromptOptions;
    if (!opts || !Array.isArray(opts.skills)) return;
    const cwd = real(opts.cwd || ctx.cwd || process.cwd());
    const hidden = new Set<string>();
    for (const [skillPath, level] of Object.entries(cfg.skills || {})) {
      if (level === "indexed" || level === "manualOnly" || level === "disabled") {
        hidden.add(real(skillPath));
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
