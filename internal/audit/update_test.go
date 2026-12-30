package audit_test

import (
	"fmt"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func eventFor(loc p.Locations, root, run string) p.UpdateEvent {
	id := p.SkillID{Source: "github.com/Owner/repo", RelativeDir: "skills/example"}
	return p.UpdateEvent{RunID: run, Phase: p.UpdateTerminal, Outcome: p.UpdateSuccess, Target: id,
		Checkout: p.CanonicalPath(filepath.Join(loc.Home, root)), Branch: "main", Upstream: "origin/main",
		Plan: &p.UpdatePlan{CurrentHeadSHA: strings.Repeat("1", 40), TargetSHA: strings.Repeat("2", 40), BehindCount: 3,
			AffectedSkills: []p.SkillID{{Source: id.Source, RelativeDir: "skills/second"}, id}}}
}

func recordUpdate(t *testing.T, a *audit.Audit, e p.UpdateEvent) {
	t.Helper()
	if err := a.RecordUpdate(e); err != nil {
		t.Fatal(e, err)
	}
}

func TestRecordUpdateS3S16(t *testing.T) {
	loc := testkit.New(t)
	a := audit.New(loc)
	blocked := eventFor(loc, "A", "blocked")
	blocked.Plan, blocked.Outcome, blocked.FailureReason = nil, p.UpdateFailed, p.FetchFailure
	recordUpdate(t, a, blocked)
	cancel := eventFor(loc, "B", "cancel")
	cancel.Outcome = p.UpdateCancelled
	recordUpdate(t, a, cancel)
	orphan := eventFor(loc, "A", "lost")
	orphan.Phase, orphan.Outcome = p.UpdateStarted, ""
	recordUpdate(t, a, orphan)
	path := historyPath(loc)
	raw := readHistory(t, path)
	if len(raw) != 3 || raw[0]["updateRunTarget"] == nil || raw[0]["updateRunPlan"] != nil || raw[1]["updateRunPlan"] == nil || raw[2]["outcome"] != nil {
		t.Fatal(raw)
	}
	before := contents(t, path)
	got := items(t, audit.New(loc), 3)
	if got[0].Outcome != "interrupted-unknown" || got[0].Update.RunID != "lost" || got[1].Outcome != "cancelled" || got[1].Update.Plan == nil || got[2].Outcome != "failed" || got[2].Update.FailureReason != "fetch-failure" || contents(t, path) != before {
		t.Fatal(got)
	}
	for _, bad := range []p.UpdateEvent{{}, {RunID: "bad", Phase: p.UpdateTerminal, Outcome: p.UpdateSuccess, Checkout: cancel.Checkout, Target: cancel.Target, Branch: "main", Upstream: "origin/main"}} {
		if a.RecordUpdate(bad) == nil || contents(t, path) != before {
			t.Fatal("无效事件写入", bad)
		}
	}
}

func TestRecordUpdateS5S7S13(t *testing.T) {
	loc := testkit.New(t)
	a := audit.New(loc)
	var events []p.UpdateEvent
	for i, reason := range []p.UpdateFailure{"", p.LockBusy, p.PreconditionChanged, p.TipChanged, p.FFRejected, "", "", p.FetchFailure, p.CommandFailure, p.UpdateVerificationFailed, p.IdentityChanged, p.InterruptedUnknown} {
		root := fmt.Sprintf("root-%d", i)
		if i == 6 {
			root = "root-1"
		}
		e := eventFor(loc, root, fmt.Sprint(i))
		e.Plan.BehindCount = i + 1
		e.Phase, e.Outcome = p.UpdateStarted, ""
		recordUpdate(t, a, e)
		e.Phase, e.Outcome = p.UpdateTerminal, p.UpdateSuccess
		if reason != "" {
			e.Outcome, e.FailureReason = p.UpdateFailed, reason
		}
		recordUpdate(t, a, e)
		events = append(events, e)
	}
	raw := readHistory(t, historyPath(loc))
	if len(raw) != 2*len(events) {
		t.Fatal(len(raw))
	}
	got := items(t, audit.New(loc), len(events))
	for i, e := range events {
		item := got[len(events)-1-i]
		u := item.Update
		if raw[2*i]["updateRunPhase"] != "started" || raw[2*i]["updateRunID"] != e.RunID || raw[2*i+1]["updateRunPhase"] != "terminal" || raw[2*i+1]["updateRunID"] != e.RunID || item.Target != e.Target || item.Outcome != string(e.Outcome) || u.RunID != e.RunID || u.Checkout != e.Checkout || u.Branch != e.Branch || u.Upstream != e.Upstream || u.FailureReason != string(e.FailureReason) || !reflect.DeepEqual(u.Plan, (*audit.Plan)(e.Plan)) {
			t.Fatalf("第 %d 项串位 %+v", i, u)
		}
	}
	bad := events[1]
	bad.FailureReason = "PRIVATE command output"
	if a.RecordUpdate(bad) == nil || strings.Contains(contents(t, historyPath(loc)), "PRIVATE") {
		t.Fatal("命令输出不能作为失败码")
	}
}

func TestRecordUpdateS17(t *testing.T) {
	loc := testkit.New(t)
	path := historyPath(loc)
	var records []string
	for i := range 199 {
		records = append(records, strings.Replace(legacy, "legacy", fmt.Sprint(i), 1))
	}
	testkit.Write(t, path, document(records...))
	a := audit.New(loc)
	if err := a.RecordCheckRun(p.Summary{Outcome: p.RunComplete, Succeeded: 1}); err != nil {
		t.Fatal(err)
	}
	e := eventFor(loc, "probe", "copy")
	e.Target = p.SkillID{Source: p.SourceKey(e.Checkout)}
	e.Branch, e.Upstream = "Owner/repo", "probe/SKILL.md"
	e.Plan.AffectedSkills = []p.SkillID{e.Target}
	recordUpdate(t, a, e)
	raw := readHistory(t, path)
	got := items(t, audit.New(loc), 200)
	u := got[0].Update
	if len(raw) != 200 || raw[0]["id"] != "1" || got[1].Action != "check-run" || got[2].Action != "source-mapping" || got[0].Target != e.Target || u.Checkout != e.Checkout || u.Branch != e.Branch || u.Upstream != e.Upstream || !reflect.DeepEqual(u.Plan, (*audit.Plan)(e.Plan)) {
		t.Fatal(u)
	}
}

func TestRecordUpdateDeniedS17(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("目录拒写使用 POSIX 权限")
	}
	loc := testkit.New(t)
	path := historyPath(loc)
	dir := filepath.Dir(path)
	reg := filepath.Join(dir, "registry.json")
	testkit.Write(t, reg, "committed")
	a := audit.New(loc)
	recordUpdate(t, a, eventFor(loc, "A", "first"))
	before := contents(t, path)
	second := eventFor(loc, "B", "second")
	file := filepath.Join(string(second.Checkout), "SKILL.md")
	testkit.Write(t, file, "已更新")
	chmod(t, dir, 0500)
	t.Cleanup(func() { chmod(t, dir, 0700) })
	if err := a.RecordUpdate(second); err == nil || !strings.Contains(err.Error(), "历史") || contents(t, path) != before || contents(t, reg) != "committed" || contents(t, file) != "已更新" {
		t.Fatal(err)
	}
	if got := items(t, audit.New(loc), 1)[0]; got.Outcome != "success" || got.Update.RunID != "first" {
		t.Fatal(got)
	}
}

func TestRecordUpdateNoopS7(t *testing.T) {
	loc := testkit.New(t)
	a := audit.New(loc)
	normal := eventFor(loc, "A", "changed")
	recordUpdate(t, a, normal)
	latest := eventFor(loc, "B", "current")
	latest.Noop = true
	recordUpdate(t, a, latest)
	raw := readHistory(t, historyPath(loc))
	if _, exists := raw[0]["updateRunNoop"]; exists || raw[1]["updateRunNoop"] != true {
		t.Fatal(raw)
	}
	latest.Outcome = p.UpdateCancelled
	if a.RecordUpdate(latest) == nil {
		t.Fatal("取消不能附注已最新")
	}
	got := items(t, audit.New(loc), 2)
	if got[0].Outcome != "success" || !got[0].Update.Noop || got[1].Outcome != "success" || got[1].Update.Noop {
		t.Fatal(got)
	}
}
