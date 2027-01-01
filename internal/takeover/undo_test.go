package takeover_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestUndoS6AfterSourceSwitch(t *testing.T) {
	t.Run("有登记增量", func(t *testing.T) { undoAfterSourceSwitch(t, false) })
	t.Run("旧 Go 批次", func(t *testing.T) { undoAfterSourceSwitch(t, true) })
}

func undoAfterSourceSwitch(t *testing.T, prior bool) {
	t.Helper()
	x, batch := choiceBatch(t)
	if prior {
		var legacy map[string]json.RawMessage
		ok(t, json.Unmarshal(bytesAt(t, x.Journal), &legacy))
		delete(legacy, "undoRegistrations")
		raw, err := json.Marshal(legacy)
		ok(t, err)
		testkit.Write(t, x.Journal, string(raw))
	}
	first, second := named(t, batch, "sample"), named(t, batch, "sample-other")
	_, err := reopened(x).SelectSource("sample", first.RelocatedSourcePath)
	ok(t, err)
	undone, err := reopened(x).Undo(batch.BatchID)
	ok(t, err)
	if undone.Status != p.BatchUndone || named(t, undone, first.SkillName).Phase != p.PhaseUndone ||
		named(t, undone, second.SkillName).Phase != p.PhaseUndone {
		t.Fatal(undone)
	}
	assertOriginal(t, first, x.Target)
	assertOriginal(t, second, filepath.Join(x.Locations.Home, ".claude", "skills", "sample-other"))
	absent(t, filepath.Join(x.Locations.Home, ".claude", "skills", "sample"))
	for path, text := range map[string]string{x.Target: "first", filepath.Join(x.Locations.Home, ".claude", "skills", "sample-other"): "second"} {
		if string(bytesAt(t, filepath.Join(path, "resource.txt"))) != text {
			t.Fatal(path)
		}
	}
	reg, err := registry.New(x.Locations).Load()
	ok(t, err)
	if len(reg.Managed)+len(reg.Claims)+len(reg.Originals) != 0 {
		t.Fatalf("切源前后的登记未全部解除：%+v", reg)
	}
	if calls := string(bytesAt(t, x.Calls)); !strings.Contains(calls, "sample codex,cursor") ||
		!strings.Contains(calls, "sample-other claude") || strings.Contains(calls, "claude,codex") {
		t.Fatal(calls)
	}
	assertUndoHistory(t, x.Locations, batch, 2)
}

func TestUndoS10Checkpoints(t *testing.T) {
	for _, phase := range []p.DistributionPhase{p.PhasePlanned, p.PhaseOriginalSecured, p.PhaseLegacyRevoked, p.PhaseProjectionInstalled} {
		t.Run(string(phase), func(t *testing.T) {
			x := sample(t, nil)
			x.Checkpoint(t, phase)
			current, err := x.Current()
			ok(t, err)
			done, err := x.Undo(current.BatchID)
			ok(t, err)
			if done.Status != p.BatchUndone {
				t.Fatal(done)
			}
			d := named(t, done, "manual")
			entry := filepath.Join(x.Locations.Home, ".claude", "skills", "manual")
			if phase == p.PhasePlanned {
				_, err := os.Readlink(entry)
				ok(t, err)
			} else {
				assertOriginal(t, d, entry)
			}
			if phase == p.PhasePlanned || phase == p.PhaseOriginalSecured {
				absent(t, x.Calls)
			} else if got := string(bytesAt(t, x.Calls)); !strings.Contains(got, "manual claude,cursor") {
				t.Fatal(got)
			}
			records, err := registry.New(x.Locations).Load()
			ok(t, err)
			if len(records.Managed) != 1 || len(records.Claims) != 1 || records.Claims[0].Level != p.Disabled || records.Claims[0].PreviousLevel != p.ManualOnly {
				t.Fatalf("无关关系被修改：%+v", records)
			}
		})
	}
}

