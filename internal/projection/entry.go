package projection

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

const markerName = ".kitmesh-managed.json"

// isolationPolicy 是非常驻档位关闭宿主隐式调用的策略文件内容。
const isolationPolicy = "policy:\n  allow_implicit_invocation: false\n"

const isolationHeader = "disable-model-invocation: true"

type marker struct {
	SchemaVersion int             `json:"schemaVersion"`
	Kind          string          `json:"kind"`
	Host          p.Host          `json:"host"`
	Source        p.SourceKey     `json:"skillSourceKey,omitempty"`
	Relative      *string         `json:"repositoryRelativePath,omitempty"`
	Root          p.CanonicalPath `json:"upstreamCheckoutCanonicalPath,omitempty"`
	BodyHash      string          `json:"generatedBodySHA256,omitempty"`
}

func entryMarker(t p.InstallTarget, body []byte) marker {
	return marker{
		SchemaVersion: 1, Kind: "skill-projection", Host: t.Claim.Host, Source: t.Claim.ID.Source,
		Relative: &t.Claim.ID.RelativeDir, Root: t.Root, BodyHash: bodyHash(body),
	}
}

func bodyHash(body []byte) string { return fmt.Sprintf("%x", sha256.Sum256(body)) }

func (m marker) matches(t p.InstallTarget) bool {
	return m.SchemaVersion == 1 && m.Kind == "skill-projection" && m.Host == t.Claim.Host &&
		m.Source == t.Claim.ID.Source && m.Relative != nil && *m.Relative == t.Claim.ID.RelativeDir &&
		m.Root != "" && pathmatch.Directory(string(m.Root), string(t.Root))
}

func readMarker(path string) (marker, error) {
	m, _, err := readMarkerFile(path)
	return m, err
}

type markerBodyHashTypeError struct{ issueError }

func (e markerBodyHashTypeError) Unwrap() error { return e.issueError }

func readMarkerFile(path string) (marker, []byte, error) {
	var m marker
	data, err := readRegular(path)
	if err != nil {
		return m, nil, err
	}
	if err := json.Unmarshal(data, &m); err != nil {
		problem := issueError{Path: path, Reason: "受管标记无法解析。请恢复原标记后重新确认。"}
		var field *json.UnmarshalTypeError
		if errors.As(err, &field) && field.Field == "generatedBodySHA256" {
			return m, nil, markerBodyHashTypeError{problem}
		}
		return m, nil, problem
	}
	return m, data, nil
}

type artifact struct {
	path string
	data []byte
	link string
	// source 记下链接所指原件项的类型、可执行位、字节摘要或链接目标，供确认摘要比对；目录只记类型，不追踪其内容。
	source string
}

type entryFiles struct {
	owner marker
	files []artifact
}

func filesFor(t p.InstallTarget, entry p.Entry) (entryFiles, error) {
	return filesForFormat(t, entry, false)
}

func filesForFormat(t p.InstallTarget, entry p.Entry, legacy bool) (entryFiles, error) {
	var out entryFiles
	doc, err := discovery.ReadScannedText(entry.Dir, entry.DirectoryID, "SKILL.md")
	if err != nil {
		return out, err
	}
	body, err := renderFormat(doc.Text, entry.Description, t.Claim.Level, legacy)
	if err != nil {
		return out, blocked(doc.Path, err.Error())
	}
	owner := entryMarker(t, body)
	data, err := json.Marshal(owner)
	if err != nil {
		return out, err
	}
	out.owner = owner
	out.files = []artifact{{path: filepath.Join(t.Path, markerName), data: data},
		{path: filepath.Join(t.Path, "SKILL.md"), data: body}}
	links, err := resources(string(entry.Dir), t.Path, "SKILL.md", "agents", markerName, ".git")
	if err != nil {
		return out, err
	}
	out.files = append(out.files, links...)
	sourceAgents := filepath.Join(string(entry.Dir), "agents")
	targetAgents := filepath.Join(t.Path, "agents")
	if exists, err := directory(sourceAgents); err != nil {
		return out, err
	} else if exists {
		links, err := resources(sourceAgents, targetAgents, "openai.yaml")
		if err != nil {
			return out, err
		}
		out.files = append(out.files, links...)
	}
	if t.Claim.Level != p.Direct {
		out.files = append(out.files, artifact{path: filepath.Join(targetAgents, "openai.yaml"), data: []byte(isolationPolicy)})
	}
	return out, nil
}

