package mcp_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

var errUnimplemented = errors.New("未实现")

type unavailable struct{}

func (unavailable) Submit(mcp.Action) (mcp.Snapshot, error) { return mcp.Snapshot{}, errUnimplemented }
func (unavailable) Reload() (mcp.Snapshot, error)           { return mcp.Snapshot{}, errUnimplemented }
func (unavailable) Save(mcp.Change) (mcp.Snapshot, error)   { return mcp.Snapshot{}, errUnimplemented }
func (unavailable) Read() (mcp.Snapshot, error)             { return mcp.Snapshot{}, errUnimplemented }
func (unavailable) Resolve(mcp.Resolution) (mcp.Snapshot, error) {
	return mcp.Snapshot{}, errUnimplemented
}
func (unavailable) Inspect(target mcp.PersonalTarget) (mcp.HostFact, error) {
	return mcp.HostFact{Target: target}, errUnimplemented
}
func (unavailable) Apply(change mcp.PersonalChange) (mcp.HostFact, error) {
	return mcp.HostFact{Target: change.Target}, errUnimplemented
}
func (unavailable) RestoreLastWrite(host mcp.AgentHost, op mcp.OperationID) (mcp.HostFact, error) {
	return mcp.HostFact{Target: mcp.PersonalTarget{Host: host, Operation: op}}, errUnimplemented
}

// 拒绝桩记录收到的组，证明样本能经公开签名原样传递。
func (u unavailable) Enumerate(host mcp.AgentHost) (mcp.PersonalEntries, error) {
	return mcp.PersonalEntries{Host: host, State: mcp.HostReadFailed, Problem: unimplementedFailure}, errUnimplemented
}
func (unavailable) Import(group mcp.ConfirmedGroup) (mcp.ImportResult, error) {
	received = append(received, group)
	return mcp.ImportResult{Status: mcp.Rejected}, errUnimplemented
}

var (
	unimplementedFailure = &mcp.Failure{Code: mcp.SourceUnverified, Reason: "未实现", Remedy: "等待实现票接入。"}
	received             []mcp.ConfirmedGroup
)

type unavailableDiscovery struct{}

func (unavailableDiscovery) Sources(scope mcp.PersonalScope) mcp.Report {
	report := mcp.Report{}
	for _, host := range scope.Hosts {
		report.Hosts = append(report.Hosts, mcp.HostRead{Host: host, State: mcp.HostReadFailed, Problem: unimplementedFailure})
	}
	return report
}
func (unavailableDiscovery) Confirm(mcp.SelectionID) (mcp.ConfirmedGroup, error) {
	return mcp.ConfirmedGroup{}, errUnimplemented
}

type unavailablePanel struct{ library mcp.SourceLibrary }

func (unavailablePanel) Sources() mcp.Report { return mcp.Report{} }
func (p unavailablePanel) Import(group mcp.ConfirmedGroup) (mcp.ImportResult, error) {
	return p.library.Import(group)
}

type unavailableProfile struct{}

func (unavailableProfile) Inspect(_ []byte, target mcp.PersonalTarget) (mcp.HostFact, error) {
	return mcp.HostFact{Target: target}, errUnimplemented
}
func (unavailableProfile) Merge([]byte, mcp.PersonalChange) ([]byte, error) {
	return nil, errUnimplemented
}

