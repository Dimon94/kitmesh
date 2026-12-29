package library_test

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
)

// goTool 在测试改写 PATH 前解析。
var goTool, _ = exec.LookPath("go")

var codexOnly = mcp.PersonalScope{Hosts: []mcp.AgentHost{personal.Codex}}

func (s *scan) registryPath() string {
	return filepath.Join(s.loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
}

func (s *scan) registry(t *testing.T) []byte {
	t.Helper()
	raw, err := os.ReadFile(s.registryPath())
	if os.IsNotExist(err) {
		return nil
	}
	must(t, err)
	return raw
}

// confirm 扫描并换出指定名称的复核组。
func confirm(t *testing.T, d mcp.Discovery, scope mcp.PersonalScope, name string) mcp.ConfirmedGroup {
	t.Helper()
	row := rows(d.Sources(scope))[name]
	if row.Capability != mcp.Importable {
		t.Fatalf("%s 不可导入: %+v", name, row)
	}
	g, err := d.Confirm(row.Selection)
	must(t, err)
	return g
}

func importer(lib mcp.Library) mcp.SourceLibrary { return lib.(mcp.SourceLibrary) }

// confirmAndImport 按窗口提交路径先确认本轮选择，再逐组导入。
func confirmAndImport(d mcp.Discovery, lib mcp.Library, selection mcp.SelectionID) (mcp.ImportResult, error) {
	group, err := d.Confirm(selection)
	if err != nil {
		return mcp.ImportResult{Status: mcp.Rejected}, err
	}
	return importer(lib).Import(group)
}

func named(snap mcp.Snapshot, name string) []mcp.Entry {
	var out []mcp.Entry
	for _, e := range snap.Entries {
		if e.Server.Name == name {
			out = append(out, e)
		}
	}
	return out
}

// noClaim 核对导入结果零分配、零归属。
func noClaim(t *testing.T, s *scan, snap mcp.Snapshot) {
	t.Helper()
	for _, e := range snap.Entries {
		if len(e.Server.Assignments) != 0 {
			t.Fatalf("%s 被追加分配: %v", e.Server.Name, e.Server.Assignments)
		}
	}
	if raw := s.registry(t); bytes.Contains(raw, []byte(`"Personal"`)) {
		t.Fatal("登记出现宿主归属")
	}
}

// allowedCalls 核对 Codex 查询只限版本、列表与本组键。
func allowedCalls(t *testing.T, s *scan, keys ...string) {
	t.Helper()
	allowed := []string{"--version", "mcp list --json"}
	for _, k := range keys {
		allowed = append(allowed, "mcp get "+k+" --json")
	}
	for _, c := range s.calls(t) {
		if !slices.Contains(allowed, c) {
			t.Fatalf("Codex 查询超出允许范围: %q", c)
		}
	}
}

// twoCodex 换成按键回放的假 Codex，个人表含 local-echo 与 second-echo 两个直连项。
func (s *scan) twoCodex(t *testing.T) {
	t.Helper()
	src := filepath.Join(s.root, "fake2", "main.go")
	s.write(t, src, fmt.Sprintf(`package main

import (
	"os"
	"path/filepath"
	"strings"
)

func main() {
	call := strings.Join(os.Args[1:], " ")
	log, _ := os.OpenFile(%q, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	log.WriteString(call + "\n")
	log.Close()
	file := map[string]string{"--version": "version", "mcp list --json": "list.json"}[call]
	if strings.HasPrefix(call, "mcp get ") && strings.HasSuffix(call, " --json") {
		file = "get-" + strings.TrimSuffix(strings.TrimPrefix(call, "mcp get "), " --json") + ".json"
	}
	raw, err := os.ReadFile(filepath.Join(%q, file))
	if file == "" || err != nil {
		os.Exit(9)
	}
	os.Stdout.Write(raw)
}
`, filepath.Join(s.root, "calls"), s.root))
	build := exec.Command(goTool, "build", "-o", filepath.Join(s.root, "bin", "codex"), src)
	build.Env = append(os.Environ(), "GOFLAGS=", "GO111MODULE=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("构建假 Codex 失败: %v\n%s", err, out)
	}
	s.twoArgs(t, `["--mode", ""]`, `["--mode",""]`)
}

// twoArgs 设定 second-echo 在个人表与 Codex 读回中的参数；local-echo 固定。
func (s *scan) twoArgs(t *testing.T, table, readback string) {
	t.Helper()
	s.write(t, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), fmt.Sprintf(`[mcp_servers.local-echo]
command = %q
args = ["--mode", ""]
env_vars = ["TOKEN"]

[mcp_servers.second-echo]
command = %q
args = %s
env_vars = ["TOKEN"]
`, s.sentinel, s.sentinel, table))
	transport := func(args string) string {
		return fmt.Sprintf(`{"type":"stdio","command":%q,"args":%s,"env":null,"env_vars":["TOKEN"],"cwd":null}`, s.sentinel, args)
	}
	item := func(name, args string) string {
		return `{"name":"` + name + `","enabled":true,"disabled_reason":null,"transport":` + transport(args) + `,"startup_timeout_sec":null,"tool_timeout_sec":null,"auth_status":"unsupported"}`
	}
	get := func(name, args string) string {
		return `{"name":"` + name + `","enabled":true,"disabled_reason":null,"transport":` + transport(args) + `,"enabled_tools":null,"disabled_tools":null,"startup_timeout_sec":null,"tool_timeout_sec":null}`
	}
	must(t, os.WriteFile(filepath.Join(s.root, "list.json"), []byte("["+item("local-echo", `["--mode",""]`)+","+item("second-echo", readback)+"]"), 0o600))
	must(t, os.WriteFile(filepath.Join(s.root, "get-local-echo.json"), []byte(get("local-echo", `["--mode",""]`)), 0o600))
	must(t, os.WriteFile(filepath.Join(s.root, "get-second-echo.json"), []byte(get("second-echo", readback)), 0o600))
}

