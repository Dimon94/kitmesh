package library_test

import (
	"errors"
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

func isolated(t *testing.T) personal.Locations {
	t.Helper()
	loc := testkit.New(t)
	t.Setenv("HOME", loc.Home)
	t.Setenv("CFFIXED_USER_HOME", loc.Home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(loc.Home, ".claude"))
	t.Setenv("XDG_CONFIG_HOME", loc.ConfigDir)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	return loc
}

func failure(t *testing.T, err error, code mcp.FailureCode) *mcp.Failure {
	t.Helper()
	var f *mcp.Failure
	if !errors.As(err, &f) || f.Code != code || f.Reason == "" || f.Remedy == "" {
		t.Fatalf("未返回可处理的 %s 错误", code)
	}
	return f
}

func TestS1ReadAndRejectInvalidDrafts(t *testing.T) {
	loc := isolated(t)
	lib := library.New(loc, nil)
	if s, err := lib.Read(); err != nil || len(s.Entries) != 0 || s.Pending != nil {
		t.Fatal("空库读取失败")
	}
	for _, bad := range []struct{ name, cmd, env, field string }{
		{"", "probe", "", "name"}, {"中文", "probe", "", "name"}, {"a.b", "probe", "", "name"}, {"a b", "probe", "", "name"},
		{"a", "  ", "", "command"}, {"a", `"" arg`, "", "command"}, {"a", `probe "open`, "", "command"},
		{"a", `"C:\Program Files\echo.exe`, "", "command"},
		{"a", "probe", "KEY=${BROKEN", "env"}, {"a", "probe", "1K=${KEY}", "env"}, {"a", "probe", "A=${K}\nB=${x y}", "env"},
	} {
		s, err := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: bad.name, CommandLine: bad.cmd, Environment: bad.env}, Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}}}})
		if failure(t, err, mcp.InvalidField).Field != bad.field || s.Pending != nil || len(s.Entries) > 0 {
			t.Fatalf("未定位 %s 或意外登记", bad.field)
		}
	}
	for _, dir := range []string{loc.Home, loc.ConfigDir} {
		if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
			t.Fatal("只读和校验不能写目录")
		}
	}
}

func save(t *testing.T, l mcp.Library, c mcp.Change) mcp.Snapshot {
	t.Helper()
	s, err := l.Save(c)
	if err != nil || s.Pending != nil {
		t.Fatalf("保存 %s 未完成", c.Kind)
	}
	return s
}

func read(t *testing.T, l mcp.Library) mcp.Snapshot {
	t.Helper()
	s, err := l.Read()
	if err != nil {
		t.Fatalf("重开失败，%v", err)
	}
	return s
}

func TestS5LibraryOnlyPreservesArguments(t *testing.T) {
	loc := isolated(t)
	t.Setenv("TEST_MODE", "private-test-value")
	draft := mcp.Draft{Input: definition.FormInput{Name: "echo_1-ok", CommandLine: `"/tmp/local probe" "blue sky" ""`, Environment: "MODE=${TEST_MODE}\nA=${OTHER}"}}
	first := save(t, library.New(loc, nil), mcp.Change{Kind: mcp.Add, Draft: draft})
	s := read(t, library.New(loc, nil))
	if len(s.Entries) != 1 || s.LastWrite != nil {
		t.Fatal("仅入库不应记录宿主写入")
	}
	a := s.Entries[0].Server
	if a.ID == "" || a.ID != first.Entries[0].Server.ID || !a.Enabled || len(a.Assignments) != 0 || a.Link.(definition.Stdio).Command != "/tmp/local probe" || !slices.Equal(a.Link.(definition.Stdio).Args, []string{"blue sky", ""}) || a.Link.(definition.Stdio).Env["MODE"] != "${TEST_MODE}" || a.Link.(definition.Stdio).Env["A"] != "${OTHER}" {
		t.Fatal("身份、参数或引用读回不符")
	}
	_, err := library.New(loc, nil).Save(mcp.Change{Kind: mcp.Add, Draft: draft})
	if f := failure(t, err, mcp.NameConflict); f.Field != "name" || strings.Contains(f.Reason, os.Getenv("TEST_MODE")) {
		t.Fatal("同名错误未定位或泄漏变量")
	}
}

func add(name string, assigned bool) mcp.Change {
	hosts := map[mcp.AgentHost]struct{}{}
	if assigned {
		hosts[personal.Claude] = struct{}{}
	}
	return mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Assigned: hosts, Input: definition.FormInput{Name: name, CommandLine: `probe "blue sky" ""`, Environment: "MODE=${TEST_MODE}"}}}
}

func action(kind mcp.ChangeKind, e mcp.Entry) mcp.Change {
	return mcp.Change{Kind: kind, ServerID: e.Server.ID, Before: &e, Host: personal.Claude}
}
func remove(e mcp.Entry) mcp.Change {
	return action(mcp.Remove, e)
}
func edit(e mcp.Entry, name, cmd string) mcp.Change {
	return mcp.Change{Kind: mcp.Edit, ServerID: e.Server.ID, Before: &e, Draft: mcp.Draft{Input: definition.FormInput{Name: name, CommandLine: cmd}}}
}

