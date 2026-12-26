package identity

import (
	"bytes"
	"cmp"
	"crypto/sha1"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.CompareCopies = CompareCopies

// CompareCopies 按本地原件返回核对结果。正文关联只定位上游，只有完整旧树能提供更新版本。
func CompareCopies(records []p.ManagedSkill, evidence p.LocalEvidence, history p.History) []p.CopyAssessment {
	dirs := make(scannedPaths)
	for dir := range evidence.Associations {
		dirs[dir] = true
	}
	for dir := range evidence.History {
		dirs[dir] = true
	}
	var results []p.CopyAssessment
	for _, m := range records {
		if m.ID.Source != p.SourceKey(m.CheckoutRoot) || m.ID.RelativeDir != "" {
			continue
		}
		dir := dirs.match(m.CheckoutRoot)
		link, linked := evidence.Associations[dir]
		if m.Upstream != nil {
			link = *m.Upstream
		} else if !linked {
			matches := evidence.History[dir]
			if len(matches) == 0 {
				continue
			}
			if len(matches) > 1 {
				results = append(results, p.CopyAssessment{Dir: dir, State: p.CopyAmbiguous,
					Reason: "多个上游目录匹配这份技能。", Recovery: "请核对来源仓库和技能路径。"})
				continue
			}
			link = matches[0]
		}
		if link.Repository != history.Repository {
			continue
		}
		results = append(results, compareCopy(dir, link, history))
	}
	return results
}

func compareCopy(dir p.CanonicalPath, link p.Upstream, history p.History) p.CopyAssessment {
	a := p.CopyAssessment{Dir: dir, State: p.CopyCheckFailed}
	if !validRepository(link.Repository) || !fs.ValidPath(link.File) || path.Base(link.File) != "SKILL.md" {
		a.Reason, a.Recovery = "无法核实上游路径。", "请核对来源仓库和技能路径。"
		return a
	}
	folder, _ := path.Split(link.File)
	folder = strings.TrimSuffix(folder, "/")
	a.Source = p.SkillID{Source: p.SourceKey("github.com/" + link.Repository), RelativeDir: folder}
	if history.Err != nil {
		a.Reason, a.Recovery = "无法取回上游历史。", "请检查网络和仓库地址后重新检查。"
		return a
	}
	tip, present := history.Current[folder]
	if !present && len(history.Previous[folder]) != 0 {
		a.State, a.Reason, a.Recovery = p.CopyDeleted, "上游已删除这个技能。", "请保留本地副本并核对上游路径。"
		return a
	}
	if tip.Commit == "" || tip.Tree == "" {
		a.Reason, a.Recovery = "无法核实上游版本。", "请核对上游路径后重新检查。"
		return a
	}
	tree, err := copyTree(string(dir))
	if err != nil {
		a.Reason, a.Recovery = "无法读取完整的本地目录。", "请检查文件类型和读取权限后重新检查。"
		return a
	}
	local := fmt.Sprintf("%x", tree)
	if local == tip.Tree {
		a.State = p.CopyCurrent
		return a
	}
	for _, base := range history.Previous[folder] {
		if base.Tree == local && base.Commit != "" && base.Commit != tip.Commit {
			a.State, a.Base, a.Tip = p.CopyUpdateAvailable, base, tip
			return a
		}
	}
	a.State, a.Reason, a.Recovery = p.CopyModified, "本地目录与上游历史版本不同。", "请先核对本地修改。"
	return a
}

// Git 排序时在目录名后附加斜杠，写入树对象时去掉它。
func copyTree(dir string) ([]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	sortName := func(entry fs.DirEntry) string {
		if entry.IsDir() {
			return entry.Name() + "/"
		}
		return entry.Name()
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return cmp.Compare(sortName(a), sortName(b)) })
	var data bytes.Buffer
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		mode := "100644"
		var id []byte
		switch {
		case info.IsDir():
			mode = "40000"
			id, err = copyTree(filepath.Join(dir, entry.Name()))
		case info.Mode().IsRegular():
			if info.Mode()&0o111 != 0 {
				mode = "100755"
			}
			id, err = copyBlob(dir, info)
		default:
			return nil, fs.ErrInvalid
		}
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&data, "%s %s\x00", mode, entry.Name())
		data.Write(id)
	}
	h := sha1.New()
	fmt.Fprintf(h, "tree %d\x00", data.Len())
	h.Write(data.Bytes())
	return h.Sum(nil), nil
}

func copyBlob(dir string, info fs.FileInfo) ([]byte, error) {
	f, err := os.OpenInRoot(dir, info.Name())
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", info.Size())
	_, err = io.Copy(h, f)
	return h.Sum(nil), err
}
