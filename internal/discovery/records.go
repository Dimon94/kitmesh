package discovery

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

func (s *ProjectScan) readHosts(home string, candidates map[p.CanonicalPath]p.Project) {
	for _, source := range []struct {
		host       p.Host
		name, file string
		parse      func([]byte) ([]string, error)
	}{
		{p.Claude, "Claude Code", ".claude.json", claudeProjects},
		{p.Codex, "Codex", ".codex/config.toml", codexProjects},
	} {
		file := filepath.Join(home, source.file)
		data, err := os.ReadFile(file)
		missing := errors.Is(err, os.ErrNotExist)
		s.Sources = append(s.Sources, p.RootReport{Path: file, Missing: missing})
		if missing {
			continue
		}
		var paths []string
		if err == nil {
			paths, err = source.parse(data)
		}
		if err != nil {
			s.Issues = append(s.Issues, p.Issue{Path: file, Reason: fmt.Sprintf("无法读取 %s 项目记录。请检查文件格式和读取权限后重新扫描。%v", source.name, err)})
			continue
		}
		for _, path := range paths {
			root, err := ProjectRoot(home, path)
			if err != nil {
				continue
			}
			project := candidates[root.Path]
			if !slices.Contains(project.Hosts, source.host) {
				project.Hosts = append(project.Hosts, source.host)
				candidates[root.Path] = project
			}
		}
	}
	if s.Sources[0].Missing && s.Sources[1].Missing {
		s.Warnings = append(s.Warnings, p.Issue{Reason: "未找到 Claude Code 或 Codex 项目记录。可在设置中手动添加项目文件夹。"})
	}
}

func claudeProjects(data []byte) ([]string, error) {
	var doc *struct {
		Projects jsontext.Value `json:"projects"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return nil, errors.New("需要 JSON 对象。")
	}
	if doc.Projects == nil {
		return nil, nil
	}
	var projects map[string]jsontext.Value
	if err := json.Unmarshal(doc.Projects, &projects); err != nil || projects == nil {
		return nil, errors.New("projects 应为对象。")
	}
	return slices.Sorted(maps.Keys(projects)), nil
}

// 只读取 Codex 的项目表头。字符串和多行数组中的方括号不是表头。
func codexProjects(data []byte) ([]string, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("需要 UTF-8 文本。")
	}
	var paths []string
	defined := make(map[[2]string]bool)
	var multiline string
	brackets := 0
	for n, line := range strings.Split(string(data), "\n") {
		header := multiline == "" && brackets == 0
		var err error
		line, multiline, err = tomlLine(line, multiline, &brackets)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行引号不完整。", n+1)
		}
		if !header || line == "" {
			continue
		}
		if !strings.HasPrefix(line, "[") {
			if !strings.Contains(line, "=") || strings.HasSuffix(line, "=") {
				return nil, fmt.Errorf("第 %d 行缺少赋值。", n+1)
			}
			continue
		}
		if brackets != 0 || !strings.HasSuffix(line, "]") {
			return nil, fmt.Errorf("第 %d 行表头不完整。", n+1)
		}
		key := strings.TrimSpace(line[1 : len(line)-1])
		table, rest, ok := strings.Cut(key, ".")
		table = strings.TrimSpace(table)
		if !ok || (table != "projects" && table != "'projects'" && table != `"projects"`) {
			continue
		}
		path, suffix, err := projectTableKey(rest)
		if err != nil {
			return nil, fmt.Errorf("第 %d 行项目路径格式有误。%w", n+1, err)
		}
		keyParts := [2]string{path, suffix}
		if defined[keyParts] {
			return nil, fmt.Errorf("第 %d 行重复定义项目表。", n+1)
		}
		defined[keyParts] = true
		if filepath.IsAbs(path) {
			paths = append(paths, path)
		}
	}
	if multiline != "" || brackets != 0 {
		return nil, errors.New("字符串或数组未结束。")
	}
	return paths, nil
}

func tomlLine(line, multi string, brackets *int) (string, string, error) {
	for i := 0; i < len(line); {
		if multi != "" {
			end := strings.Index(line[i:], multi)
			if end < 0 {
				return "", multi, nil
			}
			i += end + 3
			multi = ""
			continue
		}
		switch line[i] {
		case '#':
			return strings.TrimSpace(line[:i]), "", nil
		case '[':
			*brackets++
		case ']':
			*brackets--
		case '"', '\'':
			if strings.HasPrefix(line[i:], `"""`) || strings.HasPrefix(line[i:], "'''") {
				multi = line[i : i+3]
				i += 3
				continue
			}
			quoted, err := quotedKey(line[i:])
			if err != nil {
				return "", "", err
			}
			i += len(quoted)
			continue
		}
		i++
	}
	return strings.TrimSpace(line), multi, nil
}

func quotedKey(text string) (string, error) {
	if strings.HasPrefix(text, "'") {
		if i := strings.IndexByte(text[1:], '\''); i >= 0 {
			return text[:i+2], nil
		}
	}
	if strings.HasPrefix(text, `"`) {
		return strconv.QuotedPrefix(text)
	}
	return "", errors.New("缺少引号")
}

var bareProjectKey = regexp.MustCompile(`^[a-zA-Z0-9_-]+`)

func projectTableKey(text string) (string, string, error) {
	path, tail, err := projectKeySegment(text)
	if err != nil {
		return "", "", err
	}
	var suffix strings.Builder
	for tail != "" {
		if tail[0] != '.' {
			return "", "", errors.New("项目表键之间缺少点。")
		}
		var key string
		key, tail, err = projectKeySegment(tail[1:])
		if err != nil {
			return "", "", errors.New("点后缺少有效的项目表键。")
		}
		suffix.WriteString(strconv.Quote(key))
	}
	return path, suffix.String(), nil
}

func projectKeySegment(text string) (string, string, error) {
	text = strings.Trim(text, " \t")
	if key := bareProjectKey.FindString(text); key != "" {
		return key, strings.TrimLeft(text[len(key):], " \t"), nil
	}
	quoted, err := quotedKey(text)
	if err != nil {
		return "", "", err
	}
	tail := strings.TrimLeft(text[len(quoted):], " \t")
	if quoted[0] == '\'' {
		return quoted[1 : len(quoted)-1], tail, nil
	}
	key, err := strconv.Unquote(quoted)
	return key, tail, err
}
