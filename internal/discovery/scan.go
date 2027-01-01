package discovery

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/pathmatch"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ personal.Roots    = Roots
	_ personal.Scan     = Scan
	_ personal.ReadText = ReadText
)

func Roots(home string) personal.PersonalRoots {
	return personal.PersonalRoots{
		{Path: filepath.Join(home, ".claude/skills"), Hosts: []personal.Host{personal.Claude}},
		{Path: filepath.Join(home, ".codex/skills"), Hosts: []personal.Host{personal.Codex}},
		{Path: filepath.Join(home, ".pi/agent/skills"), Hosts: []personal.Host{personal.Pi}},
		{Path: filepath.Join(home, ".gemini/config/skills"), Hosts: []personal.Host{personal.Antigravity}},
		{Path: filepath.Join(home, ".agents/skills"), Hosts: []personal.Host{personal.Codex, personal.Pi, personal.Antigravity}},
	}
}

type scan struct {
	ctx context.Context
	personal.ScanResult
	worktrees  map[string]bool
	sourceRoot string
}

// Scan 按个人根分别去重。登记原件只读所选目录，投影标记不扩大扫描范围。
// 默认根缺失只记入 Roots。存在问题时，有可读入口为 Partial，否则为 Failed。
func Scan(roots personal.PersonalRoots, originals []personal.Original) personal.ScanResult {
	return ScanContext(context.Background(), roots, originals)
}

func ScanContext(ctx context.Context, roots personal.PersonalRoots, originals []personal.Original) personal.ScanResult {
	s := scan{ctx: ctx, worktrees: make(map[string]bool)}
	readable := false
	for _, root := range roots {
		info, err := os.Lstat(root.Path)
		missing := errors.Is(err, os.ErrNotExist)
		linked := err == nil && len(root.Hosts) == 1 && info.Mode()&os.ModeSymlink != 0
		s.Roots = append(s.Roots, personal.RootReport{Path: root.Path, Missing: missing, LinkedHostRoot: linked})
		if missing {
			continue
		}
		if err != nil {
			s.issue(root.Path, err.Error())
			continue
		}
		r := rootScan{scan: &s, root: root, seen: make(map[personal.FileID]bool)}
		if r.visit(root.Path, info.Mode(), "", 0) {
			readable = true
		}
	}
	for _, original := range originals {
		if s.original(original) {
			readable = true
		}
	}
	s.canceled("")
	switch {
	case len(s.Issues) == 0:
		s.Outcome = personal.Complete
	case readable:
		s.Outcome = personal.Partial
	default:
		s.Outcome = personal.Failed
	}
	return s.ScanResult
}

// canceled 把被取消的扫描记为问题，使其不报 Complete。visit 遇到取消直接返回，不逐项记录。
func (s *scan) canceled(path string) {
	if s.ctx.Err() != nil {
		s.issue(path, "扫描已取消，结果不完整。请重新扫描。")
	}
}

func (s *scan) directoryIssue(path string, err error) {
	var disk *os.PathError
	if errors.As(err, &disk) {
		s.readIssue(path, directoryReadFailure, disk)
		return
	}
	s.issue(path, err.Error())
}

func (s *scan) readIssue(path, reason string, err error) {
	s.Issues = append(s.Issues, personal.Issue{Path: path, Reason: reason, RawErr: err.Error()})
}

func (s *scan) issue(path, reason string) {
	s.Issues = append(s.Issues, personal.Issue{Path: path, Reason: reason})
}

type rootScan struct {
	*scan
	root      personal.PersonalRoot
	seen      map[personal.FileID]bool
	workspace personal.CanonicalPath
	projects  map[personal.CanonicalPath]personal.Project
	warnings  *[]personal.Issue
	home      string
}

