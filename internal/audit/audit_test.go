package audit_test

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

const legacy = `{"id":"legacy","recordedAt":"2026-08-25T00:00:00Z","outcome":"created","installationCanonicalPath":"/installation","target":{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"skills/example"}}`

func historyPath(loc personal.Locations) string {
	return filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "audit-history.json")
}

func readHistory(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version int              `json:"schemaVersion"`
		Records []map[string]any `json:"records"`
	}
	if err := json.Unmarshal(data, &doc, json.RejectUnknownMembers(true)); err != nil || doc.Version != 1 {
		t.Fatalf("历史格式错误 %s (%v)", data, err)
	}
	return doc.Records
}

func TestRecordCheckRun(t *testing.T) {
	loc := testkit.New(t)
	path := historyPath(loc)
	testkit.Write(t, path, `{"schemaVersion":1,"records":[`+legacy+`]}`)
	previous := readHistory(t, path)
	ids := map[string]bool{"legacy": true}
	for _, tc := range []struct {
		summary    personal.Summary
		outcome    string
		ok, failed float64
	}{
		{personal.Summary{Outcome: personal.RunPartial, Succeeded: 1, Failed: 1, Skipped: 1}, "partial", 1, 1},
		{personal.Summary{Outcome: personal.RunFailed, Failed: 2, Skipped: 1}, "failed", 0, 2},
		{personal.Summary{Outcome: personal.RunComplete, Succeeded: 2, Skipped: 1}, "complete", 2, 0},
	} {
		start := time.Now().Truncate(time.Second)
		var record personal.RecordCheckRun = audit.New(loc).RecordCheckRun
		if err := record(tc.summary); err != nil {
			t.Fatal(err)
		}
		records := readHistory(t, path)
		if len(records) != len(previous)+1 || !reflect.DeepEqual(records[:len(previous)], previous) {
			t.Fatalf("应保留旧记录并只追加一条，读到 %v", records)
		}
		last := records[len(previous)]
		id, _ := last["id"].(string)
		stamp, _ := last["recordedAt"].(string)
		when, err := time.Parse(time.RFC3339, stamp)
		if id == "" || ids[id] || err != nil || when.Before(start) || when.After(time.Now()) {
			t.Fatalf("记录标识或时间错误 %v", last)
		}
		ids[id] = true
		want := map[string]any{
			"id": id, "recordedAt": stamp, "action": "check-run", "outcome": tc.outcome,
			"checkRunScope": map[string]any{"checkableCount": 2.0, "succeededCount": tc.ok, "failedCount": tc.failed, "skippedCount": 1.0},
		}
		if !reflect.DeepEqual(last, want) {
			t.Fatalf("读到 %v，预期 %v", last, want)
		}
		t.Logf("读回 %d 条，首条 %s，末条 %v", len(records), records[0]["id"], last)
		previous = records
	}
}

func TestHistoryRetention(t *testing.T) {
	loc := testkit.New(t)
	path := historyPath(loc)
	var records []string
	for i := range 200 {
		records = append(records, strings.Replace(legacy, "legacy", fmt.Sprint(i), 1))
	}
	testkit.Write(t, path, `{"schemaVersion":1,"records":[`+strings.Join(records, ",")+`]}`)
	if err := audit.New(loc).RecordCheckRun(personal.Summary{Outcome: personal.RunComplete, Succeeded: 1}); err != nil {
		t.Fatal(err)
	}
	got := readHistory(t, path)
	if len(got) != 200 || got[0]["id"] != "1" || got[198]["id"] != "199" || got[199]["action"] != "check-run" {
		t.Fatal("应按追加顺序仅保留最近 200 条")
	}
}

func TestHistoryUnavailable(t *testing.T) {
	loc := testkit.New(t)
	path := historyPath(loc)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	err := audit.New(loc).RecordCheckRun(personal.Summary{Outcome: personal.RunFailed, Failed: 1})
	if err == nil || !strings.Contains(err.Error(), "历史不可用") {
		t.Fatalf("历史路径被目录占用，应返回历史错误，读到 %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "registry.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("历史拒写不应创建登记，读到 %v", err)
	}
	t.Log(err)
}

func TestFirstTerminalCreatesHistory(t *testing.T) {
	loc := testkit.New(t)
	writer := audit.New(loc)
	if err := writer.RecordCheckRun(personal.Summary{}); err == nil {
		t.Fatal("空摘要没有终态")
	}
	if err := writer.RecordCheckRun(personal.Summary{Outcome: personal.RunComplete, Skipped: 1}); err != nil {
		t.Fatal(err)
	}
	records := readHistory(t, historyPath(loc))
	if len(records) != 1 || records[0]["outcome"] != "complete" {
		t.Fatalf("首次终态前不应有记录，读到 %v", records)
	}
}
