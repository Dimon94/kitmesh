package projection

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type observedProjection struct {
	mcp.Projection
	attempts []mcp.PersonalChange
}

func (p *observedProjection) Apply(change mcp.PersonalChange) (mcp.HostFact, error) {
	p.attempts = append(p.attempts, change)
	return p.Projection.Apply(change)
}

func saveDefinition(t *testing.T, lib mcp.Library, c mcp.Change) mcp.Snapshot {
	t.Helper()
	s, err := lib.Save(c)
	if err != nil || s.Pending != nil {
		t.Fatalf("登记未保存，%v", err)
	}
	return s
}

func addDefinition(input definition.DraftInput, hosts ...mcp.AgentHost) mcp.Change {
	assigned := make(map[mcp.AgentHost]struct{}, len(hosts))
	for _, host := range hosts {
		assigned[host] = struct{}{}
	}
	return mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: input, Assigned: assigned}}
}

func editDefinition(before mcp.Entry, input definition.DraftInput) mcp.Change {
	return mcp.Change{Kind: mcp.Edit, Before: &before, ServerID: before.Server.ID, Draft: mcp.Draft{Input: input}}
}

func decodeDocument(t *testing.T, text string) map[string]any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var doc map[string]any
	if err := decoder.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func requireClaudeEntry(t *testing.T, f fixture, name, expected string) {
	t.Helper()
	want := decodeDocument(t, original)
	want["mcpServers"].(map[string]any)[name] = decodeDocument(t, expected)
	if !reflect.DeepEqual(decodeDocument(t, read(t, f.path)), want) {
		t.Fatal("Claude Code 入口、邻项或其他范围不符")
	}
}

func requireClaudeReceipt(t *testing.T, f fixture, target mcp.PersonalTarget, name string) {
	t.Helper()
	fact := inspectEvidence(t, f, target, mcp.Written)
	if fact.Target.Name != name || fact.Target.Host != personal.Claude || fact.Target.ServerID != target.ServerID ||
		fact.Target.Operation != target.Operation || fact.Target.Ownership == "" || fact.State != mcp.Managed {
		t.Fatal("回执未绑定实际 Save 的服务器、宿主、目标和操作")
	}
}