func echoInput(s *scan, name, args, notes string) mcp.Draft {
	return mcp.Draft{Input: definition.JSONInput(fmt.Sprintf(`{"name":%q,"command":%q,"args":%s,"env":{"TOKEN":"${TOKEN}"}%s}`, name, s.sentinel, args, notes))}
}

func libraryOnly(d mcp.Draft) mcp.Change {
	d.Assigned = map[mcp.AgentHost]struct{}{}
	return mcp.Change{Kind: mcp.Add, Draft: d}
}

func TestImportS2CopiesDefinitionOnce(t *testing.T) {
	s := newScan(t)
	s.codexTable(t, `["--mode", ""]`, "")
	d, lib := s.discovery()
	g := confirm(t, d, allHosts, "local-echo")

	res, err := importer(lib).Import(g)
	if err != nil || res.Status != mcp.Created || res.ServerID == "" {
		t.Fatalf("导入失败: %+v %v", res, err)
	}
	// 重开：新实例读回同一 ID。
	_, reopened := s.discovery()
	snap := read(t, reopened)
	got := named(snap, "local-echo")
	if len(snap.Entries) != 1 || len(got) != 1 || got[0].Server.ID != res.ServerID || !got[0].Server.Enabled || snap.Pending != nil {
		t.Fatalf("登记不符: %+v", snap)
	}
	link, _ := got[0].Server.Definition.Link.(definition.Stdio)
	if !slices.Equal(link.Args, []string{"--mode", ""}) || link.Env["TOKEN"] != "${TOKEN}" || link.Command != s.sentinel {
		t.Fatalf("定义未原样复制: %+v", link)
	}
	noClaim(t, s, snap)
	registry := s.registry(t)
	if snap.LastWrite != nil {
		t.Fatal("导入产生上次写入")
	}
	row := rows(d.Sources(allHosts))["local-echo"]
	if row.Capability != mcp.AlreadyInLibrary || len(row.Sources) != 1 || row.Sources[0].Origin != mcp.DirectPersonal {
		t.Fatalf("重扫未见已入库: %+v", row)
	}
	allowedCalls(t, s, "local-echo")
	s.untouched(t, registry)
	if entries, _ := os.ReadDir(filepath.Join(s.loc.ConfigDir, "com.dimon.kitmesh", "mcp")); len(entries) != 1 || entries[0].Name() != "library" {
		t.Fatalf("产生宿主回执或阶段目录: %v", entries)
	}
}

func TestImportS3ConcurrentWindows(t *testing.T) {
	s := newScan(t)
	s.codexTable(t, `["--mode", ""]`, "")
	d, lib := s.discovery()
	g := confirm(t, d, allHosts, "local-echo")

	// 两个窗口持同一确认：一次 Created、一次 Existing，ID 相同。
	_, other := s.discovery()
	var wg sync.WaitGroup
	results := make([]mcp.ImportResult, 2)
	errs := make([]error, 2)
	for i, l := range []mcp.Library{lib, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = importer(l).Import(g)
		}()
	}
	wg.Wait()
	statuses := []mcp.ImportStatus{results[0].Status, results[1].Status}
	slices.Sort(statuses)
	want := []mcp.ImportStatus{mcp.Created, mcp.Existing}
	slices.Sort(want)
	if errs[0] != nil || errs[1] != nil || !slices.Equal(statuses, want) || results[0].ServerID != results[1].ServerID {
		t.Fatalf("并发结果不符: %+v %v", results, errs)
	}
	registry := s.registry(t)
	before, err := os.Stat(s.registryPath())
	must(t, err)
	if res, err := importer(lib).Import(g); err != nil || res.Status != mcp.Existing || res.ServerID != results[0].ServerID {
		t.Fatalf("重复提交: %+v %v", res, err)
	}
	after, err := os.Stat(s.registryPath())
	must(t, err)
	if !os.SameFile(before, after) || !bytes.Equal(registry, s.registry(t)) {
		t.Fatal("Existing 仍替换了登记")
	}
	if n := len(read(t, lib).Entries); n != 1 {
		t.Fatalf("登记 %d 项", n)
	}
	s.untouched(t, registry)
}

