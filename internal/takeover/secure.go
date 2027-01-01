package takeover

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

func inside(root, path string) bool {
	relative, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(relative) && relative != "."
}

func canonical(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return resolved
}

func excluded(name string) bool { return name == ".DS_Store" || name == ".magpie-library" }

// treeDigest 保持 Swift 检查点的摘要格式。以相对路径排序，链接仅记录链接文字。
func treeDigest(dir string) (string, error) {
	return digestWithBody(dir, nil)
}

func digestWithBody(dir string, body []byte) (string, error) {
	in, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !in.IsDir() {
		return "", fmt.Errorf("%s：需要实际原件目录", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	var paths []string
	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path != "." && !excluded(entry.Name()) {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	slices.Sort(paths)
	h := sha256.New()
	for _, path := range paths {
		info, err := root.Lstat(path)
		if err != nil {
			return "", err
		}
		io.WriteString(h, path+"\x00")
		switch {
		case info.Mode().IsRegular():
			if path == "SKILL.md" && body != nil {
				io.WriteString(h, "F")
				h.Write(body)
				break
			}
			f, err := root.Open(path)
			if err != nil {
				return "", err
			}
			io.WriteString(h, "F")
			_, err = io.Copy(h, f)
			f.Close()
			if err != nil {
				return "", err
			}
		case info.Mode()&os.ModeSymlink != 0:
			link, err := root.Readlink(path)
			if err != nil {
				return "", err
			}
			io.WriteString(h, "L"+link)
		case info.IsDir():
			io.WriteString(h, "D")
		default:
			return "", fmt.Errorf("%s：原件含不支持的文件类型", filepath.Join(dir, path))
		}
		io.WriteString(h, "\x00")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkTree(path, want string) error {
	if path == "" || want == "" {
		return fmt.Errorf("%s：缺少原件位置或摘要", path)
	}
	digest, err := treeDigest(path)
	if err != nil {
		return err
	}
	if digest != want {
		return fmt.Errorf("%s：目录内容与原件摘要不符。请核对备份或副本", path)
	}
	return nil
}

// copyVerified 以完整目录为发布单位。中断后只接纳原摘要一致的已发布副本。
func copyVerified(src, dst, digest string) error {
	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return checkTree(dst, digest)
	}
	stage, err := stageCopy(src, dst, digest)
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	return publishCopy(stage, dst)
}

func stageCopy(src, dst, digest string) (string, error) {
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(parent, ".magpie-copy-")
	if err != nil {
		return "", err
	}
	if err := os.CopyFS(stage, os.DirFS(src)); err != nil {
		return "", errors.Join(err, os.RemoveAll(stage))
	}
	if err := checkTree(stage, digest); err != nil {
		return "", errors.Join(err, os.RemoveAll(stage))
	}
	return stage, nil
}

// Secure 先验证预览摘要，再按原分发名保全。调用方保存返回的 originalSecured。
func (t *Takeover) Secure(item p.MagpieItem, backupDirectory string) (p.Distribution, error) {
	d := item.Distribution
	src := string(d.OriginalSourcePath)
	if d.FailureReason != "" || len(d.RevokedHosts) == 0 {
		return d, fmt.Errorf("%s：%s", d.SkillName, cmp.Or(d.FailureReason, "没有可停发的宿主"))
	}
	if d.Phase == p.PhaseOriginalSecured {
		return d, t.secured(d)
	}
	if d.Phase != p.PhasePlanned || !distributionName(string(d.SkillName)) {
		return d, fmt.Errorf("%s：当前记录不能保全原件", d.SkillName)
	}
	if d.OriginalContentSHA256 == "" {
		// 旧版 planned 检查点的原摘要在复制前才生成。
		lib, err := t.library()
		if err != nil {
			return d, err
		}
		row, exists := lib.skill(d.SkillName)
		if !exists || row.OffHere || !sameAgents(row.Agents, d.OriginalAgents) {
			return d, fmt.Errorf("%s：原名单已变化，无法保全旧检查点", d.SkillName)
		}
		original, _, err := t.original(row)
		if err != nil {
			return d, err
		}
		if canonical(src) != string(original.Path) {
			return d, fmt.Errorf("%s：原件位置已变化，无法保全旧检查点", src)
		}
		src, d.OriginalSourcePath = string(original.Path), original.Path
		d.OriginalContentSHA256, err = treeDigest(src)
		if err != nil {
			return d, err
		}
		item.Distribution = d
	}
	if err := checkTree(src, d.OriginalContentSHA256); err != nil {
		return d, fmt.Errorf("%s：无法保全原件 %s：%w", d.SkillName, src, err)
	}
	d.BackupSourcePath = filepath.Join(backupDirectory, string(d.SkillName))
	if err := copyVerified(src, d.BackupSourcePath, d.OriginalContentSHA256); err != nil {
		return d, err
	}
	if t.needsCopy(item) {
		dest, err := t.storeCandidate(d, filepath.Base(backupDirectory))
		if err != nil {
			return d, err
		}
		d.RelocatedSourcePath = dest
	}
	d.Phase = p.PhaseOriginalSecured
	return d, nil
}

func (t *Takeover) needsCopy(item p.MagpieItem) bool {
	src := string(item.OriginalSourcePath)
	if item.GroupName != "" || len(item.Options) > 1 || inside(canonical(filepath.Dir(t.librarySlot(string(item.SkillName)))), src) {
		return true
	}
	for _, root := range t.personalRoots() {
		if inside(canonical(root.Path), src) {
			return true
		}
	}
	return false
}

func (t *Takeover) secured(d p.Distribution) error {
	if err := checkTree(d.BackupSourcePath, d.OriginalContentSHA256); err != nil {
		return fmt.Errorf("%s：无法核实备份 %s：%w", d.SkillName, d.BackupSourcePath, err)
	}
	if d.RelocatedSourcePath != "" {
		return checkCandidate(d, string(d.RelocatedSourcePath))
	}
	return checkTree(string(d.OriginalSourcePath), d.OriginalContentSHA256)
}
