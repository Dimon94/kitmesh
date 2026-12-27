package testkit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type Checkouts struct {
	p.Locations
	First, Second p.Checkout
	Alias, Remote string
}

// 两根分别停在本地上游的前两版。origin 只作来源标识。
func NewCheckouts(t testing.TB) Checkouts {
	t.Helper()
	locations := New(t)
	remote := filepath.Join(locations.Home, "remote")
	file := filepath.Join(remote, "SKILL.md")
	Write(t, file, "---\nname: demo\ndescription: 样本\n---\n第一版\n")
	Repository(t, remote, "")
	root := filepath.Join(locations.Home, ".agents", "skills")
	clone := func(name string) p.Checkout {
		t.Helper()
		dir := filepath.Join(root, name)
		Git(t, locations.Home, "clone", "-q", "--no-local", remote, dir)
		Git(t, dir, "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
		return p.Checkout{Source: "example.invalid/Demo/Repo", Root: p.CanonicalPath(dir)}
	}
	first := clone("first")
	Write(t, filepath.Join(remote, "README"), "第二版\n")
	Git(t, remote, "add", "README")
	Git(t, remote, "commit", "-qm", "第二版")
	second := clone("second")
	Write(t, filepath.Join(remote, "README"), "第三版\n")
	Git(t, remote, "commit", "-qam", "第三版")
	alias := filepath.Join(root, "alias")
	if err := os.Symlink(string(first.Root), alias); err != nil {
		t.Fatal(err)
	}
	return Checkouts{Locations: locations, First: first, Second: second, Alias: alias, Remote: remote}
}

type Transfer struct {
	Root    p.CanonicalPath
	Started bool
}

type pause struct {
	started, release chan struct{}
}

type Transport struct {
	remote string
	mu     sync.Mutex
	paused map[p.CanonicalPath]pause
	events []Transfer
}

func NewTransport(remote string) *Transport {
	return &Transport{remote: remote, paused: make(map[p.CanonicalPath]pause)}
}

// Pause 只拦住指定根的下一次取回。收到开始信号后可修改现场，再调用 release。
func (tr *Transport) Pause(root p.CanonicalPath) (started <-chan struct{}, release func()) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	gate := pause{make(chan struct{}), make(chan struct{})}
	tr.paused[root] = gate
	return gate.started, func() { close(gate.release) }
}

func (tr *Transport) Events() []Transfer {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return slices.Clone(tr.events)
}

func (tr *Transport) Fetch(ctx context.Context, target p.Target) error {
	root := target.Checkout.Root
	tr.mu.Lock()
	gate, paused := tr.paused[root]
	delete(tr.paused, root)
	tr.events = append(tr.events, Transfer{Root: root, Started: true})
	tr.mu.Unlock()
	defer func() {
		tr.mu.Lock()
		tr.events = append(tr.events, Transfer{Root: root})
		tr.mu.Unlock()
	}()
	if paused {
		close(gate.started)
		select {
		case <-gate.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ref := target.Identity.UpstreamRef
	branch := strings.TrimPrefix(ref, target.Upstream.RemoteName+"/")
	cmd := gitCommand(ctx, string(root), "fetch", "--no-tags", "--", tr.remote, "+refs/heads/"+branch+":refs/remotes/"+ref)
	cmd.Env = append(cmd.Env, "GIT_ALLOW_PROTOCOL=file")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("从隔离仓库取回 %s 失败：%w，%s", ref, err, out)
	}
	return nil
}
