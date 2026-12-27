package testkit_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestCheckoutsAndControlledFetch(t *testing.T) {
	f := testkit.NewCheckouts(t)
	scan := discovery.Scan(discovery.Roots(f.Home), nil)
	catalog := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
	if scan.Outcome != p.Complete || len(catalog.Skills) != 1 || len(catalog.Checkouts) != 2 ||
		!slices.Contains(catalog.Skills[0].Checkouts, f.First) || !slices.Contains(catalog.Skills[0].Checkouts, f.Second) {
		t.Fatalf("同源检出或别名归并错误：%+v，%+v", scan, catalog)
	}
	ref := func(root, name string) string {
		t.Helper()
		return strings.TrimSpace(testkit.Git(t, root, "rev-parse", "--verify", name))
	}
	first, second := string(f.First.Root), string(f.Second.Root)
	a, b, tip := ref(first, "HEAD"), ref(second, "HEAD"), ref(f.Remote, "HEAD")
	alias, err := filepath.EvalSymlinks(f.Alias)
	if err != nil || alias != first || ref(f.Alias, "HEAD") != a || a != ref(f.Remote, "HEAD~2") || b != ref(f.Remote, "HEAD~1") {
		t.Fatalf("根与提交不符：%s %s，别名 %s，%v", a, b, alias, err)
	}
	t.Logf("第一根 %s HEAD=%s，别名 %s；第二根 %s HEAD=%s", first, a, f.Alias, second, b)

	transport := testkit.NewTransport(f.Remote)
	var fetch p.Fetch = transport.Fetch
	started, release := transport.Pause(f.First.Root)
	target := func(c p.Checkout) p.Target {
		return p.Target{Checkout: c, Identity: p.Digest{CheckoutRoot: c.Root, Branch: "main", UpstreamRef: "origin/main"},
			Upstream: p.GitUpstream{RemoteName: "origin"}}
	}
	done := make(chan error, 1)
	go func() { done <- fetch(t.Context(), target(f.First)) }()
	<-started
	if err := fetch(t.Context(), target(f.Second)); err != nil {
		t.Fatal(err)
	}
	if ref(first, "origin/main") != a || ref(second, "origin/main") != tip {
		t.Fatal("暂停第一根期间应只推进第二根的跟踪引用")
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	want := []testkit.Transfer{
		{Root: f.First.Root, Started: true}, {Root: f.Second.Root, Started: true},
		{Root: f.Second.Root}, {Root: f.First.Root},
	}
	if got := transport.Events(); !slices.Equal(got, want) {
		t.Fatalf("传输起止顺序错误：%+v", got)
	}
	if ref(first, "origin/main") != tip || ref(first, "HEAD") != a || ref(second, "HEAD") != b {
		t.Fatal("释放后跟踪引用未推进或本地 HEAD 变动")
	}
	if files, err := os.ReadDir(f.ConfigDir); err != nil || len(files) != 0 {
		t.Fatalf("隔离配置目录异常：%v，%v", files, err)
	}
	t.Logf("起止记录 %+v，两个跟踪引用均为 %s，本地 HEAD 未变", transport.Events(), tip)
}
