package legacyresidue

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/personal"
)

var piOwners = []string{"reefward", "pagugu"}

// VerifiedPiArtifact 只供本轮展示和原样回传。文件身份不由调用方填写。
type VerifiedPiArtifact struct {
	Path, Owner, MarkerPath string
	file                    fs.FileInfo
}

type UninstallError struct {
	Path    string
	Removed []string
	Err     error
}

func (e *UninstallError) Error() string {
	return fmt.Sprintf("无法移除旧 Pi 文件 %s（%v）。请核对归属和权限后重新检查。", e.Path, e.Err)
}

func (e *UninstallError) Unwrap() error { return e.Err }

// 先跳过注释和字符串，避免把块注释或模板字符串中的整行声明当作归属标记。
var declaration = regexp.MustCompile(`(?m)//[^\n]*|(?s:/\*.*?(?:\*/|\z))|` +
	`"(?:\\.|[^"\\\n])*"|'(?:\\.|[^'\\\n])*'|\x60(?:\\.|[^\x60\\])*\x60|` +
	`^[ \t]*(?:export[ \t]+)?const[ \t]+(REEFWARD|PAGUGU)_PI_EXTENSION_VERSION[ \t]*=[ \t]*(?:"[0-9]+"|'[0-9]+')[ \t]*;?[ \t]*\r?$`)

func (r *Report) marked(script, owner string) bool {
	b, err := os.ReadFile(script)
	if err != nil {
		r.readIssue(personal.Pi, script, err)
		return false
	}
	if !utf8.Valid(b) {
		r.encodingIssue(personal.Pi, script)
		return false
	}
	for _, match := range declaration.FindAllSubmatch(b, -1) {
		if string(match[1]) == strings.ToUpper(owner) {
			return true
		}
	}
	return false
}

func (r *Report) piFile(path string, eligible bool) fs.FileInfo {
	info, err := os.Lstat(path)
	if err != nil {
		r.readIssue(personal.Pi, path, err)
		return nil
	}
	if eligible && info.Mode().IsRegular() {
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			r.readIssue(personal.Pi, path, err)
		} else if real == path {
			return info
		}
	}
	r.unknown(path)
	return nil
}

func (r *Report) unknown(path string) {
	r.UnverifiedPi = append(r.UnverifiedPi, Hint{personal.Pi, path, "无法核实旧版 Pi 文件归属。请核对来源，再决定是否手动处理。"})
}

func (r *Report) checkPi(home, owner string) {
	agent := filepath.Join(home, ".pi/agent")
	script := filepath.Join(agent, "extensions", owner+"-visibility", "index.ts")
	marker := r.piFile(script, true)
	if marker != nil && !r.marked(script, owner) {
		r.unknown(script)
		marker = nil
	}
	dir := filepath.Join(agent, owner)
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.readIssue(personal.Pi, dir, err)
		return
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "visibility.json", "visibility.json.reefward-backup", "visibility.json.reefward-backup-missing":
			path := filepath.Join(dir, entry.Name())
			if info := r.piFile(path, marker != nil); info != nil {
				r.VerifiedPiArtifacts = append(r.VerifiedPiArtifacts, VerifiedPiArtifact{path, owner, script, info})
			}
		}
	}
	if marker != nil {
		r.VerifiedPiArtifacts = append(r.VerifiedPiArtifacts, VerifiedPiArtifact{script, owner, script, marker})
	}
}

// UninstallLegacyPi 只处理已披露且仍归属同一扩展的文件。失败时返回当下的磁盘报告。
func UninstallLegacyPi(home string, shown []VerifiedPiArtifact) (Report, error) {
	var removed []string
	fail := func(path string, err error) (Report, error) {
		return Inspect(home), &UninstallError{path, removed, err}
	}
	for _, owner := range piOwners {
		var disclosed []VerifiedPiArtifact
		for _, a := range shown {
			if a.Owner == owner {
				disclosed = append(disclosed, a)
			}
		}
		if len(disclosed) == 0 {
			continue
		}
		var current Report
		current.checkPi(home, owner)
		if len(current.Issues) != 0 {
			issue := current.Issues[0]
			return fail(issue.Path, errors.New(issue.Reason))
		}
		if path := changed(disclosed, current.VerifiedPiArtifacts); path != "" {
			return fail(path, errors.New("文件或归属已变化"))
		}
		var dirs []string
		for _, a := range current.VerifiedPiArtifacts {
			if err := os.Remove(a.Path); err != nil {
				return fail(a.Path, err)
			}
			removed = append(removed, a.Path)
			dir := filepath.Dir(a.Path)
			if !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
		for _, dir := range dirs {
			if err := os.Remove(dir); err != nil && !errors.Is(err, fs.ErrExist) {
				return fail(dir, err)
			}
		}
	}
	return Inspect(home), nil
}

// 新配置也需要保留标记，供下一轮重新核实。删除顺序始终来自磁盘检查。
func changed(shown, current []VerifiedPiArtifact) string {
	for _, a := range slices.Backward(shown) {
		if !slices.ContainsFunc(current, func(b VerifiedPiArtifact) bool {
			return a.Path == b.Path && a.MarkerPath == b.MarkerPath && a.file != nil && os.SameFile(a.file, b.file) &&
				a.file.Size() == b.file.Size() && a.file.ModTime().Equal(b.file.ModTime())
		}) {
			return a.Path
		}
	}
	for _, a := range current {
		if !slices.ContainsFunc(shown, func(b VerifiedPiArtifact) bool { return a.Path == b.Path }) {
			return a.Path
		}
	}
	return ""
}
