package audit_test

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func document(records ...string) string {
	return `{"schemaVersion":1,"records":[` + strings.Join(records, ",") + `]}`
}

func contents(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func items(t *testing.T, a *audit.Audit, count int) []audit.Item {
	t.Helper()
	h, err := a.History()
	if err != nil || len(h.Items) != count {
		t.Fatalf("应有 %d 项，读到 %v，%v", count, h, err)
	}
	return h.Items
}

const stamp = `"recordedAt":"2026-08-25T00:00:00Z"`

func TestS4S14MixedHistory(t *testing.T) {
	loc := testkit.New(t)
	path := historyPath(loc)
	progress := filepath.Join(filepath.Dir(path), "takeover-progress.json")
	testkit.Write(t, progress, "interrupted")
	create := strings.Replace(legacy, `"id":"legacy"`, `"id":"create","action":"source-mapping"`, 1)
	remove := strings.NewReplacer("create\"", "remove\"", "created", "deleted").Replace(create)
	check := `{"id":"check",` + stamp + `,"action":"check-run","outcome":"partial","checkRunScope":{"checkableCount":2,"succeededCount":1,"failedCount":1,"skippedCount":1,"failedPaths":["PRIVATE"]},"stdout":"PRIVATE","stderr":"PRIVATE","credentials":"PRIVATE","content":"PRIVATE","environment":"PRIVATE"}`
	take := `{"id":"take",` + stamp + `,"action":"one-click-takeover","outcome":"partial","takeoverSummary":{"toolName":"Magpie","succeededCount":3,"failedCount":1,"backupPath":"/backups/b","isUndo":false}}`
	undo := strings.NewReplacer(`"take"`, `"undo"`, "partial", "success", "false", "true").Replace(take)
	before := document(legacy, create, remove, check, take, undo)
	testkit.Write(t, path, before)
	got := items(t, audit.New(loc), 6)
	for i, id := range []string{"undo", "take", "check", "remove", "create", "legacy"} {
		if got[i].ID != id || got[i].RecordedAt.UTC().Format("2006-01-02T15:04:05Z") != "2026-08-25T00:00:00Z" {
			t.Fatalf("同秒顺序或时间错误 %v", got[i])
		}
	}
	for i, outcome := range []string{"success", "partial"} {
		if got[i].Action != "one-click-takeover" || got[i].Outcome != outcome || *got[i].Takeover != (audit.TakeoverSummary{ToolName: "Magpie", Succeeded: 3, Failed: 1, BackupPath: "/backups/b", IsUndo: i == 0}) {
			t.Fatalf("接管摘要错误 %+v", got[i])
		}
	}
	if got[2].Action != "check-run" || got[2].Outcome != "partial" || *got[2].Scope != (audit.CheckRunScope{Checkable: 2, Succeeded: 1, Failed: 1, Skipped: 1}) {
		t.Fatalf("检查摘要错误 %+v", got[2])
	}
	for i, outcome := range []string{"deleted", "created", "created"} {
		it := got[i+3]
		if it.Action != "source-mapping" || it.Outcome != outcome || it.Path != "/installation" || it.Target != (personal.SkillID{Source: "github.com/Owner/repo", RelativeDir: "skills/example"}) {
			t.Fatalf("映射错误 %+v", it)
		}
	}
	view, err := json.Marshal(got)
	if err != nil || strings.Contains(string(view), "PRIVATE") || contents(t, path) != before || contents(t, progress) != "interrupted" {
		t.Fatal("历史泄露附加字段或改写了现场", err)
	}
}

const skill = `{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"skills/example"}`
const other = `{"skillSourceKey":"github.com/Owner/repo","repositoryRelativePath":"skills/second"}`
const versions = `,"currentHeadSHA":"1111111111111111111111111111111111111111","targetSHA":"2222222222222222222222222222222222222222","behindCount":3`

func update(id, run, fields string) string {
	return fmt.Sprintf(`{"id":%q,%s,"action":"update-run","updateRunID":%q,%s}`, id, stamp, run, fields)
}

func TestS5S6S13UpdateHistory(t *testing.T) {
	loc := testkit.New(t)
	root := filepath.Join(loc.Home, "checkout")
	testkit.Write(t, filepath.Join(root, "SKILL.md"), "sample")
	testkit.Repository(t, root, "")
	head := testkit.Git(t, root, "rev-parse", "HEAD")
	target := fmt.Sprintf(`"skillIdentity":%s,"checkoutCanonicalPath":%q,"branchName":"main","upstreamRefName":"origin/main"`, skill, root)
	plan := `"updateRunPlan":{` + target + versions + `,"affectedSkills":[` + other + "," + skill + `]}`
	start := `"updateRunPhase":"started",` + plan
	terminal := `"updateRunPhase":"terminal","outcome":`
	fail := terminal + `"failed","updateFailureReason":"verification-failed",` + plan
	copyPlan := strings.NewReplacer(skill, `{"skillSourceKey":"/copies/example","repositoryRelativePath":""}`, other+",", "", fmt.Sprintf("%q", root), `"/copies/example"`, `"main"`, `"owner/repo"`, "origin/main", "skills/example/SKILL.md").Replace(plan)
	records := []string{update("one", "first", start), update("orphan", "lost", start), update("failed", "first", fail),
		update("retry", "second", start), update("cancel", "cancelled", terminal+`"cancelled",`+plan),
		update("success", "second", terminal+`"success",`+plan), update("copy", "copy", terminal+`"success",`+copyPlan)}
	reasons := []string{"lock-busy", "identity-changed", "fetch-failure", "precondition-changed", "tip-changed", "ff-rejected", "command-failure", "verification-failed", "interrupted-unknown"}
	for _, code := range reasons {
		records = append(records, update(code, code, terminal+`"failed","updateFailureReason":"`+code+`","updateRunTarget":{`+strings.Replace(target, "Owner/repo", "Another/repo", 1)+`}`))
	}
	before := document(records...)
	path := historyPath(loc)
	testkit.Write(t, path, before)
	got := items(t, audit.New(loc), 14)
	for i, word := range []string{"进程", "扫描", "网络", "检出", "更新", "分叉", "仓库", "工作树", "扫描"} {
		it := got[8-i]
		u := it.Update
		if it.ID != reasons[i] || it.Outcome != "failed" || it.Target.Source != "github.com/Another/repo" || it.Target.RelativeDir != "skills/example" || string(u.Checkout) != root || u.Plan != nil || u.FailureReason != reasons[i] || u.Reason == "" || !strings.Contains(u.Recovery, word) {
			t.Fatalf("仅目标失败 %s %+v", reasons[i], u)
		}
	}
	cp := got[9]
	if cp.Target != (personal.SkillID{Source: "/copies/example"}) || cp.Update.Checkout != "/copies/example" || cp.Update.Branch != "owner/repo" || cp.Update.Upstream != "skills/example/SKILL.md" || !reflect.DeepEqual(cp.Update.Plan.AffectedSkills, []personal.SkillID{cp.Target}) {
		t.Fatalf("受管副本语义错误 %+v", cp.Update)
	}
	for i, outcome := range []string{"success", "cancelled", "failed", "interrupted-unknown"} {
		it := got[10+i]
		u := it.Update
		p := u.Plan
		if it.ID != []string{"success", "cancel", "failed", "orphan"}[i] || it.Action != "update-run" || it.Outcome != outcome || u.RunID != []string{"second", "cancelled", "first", "lost"}[i] || u.FailureReason != []string{"", "", "verification-failed", "interrupted-unknown"}[i] ||
			string(u.Checkout) != root || u.Branch != "main" || u.Upstream != "origin/main" || p.CurrentHeadSHA != strings.Repeat("1", 40) || p.TargetSHA != strings.Repeat("2", 40) || p.BehindCount != 3 ||
			it.Target != (personal.SkillID{Source: "github.com/Owner/repo", RelativeDir: "skills/example"}) || !reflect.DeepEqual(p.AffectedSkills, []personal.SkillID{{Source: it.Target.Source, RelativeDir: "skills/second"}, it.Target}) {
			t.Fatalf("运行记录串位 %+v %+v", it, u)
		}
	}
	if got[13].Update.Reason != "结果未知（已中断）" {
		t.Fatal("孤立开始没有说明中断")
	}
	testkit.Git(t, root, "commit", "--allow-empty", "-qm", "新版本")
	now := testkit.Git(t, root, "rev-parse", "HEAD")
	if head == now || !reflect.DeepEqual(items(t, audit.New(loc), 14), got) || contents(t, path) != before || testkit.Git(t, root, "rev-parse", "HEAD") != now {
		t.Fatal("历史与当前 Git 相互影响")
	}
}

func TestS12AppendReadback(t *testing.T) {
	loc := testkit.New(t)
	a := audit.New(loc)
	event := audit.MappingEvent{Path: "/copy", Target: personal.SkillID{Source: "github.com/Owner/repo"}}
	for _, outcome := range []audit.MappingOutcome{audit.MappingCreated, audit.MappingDeleted} {
		event.Outcome = outcome
		if err := a.RecordMapping(event); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.RecordCheckRun(personal.Summary{Outcome: personal.RunPartial, Succeeded: 1, Failed: 1, Skipped: 1}); err != nil {
		t.Fatal(err)
	}
	got := items(t, audit.New(loc), 3)
	if got[0].Outcome != "partial" || got[0].Scope.Failed != 1 || got[1].Outcome != "deleted" || got[2].Outcome != "created" || got[1].Target != event.Target || got[2].Target != event.Target || len(readHistory(t, historyPath(loc))) != 3 {
		t.Fatal(got)
	}
}

func TestS7HistoryUnavailable(t *testing.T) {
	loc := testkit.New(t)
	a := audit.New(loc)
	path := historyPath(loc)
	items(t, a, 0)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("缺文件时不新建", err)
	}
	reg := filepath.Join(filepath.Dir(path), "registry.json")
	testkit.Write(t, reg, "unchanged")
	for _, bad := range []string{
		"PRIVATE",
		document(legacy, legacy),
		document(strings.Replace(legacy, `"repositoryRelativePath":"skills/example"`, `"ignored":true`, 1)),
		document(strings.Replace(legacy, "github.com", "https://PRIVATE@github.com", 1)),
		document(update("f", "run", `"updateRunPhase":"terminal","outcome":"failed","updateFailureReason":"PRIVATE","updateRunTarget":{"skillIdentity":`+skill+`,"checkoutCanonicalPath":"/c","branchName":"a","upstreamRefName":"b"}`)),
		document(`{"id":"check",` + stamp + `,"action":"check-run","outcome":"partial","checkRunScope":{"checkableCount":1,"succeededCount":1,"failedCount":1,"skippedCount":0}}`)} {
		testkit.Write(t, path, bad)
		if err := a.RecordCheckRun(personal.Summary{Outcome: personal.RunComplete}); err == nil || contents(t, path) != bad {
			t.Fatal("损坏历史被追加覆盖", err)
		}
		h, err := a.History()
		if err == nil || !strings.Contains(err.Error(), "历史不可用") || strings.Contains(err.Error(), "PRIVATE") || len(h.Items) != 0 {
			t.Fatal("坏件被误读或泄露", err)
		}
		files, err := filepath.Glob(filepath.Join(filepath.Dir(path), "audit-history.corrupt-*.json"))
		if err != nil || len(files) != 1 {
			t.Fatal("缺少隔离原件", files, err)
		}
		if contents(t, files[0]) != bad {
			t.Fatal("坏件字节丢失")
		}
		if err := os.Remove(files[0]); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.RecordCheckRun(personal.Summary{Outcome: personal.RunComplete}); err != nil {
		t.Fatal(err)
	}
	items(t, a, 1)
	if contents(t, reg) != "unchanged" {
		t.Fatal("登记变化")
	}
}

func TestS7DanglingHistoryLink(t *testing.T) {
	loc := testkit.New(t)
	a := audit.New(loc)
	path := historyPath(loc)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join("unmounted", "history.json")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if h, err := a.History(); err == nil || !strings.Contains(err.Error(), "历史不可用") || len(h.Items) != 0 {
		t.Errorf("失联链接应返回历史不可用，读到 %v，%v", h, err)
	}
	event := audit.MappingEvent{Outcome: audit.MappingCreated, Path: "/copy", Target: personal.SkillID{Source: "github.com/Owner/repo"}}
	if err := a.RecordMapping(event); err == nil || !strings.Contains(err.Error(), "操作记录未保存") {
		t.Errorf("失联链接应拒绝追加，读到 %v", err)
	}
	if err := a.ClearHistory(); err == nil || !strings.Contains(err.Error(), "未能确认清空操作记录") || !strings.Contains(err.Error(), path) {
		t.Errorf("失联链接应拒绝清空并报告位置 %s，读到 %v", path, err)
	}
	if got, err := os.Readlink(path); err != nil || got != target {
		t.Errorf("历史链接应保留 %q，读到 %q，%v", target, got, err)
	}
	if _, err := os.Lstat(filepath.Join(dir, target)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("失联目标应保持缺失，读到 %v", err)
	}
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestS7S8DeniedHistory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("目录拒写使用 POSIX 权限")
	}
	loc := testkit.New(t)
	a := audit.New(loc)
	path := historyPath(loc)
	dir := filepath.Dir(path)
	reg := filepath.Join(dir, "registry.json")
	testkit.Write(t, reg, "committed")
	testkit.Write(t, path, document(legacy))
	chmod(t, dir, 0o500)
	t.Cleanup(func() { chmod(t, dir, 0o700) })
	if err := a.ClearHistory(); err == nil || contents(t, path) != document(legacy) {
		t.Fatal("拒写时丢失历史", err)
	}
	if err := a.RecordCheckRun(personal.Summary{Outcome: personal.RunComplete}); err == nil || contents(t, reg) != "committed" {
		t.Fatal("拒写时改变登记", err)
	}
	items(t, a, 1)
	chmod(t, path, 0)
	if _, err := a.History(); err == nil || !strings.Contains(err.Error(), "历史不可用") {
		t.Fatal("不可读时误报空历史", err)
	}
	chmod(t, path, 0o600)
	if contents(t, path) != document(legacy) {
		t.Fatal("隔离失败丢失原件")
	}
	chmod(t, dir, 0o700)
	chmod(t, path, 0)
	if _, err := a.History(); err == nil {
		t.Fatal("不可读文件隔离后仍须报错")
	}
	files, err := filepath.Glob(filepath.Join(dir, "audit-history.corrupt-*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal("不可读原件未隔离", files, err)
	}
	chmod(t, files[0], 0o600)
	if contents(t, files[0]) != document(legacy) {
		t.Fatal("不可读原件变化")
	}
}

func TestS8ClearOnlyHistory(t *testing.T) {
	loc := testkit.New(t)
	path := historyPath(loc)
	dir := filepath.Dir(path)
	preserved := []string{
		filepath.Join(dir, "registry.json"), filepath.Join(dir, "takeover-progress.json"),
		filepath.Join(dir, "audit-history.corrupt-old.json"), filepath.Join(dir, "index.json"),
		filepath.Join(loc.Home, "skills", "SKILL.md"), filepath.Join(loc.Home, ".codex", "config.toml"),
		filepath.Join(loc.Home, "backup", "original"),
	}
	for _, p := range preserved {
		testkit.Write(t, p, "before")
	}
	testkit.Write(t, path, document(legacy))
	a := audit.New(loc)
	if err := a.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	items(t, audit.New(loc), 0)
	if contents(t, path) != document() {
		t.Fatal("清空必须写入 v1 空集合")
	}
	for _, p := range preserved {
		if contents(t, p) != "before" {
			t.Fatal("误改", p)
		}
	}
}