func TestM03ClaudeS1S2S3DefinitionDelivery(t *testing.T) {
	t.Run("表单改名", func(t *testing.T) {
		f := setup(t)
		testkit.Write(t, f.path, original)
		t.Setenv("TEST_MODE", "isolated-unexpanded-sentinel")
		testkit.Write(t, filepath.Join(f.loc.Home, "local probe"), "#!/bin/sh\ntouch started\n")
		if err := os.Chmod(filepath.Join(f.loc.Home, "local probe"), 0700); err != nil {
			t.Fatal(err)
		}
		p := &observedProjection{Projection: New(f.loc)}
		lib := library.New(f.loc, p)
		form := definition.FormInput{Name: "old", CommandLine: `"` + filepath.Join(f.loc.Home, "local probe") + `" "blue sky" ""`,
			Environment: "MODE=${TEST_MODE}\nTEXT=a=b"}
		before := saveDefinition(t, lib, addDefinition(form, personal.Claude)).Entries[0]
		form.Name, form.Notes, form.Timeout = "renamed", "库内备注", "15000"
		form.Extra = map[string]json.RawMessage{"vendor": json.RawMessage(`{"keep":1}`)}
		s := saveDefinition(t, lib, editDefinition(before, form))
		target := s.LastWrite.Targets[personal.Claude]
		if len(p.attempts) != 2 || target != p.attempts[1].Target || target.Name != "old" ||
			target.ServerID != before.Server.ID || target.Ownership == "" || target.Operation.ID == "" {
			t.Fatal("改名必须一次从实际原目标交付")
		}
		command, err := json.Marshal(filepath.Join(f.loc.Home, "local probe"))
		if err != nil {
			t.Fatal(err)
		}
		requireClaudeEntry(t, f, "renamed", `{"type":"stdio","command":`+string(command)+`,"args":["blue sky",""],"env":{"MODE":"${TEST_MODE}","TEXT":"a=b"},"timeout":15000}`)
		requireClaudeReceipt(t, f, target, "renamed")
		reopened, err := library.New(f.loc, New(f.loc)).Read()
		if err != nil || reopened.Entries[0].Server.ID != before.Server.ID || reopened.Entries[0].Server.Notes != form.Notes ||
			reopened.Entries[0].Hosts[personal.Claude].State != mcp.Managed {
			t.Fatal("重开遗漏库内定义或 Claude Code 归属")
		}
		if _, err := os.Stat("started"); !os.IsNotExist(err) {
			t.Fatal("保存启动了命令")
		}
	})

	t.Run("远程定义和恢复", func(t *testing.T) {
		f := setup(t)
		testkit.Write(t, f.path, original)
		t.Setenv("TEST_KEY", "isolated-unexpanded-sentinel")
		p := &observedProjection{Projection: New(f.loc)}
		lib := library.New(f.loc, p)
		const http = `{"type":"http","url":"https://example.invalid/mcp","headers":{"Authorization":"Bearer ${TEST_KEY}"}}`
		s := saveDefinition(t, lib, addDefinition(definition.JSONInput(`{"name":"events","notes":"库内备注",`+http[1:]), personal.Claude))
		requireClaudeEntry(t, f, "events", http)
		requireClaudeReceipt(t, f, s.LastWrite.Targets[personal.Claude], "events")
		const httpTimed = `{"type":"http","url":"https://example.invalid/mcp","headers":{"Authorization":"Bearer ${TEST_KEY}"},"timeout":5000}`
		s = saveDefinition(t, lib, editDefinition(s.Entries[0], definition.JSONInput(`{"name":"events",`+httpTimed[1:])))
		requireClaudeEntry(t, f, "events", httpTimed)
		httpRaw := read(t, f.path)
		before := s.Entries[0]
		s = saveDefinition(t, lib, editDefinition(before, definition.FormInput{
			Name: "events", Type: "sse", URL: "https://example.invalid/events", Headers: "X-Test: ${TEST_KEY}", Timeout: "7000",
		}))
		target := s.LastWrite.Targets[personal.Claude]
		if len(p.attempts) != 3 || target != p.attempts[2].Target || target.ServerID != before.Server.ID ||
			target.Name != before.Server.Name || target.Ownership == "" || target.Operation.ID == p.attempts[1].Target.Operation.ID {
			t.Fatal("切换连接必须沿用实际目标和身份，使用新操作")
		}
		requireClaudeEntry(t, f, "events", `{"type":"sse","url":"https://example.invalid/events","headers":{"X-Test":"${TEST_KEY}"},"timeout":7000}`)
		requireClaudeReceipt(t, f, target, "events")
		restored, err := library.New(f.loc, New(f.loc)).Resolve(mcp.Resolution{Kind: mcp.Restore, Operation: s.LastWrite.Operation})
		if err != nil || restored.Pending != nil || restored.Entries[0].Server.ID != before.Server.ID ||
			read(t, f.path) != httpRaw {
			t.Fatal("恢复未还原同一登记及原 HTTP 原文")
		}
	})
}

