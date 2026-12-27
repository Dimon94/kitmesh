package app_test

import (
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestPreviewLocalS2S5S6S7S8(t *testing.T) {
	l := testkit.New(t)
	root := filepath.Join(l.Home, "two skills")
	first, second := filepath.Join(root, "a"), filepath.Join(root, "b")
	for _, dir := range []string{first, second} {
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill("same"))
		testkit.Write(t, filepath.Join(dir, "asset"), dir)
	}
	one, err := discovery.OriginalAt(p.CanonicalPath(first))
	if err != nil {
		t.Fatal(err)
	}
	r := registry.New(l)
	if _, err := r.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Commit(registry.RegisterOriginals([]p.Registration{{Original: one}})); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(l.Home, "alias")
	if err := os.Symlink(first, alias); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(l.Home, ".config", "other", "manifest"), "untouched")
	before := disk(t, l)
	a := app.Open(l)
	a.SelectScope(app.Projects)
	a.Search("same")
	row := a.Model().Library.Groups[0].Rows[0]
	a.PreviewSource(root)
	v := a.Model().Preview
	if len(v.Candidates) != 2 || v.Candidates[0].ID == v.Candidates[1].ID || v.Candidates[0].Fingerprint == v.Candidates[1].Fingerprint {
		t.Fatal(v)
	}
	a.EditSource("invalid")
	if v := a.Model().Preview; v.Input != "invalid" || len(v.Candidates) != 0 {
		t.Fatal(v)
	}
	for _, input := range []string{l.Home, filepath.Join(l.Home, "not-found"), "file://elsewhere/tmp", "https://user:secret@example.invalid/repo"} {
		a.PreviewSource(input)
		if v := a.Model().Preview; v.Input != input || v.Err == nil || len(v.Candidates) != 0 {
			t.Fatal(v)
		}
	}
	path := filepath.ToSlash(first)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	for _, input := range []string{alias, "~/two skills/a", (&url.URL{Scheme: "file", Path: path}).String()} {
		a.PreviewSource(input)
		v := a.Model().Preview
		if len(v.Candidates) != 1 || v.Candidates[0].Original.Path != one.Path || *v.Candidates[0].Original.Anchor != *one.Anchor || v.Candidates[0].ID.Source != p.SourceKey(first) {
			t.Fatal(v)
		}
	}
	a.PreviewRetained("", one.Path)
	if v := a.Model().Preview; v.Err == nil || len(v.Candidates) != 0 {
		t.Fatal("缺失行身份时不能退回普通目录预览", v)
	}
	a.PreviewRetained(row.RowID, p.CanonicalPath(second))
	if v := a.Model().Preview; v.Err == nil || len(v.Candidates) != 0 {
		t.Fatal(v)
	}
	a.PreviewRetained(row.RowID, row.Dir)
	if v := a.Model().Preview; len(v.Candidates) != 1 || v.Candidates[0].Original.Path != one.Path || v.Candidates[0].Checkout != nil {
		t.Fatal(v)
	}
	a.CancelPreview()
	if m := a.Model(); m.Preview != nil || m.Scope != app.Projects || m.Query != "same" || !maps.Equal(before, disk(t, l)) {
		t.Fatal("取消后范围、查询、原件或登记变化")
	}
	t.Log("本机同名原件、别名、文件 URL、改选和取消", first, second)
}

func TestPreviewRetainedS4S10S15(t *testing.T) {
	l := testkit.New(t)
	root := filepath.Join(support(l), "Sources", "97FC440B-5760-45BC-B13D-EC43B70090B3")
	for _, name := range []string{"alpha", "beta", "other"} {
		testkit.Write(t, filepath.Join(root, name, "SKILL.md"), skill(name))
	}
	testkit.Repository(t, root, "https://example.invalid/Demo/Repo.git")
	head := strings.TrimSpace(testkit.Git(t, root, "rev-parse", "HEAD"))
	alpha, beta := filepath.Join(root, "alpha"), filepath.Join(root, "beta")
	file := filepath.Join(support(l), "registry.json")
	for _, version := range []int{1, 2, 3, 4} {
		writeJSON(t, file, registration(version, alpha, beta))
		before := disk(t, l)
		a := app.Open(l)
		a.Rescan()
		if version == 4 {
			a.PreviewSource(root)
			if m := a.Model(); m.Blocked == nil || m.Preview != nil || !maps.Equal(before, disk(t, l)) {
				t.Fatal(m)
			}
			continue
		}
		a.Search("说明 beta")
		row := a.Model().Library.Groups[0].Rows[0]
		a.PreviewRetained(row.RowID, p.CanonicalPath(alpha))
		if v := a.Model().Preview; v.Err == nil || len(v.Candidates) > 0 {
			t.Fatal(v)
		}
		a.PreviewRetained(row.RowID, row.Dir)
		v := a.Model().Preview
		if len(v.Candidates) != 1 || len(v.Preselected) != 1 || v.Preselected[0] != v.Candidates[0].ID {
			t.Fatal(v)
		}
		c := v.Candidates[0]
		if c.Original.Path != p.CanonicalPath(beta) || c.Checkout.Root != p.CanonicalPath(root) || c.Head != head || c.Fingerprint == "" || c.ID.RelativeDir != "beta" {
			t.Fatal(c)
		}
		a.CancelPreview()
		if m := a.Model(); m.Records.SchemaVersion != version || m.Library.Count != 1 || m.Query != "说明 beta" || !maps.Equal(before, disk(t, l)) {
			t.Fatal(m)
		}
		t.Logf("v%d 原行 %s %s %s", version, row.RowID, c.Original.Path, c.Head)
	}
}
