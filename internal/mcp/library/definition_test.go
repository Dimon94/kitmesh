package library_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type projections map[mcp.AgentHost]*projection

func (p projections) Inspect(target mcp.PersonalTarget) (mcp.HostFact, error) {
	return p[target.Host].Inspect(target)
}

func (p projections) Apply(change mcp.PersonalChange) (mcp.HostFact, error) {
	return p[change.Target.Host].Apply(change)
}

func (p projections) RestoreLastWrite(host mcp.AgentHost, op mcp.OperationID) (mcp.HostFact, error) {
	return p[host].RestoreLastWrite(host, op)
}

func editDefinition(entry mcp.Entry, input definition.DraftInput) mcp.Change {
	return mcp.Change{Kind: mcp.Edit, ServerID: entry.Server.ID, Before: &entry, Draft: mcp.Draft{Input: input}}
}

func registryText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestM03S1LegacyStdioEdit(t *testing.T) {
	loc, claude := isolated(t), host(t)
	path := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
	probe := filepath.Join(loc.Home, "local probe")
	testkit.Write(t, probe, "#!/bin/sh\ntouch started\n")
	if err := os.Chmod(probe, 0700); err != nil {
		t.Fatal(err)
	}
	seed := `{"Server":{"ID":"A","Name":"old","Command":` + string(marshalTest(t, probe)) + `,"Arguments":["blue sky",""],"Environment":{"MODE":"${TEST_MODE}"},"Enabled":true,"Assignments":{"claude":{}}},"Version":1`
	seeded := `{"Records":[` + seed + `,"Personal":{"claude":{"Name":"old","Ownership":"legacy"}}}],"LastWrite":{"Operation":{"ID":"legacy"},"After":` + seed + `}}}`
	testkit.Write(t, path, seeded)
	claude.keys["old"] = mcp.PersonalTarget{ServerID: "A", Host: personal.Claude, Name: "old", Ownership: "legacy"}
	lib := library.New(loc, claude)
	legacy := read(t, lib)
	if registryText(t, path) != seeded || legacy.LastWrite == nil || legacy.LastWrite.Operation.ID != "legacy" ||
		legacy.Entries[0].Hosts[personal.Claude].State != mcp.Managed {
		t.Fatal("旧登记及上次写入必须原样只读")
	}
	rendered, err := definition.Render(legacy.Entries[0].Server.Definition, definition.Form)
	if err != nil {
		t.Fatal(err)
	}
	form := rendered.(definition.FormInput)
	form.Name, form.Notes, form.Timeout = "new", "仅登记备注", "15000"
	form.Environment += "\nTEXT=a=b"
	save(t, lib, editDefinition(legacy.Entries[0], form))
	entry := read(t, library.New(loc, claude)).Entries[0]
	link := entry.Server.Link.(definition.Stdio)
	if entry.Server.ID != "A" || entry.Server.Name != "new" || !entry.Server.Enabled || !maps.Equal(entry.Server.Assignments, legacy.Entries[0].Server.Assignments) ||
		link.Command != probe || !slices.Equal(link.Args, []string{"blue sky", ""}) || link.Env["MODE"] != "${TEST_MODE}" || link.Env["TEXT"] != "a=b" ||
		entry.Server.Notes != form.Notes || entry.Server.TimeoutMS == nil || *entry.Server.TimeoutMS != 15000 {
		t.Fatal("表单改名后丢失原身份、参数或定义字段")
	}
	if claude.attempts != 1 || claude.request.Name != "old" || claude.request.Ownership != "legacy" ||
		claude.desired.Name != "new" || claude.desired.Notes != "" || len(claude.keys) != 1 || claude.keys["new"].ServerID != "A" {
		t.Fatal("应仅交付一次，从原受管键改名")
	}
	if _, err := os.Stat("started"); !os.IsNotExist(err) {
		t.Fatal("保存启动了命令")
	}
}

