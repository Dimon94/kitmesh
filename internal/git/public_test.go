package git_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/git"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func publicSource(t *testing.T, input string) git.PublicSource {
	t.Helper()
	source, err := git.ParsePublic(input)
	if err != nil {
		t.Fatal(err)
	}
	return source
}

func TestPublicInputS2S6(t *testing.T) {
	loc, checkout := testkit.NewSource(t)
	g := git.New(loc)
	if got := publicSource(t, "https://GitLab.com/Group/Team/Repo.git").Source; got != "gitlab.com/Group/Team/Repo" {
		t.Fatal(got)
	}
	if got := publicSource(t, " Demo/Repo ").Source; got != "github.com/Demo/Repo" {
		t.Fatal(got)
	}
	for _, input := range []string{
		"https://user:token@example.invalid/Repo", "https://example.invalid/Repo?key=token",
		"https://example.invalid/Repo#", "https://example.invalid/Repo?", "https://github.com/Demo/Repo/tree",
		"https://github.com/Demo/Repo/tree/main/%2e%2e", "Demo/..", "http://example.invalid/Repo",
		"git@example.invalid:Demo/Repo", "ssh://example.invalid/Repo", string(checkout.Root), "file://" + string(checkout.Root),
	} {
		source, err := git.ParsePublic(input)
		if !errors.Is(err, git.ErrPublicAddress) {
			t.Fatalf("未拒绝 %q：%v", input, err)
		}
		if _, err := g.StagePublic(t.Context(), source, loc.ConfigDir); !errors.Is(err, git.ErrPublicAddress) {
			t.Fatal(err)
		}
	}
	if entries, err := os.ReadDir(loc.ConfigDir); err != nil || len(entries) != 0 {
		t.Fatal("无效地址进入了暂存", entries, err)
	}
}