func TestImportS3CrossProcessBusy(t *testing.T) {
	// 另一进程持锁：Busy，无 ID，不重试。
	fresh := newScan(t)
	fresh.codexTable(t, `["--mode", ""]`, "")
	fd, flib := fresh.discovery()
	fg := confirm(t, fd, allHosts, "local-echo")
	must(t, os.MkdirAll(filepath.Dir(fresh.registryPath()), 0o700))
	release := holdLock(t, fresh.registryPath()+".lock")
	res, err := importer(flib).Import(fg)
	if res.Status != mcp.Busy || res.ServerID != "" || failure(t, err, mcp.RegistrationBusy) == nil || fresh.registry(t) != nil {
		t.Fatalf("争锁结果不符: %+v %v", res, err)
	}
	release()
	fg = confirm(t, fd, allHosts, "local-echo")
	res, err = importer(flib).Import(fg)
	if err != nil || res.Status != mcp.Created {
		t.Fatalf("释放后导入失败: %+v %v", res, err)
	}
	if got := named(read(t, flib), "local-echo"); len(got) != 1 || got[0].Server.ID != res.ServerID {
		t.Fatalf("释放后登记不符: %+v", got)
	}
	fresh.untouched(t, fresh.registry(t))
}

// holdLock 另起本测试二进制持有登记锁，返回释放函数。
func holdLock(t *testing.T, path string) func() {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run", "^TestHelperHoldLock$")
	cmd.Env = append(os.Environ(), "KITMESH_HOLD_LOCK="+path)
	stdin, err := cmd.StdinPipe()
	must(t, err)
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "locked" {
		t.Fatalf("持锁进程未就绪: %q %v", line, err)
	}
	return func() {
		stdin.Close()
		must(t, cmd.Wait())
	}
}

func TestHelperHoldLock(t *testing.T) {
	path := os.Getenv("KITMESH_HOLD_LOCK")
	if path == "" {
		t.Skip("仅供持锁子进程")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	must(t, err)
	must(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX))
	fmt.Println("locked")
	bufio.NewReader(os.Stdin).ReadString('\n')
	f.Close()
}

func TestImportS5NameJudgement(t *testing.T) {
	t.Run("Pi 等价占位整组拒绝", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		g := confirm(t, d, allHosts, "local-echo")
		save(t, lib, libraryOnly(echoInput(s, "local_echo", `["--other"]`, "")))
		registry := s.registry(t)
		res, err := importer(lib).Import(g)
		if res.Status != mcp.Rejected || res.ServerID == "" && failure(t, err, mcp.NameConflict) == nil {
			t.Fatalf("等价名未拒绝: %+v %v", res, err)
		}
		if res.ServerID != "" || len(read(t, lib).Entries) != 1 {
			t.Fatal("拒绝时产生登记")
		}
		s.untouched(t, registry)
	})
	t.Run("同名异参整组拒绝", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		g := confirm(t, d, allHosts, "local-echo")
		save(t, lib, libraryOnly(echoInput(s, "local-echo", `["--mode"]`, "")))
		registry := s.registry(t)
		res, err := importer(lib).Import(g)
		if res.Status != mcp.Rejected || res.ServerID != "" || failure(t, err, mcp.NameConflict) == nil {
			t.Fatalf("同名异参未拒绝: %+v %v", res, err)
		}
		s.untouched(t, registry)
	})
	t.Run("异名同连接独立", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		kept := save(t, lib, libraryOnly(echoInput(s, "echo-copy", `["--mode",""]`, ""))).Entries[0].Server.ID
		g := confirm(t, d, allHosts, "local-echo")
		res, err := importer(lib).Import(g)
		snap := read(t, lib)
		if err != nil || res.Status != mcp.Created || res.ServerID == kept || len(snap.Entries) != 2 {
			t.Fatalf("异名同连接未独立: %+v %v %+v", res, err, snap)
		}
	})
	t.Run("既有同定义只读并保留原项", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		g := confirm(t, d, allHosts, "local-echo")
		stored := save(t, lib, libraryOnly(echoInput(s, "local-echo", `["--mode",""]`, `,"notes":"keep me"`))).Entries[0]
		registry := s.registry(t)
		// 另一窗口核对已入库状态，保留原窗口的同轮确认。
		other, _ := s.discovery()
		if row := rows(other.Sources(allHosts))["local-echo"]; row.Capability != mcp.AlreadyInLibrary || row.Selection != "" {
			t.Fatalf("既有项可选: %+v", row)
		}
		res, err := importer(lib).Import(g)
		if err != nil || res.Status != mcp.Existing || res.ServerID != stored.Server.ID {
			t.Fatalf("既有项结果不符: %+v %v", res, err)
		}
		got := named(read(t, lib), "local-echo")
		if len(got) != 1 || got[0].Server.Definition.Notes != "keep me" {
			t.Fatalf("备注丢失: %+v", got)
		}
		s.untouched(t, registry)
	})
}