func TestM03ClaudeS5RemoteDriftAndReceipt(t *testing.T) {
	const http = `{"type":"http","url":"https://example.invalid/mcp"}`
	const sse = `{"type":"sse","url":"https://example.invalid/events","headers":{}}`
	for _, scenario := range []string{"同值占位", "扩写目标", "提交前漂移", "换文件合并邻项", "写后中断"} {
		t.Run(scenario, func(t *testing.T) {
			f := setup(t)
			testkit.Write(t, f.path, original)
			hosts := New(f.loc).(projections)
			p := &observedProjection{Projection: hosts}
			lib := library.New(f.loc, p)
			first := saveDefinition(t, lib, addDefinition(definition.JSONInput(`{"name":"old",`+http[1:]), personal.Claude)).Entries[0]
			c := editDefinition(first, definition.JSONInput(`{"name":"renamed",`+sse[1:]))
			originalRaw := read(t, f.path)
			if scenario == "写后中断" {
				interrupt(t, hosts[personal.Claude], "recorded", func() { lib.Save(c) })
				op := p.attempts[1].Target
				requireClaudeReceipt(t, f, op, "renamed")
				reopened := library.New(f.loc, p)
				s, err := reopened.Read()
				if err != nil || s.Pending == nil || s.Pending.Hosts[personal.Claude].Evidence != mcp.Written {
					t.Fatalf("重开未找到已写回执，%v", err)
				}
				after := info(t, f.path)
				s, err = reopened.Resolve(mcp.Resolution{Kind: mcp.CompleteRegistration, Host: personal.Claude, Operation: op.Operation})
				if err != nil || s.Pending != nil || s.Entries[0].Server.ID != first.Server.ID ||
					len(p.attempts) != 2 || !os.SameFile(after, info(t, f.path)) {
					t.Fatalf("写后中断应只补一次登记，%v", err)
				}
				requireClaudeEntry(t, f, "renamed", sse)
				return
			}

			external, code := originalRaw, mcp.FileChanged
			switch scenario {
			case "同值占位":
				external, code = strings.Replace(originalRaw, `"old":`, `"renamed":`+sse+`,"old":`, 1), mcp.NameConflict
			case "扩写目标":
				external, code = strings.Replace(originalRaw, `"old":{`, `"old":{"vendor":true,`, 1), mcp.TargetChanged
			case "提交前漂移", "换文件合并邻项":
				external = strings.Replace(originalRaw, `"plugin":true`, `"plugin":false`, 1)
			}
			if scenario == "提交前漂移" {
				hosts[personal.Claude].at = func(now string) {
					if now == "replacing" {
						replace(t, f.path, external)
					}
				}
			} else {
				replace(t, f.path, external)
			}
			if scenario == "换文件合并邻项" {
				s := saveDefinition(t, lib, c)
				requireClaudeReceipt(t, f, s.LastWrite.Targets[personal.Claude], "renamed")
				want := decodeDocument(t, strings.Replace(original, `"plugin":true`, `"plugin":false`, 1))
				want["mcpServers"].(map[string]any)["renamed"] = decodeDocument(t, sse)
				if !reflect.DeepEqual(decodeDocument(t, read(t, f.path)), want) {
					t.Fatal("换文件后未保全最新邻项和其余范围")
				}
				return
			}
			s, err := lib.Save(c)
			var failure *mcp.Failure
			if !errors.As(err, &failure) || failure.Code != code || read(t, f.path) != external || s.Pending == nil ||
				s.Pending.Hosts[personal.Claude].Evidence != mcp.NotWritten || s.Entries[0].Version != first.Version {
				t.Fatalf("本次应明确未写并保留现场和登记，%v", err)
			}
		})
	}
}