func TestUndoS11FailureAndCommitGap(t *testing.T) {
	for _, mode := range []string{"进程失败", "登记漂移", "解除已落盘"} {
		t.Run(mode, func(t *testing.T) {
			var refused bool
			x := sample(t, func(cli takeover.MagpieCLI) p.MagpieCLI {
				return restoreFault{MagpieCLI: cli, takeOver: cli.TakeOver, setAgents: func(name string, agents []string) error {
					if refused && name == "manual" && slices.Contains(agents, "claude") {
						return errors.New("隔离进程返回失败")
					}
					return cli.SetAgents(name, agents)
				}}
			})
			scope, _ := x.preview("manual", p.Claude)
			batch, err := x.Start(scope)
			ok(t, err)
			var engine = x.Takeover
			regPath := filepath.Join(filepath.Dir(x.Journal), "registry.json")
			entry := filepath.Join(x.Locations.Home, ".claude", "skills", "manual")
			marker := filepath.Join(entry, ".kitmesh-managed.json")
			if mode == "进程失败" {
				refused = true
			} else if mode == "登记漂移" {
				reg := &commitHook{Registry: registry.New(x.Locations), before: func() {
					testkit.Write(t, regPath, strings.Replace(string(bytesAt(t, regPath)), `"schemaVersion":3`, `"schemaVersion":3,"unrelated":true`, 1))
				}}
				engine = takeover.New(x.Locations, filepath.Dir(x.Journal), x.writer, reg, nil)
			} else {
				engine = takeover.New(x.Locations, filepath.Dir(x.Journal), x.writer, committedBeforeStop{registry.New(x.Locations)}, nil)
			}
			kept := filepath.Join(x.Locations.Home, ".cursor", "skills", "manual", "SKILL.md")
			originalKept := bytesAt(t, kept)
			blocked, err := engine.Undo(batch.BatchID)
			if err == nil || blocked.Status != p.BatchUndoing || named(t, blocked, "manual").FailureReason == "" {
				t.Fatalf("缺少受阻结果：%+v %v", blocked, err)
			}
			if refused {
				bytesAt(t, marker)
			} else {
				assertOriginal(t, named(t, blocked, "manual"), entry)
			}
			reopen := reopened(x)
			current, err := reopen.Current()
			ok(t, err)
			if !reflect.DeepEqual(blocked, current) {
				t.Fatalf("重开进度不一致：%+v", current)
			}
			if _, err := reopen.Resume(batch.BatchID); err == nil {
				t.Fatal("撤销中仍可继续接管")
			}
			history, err := audit.New(x.Locations).History()
			ok(t, err)
			if len(history.Items) != 1 || history.Items[0].Takeover.IsUndo {
				t.Fatal(history)
			}
			before := string(bytesAt(t, x.Calls))
			refused = false
			done, err := reopen.Undo(batch.BatchID)
			ok(t, err)
			if mode != "进程失败" && string(bytesAt(t, x.Calls)) != before {
				t.Fatal("已恢复名单被重放")
			}
			if done.Status != p.BatchUndone || !slices.Equal(originalKept, bytesAt(t, kept)) {
				t.Fatal(done)
			}
			assertOriginal(t, named(t, done, "manual"), entry)
			assertUndoHistory(t, x.Locations, batch, 1)
			_, err = reopen.Undo(batch.BatchID)
			ok(t, err)
			assertUndoHistory(t, x.Locations, batch, 1)
		})
	}
}

type committedBeforeStop struct{ *registry.Registry }

func (r committedBeforeStop) Commit(change registry.Change) (p.Records, error) {
	records, err := r.Registry.Commit(change)
	if err == nil {
		err = errors.New("登记已落盘，调用方尚未收到确认")
	}
	return records, err
}

