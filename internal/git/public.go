package git

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var (
	ErrPublicAddress     = errors.New("请输入不含凭据、查询串或片段的公开 HTTPS 仓库地址或 GitHub owner/repo 简写")
	ErrPublicUnavailable = errors.New("无法匿名读取仓库，请核对地址、网络和公开权限")
	ErrPublicEmpty       = errors.New("仓库没有提交，请选择已有提交的公开仓库")
)

// Subpath 只供预选候选项，克隆始终包含整棵工作树。
type PublicSource struct {
	Source          p.SourceKey
	Branch, Subpath string
	address         string
}

func ParsePublic(input string) (PublicSource, error) {
	raw := strings.TrimSpace(input)
	if !strings.Contains(raw, "://") {
		return githubSource(raw, "", "")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(raw, "?#") || strings.ContainsAny(u.Path, "\\\x00\r\n") {
		return PublicSource{}, ErrPublicAddress
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for _, part := range parts {
		if part == "." || part == ".." || part == "" {
			return PublicSource{}, ErrPublicAddress
		}
	}
	if strings.EqualFold(u.Host, "github.com") && len(parts) >= 3 && parts[2] == "tree" {
		if len(parts) < 4 || strings.HasPrefix(parts[3], "-") {
			return PublicSource{}, ErrPublicAddress
		}
		return githubSource(parts[0]+"/"+parts[1], parts[3], strings.Join(parts[4:], "/"))
	}
	key := normalized(raw)
	if key == "" {
		return PublicSource{}, ErrPublicAddress
	}
	return PublicSource{Source: p.SourceKey(key), address: u.String()}, nil
}

func githubSource(name, branch, subpath string) (PublicSource, error) {
	if strings.HasSuffix(strings.ToLower(name), ".git") {
		name = name[:len(name)-4]
	}
	_, repo, _ := strings.Cut(name, "/")
	if !githubName.MatchString(name) || repo == "." || repo == ".." {
		return PublicSource{}, ErrPublicAddress
	}
	key := "github.com/" + name
	return PublicSource{Source: p.SourceKey(key), Branch: branch, Subpath: subpath, address: "https://" + key + ".git"}, nil
}

// StagePublic 的 storage 是应用支持目录。调用方在确认时 Retain，在取消或丢弃晚到结果时 Discard。
func (g *Git) StagePublic(ctx context.Context, source PublicSource, storage string) (StagedCheckout, error) {
	if source.address == "" {
		return StagedCheckout{}, ErrPublicAddress
	}
	home, err := os.MkdirTemp("", "kitmesh-git-")
	if err != nil {
		return StagedCheckout{}, err
	}
	defer os.RemoveAll(home)
	stage, err := newStage(storage, source.Source)
	if err != nil {
		return StagedCheckout{}, err
	}
	r := repository{dir: filepath.Dir(string(stage.checkout.Root)), anonymousHome: home}
	if err := r.clonePublic(ctx, source, &stage); err != nil {
		return StagedCheckout{}, errors.Join(err, stage.Discard())
	}
	return stage, nil
}

func (r repository) clonePublic(ctx context.Context, source PublicSource, stage *StagedCheckout) error {
	args := []string{"clone", "--template=", "--no-recurse-submodules"}
	if source.Branch != "" {
		args = append(args, "--branch", source.Branch)
	}
	root := string(stage.checkout.Root)
	if _, err := r.run(ctx, network, append(args, "--", source.address, root)...); err != nil {
		if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		if source.Branch != "" {
			return fmt.Errorf("%w，请核对分支「%s」", ErrPublicUnavailable, source.Branch)
		}
		return ErrPublicUnavailable
	}
	r.dir = root
	f := &stage.Facts
	// 与 Inspect 共用事实读取，继续隔离用户的全局配置和凭据。
	if err := r.inspect(ctx, f); err != nil {
		if f.Head == "(initial)" {
			return ErrPublicEmpty
		}
		return err
	}
	id := f.Identity
	if id.CheckoutRoot != stage.checkout.Root || id.NormalizedRemoteURL != string(source.Source) ||
		f.Dirty || source.Branch != "" && id.Branch != source.Branch {
		return fmt.Errorf("检出 %s 的根、来源、分支或文件状态不符，请重新预览", root)
	}
	return ctx.Err()
}
