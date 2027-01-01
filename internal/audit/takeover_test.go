package audit_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestRecordTakeoverS4(t *testing.T) {
	loc := testkit.New(t)
	backupDir := filepath.Join(loc.Home, "backups", "magpie-s4")
	testkit.Write(t, filepath.Join(backupDir, "alpha", "SKILL.md"), "alpha")
	a := audit.New(loc)
	var record p.RecordOneClickTakeover[audit.TakeoverOutcome] = a.RecordOneClickTakeover
	path := historyPath(loc)

	takeover := p.TakeoverSummary{
		ToolName:       "Magpie",
		SucceededCount: 2,
		FailedCount:    0,
		BackupPath:     backupDir,
		IsUndo:         false,
	}
	start := time.Now().Truncate(time.Second)
	if err := record(takeover, audit.TakeoverComplete); err != nil {
		t.Fatal(err)
	}
	afterTakeover := readHistory(t, path)
	first := appendedRecord(t, afterTakeover, []map[string]any{}, start)
	wantFirst := map[string]any{
		"id": first["id"], "recordedAt": first["recordedAt"],
		"action": "one-click-takeover", "outcome": "complete",
		"takeoverSummary": map[string]any{
			"toolName": "Magpie", "succeededCount": 2.0, "failedCount": 0.0,
			"backupPath": backupDir, "isUndo": false,
		},
	}
	if !reflect.DeepEqual(first, wantFirst) {
		t.Fatalf("交接记录格式不符 %v，预期 %v", first, wantFirst)
	}

	undo := p.TakeoverSummary{
		ToolName:       "Magpie",
		SucceededCount: 2,
		FailedCount:    0,
		BackupPath:     backupDir,
		IsUndo:         true,
	}
	start = time.Now().Truncate(time.Second)
	if err := record(undo, audit.TakeoverSuccess); err != nil {
		t.Fatal(err)
	}
	afterUndo := readHistory(t, path)
	second := appendedRecord(t, afterUndo, afterTakeover, start)
	wantSecond := map[string]any{
		"id": second["id"], "recordedAt": second["recordedAt"],
		"action": "one-click-takeover", "outcome": "success",
		"takeoverSummary": map[string]any{
			"toolName": "Magpie", "succeededCount": 2.0, "failedCount": 0.0,
			"backupPath": backupDir, "isUndo": true,
		},
	}
	if !reflect.DeepEqual(second, wantSecond) {
		t.Fatalf("撤销记录格式不符 %v，预期 %v", second, wantSecond)
	}

	got := items(t, audit.New(loc), 2)
	if got[0].Action != "one-click-takeover" || got[0].Outcome != "success" ||
		*got[0].Takeover != (audit.TakeoverSummary{ToolName: "Magpie", Succeeded: 2, Failed: 0, BackupPath: backupDir, IsUndo: true}) {
		t.Fatalf("撤销读回错误 %+v", got[0])
	}
	if got[1].Action != "one-click-takeover" || got[1].Outcome != "complete" ||
		*got[1].Takeover != (audit.TakeoverSummary{ToolName: "Magpie", Succeeded: 2, Failed: 0, BackupPath: backupDir, IsUndo: false}) {
		t.Fatalf("交接读回错误 %+v", got[1])
	}
	if info, err := os.Stat(got[0].Takeover.BackupPath); err != nil || !info.IsDir() {
		t.Fatalf("备份目录与实际位置不符 %v", err)
	}
}

