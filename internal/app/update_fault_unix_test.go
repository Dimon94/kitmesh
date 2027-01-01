//go:build !windows

package app

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestFaultHistoryS17(t *testing.T) {
	x := updateSample(t)
	file := filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "audit-history.json")
	type record struct {
		ID      string
		Run     string `json:"updateRunID"`
		Phase   string `json:"updateRunPhase"`
		Outcome string
		Failure string `json:"updateFailureReason"`
	}
	read := func() []record {
		var history struct{ Records []record }
		raw := updateBytes(t, file)
		if err := json.Unmarshal([]byte(raw), &history); err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{"SYNTHETIC_CREDENTIAL", "第一版", "检查资源。", "merge --ff-only", "fetch --"} {
			if strings.Contains(raw, private) {
				t.Fatal("历史泄漏", private)
			}
		}
		return history.Records
	}
	old := read()
	a := Open(x.Locations)
	a.WindowOpened()
	sel := p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}}
	review := func() p.ReviewID {
		t.Helper()
		a.ReviewUpdates(sel)
		rev := a.Model().Updates.Review
		if rev.ID == "" || len(rev.Roots) != 1 {
			t.Fatal(rev)
		}
		return rev.ID
	}
	a.CancelUpdates(review())
	a.CheckNow()
	dirty := filepath.Join(string(x.First.Root), "dirty")
	testkit.Write(t, dirty, "本地修改")
	a.ReviewUpdates(sel)
	block := a.Model().Updates.Review
	if block.ID != "" || len(block.Excluded) != 1 || block.Excluded[0].FailureReason != p.PreconditionChanged {
		t.Fatal(block)
	}
	if err := os.Remove(dirty); err != nil {
		t.Fatal(err)
	}
	a.CheckNow()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := filepath.Join(bin, "git")
	testkit.Write(t, script, `#!/bin/sh
case " $* " in *" merge "*) echo "SYNTHETIC_CREDENTIAL $*" >&2; exit 97;; esac
exec "`+real+`" "$@"
`)
	if err := os.Chmod(script, 0755); err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("PATH")
	t.Setenv("PATH", bin+":"+path)
	a.ConfirmUpdates(review())
	failed := a.Model().Updates.Results
	if len(failed) != 1 || failed[0].FailureReason != p.CommandFailure {
		t.Fatal(failed)
	}
	t.Setenv("PATH", path)
	a.CheckNow()
	a.ConfirmUpdates(review())
	success := a.Model().Updates.Results
	if len(success) != 1 || success[0].Outcome != p.UpdateSuccess {
		t.Fatal(success)
	}
	records := read()
	if len(old) != 2 || !slices.Equal(records[:len(old)], old) {
		t.Fatal(records)
	}
	var terminals []record
	starts := map[string]int{}
	for _, r := range records {
		switch r.Phase {
		case "started":
			starts[r.Run]++
		case "terminal":
			terminals = append(terminals, r)
		}
	}
	if len(terminals) != 4 || terminals[0].Outcome != "cancelled" || terminals[1].Run != block.Excluded[0].RunID || terminals[1].Outcome != "failed" || terminals[1].Failure != "precondition-changed" || terminals[2].Run != failed[0].RunID || terminals[2].Failure != "command-failure" || terminals[2].Outcome != "failed" || terminals[3].Run != success[0].RunID || terminals[3].Outcome != "success" || len(starts) != 2 || starts[success[0].RunID] != 1 || starts[failed[0].RunID] != 1 {
		t.Fatal(records)
	}
	sel.Roots = []p.CanonicalPath{x.Second.Root}
	id := review()
	before := updateBytes(t, file)
	dir := filepath.Dir(file)
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	a.ConfirmUpdates(id)
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	results := a.Model().Updates.Results
	if len(results) != 1 || results[0].Outcome != p.UpdateSuccess || results[0].HistoryErr == nil || results[0].Path != x.Second.Root || updateBytes(t, file) != before || testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD") != testkit.Git(t, x.Remote, "rev-parse", "HEAD") {
		t.Fatal(results)
	}
	reopened := Open(x.Locations)
	reopened.OpenHistory()
	seen := map[string]string{}
	for _, it := range reopened.Model().Activity.Items {
		if it.Update != nil {
			seen[it.Update.RunID] = it.Outcome
		}
	}
	if len(seen) != 4 {
		t.Fatal(seen)
	}
	for _, r := range terminals {
		if seen[r.Run] != r.Outcome {
			t.Fatal(r, seen)
		}
	}
}

func TestFaultConcurrentWritesS15(t *testing.T) {
	x := updateSample(t)
	dir := filepath.Join(x.Home, "incoming")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: incoming\ndescription: incoming\n---\n")
	queue := make(chan func(), 64)
	a := OpenWithPost(x.Locations, func(f func()) { queue <- f })
	defer a.TerminateInFlight()
	wait := func(done func() bool) {
		t.Helper()
		timeout := time.After(30 * time.Second)
		for !done() {
			select {
			case f := <-queue:
				f()
			case <-timeout:
				t.Fatal(a.Model().Updates.Phase, a.Model().Preview)
			}
		}
	}
	a.WindowOpened()
	wait(func() bool { return a.Model().Summary != nil })
	a.PreviewSource(dir)
	wait(func() bool { return !a.Model().Preview.Reading })
	preview := a.Model().Preview
	if len(preview.Candidates) != 1 {
		t.Fatal(preview)
	}
	a.SelectInstall([]p.SkillID{preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	wait(func() bool { return !a.Model().Preview.Reviewing })
	plan := a.Model().Preview.Review
	if plan == nil {
		t.Fatal(a.Model().Preview.Err)
	}
	m := a.Model()
	row := slices.IndexFunc(m.Catalog.Skills, func(k p.Skill) bool { return k.Dir == x.Original.Path })
	if row < 0 {
		t.Fatal(m.Catalog.Skills)
	}
	k := m.Catalog.Skills[row]
	change, err := a.PreviewExposure([]p.Selection{{ID: k.ID, Original: x.Original, Location: p.Location{RowID: k.RowID, Dir: k.Dir, DirectoryID: k.DirectoryID}, Host: p.Codex, Level: p.Direct}})
	if err != nil || len(change.Targets) != 1 {
		t.Fatal(change, err)
	}
	a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}})
	for _, phase := range []UpdatePhase{UpdateChecking, UpdateShown, UpdateApplying, UpdateRefreshing} {
		wait(func() bool { return a.Model().Updates.Phase == phase })
		a.ConfirmInstall(plan.ID)
		if err := a.ConfirmExposure(change); err == nil {
			t.Fatal(phase, "接受改档")
		}
		if m := a.Model(); m.Preview.Saving || m.Preview.Review != plan || len(m.PendingExposure) != 0 || m.Updates.Phase != phase {
			t.Fatal(phase, m.Preview)
		}
		if phase == UpdateShown {
			a.ConfirmUpdates(a.Model().Updates.Review.ID)
		}
	}
	wait(func() bool { return a.Model().Updates.Phase == UpdateReported })
	after := a.Model()
	if len(after.Updates.Results) != 1 || after.Updates.Results[0].Outcome != p.UpdateSuccess || len(after.Records.Managed) != 1 || !slices.Equal(after.Records.Claims, m.Records.Claims) || after.Preview.Saving || len(after.PendingExposure) != 0 {
		t.Fatal(after.Updates, after.Preview)
	}
}
