package mcp_test

import (
	"errors"
	"os"
	"path/filepath"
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