func TestImportS6KeepsFirstGroup(t *testing.T) {
	s := newScan(t)
	s.twoCodex(t)
	d, lib := s.discovery()
	report := d.Sources(codexOnly)
	first, err := d.Confirm(rows(report)["local-echo"].Selection)
	must(t, err)
	second, err := d.Confirm(rows(report)["second-echo"].Selection)
	must(t, err)

	created, err := importer(lib).Import(first)
	if err != nil || created.Status != mcp.Created {
		t.Fatalf("首组导入失败: %+v %v", created, err)
	}
	// 次组提交前被外改。
	s.twoArgs(t, `["--mode", "x"]`, `["--mode","x"]`)
	registry := s.registry(t)
	res, err := importer(lib).Import(second)
	if res.Status != mcp.Rejected || res.ServerID != "" || failure(t, err, mcp.SourceChanged) == nil {
		t.Fatalf("外改次组未拒绝: %+v %v", res, err)
	}
	if !bytes.Equal(registry, s.registry(t)) {
		t.Fatal("拒绝时改写登记")
	}
	snap := read(t, lib)
	if len(snap.Entries) != 1 || snap.Entries[0].Server.ID != created.ServerID {
		t.Fatalf("首组未保留: %+v", snap)
	}
	// 修复重扫：首组已入库，次组按新定义可选一次。
	got := rows(d.Sources(codexOnly))
	if got["local-echo"].Capability != mcp.AlreadyInLibrary || got["second-echo"].Capability != mcp.Importable {
		t.Fatalf("重扫不符: %+v", got)
	}
	again, err := d.Confirm(got["second-echo"].Selection)
	must(t, err)
	if res, err := importer(lib).Import(again); err != nil || res.Status != mcp.Created {
		t.Fatalf("重扫后次组导入失败: %+v %v", res, err)
	}
	snap = read(t, lib)
	if len(named(snap, "local-echo")) != 1 || len(named(snap, "second-echo")) != 1 || len(snap.Entries) != 2 {
		t.Fatalf("重复登记: %+v", snap)
	}
	noClaim(t, s, snap)
	allowedCalls(t, s, "local-echo", "second-echo")
	s.untouched(t, s.registry(t))
}

func TestImportS7KeepsReferenceWithoutLeak(t *testing.T) {
	s := newScan(t)
	s.codexTable(t, `["--mode", ""]`, "")
	d, lib := s.discovery()
	g := confirm(t, d, allHosts, "local-echo")
	t.Setenv("TOKEN", "expanded-secret")
	if res, err := importer(lib).Import(g); err != nil || res.Status != mcp.Created {
		t.Fatalf("导入失败: %+v %v", res, err)
	}
	if raw := s.registry(t); !bytes.Contains(raw, []byte("${TOKEN}")) || bytes.Contains(raw, []byte("expanded-secret")) {
		t.Fatal("引用未原文保留或被展开")
	}
	// 拒绝错误不带命令、参数、引用或摘要。
	s.codexTable(t, `["--mode", "y"]`, "")
	s.codex(t, "codex-cli 0.180.0", `["--mode","y"]`)
	_, err := importer(lib).Import(g)
	for _, leak := range []string{s.sentinel, "--mode", "${TOKEN}", "expanded-secret", g.Sources[0].Digest} {
		if err == nil || strings.Contains(fmt.Sprintf("%v %+v", err, err), leak) {
			t.Fatalf("错误泄露 %q: %v", leak, err)
		}
	}
}

func TestImportS8RejectsBlockedLibrary(t *testing.T) {
	t.Run("待办", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		g := confirm(t, d, allHosts, "local-echo")
		// Claude 个人配置所在目录不可写，分配交付失败后留下待办。
		claude := filepath.Join(s.loc.Home, ".claude.json")
		s.write(t, claude, `{}`)
		must(t, os.Chmod(s.loc.Home, 0o500))
		t.Cleanup(func() { os.Chmod(s.loc.Home, 0o700) })
		_, _ = lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.JSONInput(`{"name":"other","command":"other-mcp"}`), Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}}}})
		must(t, os.Chmod(s.loc.Home, 0o700))
		before := read(t, lib)
		if before.Pending == nil {
			t.Skip("Unknown：交付失败未留下待办，无法在本夹具构造")
		}
		registry := s.registry(t)
		res, err := importer(lib).Import(g)
		if res.Status != mcp.Rejected || res.ServerID != "" || failure(t, err, mcp.RegistrationChanged) == nil {
			t.Fatalf("待办时未拒绝: %+v %v", res, err)
		}
		_, reopened := s.discovery()
		if after := read(t, reopened); after.Pending == nil || len(after.Entries) != len(before.Entries) || !bytes.Equal(registry, s.registry(t)) {
			t.Fatal("拒绝改动了待办或登记")
		}
	})
	t.Run("暂停拒绝且无成功ID", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		g := confirm(t, d, allHosts, "local-echo")
		stored := save(t, lib, libraryOnly(echoInput(s, "local-echo", `["--mode",""]`, ""))).Entries[0]
		paused := save(t, lib, action(mcp.Pause, stored)).Entries[0]
		registry := s.registry(t)
		res, err := importer(lib).Import(g)
		if res.Status != mcp.Rejected || res.ServerID != "" || err == nil || err.(*mcp.Failure).Remedy == "" {
			t.Fatalf("暂停项结果不符: %+v %v", res, err)
		}
		if got := named(read(t, lib), "local-echo"); len(got) != 1 || got[0].Server.ID != paused.Server.ID || got[0].Server.Enabled {
			t.Fatalf("暂停项被改: %+v", got)
		}
		s.untouched(t, registry)
	})
	t.Run("归属争议", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		g := confirm(t, d, allHosts, "local-echo")
		// 以同名异值占住 Claude 原键，分配后该端为 Occupied。
		s.write(t, filepath.Join(s.loc.Home, ".claude.json"), `{"mcpServers":{"local-echo":{"command":"someone-else"}}}`)
		_, serr := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: echoInput(s, "local-echo", `["--mode",""]`, "").Input, Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}}}})
		// 同名占位使新增停在待办，该端争议由待办承载。
		snap := read(t, lib)
		if serr == nil || snap.Pending == nil || len(snap.Entries) != 0 {
			t.Fatalf("未形成归属争议: %v %+v", serr, snap)
		}
		registry := s.registry(t)
		res, err := importer(lib).Import(g)
		if res.Status != mcp.Rejected || res.ServerID != "" || failure(t, err, mcp.RegistrationChanged) == nil {
			t.Fatalf("争议时未拒绝: %+v %v", res, err)
		}
		if _, reopened := s.discovery(); read(t, reopened).Pending == nil || !bytes.Equal(registry, s.registry(t)) {
			t.Fatal("拒绝改动了登记")
		}
	})
	t.Run("登记替换失败", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		save(t, lib, libraryOnly(echoInput(s, "unrelated", `[]`, "")))
		g := confirm(t, d, allHosts, "local-echo")
		registry := s.registry(t)
		dir := filepath.Dir(s.registryPath())
		must(t, os.Chmod(dir, 0o500))
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
		res, err := importer(lib).Import(g)
		must(t, os.Chmod(dir, 0o700))
		if res.Status != mcp.Rejected || res.ServerID != "" || err == nil {
			t.Fatalf("替换失败未拒绝: %+v %v", res, err)
		}
		_, reopened := s.discovery()
		if snap := read(t, reopened); len(snap.Entries) != 1 || !bytes.Equal(registry, s.registry(t)) {
			t.Fatalf("替换失败留下半组: %+v", snap)
		}
		// 重启后重扫可正常导入一次。
		g = confirm(t, d, allHosts, "local-echo")
		if res, err := importer(reopened).Import(g); err != nil || res.Status != mcp.Created {
			t.Fatalf("修复后导入失败: %+v %v", res, err)
		}
	})
}