func marshalTest(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestM03S2S3S4RemoteDefinition(t *testing.T) {
	loc, claude := isolated(t), host(t)
	lib := library.New(loc, claude)
	assigned := map[mcp.AgentHost]struct{}{personal.Claude: {}}
	http := definition.JSONInput(`{"name":"events","type":"http","url":"https://example.invalid/mcp","headers":{"Authorization":"Bearer ${TEST_KEY}"},"notes":"HTTP 登记","timeout":5000}`)
	save(t, lib, mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: http, Assigned: assigned}})
	first := read(t, library.New(loc, claude))
	initial := first.Entries[0]
	link := initial.Server.Link.(definition.HTTP)
	if len(first.Entries) != 1 || link.URL != "https://example.invalid/mcp" || link.Headers["Authorization"] != "Bearer ${TEST_KEY}" ||
		initial.Server.Notes != "HTTP 登记" || initial.Server.TimeoutMS == nil || *initial.Server.TimeoutMS != 5000 ||
		claude.attempts != 1 || claude.request.Host != personal.Claude || claude.request.ServerID != initial.Server.ID ||
		claude.request.Name != "events" || claude.desired.Link.(definition.HTTP).Headers["Authorization"] != link.Headers["Authorization"] ||
		claude.desired.TimeoutMS == nil || *claude.desired.TimeoutMS != 5000 {
		t.Fatal("HTTP 保存、重开或交付不符")
	}
	path := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
	unchanged := registryText(t, path)
	for _, invalid := range []struct {
		input definition.JSONInput
		field string
	}{
		{`{"name":"events","type":"http","url":"https://example.invalid","assignments":{"pi":{}}}`, "assignments"},
		{`{"name":"events","type":"http","url":"https://example.invalid","command":"probe"}`, "command"},
	} {
		s, err := lib.Save(editDefinition(initial, invalid.input))
		if failure(t, err, mcp.InvalidField).Field != invalid.field || s.Pending != nil ||
			s.Entries[0].Version != initial.Version || claude.attempts != 1 || registryText(t, path) != unchanged {
			t.Fatal("非法草稿改变了登记、待办或交付")
		}
	}
	sse := definition.FormInput{Name: "events", Type: "sse", URL: "https://example.invalid/events", Headers: "X-Test: new"}
	edit := editDefinition(initial, sse)
	edit.Draft.Assigned = map[mcp.AgentHost]struct{}{personal.Pi: {}}
	save(t, lib, edit)
	reopened := read(t, library.New(loc, claude))
	updated := reopened.Entries[0]
	result := updated.Server.Link.(definition.SSE)
	if updated.Server.ID != initial.Server.ID || updated.Server.Enabled != initial.Server.Enabled ||
		!maps.Equal(updated.Server.Assignments, assigned) || result.URL != sse.URL || !maps.Equal(result.Headers, map[string]string{"X-Test": "new"}) ||
		updated.Server.TimeoutMS != nil || claude.attempts != 2 || claude.desired.Link.(definition.SSE).URL != sse.URL {
		t.Fatal("切换 SSE 后旧分支残留或登记身份、分配被覆盖")
	}
}

