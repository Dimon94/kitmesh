package git

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// 与 M01 来源键使用同样的地址规则。无法归因的远程不填入身份摘要。
func normalized(raw string) string {
	if !strings.Contains(raw, "://") {
		user, rest, ok := strings.Cut(raw, "@")
		host, path, colon := strings.Cut(rest, ":")
		if !ok || !colon || user == "" || strings.HasPrefix(user, "-") || strings.ContainsAny(user+host, "/@ \t\n") || strings.HasPrefix(path, ":") {
			return ""
		}
		raw = "ssh://" + host + "/" + path
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || strings.HasPrefix(u.Host, "-") {
		return ""
	}
	switch u.Scheme {
	case "http", "https", "ssh", "git":
	default:
		return ""
	}
	path := strings.Trim(u.EscapedPath(), "/")
	if strings.HasSuffix(strings.ToLower(path), ".git") {
		path = strings.TrimRight(path[:len(path)-4], "/")
	}
	if path == "" {
		return ""
	}
	return strings.ToLower(u.Host) + "/" + path
}

func (r repository) paths(ctx context.Context, f *p.Facts) (string, error) {
	out, err := r.run(ctx, local, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 3 {
		return "", fmt.Errorf("无法识别 %s 的 Git 路径，请核对工作树", r.dir)
	}
	root, err := filepath.EvalSymlinks(lines[0])
	if err != nil {
		return "", err
	}
	common, err := filepath.EvalSymlinks(lines[1])
	if err != nil {
		return "", err
	}
	f.Identity.CheckoutRoot = p.CanonicalPath(root)
	f.CommonDir = p.CanonicalPath(common)
	f.Identity.CommonDirID, err = directoryID(common)
	return filepath.FromSlash(lines[2]), err
}

// Inspect 在读取失败时同时保留已取得的事实与 InspectionError。
func (g *Git) Inspect(ctx context.Context, c p.Checkout) (p.Facts, error) {
	r := repository{dir: string(c.Root)}
	var f p.Facts
	f.InspectionError = r.inspect(ctx, &f)
	return f, f.InspectionError
}

func (r repository) inspect(ctx context.Context, f *p.Facts) error {
	config, err := r.config(ctx)
	if err != nil {
		return err
	}
	id := &f.Identity
	id.NormalizedRemoteURL = normalized(config["remote.origin.url"])
	dir, err := r.paths(ctx, f)
	if err != nil {
		return err
	}
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "rebase-merge", "rebase-apply"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			f.Dirty = true
			break
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if !f.Dirty {
		// 手动提交冲突解决会清除 CHERRY_PICK_HEAD，拣选序列仍在 todo。
		todo, err := os.ReadFile(filepath.Join(dir, "sequencer", "todo"))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		f.Dirty = strings.HasPrefix(string(todo), "pick ")
	}
	status, err := r.run(ctx, local, "status", "--porcelain=v2", "--branch", "--no-ahead-behind", "-z", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(status, "\x00") {
		if !strings.HasPrefix(line, "# ") {
			f.Dirty = f.Dirty || line != ""
			break
		}
		key, value, _ := strings.Cut(line[2:], " ")
		switch key {
		case "branch.oid":
			f.Head = value
		case "branch.head":
			if value != "(detached)" {
				id.Branch = value
			}
		case "branch.upstream":
			id.UpstreamRef = value
		}
	}
	if f.Head == "" || f.Head == "(initial)" {
		return fmt.Errorf("%s 没有可读取的 HEAD，请核对本地提交", r.dir)
	}
	if id.Branch == "" {
		return nil
	}
	trees, err := r.run(ctx, local, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return err
	}
	f.SiblingConflict = strings.Count(trees, "\x00branch refs/heads/"+id.Branch+"\x00") > 1
	if id.UpstreamRef == "" {
		return nil
	}
	remote := config["branch."+id.Branch+".remote"]
	f.Upstream = p.GitUpstream{RemoteName: remote, NormalizedRemoteURL: normalized(config["remote."+remote+".url"])}
	ref := "refs/remotes/" + id.UpstreamRef
	refs, err := r.run(ctx, local, "for-each-ref", "--format=%(refname) %(objectname)", ref)
	if err != nil {
		return err
	}
	for line := range strings.Lines(refs) {
		if name, sha, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " "); name == ref {
			f.TrackingSHA = sha
			break
		}
	}
	if f.TrackingSHA == "" {
		return nil
	}
	// 用刚读到的两个提交计算距离，避免用户同时取回时把旧距离配给新提交。
	counts, err := r.run(ctx, local, "rev-list", "--left-right", "--count", f.Head+"..."+f.TrackingSHA, "--")
	if err != nil {
		return err
	}
	var pos p.Position
	if _, err := fmt.Sscan(counts, &pos.Ahead, &pos.Behind); err != nil {
		return err
	}
	f.Position = &pos
	return nil
}

// Fetch 只允许写入目标的远端跟踪引用、FETCH_HEAD 和取回对象。
func (g *Git) Fetch(ctx context.Context, t p.Target) error {
	r := repository{dir: string(t.Checkout.Root)}
	config, err := r.config(ctx)
	if err != nil {
		return err
	}
	id, remote := t.Identity, t.Upstream.RemoteName
	address := config["remote."+remote+".url"]
	merge := config["branch."+id.Branch+".merge"]
	name, ok := strings.CutPrefix(merge, "refs/heads/")
	if !ok || name == "" || remote == "" || remote == "." || id.UpstreamRef != remote+"/"+name ||
		config["branch."+id.Branch+".remote"] != remote || id.NormalizedRemoteURL == "" ||
		string(t.Checkout.Source) != id.NormalizedRemoteURL || normalized(config["remote.origin.url"]) != id.NormalizedRemoteURL ||
		normalized(address) != id.NormalizedRemoteURL || t.Upstream.NormalizedRemoteURL != id.NormalizedRemoteURL {
		return fmt.Errorf("%s 的上游与检查目标不符，请核对远程与分支", r.dir)
	}
	var current p.Facts
	if _, err := r.paths(ctx, &current); err != nil {
		return err
	}
	head, err := r.run(ctx, local, "symbolic-ref", "HEAD")
	if err != nil {
		return err
	}
	if current.Identity.CheckoutRoot != id.CheckoutRoot || current.Identity.CommonDirID != id.CommonDirID || strings.TrimSuffix(head, "\n") != "refs/heads/"+id.Branch {
		return fmt.Errorf("%s 的检出已变化，请重新扫描", r.dir)
	}
	dest := "refs/remotes/" + id.UpstreamRef
	if _, err := r.run(ctx, local, "check-ref-format", dest); err != nil {
		return err
	}
	// Git 会沿符号引用写入其目标，可能越过 refs/remotes。
	_, err = r.run(ctx, local, "symbolic-ref", "-q", dest)
	var exit *exec.ExitError
	if err == nil {
		return fmt.Errorf("%s 是符号引用，请核对远端跟踪分支", dest)
	}
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return err
	}
	_, err = r.run(ctx, network, "fetch", "--no-tags", "--no-prune", "--no-recurse-submodules", "--no-auto-maintenance", "--no-write-commit-graph", "--refmap=", "--", address, "+"+merge+":"+dest)
	return err
}