func TestM03ClaudeS6S8MultihostWrites(t *testing.T) {
	f := setup(t)
	t.Setenv("CODEX_HOME", filepath.Join(f.loc.Home, ".codex"))
	codexPath := filepath.Join(f.loc.Home, ".codex", "config.toml")
	testkit.Write(t, f.path, original)
	p := &observedProjection{Projection: New(f.loc)}
	lib := library.New(f.loc, p)
	form := definition.FormInput{Name: "both", CommandLine: "probe old"}
	s := saveDefinition(t, lib, addDefinition(form, personal.Claude, personal.Codex))
	entry := s.Entries[0]
	last := s.LastWrite.Operation
	claudeBefore, codexBefore := read(t, f.path), read(t, codexPath)
	claudeFile, codexFile := info(t, f.path), info(t, codexPath)
	form.Notes = "仅登记"
	s = saveDefinition(t, lib, editDefinition(entry, form))
	if s.LastWrite.Operation != last || len(p.attempts) != 2 {
		t.Fatal("备注写入宿主或覆盖上次宿主写入")
	}
	entry = s.Entries[0]
	remote := definition.FormInput{Name: "both", Type: "http", URL: "https://example.invalid/mcp"}
	s, err := lib.Save(editDefinition(entry, remote))
	var failure *mcp.Failure
	if !errors.As(err, &failure) || failure.Code != mcp.InvalidField || failure.Field != "type" ||
		!strings.Contains(failure.Reason, "Codex") || s.Pending != nil || s.Entries[0].Version != entry.Version ||
		len(p.attempts) != 2 || read(t, f.path) != claudeBefore || read(t, codexPath) != codexBefore ||
		!os.SameFile(claudeFile, info(t, f.path)) || !os.SameFile(codexFile, info(t, codexPath)) {
		t.Fatalf("不兼容提交改变了实际入口或登记，%v", err)
	}
	form.CommandLine = `probe "blue sky" ""`
	s = saveDefinition(t, lib, editDefinition(entry, form))
	requireClaudeEntry(t, f, "both", `{"type":"stdio","command":"probe","args":["blue sky",""],"env":{}}`)
	requireClaudeReceipt(t, f, s.LastWrite.Targets[personal.Claude], "both")
	if len(p.attempts) != 4 || s.Entries[0].Server.ID != entry.Server.ID ||
		s.Entries[0].Hosts[personal.Codex].State != mcp.Managed || !strings.Contains(read(t, codexPath), `args = ["blue sky",""]`) {
		t.Fatal("兼容修正未更新两个原入口")
	}

	entry = s.Entries[0]
	s = saveDefinition(t, lib, mcp.Change{Kind: mcp.Pause, ServerID: entry.Server.ID, Before: &entry})
	last = s.LastWrite.Operation
	claudeBefore, codexBefore = read(t, f.path), read(t, codexPath)
	pauseWrites := len(p.attempts)
	s = saveDefinition(t, lib, editDefinition(s.Entries[0], remote))
	paused := s.Entries[0]
	if paused.Server.Enabled || len(paused.Server.Assignments) != 2 || s.LastWrite.Operation != last ||
		paused.Server.Link.(definition.HTTP).URL != remote.URL || len(p.attempts) != pauseWrites {
		t.Fatal("暂停中编辑改变了宿主或分配")
	}
	saveDefinition(t, lib, mcp.Change{Kind: mcp.Revoke, ServerID: paused.Server.ID, Before: &paused, Host: personal.Codex})
	s, err = lib.Save(editDefinition(paused, form))
	if !errors.As(err, &failure) || failure.Code != mcp.RegistrationChanged || s.Pending != nil ||
		len(s.Entries[0].Server.Assignments) != 1 || len(p.attempts) != pauseWrites {
		t.Fatal("陈旧提交复活了撤回分配或写入宿主")
	}

	s = saveDefinition(t, lib, addDefinition(definition.FormInput{Name: "unassigned", CommandLine: "probe old"}))
	index := slices.IndexFunc(s.Entries, func(entry mcp.Entry) bool { return entry.Server.Name == "unassigned" })
	remote.Name = "unassigned"
	saveDefinition(t, lib, editDefinition(s.Entries[index], remote))
	s, err = library.New(f.loc, p).Read()
	if err != nil || s.Entries[index].Server.Link.(definition.HTTP).URL != remote.URL ||
		len(p.attempts) != pauseWrites || read(t, f.path) != claudeBefore || read(t, codexPath) != codexBefore {
		t.Fatal("无分配远程定义必须只入库，两个个人配置须保持原样")
	}
}
