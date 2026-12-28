package library_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	projpkg "github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestM02ReadEvidence(t *testing.T) {
	loc := isolated(t)
	t.Setenv("CODEX_HOME", filepath.Join(loc.Home, ".codex"))
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(loc.Home, ".pi", "agent"))
	proj := projpkg.New(loc)
	original := mcp.LocalServer{ID: "A", Definition: definition.Definition{Name: "demo", Link: definition.Stdio{Command: "demo-mcp", Args: []string{"blue sky", ""}}}, Enabled: true,
		Assignments: map[mcp.AgentHost]struct{}{personal.Claude: {}}}
	claude := filepath.Join(loc.Home, ".claude.json")
	fact, err := proj.Apply(mcp.PersonalChange{
		Target:  mcp.PersonalTarget{ServerID: "A", Host: personal.Claude, Name: "demo", Operation: mcp.OperationID{ID: "legacy-write"}},
		Desired: &original,
	})
	if err != nil || fact.Evidence != mcp.Written {
		t.Fatalf("合成旧入口写入失败，%v", err)
	}
	db := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
	seed, err := json.Marshal(map[string]any{"Records": []any{map[string]any{
		"Server": original, "Version": 1, "Ownership": fact.Target.Ownership, "Unverified": false,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, db, string(seed))
	open := func() mcp.Library { return library.New(loc, projpkg.New(loc)) }
	at := func(path string) []byte {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	evidence := map[string]any{}
	show := func(name string, snap mcp.Snapshot) {
		t.Helper()
		raw, err := json.Marshal(snap)
		if err != nil {
			t.Fatal(err)
		}
		raw = bytes.ReplaceAll(raw, []byte(loc.Home), []byte("<isolated-home>"))
		raw = bytes.ReplaceAll(raw, []byte(loc.ConfigDir), []byte("<isolated-config>"))
		var redacted any
		if err := json.Unmarshal(raw, &redacted); err != nil {
			t.Fatal(err)
		}
		hideOwnership(redacted)
		evidence[name] = redacted
	}
	old := read(t, open())
	if !bytes.Equal(seed, at(db)) || len(old.Entries) != 1 || old.Entries[0].Hosts[personal.Claude].State != mcp.Managed {
		t.Fatal("旧登记读取改盘或丢失 Claude Code 原归属")
	}
	show("旧登记", old)
	evidence["旧登记合成输入"] = map[string]any{"Records": []any{map[string]any{
		"Server": original, "Version": 1, "Ownership": "<redacted>", "Unverified": false,
	}}}
	originalHost := at(claude)
	originalFile, err := os.Stat(claude)
	if err != nil {
		t.Fatal(err)
	}
	s := old
	for _, host := range []personal.Host{personal.Codex, personal.Pi, personal.Antigravity} {
		s = save(t, open(), mcp.Change{Kind: mcp.Assign, Host: host, ServerID: "A", Before: &s.Entries[0]})
	}
	s = read(t, open())
	entry := s.Entries[0]
	currentFile, err := os.Stat(claude)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Server.ID != "A" || !slices.Equal(entry.Server.Link.(definition.Stdio).Args, []string{"blue sky", ""}) || len(entry.Server.Assignments) != 4 ||
		!bytes.Equal(originalHost, at(claude)) || !os.SameFile(originalFile, currentFile) {
		t.Fatal("追加分配丢失身份、参数或重写了 Claude Code")
	}
	var persisted struct{ Records []map[string]json.RawMessage }
	if err := json.Unmarshal(at(db), &persisted); err != nil || len(persisted.Records) != 1 ||
		persisted.Records[0]["Ownership"] != nil || persisted.Records[0]["Personal"] == nil {
		t.Fatal("成功保存未采用逐宿主登记")
	}
	for host := range entry.Server.Assignments {
		if entry.Hosts[host].State != mcp.Managed {
			t.Fatalf("%s 未读回独立归属", host)
		}
	}
	show("同 ID 四端读回", s)
	stage := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "projection", "pi", "stage.json")
	if err := os.Remove(stage); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	s, err = open().Save(action(mcp.Pause, entry))
	failure(t, err, mcp.BackupFailed)
	s = read(t, open())
	entry = s.Entries[0]
	if entry.Server.Enabled || len(entry.Server.Assignments) != 4 || len(s.Pending.Hosts) != 1 ||
		entry.Hosts[personal.Pi].State != mcp.Managed || s.LastWrite != nil {
		t.Fatal("部分暂停未保留期望、Pi 残留或独立待办")
	}
	for _, host := range []personal.Host{personal.Claude, personal.Codex, personal.Antigravity} {
		if entry.Hosts[host].State != mcp.Missing {
			t.Fatalf("%s 已处理结果未保留", host)
		}
	}
	pi := s.Pending.Hosts[personal.Pi]
	if pi.Evidence != mcp.NotWritten || !slices.Equal(pi.Actions, []mcp.ResolutionKind{mcp.Retry}) {
		t.Fatal("部分暂停开放了非单项重试动作")
	}
	show("部分完成重开", s)
	if err := os.Remove(stage); err != nil {
		t.Fatal(err)
	}
	s, err = open().Resolve(mcp.Resolution{Kind: mcp.Retry, Host: personal.Pi, Operation: pi.Target.Operation})
	if err != nil || s.Pending != nil {
		t.Fatalf("仅重试 Pi 未结束待办，%v", err)
	}
	s = save(t, open(), mcp.Change{Kind: mcp.Revoke, Host: personal.Pi, ServerID: "A", Before: &s.Entries[0]})
	s = save(t, open(), action(mcp.Resume, s.Entries[0]))
	s = read(t, open())
	if !s.Entries[0].Server.Enabled || len(s.Entries[0].Server.Assignments) != 3 || s.Entries[0].Hosts[personal.Pi].State == mcp.Managed {
		t.Fatal("恢复重建了暂停时撤回的 Pi")
	}
	show("只恢复其余三端", s)
	raw, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("M02_READ_EVIDENCE %s", raw)
}

func hideOwnership(value any) {
	switch value := value.(type) {
	case map[string]any:
		delete(value, "Ownership")
		for _, field := range value {
			hideOwnership(field)
		}
	case []any:
		for _, item := range value {
			hideOwnership(item)
		}
	}
}

func TestM02RestorePreflightsAllHosts(t *testing.T) {
	for _, drift := range []bool{true, false} {
		name := "all-match"
		if drift {
			name = "pi-file-identity-changed"
		}
		t.Run(name, func(t *testing.T) {
			loc := isolated(t)
			t.Setenv("CODEX_HOME", filepath.Join(loc.Home, ".codex"))
			t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(loc.Home, ".pi", "agent"))
			files := map[mcp.AgentHost]string{
				personal.Claude:      filepath.Join(loc.Home, ".claude.json"),
				personal.Codex:       filepath.Join(loc.Home, ".codex", "config.toml"),
				personal.Pi:          filepath.Join(loc.Home, ".pi", "agent", "mcp.json"),
				personal.Antigravity: filepath.Join(loc.Home, ".gemini", "config", "mcp_config.json"),
			}
			open := func() mcp.Library { return library.New(loc, projpkg.New(loc)) }
			assigned := make(map[mcp.AgentHost]struct{})
			for host := range files {
				assigned[host] = struct{}{}
			}
			s := save(t, open(), mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "group", CommandLine: `demo-mcp "blue sky" ""`}, Assigned: assigned}})
			last := s.LastWrite.Operation
			if len(s.LastWrite.Targets) != len(files) {
				t.Fatal("恢复记录缺少逐项原操作")
			}
			other := save(t, open(), add("unrelated", false)).Entries[1]
			save(t, open(), edit(other, "unrelated", "updated"))

			if drift {
				path := files[personal.Pi]
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				swap := path + ".swap"
				testkit.Write(t, swap, string(raw))
				if err := os.Rename(swap, path); err != nil {
					t.Fatal(err)
				}
			}
			prior := map[string]os.FileInfo{}
			for _, path := range files {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				prior[path] = info
			}
			s, err := open().Resolve(mcp.Resolution{Kind: mcp.Restore, Operation: last})
			if drift {
				failure(t, err, mcp.FileChanged)
				if s.Pending != nil || s.LastWrite == nil || len(s.Entries) != 2 {
					t.Fatal("恢复预检失败改变了登记或待办")
				}
				for path, old := range prior {
					fresh, statErr := os.Stat(path)
					if statErr != nil || !os.SameFile(fresh, old) {
						t.Fatal("有宿主失配时仍开始了部分恢复")
					}
				}
				return
			}
			if err != nil || s.Pending != nil || s.LastWrite != nil || len(s.Entries) != 1 ||
				s.Entries[0].Server.ID != other.Server.ID || s.Entries[0].Server.Link.(definition.Stdio).Command != "updated" {
				t.Fatalf("多端恢复未回退关联登记或保护邻项，%v", err)
			}
			for path := range prior {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("恢复后原来缺失的配置仍存在")
				}
			}
		})
	}
}

