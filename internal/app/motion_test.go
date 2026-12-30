package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestReaderLateResults(t *testing.T) {
	loc := testkit.New(t)
	dir := filepath.Join(loc.Home, ".agents/skills/alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n正文")
	testkit.Write(t, filepath.Join(dir, "README"), "新内容")
	a := Open(loc)
	defer a.TerminateInFlight()
	posted := make(chan func(), 4)
	a.post = func(fn func()) { posted <- fn }
	row := a.Model().Catalog.Unattributed[0]
	a.Read(row.RowID, "")
	first := <-posted
	if r := a.Model().Reader; !r.ReadingFile || r.Name != "alpha" || r.Text != "" {
		t.Fatal(r)
	}
	a.Read(row.RowID, "README")
	(<-posted)()
	first()
	if r := a.Model().Reader; r.Text != "新内容" || r.ReadingFile || r.Err != nil {
		t.Fatal(r)
	}
	a.Read(row.RowID, "missing")
	(<-posted)()
	if r := a.Model().Reader; r.Err == nil || !slices.Contains(r.Files, "README") {
		t.Fatal(r)
	}
	for _, leave := range []func(){a.CloseReader, a.WindowClosed} {
		a.Read(row.RowID, "")
		leave()
		(<-posted)()
		if a.Model().Reader != nil {
			t.Fatal("迟到结果重新打开了阅读器")
		}
	}
}

func TestExposureQueueAndDiskFailure(t *testing.T) {
	loc := testkit.New(t)
	path := filepath.Join(loc.Home, ".agents/skills/alpha/SKILL.md")
	testkit.Write(t, path, "---\nname: alpha\ndescription: 旧内容\n---\n正文")
	a := Open(loc)
	posted := make(chan func(), 3)
	a.post = func(fn func()) { posted <- fn }
	started := make(chan string, 3)
	release := make(chan struct{})
	failure := errors.New("写入失败")
	a.writeExposure = func(review ExposureReview) ([]p.Readback, bool, error) {
		started <- review.Origin
		if review.Origin == "one" {
			<-release
			if err := os.WriteFile(path, []byte("---\nname: alpha\ndescription: 磁盘内容\n---\n正文"), 0644); err != nil {
				return nil, false, err
			}
			return nil, false, failure
		}
		return nil, false, nil
	}
	submit := func(name string) {
		review := ExposureReview{Origin: name, Impact: p.Impact{Targets: []p.InstallTarget{{Claim: p.Claim{ID: p.SkillID{RelativeDir: name}}}}}}
		if err := a.ConfirmExposure(review); err != nil {
			t.Fatal(err)
		}
	}
	submit("one")
	if <-started != "one" {
		t.Fatal("首个写入顺序错误")
	}
	submit("one")
	submit("two")
	a.Search("alpha")
	a.WindowClosed()
	close(release)
	defer a.TerminateInFlight()
	if m := a.Model(); m.Query != "alpha" || len(m.PendingExposure) != 2 || m.Exposure != nil || m.Library.Groups[0].Rows[0].Description != "旧内容" {
		t.Fatal(m.PendingExposure, m.Exposure, m.Library)
	}
	(<-posted)()
	if m := a.Model(); !errors.Is(m.Exposure.Err, failure) || m.Library.Groups[0].Rows[0].Description != "磁盘内容" || len(m.PendingExposure) != 1 {
		t.Fatal(m.Exposure, m.Library)
	}
	(<-posted)()
	if m := a.Model(); <-started != "two" || len(started) != 0 || len(m.PendingExposure) != 0 || m.Exposure.Origin != "two" || m.Exposure.Err != nil {
		t.Fatal(m.Exposure)
	}
}