func assertOriginal(t *testing.T, d p.Distribution, entry string) {
	t.Helper()
	if _, err := os.Readlink(entry); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(bytesAt(t, filepath.Join(d.BackupSourcePath, "SKILL.md")), bytesAt(t, filepath.Join(entry, "SKILL.md"))) {
		t.Fatalf("原分发 %s 内容未恢复", entry)
	}
	absent(t, filepath.Join(entry, ".kitmesh-managed.json"))
}

func assertUndoHistory(t *testing.T, locations p.Locations, batch p.Batch, count int) {
	t.Helper()
	history, err := audit.New(locations).History()
	ok(t, err)
	var entries int
	for _, row := range history.Items {
		if row.Takeover == nil || !row.Takeover.IsUndo {
			continue
		}
		entries++
		if row.Outcome != "success" || row.Takeover.Succeeded != count || row.Takeover.Failed != 0 ||
			row.Takeover.BackupPath != batch.BackupDirectory {
			t.Fatal(row)
		}
	}
	if entries != 1 {
		t.Fatal(history)
	}
}

func TestUndoS12PreservesConflicts(t *testing.T) {
	for _, conflict := range []string{"原位", "副本", "备份"} {
		t.Run(conflict, func(t *testing.T) {
			x := sample(t, nil)
			selection := p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{
				"manual": {p.Claude}, "sample-other": {p.Claude},
			}, Sources: map[p.GroupID]p.CanonicalPath{"sample": p.CanonicalPath(x.Second)}}
			scope, err := x.Preview(selection)
			ok(t, err)
			batch, err := x.Start(scope)
			ok(t, err)
			if batch.Status != p.BatchCompleted || named(t, batch, "manual").Phase != p.PhaseCompleted || named(t, batch, "sample-other").Phase != p.PhaseCompleted {
				t.Fatal(batch)
			}
			d := named(t, batch, "manual")
			path := string(d.RelocatedSourcePath)
			if conflict == "原位" {
				path = filepath.Join(x.Locations.Home, ".claude", "skills", "manual")
			} else if conflict == "备份" {
				path = d.BackupSourcePath
			}
			saved := path + ".saved"
			ok(t, os.Rename(path, saved))
			if conflict != "备份" {
				testkit.Write(t, filepath.Join(path, "SKILL.md"), "用户文件")
			}
			blocked, err := reopened(x).Undo(batch.BatchID)
			if err == nil || blocked.Status != p.BatchUndoing ||
				!strings.Contains(named(t, blocked, "manual").FailureReason, path) ||
				named(t, blocked, "sample-other").Phase != p.PhaseUndone {
				t.Fatalf("冲突无定位或健康项未恢复：%+v %v", blocked, err)
			}
			if conflict != "备份" {
				if string(bytesAt(t, filepath.Join(path, "SKILL.md"))) != "用户文件" {
					t.Fatal("用户文件被修改")
				}
				ok(t, os.RemoveAll(path))
			}
			ok(t, os.Rename(saved, path))
			before := string(bytesAt(t, x.Calls))
			done, err := reopened(x).Undo(batch.BatchID)
			ok(t, err)
			after := string(bytesAt(t, x.Calls))
			if done.Status != p.BatchUndone || strings.Count(after, "sample-other") != strings.Count(before, "sample-other") {
				t.Fatalf("续撤重放健康项：%+v %s", done, after)
			}
			reg, err := registry.New(x.Locations).Load()
			ok(t, err)
			if len(reg.Originals) != 2 || len(reg.Managed) != 1 || reg.Claims[0].Level != p.Disabled {
				t.Fatalf("独立扫描目录或原停用项未保留：%+v", reg)
			}
		})
	}
}

