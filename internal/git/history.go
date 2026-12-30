package git

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var githubName = regexp.MustCompile(`^[a-zA-Z0-9]([-a-zA-Z0-9]*[a-zA-Z0-9])?/[a-zA-Z0-9_.][-a-zA-Z0-9_.]*$`)

// History 只接收已知公开仓库的 owner/repo。失败不返回缓存中的旧树。
func (g *Git) History(ctx context.Context, name string) (p.History, error) {
	h, err := g.history(ctx, name, nil)
	if err != nil {
		return p.History{Repository: name, Err: err}, err
	}
	return h, nil
}

func (g *Git) history(ctx context.Context, name string, use func(repository, p.History) error) (p.History, error) {
	var h p.History
	owner, repo, _ := strings.Cut(name, "/")
	if !githubName.MatchString(name) || repo == "." || repo == ".." || !filepath.IsLocal(filepath.FromSlash(name)) {
		return h, fmt.Errorf("无效的 GitHub 仓库名，请核对所有者和仓库名")
	}
	home, err := os.MkdirTemp("", "kitmesh-git-")
	if err != nil {
		return h, err
	}
	defer os.RemoveAll(home)
	address := "https://github.com/" + name + ".git"
	parent := g.configDir
	if !filepath.IsAbs(parent) {
		return h, fmt.Errorf("无法定位历史缓存，请核对用户配置目录")
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		return h, err
	}
	// 创建下一层前拒绝已有链接，避免把所有者目录写到缓存之外。
	for _, part := range []string{"com.dimon.kitmesh", "GitHubHistory", owner} {
		parent = filepath.Join(parent, part)
		if err := os.Mkdir(parent, 0700); err != nil {
			if !os.IsExist(err) {
				return h, err
			}
			info, err := os.Lstat(parent)
			if err != nil {
				return h, err
			}
			if !info.IsDir() {
				return h, fmt.Errorf("历史缓存 %s 不是独立目录，请核对路径", parent)
			}
		}
	}
	r := repository{dir: filepath.Join(parent, repo), anonymousHome: home}
	ref := "HEAD"
	if info, err := os.Lstat(r.dir); os.IsNotExist(err) {
		base := repository{dir: parent, anonymousHome: home}
		if _, err := base.run(ctx, network, "clone", "--no-checkout", "--single-branch", "--no-tags", "--filter=blob:none", "--template=", "--", address, r.dir); err != nil {
			return h, err
		}
	} else {
		if err != nil {
			return h, err
		}
		if !info.IsDir() {
			return h, fmt.Errorf("历史缓存 %s 不是独立目录，请核对路径", r.dir)
		}
		meta, err := os.Lstat(filepath.Join(r.dir, ".git"))
		if err != nil {
			return h, err
		}
		if !meta.IsDir() {
			return h, fmt.Errorf("历史缓存 %s 不是独立仓库，请核对路径", r.dir)
		}
		config, err := r.config(ctx)
		if err != nil {
			return h, err
		}
		if !strings.EqualFold(config["remote.origin.url"], address) {
			return h, fmt.Errorf("历史缓存 %s 的来源不符，请核对 origin", r.dir)
		}
		ref = "refs/kitmesh/upstream"
		if _, err := r.run(ctx, network, "fetch", "--no-tags", "--no-recurse-submodules", "--no-auto-maintenance", "--no-prune", "--filter=blob:none", "--refmap=", "--", address, "+HEAD:"+ref); err != nil {
			return h, err
		}
	}
	log, err := r.run(ctx, local, "log", "--format=%H %T", "--raw", "--root", "-t", "--no-abbrev", "--no-renames", "--diff-merges=first-parent", "--no-ext-diff", "--no-textconv", "-z", ref, "--")
	if err != nil {
		return h, err
	}
	head, _, _ := strings.Cut(log, "\x00")
	commit, root, ok := strings.Cut(head, " ")
	if !ok {
		return h, fmt.Errorf("无法读取 %s 的历史提交，请核对默认分支", name)
	}
	entries, err := r.run(ctx, local, "ls-tree", "-rtz", commit)
	if err != nil {
		return h, err
	}
	h = p.History{Repository: name, Current: map[string]p.TreeVersion{"": {Commit: commit, Tree: root}}, Previous: make(map[string][]p.TreeVersion)}
	skillDirs := make(map[string]bool)
	for entry := range strings.SplitSeq(entries, "\x00") {
		meta, name, _ := strings.Cut(entry, "\t")
		if tree, ok := strings.CutPrefix(meta, "040000 tree "); ok {
			h.Current[name] = p.TreeVersion{Commit: commit, Tree: tree}
		} else if dir, file := path.Split(name); file == "SKILL.md" &&
			(strings.HasPrefix(meta, "100644 blob ") || strings.HasPrefix(meta, "100755 blob ")) {
			skillDirs[strings.TrimSuffix(dir, "/")] = true
		}
	}
	previous(&h, log)
	for dir := range h.Current {
		if !skillDirs[dir] {
			delete(h.Current, dir)
		}
	}
	if use != nil {
		return h, use(r, h)
	}
	return h, nil
}

// --raw -t -z 将目录记录与路径分开。只保留各路径每棵历史树最近一次出现的提交。
func previous(h *p.History, log string) {
	type version struct{ path, tree string }
	seen := make(map[version]bool)
	var commit string
	for log != "" {
		line, rest, _ := strings.Cut(log, "\x00")
		log = rest
		line = strings.TrimPrefix(line, "\n")
		var path, tree string
		if strings.HasPrefix(line, ":") {
			path, log, _ = strings.Cut(log, "\x00")
			fields := strings.Fields(line)
			if fields[1] != "040000" {
				continue
			}
			tree = fields[3]
		} else {
			commit, tree, _ = strings.Cut(line, " ")
		}
		key := version{path, tree}
		if h.Current[path].Tree == tree || seen[key] {
			continue
		}
		seen[key] = true
		h.Previous[path] = append(h.Previous[path], p.TreeVersion{Commit: commit, Tree: tree})
	}
}
