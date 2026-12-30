package git

import (
	"context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// StageCopy 以本轮公开历史复核两版树。失败清理临时目录，成功后调用者负责移交或清理 Dir。
func (g *Git) StageCopy(ctx context.Context, a p.CopyAssessment) (p.StagedTree, error) {
	var staged p.StagedTree
	name, ok := strings.CutPrefix(string(a.Source.Source), "github.com/")
	folder := a.Source.RelativeDir
	if !ok || a.State != p.CopyUpdateAvailable || folder != "" && (!fs.ValidPath(folder) || folder == "." || strings.Contains(folder, "\\")) {
		return staged, failure(p.PreconditionChanged, "副本来源或路径无效。", "重新核对副本关联。", nil)
	}
	_, err := g.history(ctx, name, func(r repository, h p.History) error {
		tip, ok := h.Current[folder]
		if !ok {
			return failure(p.PreconditionChanged, "上游已移除技能。", "核对上游目录并保留原件。", nil)
		}
		if tip.Commit != a.Tip.Commit {
			return failure(p.TipChanged, "上游提交已变化。", "重新检查并确认目标版本。", nil)
		}
		if tip.Tree != a.Tip.Tree || !slices.Contains(h.Previous[folder], a.Base) {
			return failure(p.UpdateVerificationFailed, "副本版本与上游历史不符。", "核对原件和上游版本。", nil)
		}
		dir, err := os.MkdirTemp("", "kitmesh-copy-")
		if err != nil {
			return failure(p.CommandFailure, "无法创建副本暂存目录。", "核对临时目录权限。", err)
		}
		actual, err := filepath.EvalSymlinks(dir)
		if err == nil {
			err = r.extract(ctx, tip.Tree, actual)
		}
		if err != nil {
			os.RemoveAll(dir)
			return failure(p.UpdateVerificationFailed, "无法取得匹配目标树的完整材料。", "核对上游文件和访问权限。", err)
		}
		staged = p.StagedTree{Dir: p.CanonicalPath(actual), Version: tip}
		return nil
	})
	var update *UpdateError
	if err != nil && !errors.As(err, &update) {
		err = failure(p.FetchFailure, "无法取得公开仓库历史。", "核对仓库来源和访问权限。", err)
	}
	return staged, err
}

// 直接读取对象，避免 checkout 过滤器或归档属性改变文件内容。
func (r repository) extract(ctx context.Context, tree, dir string) error {
	entries, err := r.run(ctx, local, "ls-tree", "-rz", tree)
	if err != nil {
		return err
	}
	for entry := range strings.SplitSeq(strings.TrimSuffix(entries, "\x00"), "\x00") {
		meta, name, _ := strings.Cut(entry, "\t")
		mode, id, ok := strings.Cut(meta, " blob ")
		rel, err := filepath.Localize(name)
		if !ok || err != nil || mode != "100644" && mode != "100755" {
			return fs.ErrInvalid
		}
		data, err := r.run(ctx, network, "cat-file", "blob", id)
		if err != nil {
			return err
		}
		hash := sha1.New()
		fmt.Fprintf(hash, "blob %d\x00", len(data))
		hash.Write([]byte(data))
		if fmt.Sprintf("%x", hash.Sum(nil)) != id {
			return fs.ErrInvalid
		}
		file := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			return err
		}
		perm := os.FileMode(0644)
		if mode == "100755" {
			perm = 0755
		}
		out, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
		if err != nil {
			return err
		}
		_, writeErr := out.WriteString(data)
		if err := errors.Join(writeErr, out.Close()); err != nil {
			return err
		}
	}
	return ctx.Err()
}