func resources(source, target string, excluded ...string) ([]artifact, error) {
	entries, err := os.ReadDir(source)
	if err != nil {
		return nil, err
	}
	var files []artifact
	for _, entry := range entries {
		if !slices.Contains(excluded, entry.Name()) {
			link := filepath.Join(source, entry.Name())
			facts, err := sourceFacts(link)
			if err != nil {
				return nil, err
			}
			files = append(files, artifact{path: filepath.Join(target, entry.Name()), link: link, source: facts})
		}
	}
	return files, nil
}

type entryLine struct {
	text, ending string
}

func splitEntryLines(text, separator string, legacy bool) []entryLine {
	parts := strings.SplitAfter(text, separator)
	lines := make([]entryLine, 0, len(parts))
	for _, part := range parts {
		body, terminated := strings.CutSuffix(part, separator)
		line := entryLine{text: body}
		if terminated {
			line.ending = separator
			if !legacy && strings.HasSuffix(body, "\r") {
				line.text = strings.TrimSuffix(body, "\r")
				line.ending = "\r\n"
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// render 保留上游正文及其他头字段，只改宿主隔离字段和需要转义的简介。
func render(text, description string, level p.ExposureLevel) ([]byte, error) {
	return renderFormat(text, description, level, false)
}

func renderFormat(text, description string, level p.ExposureLevel, legacy bool) ([]byte, error) {
	separator := "\n"
	if legacy && strings.HasSuffix(strings.SplitN(text, "\n", 2)[0], "\r") {
		separator = "\r\n"
	}
	lines := splitEntryLines(text, separator, legacy)
	end, indent := entryHeader(lines, len(text))
	if end == len(lines) {
		return nil, errors.New("技能文件头已变化。请恢复原件后重新确认。")
	}
	header := lines[1:end]
	var out strings.Builder
	out.WriteString(lines[0].text)
	out.WriteString(lines[0].ending)
	for i := 0; i < len(header); i++ {
		line := header[i]
		field := strings.TrimLeft(line.text, " ")
		key, value, _ := strings.Cut(field, ":")
		if len(line.text)-len(field) == indent {
			switch strings.Trim(strings.TrimSpace(key), "'\"") {
			case "disable-model-invocation":
				for i+1 < len(header) && strings.HasPrefix(header[i+1].text, strings.Repeat(" ", indent+1)) {
					i++
				}
				continue
			case "description":
				value = strings.TrimSpace(value)
				if value != "" && !strings.ContainsRune("\"'|>[{!&*#", rune(value[0])) &&
					(strings.Contains(description, ": ") || strings.Contains(description, ":\t")) {
					line.text = strings.Repeat(" ", indent) + "description: '" + strings.ReplaceAll(description, "'", "''") + "'"
				}
			}
		}
		out.WriteString(line.text)
		out.WriteString(line.ending)
	}
	if level != p.Direct {
		out.WriteString(strings.Repeat(" ", indent) + isolationHeader + lines[0].ending)
	}
	for _, line := range lines[end:] {
		out.WriteString(line.text)
		out.WriteString(line.ending)
	}
	return []byte(out.String()), nil
}

func entryHeader(lines []entryLine, textSize int) (end, indent int) {
	indent = textSize
	for end = 1; end < len(lines); end++ {
		line := lines[end].text
		if strings.TrimSpace(line) == "---" {
			break
		}
		field := strings.TrimLeft(line, " ")
		if _, _, ok := strings.Cut(field, ":"); ok && !strings.HasPrefix(field, "#") {
			indent = min(indent, len(line)-len(field))
		}
	}
	return end, indent
}

func isolatedEntryBody(body []byte) bool {
	lines := splitEntryLines(string(body), "\n", false)
	end, indent := entryHeader(lines, len(body))
	return strings.TrimSpace(lines[0].text) == "---" && end > 1 && end < len(lines) &&
		lines[end-1].text == strings.Repeat(" ", indent)+isolationHeader
}

func directory(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.IsDir() {
		return false, blocked(path, "此位置不是实际目录。请移走占位后重新确认。")
	}
	return true, nil
}

func readRegular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, blocked(path, "此位置不是普通文件。请移走占位或恢复原文件后重新确认。")
	}
	return os.ReadFile(path)
}

func (a artifact) missing() (bool, error) {
	return a.missingWithRecovery("")
}

func (a artifact) missingWithRecovery(recovery string) (bool, error) {
	if a.link == "" {
		data, err := readRegular(a.path)
		if errors.Is(err, os.ErrNotExist) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if !bytes.Equal(data, a.data) {
			if recovery == "" {
				recovery = "请保留修改并恢复受管内容后重新确认。"
			}
			return false, blocked(a.path, "文件内容与已确认产物不符。"+recovery)
		}
		return false, nil
	}
	actual, err := os.Readlink(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil || actual != a.link {
		return false, blocked(a.path, "资源入口未指向已确认原件。请移走占位后重新确认。")
	}
	return false, nil
}

func (f entryFiles) inspect(t p.InstallTarget, authorized bool) ([]artifact, error) {
	exists, err := directory(t.Path)
	if err != nil {
		return nil, err
	}
	if !exists {
		return f.files, nil
	}
	path := filepath.Join(t.Path, markerName)
	got, err := readMarker(path)
	if err != nil || !authorized || !got.matches(t) {
		return nil, blocked(path, "无法核实该入口的宿主、原件或所有权。请保留现有内容并改选，或恢复原标记。")
	}
	return f.inspectOwned(t, got, "")
}

func (f entryFiles) inspectOwned(t p.InstallTarget, got marker, recovery string) ([]artifact, error) {
	path := filepath.Join(t.Path, markerName)
	if got.BodyHash != "" && got.BodyHash != f.owner.BodyHash {
		return nil, blocked(path, "标记的正文摘要与原件不符。请核对原标记及正文后重新确认。")
	}
	agents := filepath.Join(t.Path, "agents")
	if _, err := directory(agents); err != nil {
		return nil, err
	}
	if t.Claim.Level == p.Direct {
		policy := filepath.Join(agents, "openai.yaml")
		if _, err := os.Lstat(policy); !errors.Is(err, os.ErrNotExist) {
			return nil, blocked(policy, "常驻入口有额外的宿主策略。请核对并移走该文件后重选。")
		}
	}
	var missing []artifact
	for _, file := range f.files[1:] {
		absent, err := file.missingWithRecovery(recovery)
		if err != nil {
			return nil, err
		}
		if absent {
			missing = append(missing, file)
		}
	}
	if got.BodyHash == "" && len(missing) > 0 && missing[0].path == filepath.Join(t.Path, "SKILL.md") {
		return nil, blocked(path, "标记缺少正文摘要，无法核实待补正文。请恢复原件和入口后重新确认。")
	}
	return missing, nil
}

func writeArtifact(file artifact) error {
	if file.link != "" {
		return os.Symlink(file.link, file.path)
	}
	f, err := os.OpenFile(file.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(file.data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		_ = os.Remove(file.path)
		return err
	}
	return nil
}

func installEntry(path string, missing []artifact) error {
	if missing[0].path == filepath.Join(path, markerName) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.Mkdir(path, 0o755); err != nil {
			return err
		}
	}
	for _, file := range missing {
		if err := os.MkdirAll(filepath.Dir(file.path), 0o755); err != nil {
			return err
		}
		if err := writeArtifact(file); err != nil {
			return err
		}
	}
	return nil
}

func sourceFacts(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		dest, err := os.Readlink(path)
		return "link:" + dest, err
	case info.IsDir():
		return "dir", nil
	}
	data, err := os.ReadFile(path)
	return fmt.Sprintf("file:%o:%s", info.Mode()&0o111, bodyHash(data)), err
}