func TestImportS10StaleSelectionRejected(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(t *testing.T, s *scan)
	}{
		{"同键少一个空参数", func(t *testing.T, s *scan) { s.codexTable(t, `["--mode"]`, "") }},
		{"只剩文件", func(t *testing.T, s *scan) { s.codex(t, "codex-cli 0.180.0", `["--mode"]`) }},
		{"个人表删除", func(t *testing.T, s *scan) {
			must(t, os.Remove(filepath.Join(os.Getenv("CODEX_HOME"), "config.toml")))
			delete(s.files, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"))
		}},
		{"重键", func(t *testing.T, s *scan) {
			s.write(t, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), "[mcp_servers.local-echo]\ncommand = \"x\"\n[mcp_servers.local-echo]\ncommand = \"y\"\n")
		}},
		{"更换启动命令", func(t *testing.T, s *scan) {
			s.write(t, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), "[mcp_servers.local-echo]\ncommand = \"npx\"\nargs = [\"-y\", \"mcp-remote\", \"https://example.invalid/mcp\"]\n")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScan(t)
			s.codexTable(t, `["--mode", ""]`, "")
			d, lib := s.discovery()
			g := confirm(t, d, allHosts, "local-echo")
			c.change(t, s)
			res, err := importer(lib).Import(g)
			if res.Status != mcp.Rejected || res.ServerID != "" || err == nil {
				t.Fatalf("旧选择未拒绝: %+v %v", res, err)
			}
			s.untouched(t, nil)
		})
	}
	t.Run("失去范围", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode", ""]`, "")
		d, lib := s.discovery()
		g := confirm(t, d, allHosts, "local-echo")
		g.Scope = mcp.PersonalScope{Hosts: []mcp.AgentHost{personal.Claude}}
		if res, err := importer(lib).Import(g); res.Status != mcp.Rejected || err == nil {
			t.Fatalf("失去范围未拒绝: %+v %v", res, err)
		}
		s.untouched(t, nil)
	})
}