func TestRecordTakeoverS8(t *testing.T) {
	loc := testkit.New(t)
	backupPartial := filepath.Join(loc.Home, "backups", "magpie-s8-partial")
	backupFailed := filepath.Join(loc.Home, "backups", "magpie-s8-failed")
	a := audit.New(loc)
	path := historyPath(loc)

	if err := a.RecordOneClickTakeover(p.TakeoverSummary{
		ToolName:       "Magpie",
		SucceededCount: 4,
		FailedCount:    1,
		BackupPath:     backupPartial,
		IsUndo:         false,
	}, audit.TakeoverPartial); err != nil {
		t.Fatal(err)
	}
	got := items(t, audit.New(loc), 1)
	if got[0].Action != "one-click-takeover" || got[0].Outcome != "partial" ||
		*got[0].Takeover != (audit.TakeoverSummary{ToolName: "Magpie", Succeeded: 4, Failed: 1, BackupPath: backupPartial, IsUndo: false}) {
		t.Fatalf("四成一败读回错误 %+v", got[0])
	}

	if err := a.RecordOneClickTakeover(p.TakeoverSummary{
		ToolName:       "Magpie",
		SucceededCount: 0,
		FailedCount:    2,
		BackupPath:     backupFailed,
		IsUndo:         false,
	}, audit.TakeoverFailed); err != nil {
		t.Fatal(err)
	}
	got = items(t, audit.New(loc), 2)
	if got[0].Outcome != "failed" ||
		*got[0].Takeover != (audit.TakeoverSummary{ToolName: "Magpie", Succeeded: 0, Failed: 2, BackupPath: backupFailed, IsUndo: false}) {
		t.Fatalf("全失败读回错误 %+v", got[0])
	}
	if got[1].Outcome != "partial" || got[1].Takeover.Succeeded != 4 || got[1].Takeover.Failed != 1 {
		t.Fatalf("前序部分成功记录被改写 %+v", got[1])
	}

	before := contents(t, path)
	for _, tc := range []struct {
		summary p.TakeoverSummary
		outcome audit.TakeoverOutcome
	}{
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 4, FailedCount: 1, BackupPath: backupPartial}, audit.TakeoverComplete},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 0, FailedCount: 1, BackupPath: backupPartial}, audit.TakeoverPartial},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 4, FailedCount: 0, BackupPath: backupPartial}, audit.TakeoverPartial},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 1, FailedCount: 1, BackupPath: backupPartial}, audit.TakeoverFailed},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 0, FailedCount: 0, BackupPath: backupPartial}, audit.TakeoverFailed},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 4, FailedCount: 0, BackupPath: backupPartial}, audit.TakeoverSuccess},
		{p.TakeoverSummary{ToolName: "   ", SucceededCount: 1, FailedCount: 0, BackupPath: backupPartial}, audit.TakeoverComplete},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: -1, FailedCount: 0, BackupPath: backupPartial}, audit.TakeoverComplete},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 1, FailedCount: -1, BackupPath: backupPartial}, audit.TakeoverPartial},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 1, FailedCount: 0, BackupPath: "relative/backup"}, audit.TakeoverComplete},
		{p.TakeoverSummary{ToolName: "Magpie", SucceededCount: 1, FailedCount: 0, BackupPath: "/backups/../dirty"}, audit.TakeoverComplete},
	} {
		if err := a.RecordOneClickTakeover(tc.summary, tc.outcome); err == nil || contents(t, path) != before {
			t.Fatalf("无效接管摘要被写入 %+v %q (%v)", tc.summary, tc.outcome, err)
		}
	}
}

func TestRecordTakeoverS11(t *testing.T) {
	loc := testkit.New(t)
	backupDir := filepath.Join(loc.Home, "backups", "magpie-s11")
	path := historyPath(loc)
	journal := filepath.Join(filepath.Dir(path), "magpie-takeover-journal.json")
	testkit.Write(t, journal, `{"status":"undoing"}`)

	a := audit.New(loc)
	if err := a.RecordOneClickTakeover(p.TakeoverSummary{
		ToolName:       "Magpie",
		SucceededCount: 2,
		FailedCount:    0,
		BackupPath:     backupDir,
		IsUndo:         false,
	}, audit.TakeoverComplete); err != nil {
		t.Fatal(err)
	}
	before := contents(t, path)

	for _, outcome := range []audit.TakeoverOutcome{audit.TakeoverFailed, audit.TakeoverPartial, audit.TakeoverComplete, ""} {
		err := a.RecordOneClickTakeover(p.TakeoverSummary{
			ToolName:       "Magpie",
			SucceededCount: 1,
			FailedCount:    1,
			BackupPath:     backupDir,
			IsUndo:         true,
		}, outcome)
		if err == nil || contents(t, path) != before {
			t.Fatalf("未核实撤销结果 %q 不应写入历史 (%v)", outcome, err)
		}
	}

	reopened := items(t, audit.New(loc), 1)
	if reopened[0].Outcome != "complete" || reopened[0].Takeover.IsUndo || contents(t, journal) != `{"status":"undoing"}` {
		t.Fatalf("撤销失败后重开不应出现成功摘要或改写进度 %+v", reopened)
	}

	if err := audit.New(loc).RecordOneClickTakeover(p.TakeoverSummary{
		ToolName:       "Magpie",
		SucceededCount: 2,
		FailedCount:    0,
		BackupPath:     backupDir,
		IsUndo:         true,
	}, audit.TakeoverSuccess); err != nil {
		t.Fatal(err)
	}

	got := items(t, audit.New(loc), 2)
	if got[0].Outcome != "success" || !got[0].Takeover.IsUndo || got[0].Takeover.Succeeded != 2 || got[0].Takeover.BackupPath != backupDir {
		t.Fatalf("撤销完成后应只追加一条成功摘要 %+v", got[0])
	}
	if got[1].Outcome != "complete" || got[1].Takeover.IsUndo || got[1].Takeover.Succeeded != 2 {
		t.Fatalf("旧接管记录不可读 %+v", got[1])
	}
}