func TestLegacyClaudeUnverifiedAndPending(t *testing.T) {
	t.Run("争议只归 Claude", func(t *testing.T) {
		loc := isolated(t)
		t.Setenv("CODEX_HOME", filepath.Join(loc.Home, ".codex"))
		db := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
		const old = `{"Records":[{"Server":{"ID":"A","Name":"demo","Command":"demo-mcp","Enabled":true,"Assignments":{"claude":{}}},"Version":3,"Unverified":true}]}`
		testkit.Write(t, db, old)
		l := library.New(loc, projpkg.New(loc))
		s := read(t, l)
		if raw, err := os.ReadFile(db); err != nil || string(raw) != old || !s.Entries[0].Hosts[personal.Claude].Unverified {
			t.Fatal("只读旧登记丢失其顶层未核实字段或落盘迁移")
		}
		s = save(t, l, mcp.Change{Kind: mcp.Assign, Host: personal.Codex, ServerID: "A", Before: &s.Entries[0]})
		if s.Entries[0].Hosts[personal.Codex].State != mcp.Managed || !s.Entries[0].Hosts[personal.Claude].Unverified {
			t.Fatal("其他宿主受阻或争议被覆盖")
		}
		_, err := l.Save(remove(s.Entries[0]))
		failure(t, err, mcp.TargetChanged)
		if got := read(t, library.New(loc, projpkg.New(loc))); got.Pending != nil || got.Entries[0].Version != s.Entries[0].Version {
			t.Fatal("争议登记被移除或产生了待办")
		}
	})
	t.Run("旧待办只补记", func(t *testing.T) {
		loc, stopped := isolated(t), host(t)
		target := mcp.PersonalTarget{ServerID: "A", Host: personal.Claude, Name: "demo", Operation: mcp.OperationID{ID: "legacy"}}
		server := mcp.LocalServer{ID: "A", Definition: definition.Definition{Name: "demo", Link: definition.Stdio{Command: "demo-mcp"}}, Enabled: true, Assignments: map[mcp.AgentHost]struct{}{personal.Claude: {}}}
		if _, err := stopped.Apply(mcp.PersonalChange{Target: target, Desired: &server}); err != nil {
			t.Fatal(err)
		}
		db := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
		old, err := json.Marshal(map[string]any{"Pending": map[string]any{
			"Change": mcp.RegistrationChange{Operation: target.Operation, After: &mcp.Entry{Server: server, Version: 1}},
			"Target": target, "Delivered": true,
		}})
		if err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, db, string(old))
		l := library.New(loc, stopped)
		want := pending(t, read(t, l), mcp.Written, mcp.CompleteRegistration)
		s := resolve(t, l, mcp.CompleteRegistration, want)
		if len(s.Entries) != 1 || s.Entries[0].Server.ID != "A" || stopped.attempts != 1 || stopped.writes != 1 {
			t.Fatal("旧待办补记时重复写入或换了身份")
		}
	})
}