// TestImportBoundedR3R4 穷举四个事件的全部次序：双确认重复提交、外改、提交中断、重启。
// 每步后断言同名至多一个 ID、零分配零归属、登记只在 Created 时替换。
func TestImportBoundedR3R4(t *testing.T) {
	s := newScan(t)
	events := []string{"double", "external", "interrupt", "restart"}
	dir := filepath.Dir(s.registryPath())
	for _, order := range permutations(events) {
		t.Run(strings.Join(order, ">"), func(t *testing.T) {
			must(t, os.RemoveAll(dir))
			s.codexTable(t, `["--mode", ""]`, "")
			s.codex(t, "codex-cli 0.180.0", `["--mode",""]`)
			d, lib := s.discovery()
			g1 := confirm(t, d, allHosts, "local-echo")
			g2 := g1
			ids := map[string]bool{}
			submit := func(l mcp.Library, g mcp.ConfirmedGroup) {
				before := s.registry(t)
				res, err := importer(l).Import(g)
				switch res.Status {
				case mcp.Created, mcp.Existing:
					if err != nil || res.ServerID == "" {
						t.Fatalf("成功无 ID: %+v %v", res, err)
					}
					ids[res.ServerID] = true
				default:
					if err == nil || res.ServerID != "" {
						t.Fatalf("失败带 ID: %+v %v", res, err)
					}
				}
				if res.Status != mcp.Created && !bytes.Equal(before, s.registry(t)) {
					t.Fatalf("%s 仍替换登记", res.Status)
				}
			}
			for _, e := range order {
				switch e {
				case "double":
					submit(lib, g1)
					submit(lib, g2)
				case "external":
					s.codexTable(t, `["--mode", "z"]`, "")
					s.codex(t, "codex-cli 0.180.0", `["--mode","z"]`)
					submit(lib, g1)
				case "interrupt":
					must(t, os.MkdirAll(dir, 0o700))
					lock, err := os.OpenFile(s.registryPath()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
					must(t, err)
					lock.Close()
					must(t, os.Chmod(dir, 0o500))
					submit(lib, g1)
					must(t, os.Chmod(dir, 0o700))
				case "restart":
					d, lib = s.discovery()
					if row := rows(d.Sources(allHosts))["local-echo"]; row.Capability == mcp.Importable {
						g, err := d.Confirm(row.Selection)
						must(t, err)
						submit(lib, g)
					}
				}
				snap := read(t, lib)
				if n := len(named(snap, "local-echo")); n > 1 || len(ids) > 1 {
					t.Fatalf("同名出现多个 ID: %d %v", n, ids)
				}
				noClaim(t, s, snap)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(s.root, "started")); !os.IsNotExist(err) {
		t.Fatal("服务器被启动")
	}
}

func permutations(items []string) [][]string {
	if len(items) <= 1 {
		return [][]string{slices.Clone(items)}
	}
	var out [][]string
	for i := range items {
		rest := append(slices.Clone(items[:i]), items[i+1:]...)
		for _, p := range permutations(rest) {
			out = append(out, append([]string{items[i]}, p...))
		}
	}
	return out
}

func TestDiscoveryRejectsUnsafeLaunch(t *testing.T) {
	for _, c := range []struct{ name, command, args string }{
		{"URL用户信息", "demo", `["https://demo:synthetic@example.invalid/path"]`},
		{"URL查询", "demo", `["--url=https://example.invalid/?key=synthetic"]`},
		{"命令模板", "${UNRESOLVED_ROOT}/server", `[]`},
		{"命令路径", "/token=sk-synthetic/server", `[]`},
		{"分离值", "demo", `["--key","synthetic"]`},
		{"内联值", "demo", `["--api-key=synthetic"]`},
		{"认证头", "demo", `["--header","Authorization: Basic synthetic"]`},
		{"路径", "demo", `["example.invalid/path?token=synthetic"]`},
		{"单花括号", "demo", `["{env:ROOT}/synthetic"]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScan(t)
			s.sentinel = c.command
			s.codexTable(t, c.args, "")
			s.codex(t, "codex-cli 0.180.0", c.args)
			r := checkRejectedSource(t, s)
			raw, err := json.Marshal(r)
			must(t, err)
			if len(s.calls(t)) != 0 || !strings.Contains(reason(r).Remedy, "${VAR}") || bytes.Contains(raw, []byte("synthetic")) {
				t.Fatal("凭据进入查询、泄漏或缺少引用提示")
			}
		})
	}
}

func TestDiscoveryRedactsInvalidKey(t *testing.T) {
	s := newScan(t)
	s.write(t, filepath.Join(s.loc.Home, ".claude.json"), `{"mcpServers":{"https://demo:synthetic@example.invalid":{"command":"demo"}}}`)
	d, _ := s.discovery()
	report := d.Sources(allHosts)
	raw, err := json.Marshal(report)
	must(t, err)
	if len(report.Rows) != 1 || report.Rows[0].Capability != mcp.ReadOnlySource || report.Rows[0].Reason == nil || bytes.Contains(raw, []byte("synthetic")) {
		t.Fatal("无效键未脱敏或缺少只读提示")
	}
}

func TestDiscoveryRequiresUnambiguousReadback(t *testing.T) {
	for _, c := range []struct{ file, old, new string }{
		{"list.json", `"enabled":true`, `"enabled":false,"enabled":true`},
		{"get.json", `"type":"stdio"`, `"type":"http","type":"stdio"`},
		{"get.json", `"enabled":true,`, ""},
	} {
		t.Run(c.file, func(t *testing.T) {
			s := newScan(t)
			s.codexTable(t, `["--mode",""]`, "")
			for _, p := range []string{filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), filepath.Join(s.root, "list.json"), filepath.Join(s.root, "get.json")} {
				raw, err := os.ReadFile(p)
				must(t, err)
				v := strings.ReplaceAll(string(raw), `["TOKEN"]`, `[]`)
				if filepath.Base(p) == c.file {
					v = strings.Replace(v, c.old, c.new, 1)
				}
				s.write(t, p, v)
			}
			d, _ := s.discovery()
			r := rows(d.Sources(allHosts))["local-echo"]
			if r.Capability != mcp.ReadOnlySource || r.Selection != "" || reason(r).Code != mcp.SourceUnverified {
				t.Fatal("缺证或重键仍可选择")
			}
		})
	}
}

func TestImportBindsScan(t *testing.T) {
	t.Run("重扫", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode",""]`, "")
		d, lib := s.discovery()
		g := confirm(t, d, allHosts, "local-echo")
		d.Sources(allHosts)
		res, err := importer(lib).Import(g)
		if res.Status != mcp.Rejected || res.ServerID != "" || err == nil {
			t.Fatal("重扫前的确认组仍可提交")
		}
		s.untouched(t, nil)
	})
	t.Run("跨窗口", func(t *testing.T) {
		s := newScan(t)
		s.codexTable(t, `["--mode",""]`, "")
		first, _ := s.discovery()
		id := rows(first.Sources(allHosts))["local-echo"].Selection
		args := `["--mode","x"]`
		s.codexTable(t, args, "")
		s.codex(t, "codex-cli 0.180.0", args)
		d, lib := s.discovery()
		next := rows(d.Sources(allHosts))["local-echo"].Selection
		res, err := confirmAndImport(d, lib, id)
		if id == "" || next == "" || id == next || res.Status != mcp.Rejected || res.ServerID != "" || err == nil {
			t.Fatal("另一窗口接受了旧选择")
		}
		s.untouched(t, nil)
	})
}

func TestImportChecksPiOutsideFilter(t *testing.T) {
	s := newScan(t)
	s.codexTable(t, `["--mode",""]`, "")
	d, lib := s.discovery()
	g := confirm(t, d, codexOnly, "local-echo")
	s.write(t, filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "mcp.json"), `{"mcpServers":{"local_echo":{"command":"other"}}}`)
	res, err := importer(lib).Import(g)
	if res.Status != mcp.Rejected || res.ServerID != "" || err == nil {
		t.Error("确认未检查 Pi 占位")
	}
	r := rows(d.Sources(codexOnly))["local-echo"]
	if r.Capability != mcp.ReadOnlySource || reason(r).Code != mcp.NameConflict {
		t.Error("筛选绕过 Pi 占位")
	}
	s.untouched(t, nil)
}

func TestImportIsolatesUnrelatedDrift(t *testing.T) {
	s := newScan(t)
	d, lib := s.discovery()
	save(t, lib, mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.JSONInput(`{"name":"other","command":"demo"}`), Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}}}})
	s.write(t, filepath.Join(s.loc.Home, ".claude.json"), `{"mcpServers":{"other":{"command":"changed"}}}`)
	s.codexTable(t, `["--mode",""]`, "")
	rr := rows(d.Sources(allHosts))
	if rr["other"].Capability != mcp.ReadOnlySource || rr["other"].Sources[0].Origin != mcp.KitMeshDrifted {
		t.Fatal("漂移项未隔离")
	}
	g, err := d.Confirm(rr["local-echo"].Selection)
	must(t, err)
	res, err := importer(lib).Import(g)
	must(t, err)
	if res.Status != mcp.Created || res.ServerID == "" {
		t.Fatal("无关组未登记")
	}
	s.untouched(t, s.registry(t))
}

