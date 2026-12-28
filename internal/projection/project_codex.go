package projection

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

const codexProjectHeader = "[[skills.config]] # kitmesh-project-skills"

type codexConfigLine struct {
	start, from, to, end int
}

type codexProjectRule struct {
	header, path, enabled codexConfigLine
	value                 codexConfigLine
	fields                int
	children              bool
}

type codexEdit struct {
	start, end int
	text       string
}

func applyCodexProject(path string, choices map[p.CanonicalPath]p.ExposureLevel) error {
	file, err := openProjectFile(path)
	if err != nil {
		return err
	}
	source := string(file.data)
	rules, err := codexProjectRules(source)
	if err != nil {
		return projectConfigError(path, err)
	}
	newline := codexNewline(source)
	var edits []codexEdit
	var added strings.Builder
	for _, dir := range slices.Sorted(maps.Keys(choices)) {
		markdown := projectMarkdown(dir)
		enabled := choices[dir] == p.Direct
		want := strconv.FormatBool(enabled)
		quoted, err := json.Marshal(markdown)
		if err != nil {
			return err
		}
		entries := rules[markdown]
		if len(entries) > 1 {
			return blocked(path, "目标技能路径在 Codex 配置中重复。请保留所需条目后重新确认。")
		}
		if len(entries) == 0 {
			if !enabled {
				added.WriteString(ownedCodexRule(string(quoted), newline))
			}
			continue
		}
		rule := entries[0]
		switch {
		case enabled && rule.fields == 2 && !rule.children && rule.enabled.end > 0 &&
			source[rule.header.start:rule.enabled.end] == ownedCodexRule(string(quoted), codexNewline(source[rule.header.start:rule.header.end])):
			edits = append(edits, codexEdit{start: rule.header.start, end: rule.enabled.end})
		case rule.enabled.end != 0:
			if source[rule.value.from:rule.value.to] != want {
				edits = append(edits, codexEdit{rule.value.from, rule.value.to, want})
			}
		case !enabled:
			line := "enabled = false" + newline
			if !strings.HasSuffix(source[rule.header.start:rule.header.end], "\n") {
				line = newline + line
			}
			edits = append(edits, codexEdit{rule.header.end, rule.header.end, line})
		}
	}
	if added.Len() != 0 {
		text := added.String()
		if source != "" && !strings.HasSuffix(source, "\n") {
			text = newline + text
		}
		edits = append(edits, codexEdit{len(source), len(source), text})
	}
	if len(edits) == 0 {
		return nil
	}
	slices.SortStableFunc(edits, func(a, b codexEdit) int { return cmp.Compare(a.start, b.start) })
	var output strings.Builder
	cursor := 0
	for _, edit := range edits {
		output.WriteString(source[cursor:edit.start])
		output.WriteString(edit.text)
		cursor = edit.end
	}
	output.WriteString(source[cursor:])
	return file.replace([]byte(output.String()), file.saveCodexOriginal)
}

func codexNewline(text string) string {
	if line, _, _ := strings.Cut(text, "\n"); strings.HasSuffix(line, "\r") {
		return "\r\n"
	}
	return "\n"
}

func ownedCodexRule(quotedPath, newline string) string {
	return codexProjectHeader + newline + "path = " + quotedPath + newline + "enabled = false" + newline
}

