//go:build !windows

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestPreviewPublicS1S2S3S7(t *testing.T) {
	l, tree := testkit.NewSource(t)
	root := string(tree.Root)
	testkit.Git(t, root, "branch", "preview")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := filepath.Join(bin, "git")
	testkit.Write(t, shim, `#!/bin/sh
export GIT_ALLOW_PROTOCOL=file
exec "`+git+`" -c "url.file://`+root+`.insteadOf=https://github.com/Demo/Repo.git" "$@"
`)
	if err := os.Chmod(shim, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	a := Open(l)
	queue := make(chan func(), 1)
	a.post = func(fn func()) { queue <- fn }
	next := func() func() {
		t.Helper()
		select {
		case fn := <-queue:
			return fn
		case <-time.After(10 * time.Second):
			t.Fatal("等待来源读取超时")
			return nil
		}
	}
	support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	empty := func() {
		t.Helper()
		if files, err := os.ReadDir(filepath.Join(support, "SourcePreviews")); err != nil || len(files) != 0 {
			t.Fatal(files, err)
		}
		for _, path := range []string{filepath.Join(support, "Sources"), filepath.Join(support, "registry.json"), filepath.Join(l.Home, ".codex")} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal(path, err)
			}
		}
	}
	a.PreviewSource("http://example.invalid/private")
	next()()
	if a.Model().Preview.Err == nil {
		t.Fatal("未拒绝 HTTP")
	}
	if _, err := os.Stat(support); !os.IsNotExist(err) {
		t.Fatal("非法地址进入暂存", err)
	}
	a.PreviewSource("Demo/Repo")
	late := next()
	if !a.Model().Preview.Reading {
		t.Fatal("等待发布时应可取消")
	}
	a.CancelPreview()
	a.PreviewSource("https://github.com/Demo/Repo/tree/preview/alpha")
	late()
	if v := a.Model().Preview; !v.Reading || len(v.Candidates) != 0 {
		t.Fatal(v)
	}
	next()()
	v := a.Model().Preview
	if v.Err != nil || v.Branch != "preview" || len(v.Candidates) != 2 || len(v.Preselected) != 1 || v.Preselected[0].RelativeDir != "alpha" {
		t.Fatal(v)
	}
	for _, c := range v.Candidates {
		if c.Head == "" || c.Fingerprint == "" || c.ID.Source != "github.com/Demo/Repo" || !strings.Contains(c.Description, c.Name) || c.Original.Path == "" {
			t.Fatal(c)
		}
		if _, err := os.Stat(filepath.Join(string(c.Original.Path), "resource.txt")); err != nil {
			t.Fatal(err)
		}
		t.Log(c.Name, c.Description, c.ID, c.Head, c.Original.Path)
	}
	if _, err := os.Stat(string(v.Destination)); !os.IsNotExist(err) {
		t.Fatal("提前落位", err)
	}
	a.EditSource("Demo/Repo")
	empty()
	a.PreviewSource("Demo/Repo")
	late = next()
	a.CancelPreview()
	late()
	if a.Model().Preview != nil {
		t.Fatal("取消后旧预览复现")
	}
	empty()
}