func (r rootScan) visit(path string, mode os.FileMode, link string, depth int) bool {
	if r.ctx.Err() != nil {
		return false
	}
	isLink := mode&os.ModeSymlink != 0
	if isLink && r.sourceRoot != "" {
		if err := sourceLink(path, r.sourceRoot); err != nil {
			r.issue(path, err.Error())
		}
		return false
	}
	if isLink {
		target, err := os.Readlink(path)
		if err != nil {
			r.issue(path, err.Error())
			return false
		}
		link = target
		info, err := os.Stat(path)
		if err != nil {
			r.readIssue(path, "软链接无法解析，请检查目标后重新扫描。", err)
			return false
		}
		mode = info.Mode()
	}
	if !mode.IsDir() {
		if path == r.root.Path && r.workspace == "" {
			r.issue(path, "个人技能根不是目录。请恢复目录后重新扫描。")
		}
		return false
	}
	dir, id, err := directoryIdentity(path, nil)
	if err != nil {
		r.directoryIssue(path, err)
		return false
	}
	if r.workspace != "" && !r.enterProject(path, dir, depth, isLink) {
		return false
	}
	if r.seen[id] {
		return false
	}
	r.seen[id] = true
	children, err := os.ReadDir(dir)
	if err != nil {
		r.readIssue(path, "目录不可读，请检查权限后重新扫描。", err)
		return false
	}
	var skill, repository bool
	var projection *personal.Projection
	for _, child := range children {
		switch child.Name() {
		case markerName:
			if r.sourceRoot != "" {
				return false
			}
			projection, err = readMarker(dir, filepath.Base(path))
			if err != nil {
				r.issue(filepath.Join(path, markerName), err.Error())
				return false
			}
			if projection == nil {
				return true
			}
		case "SKILL.md":
			skill = true
		case ".git":
			repository = true
		}
	}
	if repository {
		if r.sourceRoot != "" && depth > 0 {
			if !r.worktrees[r.sourceRoot] {
				r.issue(path, localGitReason)
			}
			return false
		}
		r.recordWorktree(dir)
	}
	if skill || projection != nil {
		r.addSkill(personal.Entry{
			Workspace: r.workspace, Root: r.root.Path, Hosts: r.root.Hosts, AsFound: path, Dir: personal.CanonicalPath(dir),
			DirectoryID: id, LinkTarget: link, Projection: projection,
		})
		return true
	}
	for _, child := range children {
		if (child.Name() != ".git" || r.workspace != "") && (child.IsDir() || child.Type()&os.ModeSymlink != 0) {
			r.visit(filepath.Join(path, child.Name()), child.Type(), link, depth+1)
		}
	}
	return true
}

func (s *scan) original(original personal.Original) bool {
	dir := string(original.Path)
	found := original.AsFound
	if found == "" {
		found = dir
	}
	canonical, id, err := directoryIdentity(dir, original.Anchor)
	if err != nil {
		s.directoryIssue(found, err)
		return false
	}
	if !pathmatch.Directory(dir, canonical) {
		s.issue(dir, "登记路径已改指其他目录。请恢复原件后重新扫描。")
		return false
	}
	if err := checkOriginal(canonical); err != nil {
		s.issue(found, err.Error())
		return false
	}
	return s.addSkill(personal.Entry{Root: dir, AsFound: found, Dir: personal.CanonicalPath(canonical), DirectoryID: id, Original: true})
}

func (s *scan) addSkill(entry personal.Entry) bool {
	dir := string(entry.Dir)
	if s.sourceRoot != "" {
		entry.Original = true
		entry.Root = dir
	}
	var err error
	md := filepath.Join(dir, "SKILL.md")
	entry.Name, entry.Description, err = metadata(md)
	if err != nil {
		s.issue(filepath.Join(entry.AsFound, "SKILL.md"), err.Error())
		return false
	}
	if entry.Name == "" {
		entry.Name = filepath.Base(entry.AsFound)
	}
	entry.MarkdownID, err = markdownID(md)
	if err != nil {
		s.issue(filepath.Join(entry.AsFound, "SKILL.md"), err.Error())
		return false
	}
	if entry.Projection == nil {
		boundary := s.sourceRoot
		if boundary == "" {
			entry.WorktreeRoot, err = s.nearestWorktree(dir)
		} else if s.worktrees[boundary] {
			entry.WorktreeRoot = personal.CanonicalPath(boundary)
		} else {
			boundary = dir
		}
		if err != nil {
			s.issue(entry.AsFound, err.Error())
		} else if boundary != "" || entry.WorktreeRoot == "" && entry.Workspace == "" {
			entry.Fingerprint, err = fingerprint(dir, boundary)
			if err != nil {
				var pathErr *os.PathError
				path := entry.AsFound
				if errors.As(err, &pathErr) {
					path = entry.AsFound + strings.TrimPrefix(pathErr.Path, dir)
				}
				s.issue(path, "内容读取不完整，无法计算目录指纹。请检查文件后重新扫描。"+err.Error())
			}
		}
	}
	s.Entries = append(s.Entries, entry)
	return true
}

func (s *scan) nearestWorktree(dir string) (personal.CanonicalPath, error) {
	root, err := worktreeRoot(dir, s.worktrees)
	if root != "" {
		s.recordWorktree(string(root))
	}
	return root, err
}

func worktreeRoot(dir string, known map[string]bool) (personal.CanonicalPath, error) {
	for {
		if known[dir] {
			return personal.CanonicalPath(dir), nil
		}
		_, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil {
			return personal.CanonicalPath(dir), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

func (s *scan) recordWorktree(dir string) {
	if s.worktrees[dir] {
		return
	}
	s.worktrees[dir] = true
	out, err := localGit(s.ctx, dir, "config", "--local", "--get", "remote.origin.url")
	tree := personal.Worktree{Root: personal.CanonicalPath(dir), Origin: strings.TrimSpace(string(out))}
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		s.issue(dir, fmt.Sprintf("本地 Git 来源读取失败。请检查工作树后重新扫描。%v", err))
		tree.OriginUnreadable = true
	}
	s.Worktrees = append(s.Worktrees, tree)
}

func localGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := git.CommandContext(ctx, args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0"}
	return cmd.Output()
}