func (file projectFile) saveCodexOriginal() error {
	const suffix = ".kitmesh-project-backup"
	for _, path := range []string{file.path + suffix, file.path + suffix + "-missing"} {
		original, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !original.Mode().IsRegular() {
			return blocked(path, "原件留存位置需要普通文件。请移走占位后重新确认。")
		}
		return nil
	}
	path := file.path + suffix
	if file.info == nil {
		path += "-missing"
	}
	original, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := original.Write(file.data)
	if err := errors.Join(writeErr, original.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func inspectCodexProject(path string, dir p.CanonicalPath) (p.ExposureLevel, error) {
	file, err := openProjectFile(path)
	if err != nil {
		return p.Unselected, err
	}
	rules, err := codexProjectRules(string(file.data))
	if err != nil {
		return p.Unselected, projectConfigError(path, err)
	}
	entries := rules[projectMarkdown(dir)]
	switch len(entries) {
	case 0:
	case 1:
		rule := entries[0]
		if rule.enabled.end != 0 && string(file.data[rule.value.from:rule.value.to]) == "false" {
			return p.Disabled, nil
		}
	default:
		return p.Unselected, blocked(path, "目标技能路径在 Codex 配置中重复。请保留所需条目后重新核对。")
	}
	return p.Direct, nil
}

func codexProjectRules(source string) (map[string][]*codexProjectRule, error) {
	lines, err := codexProjectLines(source)
	if err != nil {
		return nil, err
	}
	rules := make(map[string][]*codexProjectRule)
	var table []string
	var rule, latest *codexProjectRule
	for _, line := range lines {
		code := source[line.from:line.to]
		if strings.HasPrefix(code, "[") {
			rule = nil
			array := strings.HasPrefix(code, "[[")
			open, close := "[", "]"
			if array {
				open, close = "[[", "]]"
			}
			if !strings.HasSuffix(code, close) {
				return nil, errors.New("Codex 配置表头不完整。")
			}
			table, err = codexKeys(code[len(open) : len(code)-len(close)])
			if err != nil {
				return nil, err
			}
			if slices.Equal(table, []string{"skills", "config"}) {
				if !array {
					return nil, errors.New("请将 skills.config 写为 [[skills.config]] 表数组。")
				}
				rule = &codexProjectRule{header: line}
				latest = rule
			} else if len(table) > 2 && table[0] == "skills" && table[1] == "config" && latest != nil {
				latest.children = true
			}
			continue
		}
		keyEnd := codexAssignment(code)
		if keyEnd < 0 {
			return nil, errors.New("Codex 配置缺少赋值。")
		}
		if rule == nil && len(table) != 0 && !slices.Equal(table, []string{"skills"}) {
			continue
		}
		keys, err := codexKeys(code[:keyEnd])
		if err != nil {
			return nil, err
		}
		if rule == nil {
			if slices.Equal(table, []string{"skills"}) && keys[0] == "config" ||
				len(table) == 0 && (keys[0] == "skills" && (len(keys) == 1 || keys[1] == "config")) {
				return nil, errors.New("请将 skills.config 写为 [[skills.config]] 表数组。")
			}
			continue
		}
		rule.fields++
		if len(keys) != 1 {
			continue
		}
		value := strings.TrimLeft(code[keyEnd+1:], " \t")
		switch keys[0] {
		case "path":
			path, tail, err := codexQuoted(value)
			if err != nil || tail != "" || rule.path.end != 0 {
				return nil, errors.New("skills.config 的 path 无效或重复赋值。")
			}
			rule.path = line
			rules[path] = append(rules[path], rule)
		case "enabled":
			if (value != "true" && value != "false") || rule.enabled.end != 0 {
				return nil, errors.New("skills.config 的 enabled 必须是唯一布尔值。")
			}
			rule.enabled = line
			rule.value = codexConfigLine{from: line.to - len(value), to: line.to}
		}
	}
	return rules, nil
}

func codexAssignment(code string) int {
	for i := 0; i < len(code); i++ {
		switch code[i] {
		case '=':
			return i
		case '"', '\'':
			end, err := codexStringEnd(code, i)
			if err != nil {
				return -1
			}
			i = end - 1
		}
	}
	return -1
}

func codexKeys(code string) ([]string, error) {
	var keys []string
	for {
		code = strings.Trim(code, " \t")
		var key string
		var err error
		if strings.HasPrefix(code, "\"") || strings.HasPrefix(code, "'") {
			key, code, err = codexQuoted(code)
		} else {
			i := 0
			for ; i < len(code); i++ {
				c := code[i]
				if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '-') {
					break
				}
			}
			if i == 0 {
				return nil, errors.New("Codex 配置的键无效。")
			}
			key, code = code[:i], code[i:]
		}
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
		code = strings.TrimLeft(code, " \t")
		if code == "" {
			return keys, nil
		}
		if code[0] != '.' {
			return nil, errors.New("Codex 配置的键无效。")
		}
		code = code[1:]
	}
}

func codexQuoted(text string) (string, string, error) {
	if strings.HasPrefix(text, "'") {
		if i := strings.IndexByte(text[1:], '\''); i >= 0 {
			return text[1 : i+1], strings.TrimSpace(text[i+2:]), nil
		}
	}
	if strings.HasPrefix(text, "\"") {
		raw, err := strconv.QuotedPrefix(text)
		if err == nil {
			value, err := strconv.Unquote(raw)
			return value, strings.TrimSpace(text[len(raw):]), err
		}
	}
	return "", "", errors.New("Codex 配置的引号不完整。")
}

func codexProjectLines(source string) ([]codexConfigLine, error) {
	if !utf8.ValidString(source) {
		return nil, errors.New("Codex 配置需要 UTF-8 文本。")
	}
	var lines []codexConfigLine
	for start := 0; start < len(source); {
		end, cut, err := codexLineEnd(source, start)
		if err != nil {
			return nil, err
		}
		code := strings.TrimLeft(source[start:cut], " \t")
		from := cut - len(code)
		code = strings.TrimRight(code, " \t\r")
		if code != "" {
			lines = append(lines, codexConfigLine{start, from, from + len(code), end})
		}
		start = end
	}
	return lines, nil
}

func codexLineEnd(source string, start int) (end, cut int, err error) {
	var group []byte
	for i := start; i < len(source); i++ {
		switch source[i] {
		case '"', '\'':
			end, err := codexStringEnd(source, i)
			if err != nil {
				return 0, 0, err
			}
			i = end - 1
		case '[', '{':
			group = append(group, source[i])
		case ']', '}':
			if n := len(group); n != 0 && (group[n-1] == '[' && source[i] == ']' || group[n-1] == '{' && source[i] == '}') {
				group = group[:n-1]
			} else {
				return 0, 0, errors.New("Codex 配置括号不配对。")
			}
		case '#':
			stop := strings.IndexByte(source[i:], '\n')
			if stop == -1 {
				if len(group) != 0 {
					return 0, 0, errors.New("Codex 配置的数组或内联表未结束。")
				}
				return len(source), i, nil
			}
			if len(group) == 0 {
				return i + stop + 1, i, nil
			}
			i += stop
		case '\n':
			if len(group) == 0 {
				return i + 1, i, nil
			}
		}
	}
	if len(group) != 0 {
		return 0, 0, errors.New("Codex 配置的数组或内联表未结束。")
	}
	return len(source), len(source), nil
}

func codexStringEnd(source string, start int) (int, error) {
	quote := source[start]
	marker := strings.Repeat(string(quote), 3)
	multi := strings.HasPrefix(source[start:], marker)
	cursor := start + 1
	if multi {
		cursor = start + 3
	}
	for i := cursor; i < len(source); i++ {
		if quote == '"' && source[i] == '\\' {
			i++
			continue
		}
		if multi && strings.HasPrefix(source[i:], marker) {
			end := i + 3
			for end < len(source) && source[end] == quote {
				end++
			}
			return end, nil
		}
		if !multi {
			if source[i] == quote {
				return i + 1, nil
			}
			if source[i] == '\n' {
				break
			}
		}
	}
	return 0, fmt.Errorf("Codex 配置的字符串未结束。")
}