func TestPublicRetainS1S15(t *testing.T) {
	loc, origin := testkit.NewSource(t)
	g := git.New(loc)
	root := string(origin.Root)
	head := strings.TrimSpace(testkit.Git(t, root, "rev-parse", "HEAD"))
	address := "https://example.invalid/Demo/Repo.git"
	localTransport(t, address, root)
	stage, err := g.StagePublic(t.Context(), publicSource(t, address), loc.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	temp := stage.Checkout()
	dst := string(stage.Destination())
	f := stage.Facts
	if temp.Source != origin.Source || f.Identity.NormalizedRemoteURL != string(origin.Source) || f.Identity.CheckoutRoot != temp.Root ||
		f.Head != head || f.Dirty || f.Identity.Branch != "main" || f.TrackingSHA != head {
		t.Fatal(temp, f)
	}
	name := filepath.Base(dst)
	if len(name) != 36 || dst != filepath.Join(loc.ConfigDir, "Sources", name) || string(temp.Root) != filepath.Join(loc.ConfigDir, "SourcePreviews", name) {
		t.Fatal(temp, dst)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		t.Fatal("确认前出现保留目录", err)
	}
	retained, err := stage.Retain()
	if err != nil || retained.Root != stage.Destination() || retained.Source != origin.Source {
		t.Fatal(retained, err)
	}
	if err := stage.Discard(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(string(temp.Root)); !os.IsNotExist(err) {
		t.Fatal("保留后暂存仍存在", err)
	}
	after := inspect(t, g, retained)
	if after.Identity.CheckoutRoot != retained.Root || after.Identity.CommonDirID != f.Identity.CommonDirID || after.Head != head || after.Dirty {
		t.Fatal(after)
	}
	for _, skill := range []string{"alpha", "beta"} {
		for _, file := range []string{"SKILL.md", "resource.txt"} {
			if read(t, filepath.Join(dst, skill, file)) != read(t, filepath.Join(root, skill, file)) {
				t.Fatal("保留内容不符", skill, file)
			}
		}
	}
	t.Logf("%s %s HEAD=%s，%s → %s，alpha、beta 正文和资源一致", temp.Source, f.Identity.Branch, head, temp.Root, dst)
}

func TestPublicBranchAndDiscardS2S3(t *testing.T) {
	loc, origin := testkit.NewSource(t)
	root := string(origin.Root)
	testkit.Git(t, root, "checkout", "-qb", "preview")
	testkit.Write(t, filepath.Join(root, "alpha", "resource.txt"), "preview")
	testkit.Git(t, root, "commit", "-qam", "分支资源")
	head := strings.TrimSpace(testkit.Git(t, root, "rev-parse", "HEAD"))
	testkit.Git(t, root, "checkout", "-q", "main")
	localTransport(t, "https://github.com/Demo/Repo.git", root)
	src := publicSource(t, "https://github.com/Demo/Repo/tree/preview/alpha")
	if src.Source != "github.com/Demo/Repo" || src.Branch != "preview" || src.Subpath != "alpha" {
		t.Fatal(src)
	}
	stage, err := git.New(loc).StagePublic(t.Context(), src, loc.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	path := string(stage.Checkout().Root)
	if stage.Facts.Identity.Branch != "preview" || stage.Facts.Head != head || read(t, filepath.Join(path, "alpha", "resource.txt")) != "preview" ||
		read(t, filepath.Join(path, "beta", "resource.txt")) != "beta 资源\n" {
		t.Fatal(stage.Facts)
	}
	dst := string(stage.Destination())
	if err := os.MkdirAll(dst, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := stage.Retain(); !errors.Is(err, os.ErrExist) {
		t.Fatal("未拒绝已有空目录", err)
	}
	if err := stage.Discard(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("未释放暂存", err)
	}
	if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
		t.Fatal("改变了已有目录", entries, err)
	}
	t.Logf("%s 分支 %s HEAD=%s，预选 %s，保留冲突后仅清除暂存", src.Source, src.Branch, head, src.Subpath)
}

func TestPublicReplacedStageS3(t *testing.T) {
	loc, origin := testkit.NewSource(t)
	localTransport(t, "https://github.com/Demo/Repo.git", string(origin.Root))
	stage, err := git.New(loc).StagePublic(t.Context(), publicSource(t, "Demo/Repo"), loc.ConfigDir)
	if err != nil {
		t.Fatal(err)
	}
	root := string(stage.Checkout().Root)
	if err := os.Rename(root, root+"-moved"); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(root, "existing")
	testkit.Write(t, other, "保留")
	if _, err := stage.Retain(); err == nil {
		t.Fatal("保留了替换目录")
	}
	if err := stage.Discard(); err != nil || read(t, other) != "保留" {
		t.Fatal("晚到释放改动了替换目录", err)
	}
}

func TestPublicFailuresS2S3(t *testing.T) {
	loc := testkit.New(t)
	g := git.New(loc)
	remote := filepath.Join(loc.Home, "remote")
	localTransport(t, "https://github.com/Demo/Repo.git", remote)
	source := publicSource(t, "Demo/Repo")
	for _, want := range []error{git.ErrPublicUnavailable, git.ErrPublicEmpty} {
		if want == git.ErrPublicEmpty {
			testkit.Git(t, loc.Home, "init", "-q", "--bare", remote)
		}
		if _, err := g.StagePublic(t.Context(), source, loc.ConfigDir); !errors.Is(err, want) {
			t.Fatalf("期望 %v，实际 %v", want, err)
		}
		checkPublicCleanup(t, loc)
	}
}

func checkPublicCleanup(t *testing.T, loc p.Locations) {
	t.Helper()
	if entries, err := os.ReadDir(filepath.Join(loc.ConfigDir, "SourcePreviews")); err != nil || len(entries) != 0 {
		t.Fatal("暂存未清除", entries, err)
	}
	for _, path := range []string{filepath.Join(loc.ConfigDir, "Sources"), filepath.Join(loc.ConfigDir, "registry.json"),
		filepath.Join(loc.Home, ".agents"), filepath.Join(loc.Home, ".claude")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("预览失败后产生了写入", path, err)
		}
	}
}
