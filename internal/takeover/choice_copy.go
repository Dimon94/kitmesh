package takeover

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// 只有来源目录和仓库所有者同时匹配，才把分发名视作 Magpie 别名。
func repositoryName(d p.Distribution) (string, bool) {
	owner, repo, ok := strings.Cut(d.GitHubRepository, "/")
	if !ok || !distributionName(owner) || !distributionName(repo) || !strings.HasSuffix(d.GitHubFile, "/SKILL.md") {
		return "", false
	}
	name := filepath.Base(filepath.Dir(d.GitHubFile))
	if !distributionName(name) {
		return "", false
	}
	return name, strings.EqualFold(string(d.SkillName), name+"-"+owner)
}

func originalName(d p.Distribution, declared string) string {
	if name, alias := repositoryName(d); alias && strings.EqualFold(declared, string(d.SkillName)) {
		return name
	}
	if declared != "" {
		return declared
	}
	return string(d.SkillName)
}

var rootName = regexp.MustCompile(`^([ ]*)(?:name|"name"|'name')[ \t]*:[ \t]*(['"]?)([^'" \t\r]+)(['"]?)(?:[ \t]+#.*|[ \t]*\r?)$`)

// 只替换文件头根级标量的值，保留引号、行尾、注释及正文。
func aliasBody(d p.Distribution) ([]byte, error) {
	name, alias := repositoryName(d)
	if !alias || !strings.EqualFold(name, d.GroupName) {
		return nil, nil
	}
	data, err := os.ReadFile(filepath.Join(d.BackupSourcePath, "SKILL.md"))
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	indent := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if i == 0 {
			if trimmed != "---" {
				break
			}
			continue
		}
		if trimmed == "---" || trimmed == "..." {
			break
		}
		if strings.HasPrefix(trimmed, "#") || !strings.Contains(trimmed, ":") {
			continue
		}
		if indent < 0 {
			indent = len(line) - len(strings.TrimLeft(line, " "))
		}
		m := rootName.FindStringSubmatchIndex(line)
		if m != nil && m[3] == indent && strings.EqualFold(line[m[6]:m[7]], string(d.SkillName)) {
			lines[i] = line[:m[6]] + name + line[m[7]:]
			return []byte(strings.Join(lines, "\n")), nil
		}
	}
	return nil, nil
}

func (t *Takeover) storeCandidate(d p.Distribution, batch string) (p.CanonicalPath, error) {
	dest := filepath.Join(t.supportDir, "TakeoverSources", batch, string(d.SkillName))
	if name, _ := repositoryName(d); name != "" {
		dest = filepath.Join(filepath.Dir(dest), filepath.FromSlash(d.GitHubRepository), name)
	}
	body, err := aliasBody(d)
	if err != nil {
		return "", err
	}
	if body == nil {
		err = copyVerified(d.BackupSourcePath, dest, d.OriginalContentSHA256)
	} else if _, stat := os.Lstat(dest); os.IsNotExist(stat) {
		stage, e := stageCopy(d.BackupSourcePath, dest, d.OriginalContentSHA256)
		if e != nil {
			return "", e
		}
		defer os.RemoveAll(stage)
		if e = os.WriteFile(filepath.Join(stage, "SKILL.md"), body, 0600); e != nil {
			return "", e
		}
		err = publishCopy(stage, dest)
	} else {
		err = checkCandidate(d, dest)
	}
	return p.CanonicalPath(canonical(dest)), err
}

func checkCandidate(d p.Distribution, path string) error {
	body, err := aliasBody(d)
	if err != nil {
		return err
	}
	if body == nil {
		return checkTree(path, d.OriginalContentSHA256)
	}
	want, err := digestWithBody(d.BackupSourcePath, body)
	if err != nil {
		return fmt.Errorf("%s：无法核实原名副本：%w", path, err)
	}
	return checkTree(path, want)
}