func TestS2S3S4S6AssignedLifecycle(t *testing.T) {
	loc, p := isolated(t), host(t)
	l := library.New(loc, p)
	id := save(t, l, add("echo", true)).Entries[0].Server.ID
	l = library.New(loc, p)
	s := read(t, l)
	if len(s.Entries) != 1 || s.Entries[0].Server.ID != id || s.Entries[0].Hosts[personal.Claude].State != mcp.Managed || !slices.Equal(s.Entries[0].Server.Link.(definition.Stdio).Args, []string{"blue sky", ""}) || s.Entries[0].Server.Link.(definition.Stdio).Env["MODE"] != "${TEST_MODE}" || len(p.keys) != 1 {
		t.Fatal("重开后入口、身份或参数不符")
	}
	s = save(t, l, edit(s.Entries[0], "renamed", "probe green"))
	a := s.Entries[0].Server
	if a.ID != id || len(a.Assignments) != 1 || !slices.Equal(a.Link.(definition.Stdio).Args, []string{"green"}) || p.request.Name != "echo" || len(p.keys) != 1 || p.keys["renamed"].ServerID != id {
		t.Fatal("改名丢失身份、参数或分配")
	}
	save(t, l, action(mcp.Pause, s.Entries[0]))
	l = library.New(loc, p)
	s = read(t, l)
	a = s.Entries[0].Server
	if a.Enabled || len(a.Assignments) != 1 || len(p.keys) != 0 {
		t.Fatal("暂停应保留分配并撤除入口")
	}
	s = save(t, l, action(mcp.Resume, s.Entries[0]))
	if len(p.keys) != 1 || p.keys["renamed"].ServerID != id {
		t.Fatal("恢复未重建唯一入口")
	}
	save(t, l, add("other", false))
	c := remove(s.Entries[0])
	c.Draft = mcp.Draft{Input: definition.FormInput{Name: "other", CommandLine: "invalid '"}}
	save(t, l, c)
	s = read(t, library.New(loc, p))
	if len(s.Entries) != 1 || s.Entries[0].Server.Name != "other" || len(p.keys) != 0 || s.LastWrite.After != nil || s.LastWrite.Before.Server.Name != "renamed" {
		t.Fatal("移除没有按原登记执行")
	}
}

func TestS5AssignmentIndependentOfSwitch(t *testing.T) {
	loc, p := isolated(t), host(t)
	l := library.New(loc, p)
	s := save(t, l, add("A", false))
	s = save(t, l, action(mcp.Assign, s.Entries[0]))
	s = save(t, l, action(mcp.Revoke, s.Entries[0]))
	if len(s.Entries[0].Server.Assignments) != 0 || len(p.keys) != 0 || p.writes != 2 {
		t.Fatal("撤回应保留定义")
	}
	s = save(t, l, action(mcp.Assign, s.Entries[0]))
	paused := save(t, l, action(mcp.Pause, s.Entries[0]))
	s = save(t, l, edit(paused.Entries[0], "new", "probe green"))
	s = save(t, l, action(mcp.Revoke, s.Entries[0]))
	save(t, l, action(mcp.Resume, s.Entries[0]))
	s = read(t, library.New(loc, p))
	a := s.Entries[0].Server
	if !a.Enabled || len(a.Assignments) != 0 || a.Name != "new" || len(p.keys) != 0 || p.attempts != 4 || s.LastWrite.Operation != paused.LastWrite.Operation {
		t.Fatal("暂停编辑或撤回改变了上次宿主写入")
	}
}

func TestS11NoLaunchOrExpansion(t *testing.T) {
	loc, p := isolated(t), host(t)
	marker := filepath.Join(loc.Home, "started")
	probe := filepath.Join(loc.Home, "invalid")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_MODE", "sentinel-"+filepath.Base(loc.Home))
	c := add("A", true)
	c.Draft.Input = definition.FormInput{Name: "A", CommandLine: probe, Environment: "MODE=${TEST_MODE}"}
	s := save(t, library.New(loc, p), c)
	if s.Entries[0].Hosts[personal.Claude].State != mcp.Managed || s.Entries[0].Hosts[personal.Claude].Problem != nil {
		t.Fatal("应仅报告配置读回")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("命令被启动")
	}
	if err := filepath.WalkDir(loc.ConfigDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if strings.Contains(string(b), os.Getenv("TEST_MODE")) {
			t.Fatal("展开值进入登记")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestM06RouteRegistration(t *testing.T) {
	loc := isolated(t)
	l := library.New(loc, nil)
	initial := read(t, l).Route
	if initial.On || initial.Telemetry || initial.Port != mcp.DefaultRoutePort || initial.Name != "kitmesh" {
		t.Fatal(initial)
	}
	route := mcp.RouteSettings{On: true, Port: 12345, Name: "shared", Connected: map[mcp.AgentHost]struct{}{personal.Claude: {}}, Telemetry: true}
	save(t, l, mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &initial, Route: route})
	s := save(t, l, add("a", false))
	c := action(mcp.SetServerRoute, s.Entries[0])
	c.Direct, c.KeepAlive = true, true
	save(t, l, c)
	got := read(t, library.New(loc, nil))
	if _, ok := got.Route.Connected[personal.Claude]; !ok || !got.Route.On || got.Route.Port != route.Port || got.Route.Name != route.Name || !got.Route.Telemetry || !got.Entries[0].Server.Direct || !got.Entries[0].Server.KeepAlive || got.LastWrite != nil {
		t.Fatal("路由设置未读回或产生了个人入口写入")
	}
	_, err := l.Save(mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &initial, Route: initial})
	failure(t, err, mcp.RegistrationChanged)
}