func TestIsolatedContract(t *testing.T) {
	loc := testkit.New(t)
	t.Setenv("HOME", loc.Home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(loc.Home, ".claude"))
	t.Setenv("CODEX_HOME", filepath.Join(loc.Home, ".codex"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(loc.Home, ".pi", "agent"))
	t.Setenv("XDG_CONFIG_HOME", loc.ConfigDir)
	t.Chdir(t.TempDir())

	samples := []struct {
		host           personal.Host
		path, original string
		evidence       mcp.WriteEvidence
		actions        []mcp.ResolutionKind
	}{
		{personal.Claude, ".claude.json", `{"projects":{},"mcpServers":{}}`, mcp.NotWritten, []mcp.ResolutionKind{mcp.Retry, mcp.Cancel}},
		{personal.Codex, ".codex/config.toml", "# 隔离样本\n[mcp_servers]\n", mcp.Written, []mcp.ResolutionKind{mcp.CompleteRegistration}},
		{personal.Pi, ".pi/agent/mcp.json", `{"mcpServers":{}}`, mcp.WriteUnknown, []mcp.ResolutionKind{mcp.KeepHost}},
		{personal.Antigravity, ".gemini/config/mcp_config.json", `{"mcpServers":{}}`, mcp.NotWritten, []mcp.ResolutionKind{mcp.Retry}},
	}
	assigned := make(map[mcp.AgentHost]struct{}, len(samples))
	for _, sample := range samples {
		testkit.Write(t, filepath.Join(loc.Home, sample.path), sample.original)
		assigned[sample.host] = struct{}{}
	}
	marker := filepath.Join(loc.ConfigDir, "starts")
	command := filepath.Join(loc.Home, "probe")
	if err := os.WriteFile(command, []byte("#!/bin/sh\nprintf 'start\\n' >> \""+marker+"\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	var newProjection mcp.NewProjection = func(personal.Locations) mcp.Projection { return unavailable{} }
	var newLibrary mcp.NewLibrary = func(personal.Locations, mcp.Projection) mcp.Library { return unavailable{} }
	var newPanel mcp.NewPanel = func(mcp.Library) mcp.Panel { return unavailable{} }
	projection := newProjection(loc)
	library := newLibrary(loc, projection)
	panel := newPanel(library)
	var profile mcp.HostProfile = unavailableProfile{}

	add := mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{
		Input: definition.FormInput{Name: "demo", CommandLine: command + ` "blue sky" ""`}, Assigned: assigned,
	}}
	server := mcp.LocalServer{
		ID: "A", Definition: definition.Definition{Name: "demo", Link: definition.Stdio{Command: command, Args: []string{"blue sky", ""}}},
		Enabled: true, Assignments: assigned,
	}
	entry := mcp.Entry{Server: server, Version: 1, Hosts: map[mcp.AgentHost]mcp.HostStatus{}}
	pending := mcp.Pending{
		Change: mcp.RegistrationChange{Operation: mcp.OperationID{ID: "batch"}, After: &entry},
		Hosts:  map[mcp.AgentHost]mcp.Delivery{},
	}
	lastWrite := mcp.RegistrationChange{
		Operation: pending.Change.Operation, After: &entry, Targets: map[mcp.AgentHost]mcp.PersonalTarget{},
	}
	evidence := map[mcp.WriteEvidence]bool{}
	for _, sample := range samples {
		target := mcp.PersonalTarget{
			ServerID: server.ID, Host: sample.host, Name: server.Name,
			Operation: mcp.OperationID{ID: "write-" + string(sample.host)},
		}
		problem := &mcp.Failure{Code: mcp.WriteFailed, Reason: "样例中的交付待处理", Remedy: "重新核对。"}
		entry.Hosts[sample.host] = mcp.HostStatus{State: mcp.Missing, Problem: problem}
		if sample.evidence == mcp.Written {
			lastWrite.Targets[sample.host] = target
			entry.Hosts[sample.host] = mcp.HostStatus{State: mcp.Managed}
		}
		pending.Hosts[sample.host] = mcp.Delivery{
			Target: target, Evidence: sample.evidence, Actions: sample.actions, Problem: problem,
		}
		evidence[pending.Hosts[sample.host].Evidence] = true
	}
	if len(evidence) != 3 {
		t.Fatal("逐项结果必须能区分未写、已写与缺证")
	}

	rejected := func(t *testing.T, method string, err error) {
		t.Helper()
		if !errors.Is(err, errUnimplemented) {
			t.Fatalf("%s 未明确拒绝调用，得到 %v", method, err)
		}
	}
	_, err := panel.Submit(mcp.Action{Change: &add})
	rejected(t, "Submit", err)
	_, err = panel.Reload()
	rejected(t, "Reload", err)
	_, err = library.Save(add)
	rejected(t, "Save", err)
	_, err = library.Read()
	rejected(t, "Read", err)
	for _, sample := range samples {
		host := sample.host
		t.Run(string(host), func(t *testing.T) {
			delivery := pending.Hosts[host]
			change := mcp.Change{Kind: mcp.Revoke, Host: host, ServerID: server.ID, Before: &entry}
			_, err := library.Save(change)
			rejected(t, "Save", err)
			_, err = panel.Submit(mcp.Action{Change: &change})
			rejected(t, "Submit", err)
			for _, kind := range delivery.Actions {
				resolution := mcp.Resolution{Kind: kind, Host: host, Operation: delivery.Target.Operation}
				if kind == mcp.Cancel {
					resolution.Operation = pending.Change.Operation
				}
				_, err = library.Resolve(resolution)
				rejected(t, "Resolve", err)
				_, err = panel.Submit(mcp.Action{Resolution: &resolution})
				rejected(t, "Submit", err)
			}

			refuseFact := func(method string, fact mcp.HostFact, err error) {
				t.Helper()
				rejected(t, method, err)
				if fact.Evidence != mcp.WriteUnknown || fact.State == mcp.Managed || fact.Target.Host != host {
					t.Fatalf("%s 返回了无依据的事实或丢失了宿主", method)
				}
			}
			target := delivery.Target
			fact, err := projection.Inspect(target)
			refuseFact("Inspect", fact, err)
			write := mcp.PersonalChange{Target: target, Desired: &server}
			fact, err = projection.Apply(write)
			refuseFact("Apply", fact, err)

			preflight := target
			preflight.Operation = mcp.OperationID{RestoreOf: target.Operation.ID}
			fact, err = projection.Inspect(preflight)
			refuseFact("Inspect 恢复证据", fact, err)
			restore := mcp.OperationID{ID: "restore-" + string(host), RestoreOf: preflight.Operation.RestoreOf}
			fact, err = projection.RestoreLastWrite(host, restore)
			refuseFact("RestoreLastWrite", fact, err)

			fact, err = profile.Inspect([]byte(sample.original), target)
			refuseFact("HostProfile.Inspect", fact, err)
			merged, err := profile.Merge([]byte(sample.original), write)
			rejected(t, "HostProfile.Merge", err)
			if merged != nil {
				t.Fatal("拒绝合并时不得返回可替换的文档")
			}
		})
	}
	restore := mcp.Resolution{Kind: mcp.Restore, Operation: lastWrite.Operation}
	_, err = library.Resolve(restore)
	rejected(t, "Resolve 恢复", err)
	_, err = panel.Submit(mcp.Action{Resolution: &restore})
	rejected(t, "Submit 恢复", err)

	checkSources(t, loc, command)

	for _, sample := range samples {
		got, err := os.ReadFile(filepath.Join(loc.Home, sample.path))
		if err != nil || string(got) != sample.original {
			t.Errorf("%s 宿主原文未保留，读取错误 %v", sample.host, err)
		}
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("命令启动计数应为零，启动标记检查结果 %v", err)
	}
	if files, err := os.ReadDir(loc.ConfigDir); err != nil || len(files) != 0 {
		t.Fatalf("应用目录应为空，得到 %v，错误 %v", files, err)
	}
	t.Log("四端拒绝桩无成功证据，宿主原文不变，应用目录为空，命令启动数为零")
}

// checkSources 核对 M04 来源合同：四端事实、复核组、视图摘要与逐组结果经公开签名传递，
// 拒绝桩上任何正例断言都不能通过。
func checkSources(t *testing.T, loc personal.Locations, command string) {
	t.Helper()
	var newDiscovery mcp.NewDiscovery = func(personal.Locations, mcp.SourceProjection, mcp.Library) mcp.Discovery {
		return unavailableDiscovery{}
	}
	var enumerator mcp.SourceProjection = unavailable{}
	var library mcp.SourceLibrary = unavailable{}
	discovery := newDiscovery(loc, enumerator, unavailable{})
	var panel mcp.SourcePanel = unavailablePanel{library}

	hosts := []mcp.AgentHost{personal.Claude, personal.Codex, personal.Pi, personal.Antigravity}
	scope := mcp.PersonalScope{Hosts: hosts}
	const secret, digest = "sk-样例明文", "digest-本轮内容"
	link := definition.Stdio{Command: command, Args: []string{"--mode", ""}, Env: map[string]string{"TOKEN": "${TOKEN}"}}
	echo := definition.Definition{Name: "local-echo", Link: link}
	facts := map[mcp.AgentHost]mcp.PersonalEntries{}
	unverified := &mcp.Failure{Code: mcp.SourceUnverified, Reason: "缺少宿主读回，只能查看。", Remedy: "保持只读。"}
	colored := definition.Definition{Name: "colored", Link: definition.Stdio{Command: command, Env: map[string]string{"COLOR": secret}}}
	for _, host := range hosts {
		facts[host] = mcp.PersonalEntries{Host: host, Path: string(host) + "/个人配置", State: mcp.HostListed, Entries: []mcp.PersonalEntry{
			{Key: "local-echo", Definition: &echo, Enabled: true, Origin: mcp.UnknownSource, Digest: digest, Problem: unverified},
			{Key: "colored", Definition: &colored, Enabled: true, Origin: mcp.UnknownSource, Digest: digest, Problem: unverified},
		}}
	}
	codex := facts[personal.Codex]
	codex.Entries = []mcp.PersonalEntry{
		{Key: "local-echo", Definition: &echo, Enabled: true, Origin: mcp.DirectPersonal, Digest: digest},
		{Key: "only-file", Enabled: true, Origin: mcp.UnknownSource, Problem: unverified},
	}
	facts[personal.Codex] = codex

	group := mcp.ConfirmedGroup{
		Selection: "scan-1/local-echo", Scope: scope, Definition: echo,
		Sources: []mcp.SourceBinding{{Host: personal.Codex, Path: codex.Path, Key: "local-echo", Origin: mcp.DirectPersonal, Digest: digest}},
	}
	missing := mcp.ConfirmedGroup{Selection: "scan-1/only-file", Scope: scope}
	report := mcp.Report{Rows: []mcp.SourceRow{
		{Selection: group.Selection, Name: echo.Name, Transport: "stdio", Arguments: len(link.Args), References: len(link.Env),
			Sources: []mcp.RowSource{{Host: personal.Codex, Origin: mcp.DirectPersonal, Enabled: true}}, Capability: mcp.Importable},
		{Name: "only-file", Capability: mcp.ReadOnlySource, Reason: unverified,
			Sources: []mcp.RowSource{{Host: personal.Codex, Origin: mcp.UnknownSource, Enabled: true}}},
		{Name: "colored", Transport: "stdio", References: 1, Capability: mcp.ReadOnlySource, Reason: unverified,
			Sources: []mcp.RowSource{{Host: personal.Claude, Origin: mcp.UnknownSource, Enabled: true}}},
	}}
	for _, host := range hosts {
		report.Hosts = append(report.Hosts, mcp.HostRead{Host: host, State: facts[host].State})
	}

	// 视图类型不含定义、连接、原文或摘要字段，展示值里也找不到命令、参数、引用、摘要和凭据。
	for _, view := range []reflect.Type{reflect.TypeOf(mcp.Report{}), reflect.TypeOf(mcp.HostRead{}), reflect.TypeOf(mcp.SourceRow{}), reflect.TypeOf(mcp.RowSource{})} {
		for i := range view.NumField() {
			field := view.Field(i)
			if field.Name == "Digest" || field.Name == "Definition" || field.Type == reflect.TypeOf(definition.Definition{}) {
				t.Errorf("视图类型 %s 暴露了 %s", view.Name(), field.Name)
			}
		}
	}
	shown := fmt.Sprintf("%+v", report)
	for _, hidden := range []string{command, "--mode", "${TOKEN}", digest, secret} {
		if strings.Contains(shown, hidden) {
			t.Errorf("视图摘要泄露了 %q", hidden)
		}
	}

	// 正例断言：读到四端、可选行能换出复核组、导入得到稳定 ID。拒绝桩上必须全部失败。
	listed := func(r mcp.Report) error {
		for _, read := range r.Hosts {
			if read.State != mcp.HostListed {
				return fmt.Errorf("%s 未列出", read.Host)
			}
		}
		if len(r.Hosts) != len(hosts) {
			return errors.New("宿主数不符")
		}
		return nil
	}
	imported := func(r mcp.ImportResult, err error) error {
		if err != nil || r.ServerID == "" || (r.Status != mcp.Created && r.Status != mcp.Existing) {
			return fmt.Errorf("未导入：%s，%v", r.Status, err)
		}
		return nil
	}
	if listed(report) != nil {
		t.Fatal("正例断言在合成样本上应通过")
	}
	if imported(mcp.ImportResult{Status: mcp.Created, ServerID: "A"}, nil) != nil {
		t.Fatal("导入正例断言在合成结果上应通过")
	}

	got := discovery.Sources(scope)
	if listed(got) == nil || len(got.Rows) != 0 {
		t.Fatal("拒绝桩的扫描结果不能通过正例断言")
	}
	for _, read := range got.Hosts {
		if read.Problem == nil {
			t.Fatalf("%s 的拒绝缺少原因", read.Host)
		}
	}
	for _, host := range hosts {
		entries, err := enumerator.Enumerate(host)
		if !errors.Is(err, errUnimplemented) || entries.Host != host || entries.State == mcp.HostListed || len(entries.Entries) != 0 {
			t.Fatalf("%s 的 Enumerate 未明确拒绝", host)
		}
	}
	if _, err := discovery.Confirm(group.Selection); !errors.Is(err, errUnimplemented) {
		t.Fatalf("Confirm 未明确拒绝，得到 %v", err)
	}

	received = nil
	for _, candidate := range []mcp.ConfirmedGroup{group, missing} {
		for name, call := range map[string]func(mcp.ConfirmedGroup) (mcp.ImportResult, error){
			"Library.Import": library.Import, "Panel.Import": panel.Import,
		} {
			result, err := call(candidate)
			if !errors.Is(err, errUnimplemented) || result.ServerID != "" || imported(result, err) == nil {
				t.Fatalf("%s 在拒绝桩上返回了成功结果 %+v", name, result)
			}
		}
	}
	if len(received) != 4 || !reflect.DeepEqual(received[0], group) || !reflect.DeepEqual(received[2], missing) {
		t.Fatalf("复核组未原样传递，收到 %d 组", len(received))
	}
	args := received[0].Definition.Link.(definition.Stdio).Args
	if len(args) != 2 || args[1] != "" || received[0].Definition.Link.(definition.Stdio).Env["TOKEN"] != "${TOKEN}" {
		t.Fatal("空参数或同名引用在传递中丢失")
	}
}