func TestM03S6S8MetadataAndCompatibility(t *testing.T) {
	loc, claude, codex := isolated(t), host(t), host(t)
	codex.host = personal.Codex
	lib := library.New(loc, projections{personal.Claude: claude, personal.Codex: codex})
	assigned := map[mcp.AgentHost]struct{}{personal.Claude: {}, personal.Codex: {}}
	form := definition.FormInput{Name: "demo", CommandLine: "probe", Environment: "MODE=${MODE}"}
	s := save(t, lib, mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: form, Assigned: assigned}})
	entry := s.Entries[0]
	last := s.LastWrite.Operation
	remote := definition.FormInput{Name: "demo", Type: "sse", URL: "https://example.invalid/events"}
	timeout := form
	timeout.Timeout = "2000"
	for _, candidate := range []struct {
		input definition.FormInput
		field string
	}{{remote, "type"}, {timeout, "timeout"}} {
		s, err := lib.Save(editDefinition(entry, candidate.input))
		f := failure(t, err, mcp.InvalidField)
		if f.Field != candidate.field || !strings.Contains(f.Reason, "Codex") || s.Pending != nil ||
			s.Entries[0].Version != entry.Version || claude.attempts != 1 || codex.attempts != 1 {
			t.Fatal("不兼容定义必须指出受限宿主和字段，且在首写前停止")
		}
	}
	form.Notes = "库内备注"
	form.Extra = map[string]json.RawMessage{"vendor": json.RawMessage(`{"nested":{"n":9007199254740993}}`)}
	save(t, lib, editDefinition(entry, form))
	s = read(t, lib)
	if s.LastWrite.Operation != last || claude.attempts != 1 || codex.attempts != 1 ||
		s.Entries[0].Server.Notes != form.Notes || string(s.Entries[0].Server.Extra["vendor"]) != string(form.Extra["vendor"]) {
		t.Fatal("仅改库内字段不能写宿主或丢失精度和上次写入")
	}
	form.CommandLine = `probe "blue sky"`
	s = save(t, lib, editDefinition(s.Entries[0], form))
	if s.Entries[0].Server.ID != entry.Server.ID || claude.attempts != 2 || codex.attempts != 2 ||
		!slices.Equal(claude.desired.Link.(definition.Stdio).Args, []string{"blue sky"}) ||
		!slices.Equal(codex.desired.Link.(definition.Stdio).Args, []string{"blue sky"}) ||
		claude.desired.Notes != "" || len(codex.desired.Extra) != 0 {
		t.Fatal("修正后应仅向原两端交付有效字段")
	}
	s = save(t, lib, action(mcp.Pause, s.Entries[0]))
	last = s.LastWrite.Operation
	remote.Extra = form.Extra
	save(t, lib, editDefinition(s.Entries[0], remote))
	s = read(t, lib)
	paused := s.Entries[0]
	if paused.Server.Enabled || !maps.Equal(paused.Server.Assignments, assigned) ||
		paused.Server.Link.(definition.SSE).URL != remote.URL || s.LastWrite.Operation != last ||
		string(paused.Server.Extra["vendor"]) != string(form.Extra["vendor"]) || claude.attempts != 3 || codex.attempts != 3 {
		t.Fatal("暂停中编辑改变了分配、写入记录或扩展")
	}
	revoke := action(mcp.Revoke, paused)
	revoke.Host = personal.Codex
	save(t, lib, revoke)
	s, err := lib.Save(editDefinition(paused, form))
	failure(t, err, mcp.RegistrationChanged)
	if s.Pending != nil || !maps.Equal(s.Entries[0].Server.Assignments, map[mcp.AgentHost]struct{}{personal.Claude: {}}) ||
		claude.attempts != 3 || codex.attempts != 3 {
		t.Fatal("陈旧编辑复活了已撤回的分配")
	}
	s = save(t, lib, action(mcp.Revoke, s.Entries[0]))
	s = save(t, lib, action(mcp.Resume, s.Entries[0]))
	save(t, lib, editDefinition(s.Entries[0], form))
	s = read(t, lib)
	save(t, lib, editDefinition(s.Entries[0], remote))
	s = read(t, lib)
	raw := string(marshalTest(t, s.Entries[0].Server))
	if s.Entries[0].Server.ID != entry.Server.ID || len(s.Entries[0].Server.Assignments) != 0 ||
		s.Entries[0].Server.Link.(definition.SSE).URL != remote.URL || claude.attempts != 3 || codex.attempts != 3 ||
		strings.Contains(raw, `"Command"`) || strings.Contains(raw, `"Arguments"`) || strings.Contains(raw, `"Environment"`) {
		t.Fatal("无分配改远程只能入库且须清除本地分支")
	}
}