func checkRejectedSource(t *testing.T, s *scan) mcp.SourceRow {
	t.Helper()
	d, lib := s.discovery()
	r := rows(d.Sources(allHosts))["local-echo"]
	res, err := confirmAndImport(d, lib, r.Selection)
	if r.Capability != mcp.ReadOnlySource || r.Selection != "" || reason(r).Code != mcp.SourceUnverified ||
		err == nil || res.Status != mcp.Rejected || res.ServerID != "" {
		t.Fatalf("缺证入口未拒绝：%s，提交结果 %s", r.Capability, res.Status)
	}
	s.untouched(t, nil)
	return r
}

func TestImportPersonalArguments(t *testing.T) {
	s := newScan(t)
	s.sentinel = "npx"
	args := `["mcp-remote","--stdio","blue sky",""]`
	s.codexTable(t, args, "")
	s.codex(t, "codex-cli 0.180.0", args)
	d, lib := s.discovery()
	report := d.Sources(allHosts)
	raw, err := json.Marshal(report)
	must(t, err)
	if bytes.Contains(raw, []byte("blue sky")) || bytes.Contains(raw, []byte("npx")) {
		t.Fatal("报告泄漏启动内容")
	}
	res, err := confirmAndImport(d, lib, rows(report)["local-echo"].Selection)
	if err != nil || res.Status != mcp.Created {
		t.Fatal("普通个人入口未登记")
	}
	link := read(t, lib).Entries[0].Server.Link.(definition.Stdio)
	if link.Command != s.sentinel || !slices.Equal(link.Args, []string{"mcp-remote", "--stdio", "blue sky", ""}) {
		t.Fatal("启动内容变化")
	}
	s.untouched(t, s.registry(t))
}

func TestImportOptionalReadback(t *testing.T) {
	s := newScan(t)
	s.codexTable(t, `["--mode",""]`, "")
	for _, path := range []string{filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), filepath.Join(s.root, "list.json"), filepath.Join(s.root, "get.json")} {
		raw, err := os.ReadFile(path)
		must(t, err)
		v := strings.Replace(string(raw), `["TOKEN"]`, `["BBB","AAA"]`, 1)
		v = strings.Replace(v, `"env":null,`, "", 1)
		v = strings.Replace(v, `,"cwd":null`, "", 1)
		s.write(t, path, v)
	}
	d, lib := s.discovery()
	res, err := importer(lib).Import(confirm(t, d, allHosts, "local-echo"))
	if err != nil || res.Status != mcp.Created {
		t.Fatal("可选字段缺失或引用顺序导致导入失败")
	}
}