func TestM02RenameAndRemoveKeepPartialResults(t *testing.T) {
	loc := isolated(t)
	t.Setenv("PI_CODING_AGENT_DIR", filepath.Join(loc.Home, ".pi", "agent"))
	piPath := filepath.Join(loc.Home, ".pi", "agent", "mcp.json")
	claudePath := filepath.Join(loc.Home, ".claude.json")
	testkit.Write(t, piPath, `{"mcpServers":{"taken":{"command":"external"}}}`)
	l := library.New(loc, projpkg.New(loc))
	s := save(t, l, mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "demo", CommandLine: "demo-mcp"},
		Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}, personal.Pi: {}}}})
	entry := s.Entries[0]
	s, err := l.Save(edit(entry, "taken", "demo-mcp changed"))
	failure(t, err, mcp.NameConflict)
	s = read(t, library.New(loc, projpkg.New(loc)))
	pi := s.Pending.Hosts[personal.Pi]
	if s.Entries[0].Server.Name != "taken" || s.Entries[0].Server.ID != entry.Server.ID ||
		s.Entries[0].Hosts[personal.Claude].State != mcp.Managed || s.Entries[0].Hosts[personal.Pi].State != mcp.Managed ||
		len(s.Pending.Hosts) != 1 || pi.Target.Name != "demo" || !slices.Equal(pi.Actions, []mcp.ResolutionKind{mcp.Retry}) {
		t.Fatal("改名冲突丢失已写结果、Pi 旧键或重试定位")
	}
	readFile := func(path string) []byte {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	claudeWritten := readFile(claudePath)
	var conf struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(readFile(piPath), &conf); err != nil || conf.Servers["demo"] == nil || conf.Servers["taken"] == nil {
		t.Fatal("Pi 冲突改写了旧键或外部占位")
	}
	delete(conf.Servers, "taken")
	patched, err := json.Marshal(conf)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, piPath, string(patched))
	s, err = l.Resolve(mcp.Resolution{Kind: mcp.Retry, Host: personal.Pi, Operation: pi.Target.Operation})
	if err != nil || s.Pending != nil || s.LastWrite.Targets[personal.Pi].Operation == pi.Target.Operation ||
		!bytes.Equal(claudeWritten, readFile(claudePath)) {
		t.Fatalf("改名重试重放了 Claude Code 或未换 Pi 子操作，%v", err)
	}

	stage := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "projection", "pi", "stage.json")
	if err := os.Remove(stage); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	s, err = l.Save(remove(s.Entries[0]))
	failure(t, err, mcp.BackupFailed)
	s = read(t, library.New(loc, projpkg.New(loc)))
	if len(s.Entries) != 1 || s.Entries[0].Hosts[personal.Claude].State != mcp.Missing ||
		s.Entries[0].Hosts[personal.Pi].State != mcp.Managed || s.LastWrite != nil ||
		!slices.Equal(s.Pending.Hosts[personal.Pi].Actions, []mcp.ResolutionKind{mcp.Retry}) {
		t.Fatal("部分移除提前删登记或丢失已撤除的事实")
	}
	if err := os.Remove(stage); err != nil {
		t.Fatal(err)
	}
	s, err = l.Resolve(mcp.Resolution{Kind: mcp.Retry, Host: personal.Pi, Operation: s.Pending.Hosts[personal.Pi].Target.Operation})
	if err != nil || len(s.Entries) != 0 || s.Pending != nil {
		t.Fatalf("剩余宿主移除后仍有登记或待办，%v", err)
	}
}