func TestUndoS15HistoryUnavailable(t *testing.T) {
	x := sample(t, nil)
	scope, _ := x.preview("manual", p.Claude)
	batch, err := x.Start(scope)
	ok(t, err)
	path := filepath.Join(filepath.Dir(x.Journal), "audit-history.json")
	ok(t, os.Rename(path, path+".saved"))
	ok(t, os.Mkdir(path, 0755))
	done, err := reopened(x).Undo(batch.BatchID)
	var historyErr *takeover.HistoryError
	if !errors.As(err, &historyErr) || done.Status != p.BatchUndone {
		t.Fatalf("历史失败影响业务结果：%+v %v", done, err)
	}
	details, err := reopened(x).Details(batch.BatchID)
	ok(t, err)
	if details.HistoryFailure == "" || !details.IsUndo || details.SucceededCount != 1 {
		t.Fatal(details)
	}
	ok(t, os.Remove(path))
	ok(t, os.Rename(path+".saved", path))
	_, err = reopened(x).Undo(batch.BatchID)
	ok(t, err)
	history, err := audit.New(x.Locations).History()
	ok(t, err)
	if len(history.Items) != 1 || history.Items[0].Takeover.IsUndo {
		t.Fatal(history)
	}
}

func TestUndoS10RegisteredWithoutInstallation(t *testing.T) {
	x := sample(t, nil)
	scope, _ := x.preview("manual", p.Claude)
	entry := filepath.Join(x.Locations.Home, ".claude", "skills", "manual")
	r := &commitHook{Registry: registry.New(x.Locations), after: func() { testkit.Write(t, entry, "阻止安装") }}
	engine := takeover.New(x.Locations, filepath.Dir(x.Journal), x.writer, r, nil)
	batch, err := engine.Start(scope)
	ok(t, err)
	if batch.Status != p.BatchInterrupted || named(t, batch, "manual").Phase != p.PhaseLegacyRevoked {
		t.Fatal(batch)
	}
	reg, err := r.Load()
	ok(t, err)
	if len(reg.Managed) != 2 || len(reg.Claims) != 2 {
		t.Fatal(reg)
	}
	ok(t, os.Remove(entry))
	done, err := reopened(x).Undo(batch.BatchID)
	ok(t, err)
	if done.Status != p.BatchUndone {
		t.Fatal(done)
	}
	assertOriginal(t, named(t, done, "manual"), entry)
	reg, err = r.Load()
	ok(t, err)
	if len(reg.Managed) != 1 || len(reg.Claims) != 1 || reg.Claims[0].Level != p.Disabled || len(reg.Originals) != 2 {
		t.Fatal(reg)
	}
}

func TestUndoS10PartiallyInstalled(t *testing.T) {
	x := sample(t, nil)
	selection := p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{"sample-other": {p.Claude}},
		Sources: map[p.GroupID]p.CanonicalPath{"sample": p.CanonicalPath(x.Second)}}
	scope, err := x.Preview(selection)
	ok(t, err)
	root := filepath.Join(x.Locations.Home, ".claude", "skills")
	entry := filepath.Join(root, "sample")
	index := filepath.Join(root, "kitmesh-skill-index")
	r := &commitHook{Registry: registry.New(x.Locations), after: func() { testkit.Write(t, index, "用户索引占位") }}
	batch, err := takeover.New(x.Locations, filepath.Dir(x.Journal), x.writer, r, nil).Start(scope)
	ok(t, err)
	d := named(t, batch, "sample-other")
	if batch.Status != p.BatchInterrupted || d.Phase != p.PhaseLegacyRevoked || !strings.Contains(d.FailureReason, index) {
		t.Fatal(batch)
	}
	bytesAt(t, filepath.Join(entry, ".kitmesh-managed.json"))
	if string(bytesAt(t, index)) != "用户索引占位" {
		t.Fatal("安装覆盖索引占位")
	}
	ok(t, os.Remove(index))
	done, err := reopened(x).Undo(batch.BatchID)
	ok(t, err)
	if done.Status != p.BatchUndone {
		t.Fatal(done)
	}
	assertOriginal(t, d, filepath.Join(root, "sample-other"))
	absent(t, entry)
	absent(t, index)
}