func TestImportRevisedPersonalSources(t *testing.T) {
	for _, c := range []struct {
		name, command, args string
		want                mcp.ImportStatus
	}{
		{"自带", "/Applications/ChatGPT.app/Contents/Resources/cua_node/bin/node_repl", `[]`, mcp.Rejected},
		{"相对路径", "./Codex Computer Use.app/Contents/SharedSupport/SkyComputerUseClient", `["mcp"]`, mcp.Rejected},
		{"运行时", "/openai/codex/runtimes/node", `[]`, mcp.Rejected},
		{"商店", "C:/WindowsApps/OpenAI.Codex_1.0_x64/client", `[]`, mcp.Rejected},
		{"Magpie包", "/Applications/Magpie.app/Contents/MacOS/magpie", `[]`, mcp.Rejected},
		{"Magpie等号", "npx", `["--url=http://127.0.0.1:3425/mcp/run/demo"]`, mcp.Rejected},
		{"连字符值", "demo", `["--token","-synthetic"]`, mcp.Rejected},
		{"空用户名连接串", "demo", `["redis://:synthetic@example.invalid:6379"]`, mcp.Rejected},
		{"点号分离值", "demo", `["--auth.token","synthetic"]`, mcp.Rejected},
		{"点号等号值", "demo", `["--auth.token=synthetic"]`, mcp.Rejected},
		{"无协议连接串", "demo", `["u:synthetic@tcp(example.invalid)/db"]`, mcp.Rejected},
		{"Magpie地址", "runner", `["http://127.0.0.1:3425/mcp/run/demo"]`, mcp.Rejected},
		{"同名", "magpie", `["--stdio"]`, mcp.Created},
		{"驼峰", "demo", `["--githubToken","synthetic"]`, mcp.Rejected},
		{"组合词", "demo", `["--openaiApiKey=synthetic"]`, mcp.Rejected},
		{"口令", "demo", `["--passphrase","synthetic"]`, mcp.Rejected},
		{"JSON", "demo", `["{\"token\":\"synthetic\"}"]`, mcp.Rejected},
		{"私钥", "demo", `["--private-key","synthetic"]`, mcp.Rejected},
		{"Google", "demo", `["AIza` + strings.Repeat("A", 35) + `"]`, mcp.Rejected},
		{"GitLab", "demo", `["glpat-` + strings.Repeat("A", 20) + `"]`, mcp.Rejected},
		{"Stripe", "demo", `["sk_live_` + strings.Repeat("A", 24) + `"]`, mcp.Rejected},
		{"AWS", "demo", `["ASIA` + strings.Repeat("A", 16) + `"]`, mcp.Rejected},
		{"npm", "demo", `["npm_` + strings.Repeat("A", 36) + `"]`, mcp.Rejected},
		{"HF", "demo", `["hf_` + strings.Repeat("A", 34) + `"]`, mcp.Rejected},
		{"JWT", "demo", `["eyJ` + strings.Repeat("A", 18) + ".eyJ" + strings.Repeat("B", 18) + `.syntheticdemo"]`, mcp.Rejected},
		{"格式", "demo", `["Basic U1lOVEhFVElD"]`, mcp.Rejected},
		{"包名", "demo", `["npm:demo-server@latest"]`, mcp.Created},
		{"镜像", "demo", `["demo/server:1.2@sha256:0123"]`, mcp.Created},
		{"普通值", "demo", `["demo-sk-tools"]`, mcp.Created},
		{"开关", "demo", `["--no-token","--stdio"]`, mcp.Created},
		{"TOML", "demo", `["blue sky",""]`, mcp.Created},
		{"缺类型", "demo", `[]`, mcp.Rejected},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newScan(t)
			s.sentinel = c.command
			s.codexTable(t, c.args, "")
			s.codex(t, "codex-cli 0.180.0", c.args)
			switch c.name {
			case "TOML":
				s.write(t, filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"), "[mcp_servers.local-echo]\ncommand='demo'\nargs=[\n'blue sky',\n'',\n]\nenv_vars=['TOKEN']\n")
			case "缺类型":
				p := filepath.Join(s.root, "get.json")
				raw, err := os.ReadFile(p)
				must(t, err)
				s.write(t, p, strings.Replace(string(raw), `"type":"stdio",`, "", 1))
			}
			d, lib := s.discovery()
			r := rows(d.Sources(allHosts))["local-echo"]
			res, err := confirmAndImport(d, lib, r.Selection)
			reg := s.registry(t)
			if res.Status != c.want {
				t.Fatalf("提交结果 %s", res.Status)
			}
			if c.want == mcp.Created {
				must(t, err)
				if res.ServerID == "" || !bytes.Contains(reg, []byte(res.ServerID)) || !bytes.Contains(reg, []byte(c.args)) {
					t.Fatal("登记未保留参数或 ID")
				}
			} else {
				if err == nil || r.Capability != mcp.ReadOnlySource || r.Reason == nil || len(reg) != 0 || strings.Contains(fmt.Sprint(r, err), "synthetic") {
					t.Fatal("拒绝时泄漏、落盘或缺只读原因")
				}
				if strings.HasPrefix(c.name, "Magpie") && (r.Sources[0].Origin != mcp.ExternalManager || r.Sources[0].Manager != "Magpie") {
					t.Fatal("缺少管理器来源")
				}
			}
			s.untouched(t, reg)
		})
	}
}