func TestRecordTakeoverS15(t *testing.T) {
	loc := testkit.New(t)
	path := historyPath(loc)
	dir := filepath.Dir(path)
	journal := filepath.Join(dir, "magpie-takeover-journal.json")
	reg := filepath.Join(dir, "registry.json")
	testkit.Write(t, journal, `{"status":"running"}`)
	testkit.Write(t, reg, "committed")

	oldTake := `{"id":"old-take",` + stamp + `,"action":"one-click-takeover","outcome":"partial","takeoverSummary":{"toolName":"Magpie","succeededCount":3,"failedCount":1,"backupPath":"/backups/old","isUndo":false}}`
	oldUndo := strings.NewReplacer(`"old-take"`, `"old-undo"`, "partial", "success", "false", "true").Replace(oldTake)
	records := make([]string, 0, 199)
	for i := range 197 {
		records = append(records, strings.Replace(legacy, "legacy", fmt.Sprint(i), 1))
	}
	records = append(records, oldTake, oldUndo)
	testkit.Write(t, path, document(records...))

	a := audit.New(loc)
	backupDir := filepath.Join(loc.Home, "backups", "magpie-s15")
	if err := a.RecordOneClickTakeover(p.TakeoverSummary{
		ToolName:       "Magpie",
		SucceededCount: 2,
		FailedCount:    0,
		BackupPath:     backupDir,
		IsUndo:         false,
	}, audit.TakeoverComplete); err != nil {
		t.Fatal(err)
	}
	if err := a.RecordOneClickTakeover(p.TakeoverSummary{
		ToolName:       "Magpie",
		SucceededCount: 2,
		FailedCount:    0,
		BackupPath:     backupDir,
		IsUndo:         true,
	}, audit.TakeoverSuccess); err != nil {
		t.Fatal(err)
	}

	raw := readHistory(t, path)
	if len(raw) != 200 || raw[0]["id"] != "1" {
		t.Fatalf("应仅保留最近 200 条并淘汰最旧记录，读到 %d 条，首条 %v", len(raw), raw[0]["id"])
	}
	beforeRead := contents(t, path)
	got := items(t, audit.New(loc), 200)
	if got[0].Outcome != "success" || !got[0].Takeover.IsUndo || got[0].Takeover.BackupPath != backupDir ||
		got[1].Outcome != "complete" || got[1].Takeover.IsUndo || got[1].Takeover.BackupPath != backupDir ||
		got[2].ID != "old-undo" || got[2].Outcome != "success" || !got[2].Takeover.IsUndo ||
		got[3].ID != "old-take" || got[3].Outcome != "partial" || got[3].Takeover.IsUndo {
		t.Fatalf("同秒旧历史与新接管撤销顺序或字段错误 %+v", got[:4])
	}
	if contents(t, path) != beforeRead || contents(t, journal) != `{"status":"running"}` || contents(t, reg) != "committed" {
		t.Fatal("读取历史改写了历史文件、进度或登记")
	}

	if runtime.GOOS == "windows" {
		return
	}
	chmod(t, dir, 0o500)
	t.Cleanup(func() { chmod(t, dir, 0o700) })
	for _, tc := range []struct {
		isUndo  bool
		outcome audit.TakeoverOutcome
	}{
		{false, audit.TakeoverComplete},
		{true, audit.TakeoverSuccess},
	} {
		err := a.RecordOneClickTakeover(p.TakeoverSummary{
			ToolName:       "Magpie",
			SucceededCount: 1,
			FailedCount:    0,
			BackupPath:     backupDir,
			IsUndo:         tc.isUndo,
		}, tc.outcome)
		if err == nil || !strings.Contains(err.Error(), "操作记录未保存") || !strings.Contains(err.Error(), path) {
			t.Fatalf("历史不可写应返回独立错误并带路径 %s，读到 %v", path, err)
		}
		if contents(t, path) != beforeRead || contents(t, journal) != `{"status":"running"}` || contents(t, reg) != "committed" {
			t.Fatal("历史不可写时改变了历史、进度或登记")
		}
	}
	if after := items(t, audit.New(loc), 200); after[0].ID != got[0].ID || after[1].ID != got[1].ID {
		t.Fatalf("历史不可写后既有历史损坏 %+v", after[:2])
	}
}
