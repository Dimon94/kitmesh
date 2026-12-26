package legacyresidue

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/personal"
)

type Report struct {
	VerifiedPiArtifacts []VerifiedPiArtifact
	UnverifiedPi        []Hint
	SharedConfigHints   []Hint
	Issues              []Issue
}

type Hint struct {
	Host        personal.Host
	Path, Steps string
}

type Issue struct {
	Host                   personal.Host
	Path, Reason, Recovery string
}

func (r Report) Empty() bool {
	return len(r.VerifiedPiArtifacts) == 0 && len(r.UnverifiedPi) == 0 && len(r.SharedConfigHints) == 0 && len(r.Issues) == 0
}

// Inspect 只读 App 提供的用户主目录。单个宿主检查失败时仍返回其他结果。
func Inspect(home string) Report {
	var r Report
	r.checkShared(personal.Claude, filepath.Join(home, ".claude/settings.json"))
	r.checkShared(personal.Codex, filepath.Join(home, ".codex/config.toml"))
	r.checkShared(personal.Codex, filepath.Join(home, ".codex/agents/openai.yaml"))
	for _, owner := range piOwners {
		r.checkPi(home, owner)
	}
	return r
}

func (r *Report) readIssue(host personal.Host, path string, err error) {
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	reason, recovery := "文件读取失败。", "请核对路径、文件类型和读取权限，再返回重查。"
	if errors.Is(err, fs.ErrPermission) {
		reason, recovery = "缺少读取权限。", "请恢复读取权限，再返回重查。"
	}
	r.Issues = append(r.Issues, Issue{host, path, reason, recovery})
}

func (r *Report) encodingIssue(host personal.Host, path string) {
	r.Issues = append(r.Issues, Issue{host, path, "文件无法按 UTF-8 读取。", "请核对文件编码，保存为 UTF-8 后返回重查。"})
}

func (r *Report) checkShared(host personal.Host, path string) {
	hint := func(file, steps string) { r.SharedConfigHints = append(r.SharedConfigHints, Hint{host, file, steps}) }
	b, err := os.ReadFile(path)
	switch {
	case err != nil:
		if errors.Is(err, fs.ErrNotExist) {
			if _, statErr := os.Lstat(path); statErr == nil {
				err = fs.ErrInvalid
			}
		}
		r.readIssue(host, path, err)
	case !utf8.Valid(b):
		r.encodingIssue(host, path)
	case host == personal.Claude:
		var settings map[string]json.RawMessage
		if json.Unmarshal(b, &settings) != nil || settings == nil {
			r.Issues = append(r.Issues, Issue{host, path, "JSON 格式不符合预期。", "请修正为有效的 JSON 对象，再返回重查。"})
		} else if _, ok := settings["skillOverrides"]; ok {
			hint(path, "请检查 skillOverrides，只手动移除旧版应用添加的条目。")
		}
	case filepath.Base(path) == "config.toml":
		for line := range strings.Lines(string(b)) {
			header, comment, _ := strings.Cut(line, "#")
			if strings.TrimSpace(header) == "[[skills.config]]" && strings.TrimSpace(comment) != "kitmesh-project-skills" {
				hint(path, "请检查 [[skills.config]]，只手动移除旧版应用添加的条目。")
				break
			}
		}
	default:
		hint(path, "请检查全局 policy.allow_implicit_invocation，只手动移除旧版应用添加的设置。")
	}
	dir := filepath.Dir(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		r.readIssue(host, dir, err)
		return
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(path)+".reefward-backup") {
			hint(filepath.Join(dir, entry.Name()), "请核对备份和当前配置。确认无需恢复后，可手动移除此备份。")
		}
	}
}
