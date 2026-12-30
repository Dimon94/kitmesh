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
	return newCheckouts(t, New(t), false)
}

func newCheckouts(t testing.TB, locations p.Locations, extra bool) Checkouts {
	t.Helper()
	remote := filepath.Join(locations.Home, "remote")
	file := filepath.Join(remote, "SKILL.md")
	Write(t, file, "---\nname: demo\ndescription: 样本\n---\n第一版\n")
	if extra {
		Write(t, filepath.Join(remote, "extra", "SKILL.md"), "---\nname: extra\ndescription: 第二个成员\n---\n")
	}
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
	if extra {
		if err := os.Symlink(filepath.Join(string(first.Root), "extra"), filepath.Join(root, "extra")); err != nil {
			t.Fatal(err)
		}
	}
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
	*WriteGate
	events []Transfer
}

func NewTransport(remote string) *Transport {
	return &Transport{remote: remote, WriteGate: NewWriteGate()}
}

type WriteGate struct {
	mu     sync.Mutex
	paused map[p.CanonicalPath]pause
}

func NewWriteGate() *WriteGate { return &WriteGate{paused: make(map[p.CanonicalPath]pause)} }

// Pause 只拦住指定路径的下一次写入。Transport 用它暂停对应根的取回。
func (tr *WriteGate) Pause(root p.CanonicalPath) (started <-chan struct{}, release func()) {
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

func (tr *WriteGate) BeforeWrite(ctx context.Context, root p.CanonicalPath) error {
	tr.mu.Lock()
	gate := tr.take(root)
	tr.mu.Unlock()
	return gate.wait(ctx)
}

func (tr *WriteGate) take(root p.CanonicalPath) pause {
	gate := tr.paused[root]
	delete(tr.paused, root)
	return gate
}

func (gate pause) wait(ctx context.Context) error {
	if gate.started != nil {
		close(gate.started)
		select {
		case <-gate.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (tr *Transport) Fetch(ctx context.Context, target p.Target) error {
	root := target.Checkout.Root
	tr.mu.Lock()
	gate := tr.take(root)
	tr.events = append(tr.events, Transfer{Root: root, Started: true})
	tr.mu.Unlock()
	defer func() {
		tr.mu.Lock()
		tr.events = append(tr.events, Transfer{Root: root})
		tr.mu.Unlock()
	}()
	if err := gate.wait(ctx); err != nil {
		return err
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
