package discovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ p.ScanSource = ScanSource
	_ p.OriginalAt = OriginalAt
)

// ScanSource 接收整个检出根或非 Git 目录。检出的版本和干净状态由调用方按根用 Git.Inspect 核对。
func ScanSource(root p.CanonicalPath) p.ScanResult {
	return ScanSourceContext(context.Background(), root)
}

// ScanSourceContext 让本轮取消信号到达工作树来源读取的 Git 子进程。
func ScanSourceContext(ctx context.Context, root p.CanonicalPath) p.ScanResult {
	home, err := os.UserHomeDir()
	if err != nil {
		return sourceFailure(string(root), "无法定位用户主目录。请检查用户目录设置后重试。"+err.Error())
	}
	return scanSource(ctx, home, string(root), false)
}

// ScanLocalSource 用于本机路径和选择器。即使工作树有公开 origin，也不能当作本机原件。
func ScanLocalSource(home, path string) p.ScanResult {
	return ScanLocalSourceContext(context.Background(), home, path)
}

// ScanLocalSourceContext 与 ScanLocalSource 相同，并随本轮上下文结束 Git 子进程。
func ScanLocalSourceContext(ctx context.Context, home, path string) p.ScanResult {
	return scanSource(ctx, home, path, true)
}

func sourceFailure(path, reason string) p.ScanResult {
	return p.ScanResult{Outcome: p.Failed, Issues: []p.Issue{{Path: path, Reason: reason}}}
}

const localGitReason = "所选目录属于 Git 工作树。请使用仓库地址或已有项目范围。"

func scanSource(ctx context.Context, home, path string, local bool) p.ScanResult {
	root, err := ProjectRoot(home, path)
	if err != nil {
		return sourceFailure(path, err.Error())
	}
	dir := string(root.Path)
	tree, err := worktreeRoot(dir, nil)
	if err != nil {
		return sourceFailure(path, "无法确定工作树范围。请检查目录权限后重选。"+err.Error())
	}
	if tree != "" && (local || tree != root.Path) {
		return sourceFailure(path, localGitReason)
	}
	s := scan{ctx: ctx, sourceRoot: dir, worktrees: make(map[string]bool)}
	r := rootScan{scan: &s, root: p.PersonalRoot{Path: dir}, seen: make(map[p.FileID]bool)}
	r.visit(dir, os.ModeDir, "", 0)
	s.canceled(dir)
	if len(s.Issues) != 0 {
		return p.ScanResult{Outcome: p.Failed, Issues: s.Issues}
	}
	if len(s.Worktrees) != 0 && s.Worktrees[0].Origin == "" {
		return sourceFailure(path, localGitReason)
	}
	if len(s.Entries) == 0 {
		return sourceFailure(path, "未找到可用的 SKILL.md 原件。受管投影不能作为原件，请选择其他目录。")
	}
	s.Outcome = p.Complete
	return s.ScanResult
}

func sourceLink(path, boundary string) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("无法解析链接。请恢复目标后重选。%w", err)
	}
	rel, err := filepath.Rel(boundary, target)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("链接指向来源范围 %s 以外。请修正链接后重选。", boundary)
	}
	return nil
}

// OriginalAt 只接受实际技能目录。非 Git 目录使用物理锚点，检出内的原件按保留后的规范路径登记。
func OriginalAt(dir p.CanonicalPath) (p.Original, error) {
	var empty p.Original
	file, err := openDirectory(string(dir))
	if err != nil {
		return empty, fmt.Errorf("无法打开原件 %s。请恢复目录后重选。%w", dir, err)
	}
	defer file.Close()
	path, err := directoryPath(file)
	if err != nil {
		return empty, fmt.Errorf("无法定位原件 %s。请核对目录后重选。%w", dir, err)
	}
	if err := checkOriginal(path); err != nil {
		return empty, err
	}
	if _, _, err := metadata(filepath.Join(path, "SKILL.md")); err != nil {
		return empty, fmt.Errorf("无法读取 %s 的技能原文。请检查后重选。%w", path, err)
	}
	tree, err := worktreeRoot(path, nil)
	if err != nil {
		return empty, fmt.Errorf("无法核实 %s 的工作树。请检查目录权限后重选。%w", path, err)
	}
	o := p.Original{RegisteredRoot: p.RegisteredRoot{Path: p.CanonicalPath(path), AsFound: path}}
	if tree == "" {
		volume, inode, created, err := fileIdentity(file, true)
		if err != nil {
			return empty, fmt.Errorf("无法核实原件 %s 的目录身份。请重新选择可核实的目录。%w", path, err)
		}
		o.Anchor = &p.DirectoryAnchor{Volume: volume, Inode: inode, Created: created.Sub(anchorEpoch).Seconds()}
	}
	return o, nil
}

func checkOriginal(dir string) error {
	_, err := os.Lstat(filepath.Join(dir, markerName))
	if err == nil {
		return fmt.Errorf("%s 是受管入口。请选择原件目录。", dir)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("无法核实 %s 的受管标记。请检查权限后重试。%w", dir, err)
	}
	return nil
}
