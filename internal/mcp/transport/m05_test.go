package transport_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// report 是合成子进程写给测试的观察记录，只含合成目录和进程号。
type report struct {
	PID, Grandchild int
	Env             map[string]string
	Dir, Locked     string
}

var reportKeys = []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "TMPDIR", "TMP", "TEMP", "M05_MODE", "SECRET"}

// TestM05Child 是受控 stdio 对端。M05_MODE 决定行为，全部写入只落在 Transport 提供的隔离目录或测试临时目录。
func TestM05Child(t *testing.T) {
	mode := os.Getenv("M05_MODE")
	if mode == "" {
		return
	}
	if mode == "sleep" {
		time.Sleep(time.Hour)
		os.Exit(0)
	}
	args := os.Args
	out, toolName := args[len(args)-2], args[len(args)-1]
	grandchild := exec.Command(os.Args[0], "-test.run=^TestM05Child$")
	grandchild.Env = append(os.Environ(), "M05_MODE=sleep")
	if mode == "detach" {
		detach(grandchild)
	}
	if err := grandchild.Start(); err != nil {
		os.Exit(5)
	}
	dir, _ := os.Getwd()
	r := report{PID: os.Getpid(), Grandchild: grandchild.Process.Pid, Env: map[string]string{}, Dir: dir}
	for _, key := range reportKeys {
		if value, ok := os.LookupEnv(key); ok {
			r.Env[key] = value
		}
	}
	if mode == "lock" || mode == "lock-bad" {
		r.Locked = filepath.Join(dir, "locked")
		_ = os.Mkdir(r.Locked, 0o700)
		_ = os.WriteFile(filepath.Join(r.Locked, "held"), []byte("x"), 0o600)
		_ = os.Chmod(filepath.Join(r.Locked, "held"), 0o400)
		_ = os.Chmod(r.Locked, 0o500)
	}
	raw, _ := json.Marshal(r)
	_ = os.WriteFile(out+".report", raw, 0o600)
	methods, _ := os.Create(out + ".methods")
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var req message
		_ = json.Unmarshal(scanner.Bytes(), &req)
		fmt.Fprintln(methods, req.Method)
		switch {
		case mode == "hang":
		case req.Method == "initialize" && mode == "lock-bad":
			fmt.Println(reply(req.ID, initialized("1999-01-01")))
		case req.Method == "initialize":
			fmt.Println(reply(req.ID, initialized(current)))
		case req.Method == "tools/list" && req.Params == nil:
			fmt.Println(reply(req.ID, `{"tools":[{"name":"`+toolName+`","inputSchema":{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer"}},"required":["query"]}}],"nextCursor":"p2"}`))
		case req.Method == "tools/list":
			fmt.Println(reply(req.ID, `{"tools":[]}`))
		}
	}
	// 标准输入关闭后仍不退出，证明释放靠进程树终止而非对端自愿退出。
	time.Sleep(time.Hour)
}

func childDefinition(t *testing.T, mode, toolName string, env map[string]string) (definition.Definition, string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "child")
	values := map[string]string{"M05_MODE": mode}
	for key, value := range env {
		values[key] = value
	}
	return definition.Definition{Name: toolName, Link: definition.Stdio{Command: self, Args: []string{"-test.run=^TestM05Child$", "--", out, toolName}, Env: values}}, out
}

func readReport(t *testing.T, out string) report {
	t.Helper()
	var r report
	deadline := time.Now().Add(5 * time.Second)
	for {
		raw, err := os.ReadFile(out + ".report")
		if err == nil && json.Unmarshal(raw, &r) == nil {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatal("子进程未写观察记录")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// assertReleased 核对进程树和隔离目录均已归零，且未发生工具调用。
func assertReleased(t *testing.T, r report, out string) {
	t.Helper()
	for _, pid := range []int{r.PID, r.Grandchild} {
		if alive(pid) {
			t.Errorf("进程 %d 在释放后仍存活", pid)
		}
	}
	if _, err := os.Stat(filepath.Dir(r.Dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("隔离目录未删除：%v", err)
	}
	methods, _ := os.ReadFile(out + ".methods")
	if strings.Contains(string(methods), "tools/call") {
		t.Error("列举会话发出了工具调用")
	}
}

// resolved 展开符号链接，消除临时目录在部分平台上的别名差异。
func resolved(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("隔离路径不存在：%v", err)
	}
	return real
}

func TestM05S1IsolatedStdio(t *testing.T) {
	home := os.Getenv("HOME")
	var roots []string
	var pids []int
	for round, name := range []string{"search", "lookup"} {
		d, out := childDefinition(t, "serve", name, map[string]string{"SECRET": "${TEST_VALUE}"})
		s, err := transport.Open(t.Context(), d, lookup)
		if err != nil {
			t.Fatal(err)
		}
		tools, err := s.ListTools(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := `{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer"}},"required":["query"]}`
		if len(tools) != 1 || tools[0].Name != name || string(tools[0].InputSchema) != want {
			t.Fatalf("第 %d 轮工具定义不符：%+v", round+1, tools)
		}
		r := readReport(t, out)
		root := filepath.Dir(r.Dir)
		for _, key := range reportKeys[:10] {
			if !strings.HasPrefix(resolved(t, r.Env[key]), resolved(t, root)) {
				t.Errorf("%s 未指向本会话隔离目录", key)
			}
		}
		if err := s.Close(); err != nil {
			t.Fatalf("清理未确认：%v", err)
		}
		if r.Env["SECRET"] != "synthetic-value" || r.Env["M05_MODE"] != "serve" {
			t.Error("显式变量未按本次会话展开")
		}
		methods, _ := os.ReadFile(out + ".methods")
		if strings.Count(string(methods), "initialize\n") != 1 || strings.Count(string(methods), "tools/list\n") != 2 {
			t.Errorf("握手或分页次数不符：%q", methods)
		}
		assertReleased(t, r, out)
		roots, pids = append(roots, root), append(pids, r.PID)
	}
	if roots[0] == roots[1] || pids[0] == pids[1] {
		t.Error("两轮复用了目录或进程")
	}
	if os.Getenv("HOME") != home {
		t.Error("全局环境被改动")
	}
}

func TestM05S6CancelStdio(t *testing.T) {
	t.Run("handshake", func(t *testing.T) {
		d, out := childDefinition(t, "hang", "search", nil)
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			readReport(t, out)
			cancel()
		}()
		_, err := transport.Open(ctx, d, nil)
		assertFailure(t, err, transport.StageInitialize, transport.Canceled)
		var cleanup *transport.Cleanup
		if errors.As(err, &cleanup) {
			t.Fatalf("已释放仍返回凭据：%v", cleanup)
		}
		assertReleased(t, readReport(t, out), out)
	})
	t.Run("list", func(t *testing.T) {
		d, out := childDefinition(t, "serve", "search", nil)
		s, err := transport.Open(t.Context(), d, nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err = s.ListTools(ctx)
		assertFailure(t, err, transport.StageList, transport.Canceled)
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		assertReleased(t, readReport(t, out), out)
	})
}

func unlock(t *testing.T, r report) {
	t.Helper()
	if err := os.Chmod(r.Locked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(r.Locked, "held"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertBlocked(t *testing.T, cleanup *transport.Cleanup) {
	t.Helper()
	if len(cleanup.Resources) != 1 || cleanup.Resources[0] != transport.ResourceDirectory {
		t.Fatalf("受阻资源类别不符：%v", cleanup.Resources)
	}
	if !errors.Is(cleanup.Check(), cleanup) {
		t.Fatal("受阻时 Check 未返回原凭据")
	}
	select {
	case <-cleanup.Released:
		t.Fatal("受阻时已报告释放")
	default:
	}
}

func assertCheckReleases(t *testing.T, cleanup *transport.Cleanup) {
	t.Helper()
	if err := cleanup.Check(); err != nil {
		t.Fatalf("解除占用后 Check 仍失败：%v", err)
	}
	select {
	case <-cleanup.Released:
	default:
		t.Fatal("Released 未关闭")
	}
	if err := cleanup.Check(); err != nil {
		t.Fatal(err)
	}
}

func TestM05S11BlockedCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 只读属性不阻止目录删除，受阻清理由类 Unix 平台目录权限验证")
	}
	t.Run("close", func(t *testing.T) {
		d, out := childDefinition(t, "lock", "search", nil)
		s, err := transport.Open(t.Context(), d, nil)
		if err != nil {
			t.Fatal(err)
		}
		r := readReport(t, out)
		var cleanup *transport.Cleanup
		if err := s.Close(); !errors.As(err, &cleanup) {
			t.Fatalf("目录占用时 Close 未返回凭据：%v", err)
		}
		assertBlocked(t, cleanup)
		if again := s.Close(); !errors.Is(again, cleanup) {
			t.Fatal("重复 Close 未返回同一凭据")
		}
		for _, pid := range []int{r.PID, r.Grandchild} {
			if alive(pid) {
				t.Errorf("进程 %d 未回收", pid)
			}
		}
		unlock(t, r)
		assertCheckReleases(t, cleanup)
		assertReleased(t, r, out)
	})
	t.Run("open", func(t *testing.T) {
		d, out := childDefinition(t, "lock-bad", "search", nil)
		_, err := transport.Open(t.Context(), d, nil)
		assertFailure(t, err, transport.StageInitialize, transport.ProtocolError)
		var cleanup *transport.Cleanup
		if !errors.As(err, &cleanup) {
			t.Fatalf("Open 失败未同时返回凭据：%v", err)
		}
		assertBlocked(t, cleanup)
		r := readReport(t, out)
		unlock(t, r)
		select {
		case <-cleanup.Released:
		case <-time.After(5 * time.Second):
			t.Fatal("解除占用后后台未完成释放")
		}
		assertReleased(t, r, out)
	})
}

func TestM05S12IsolationKeys(t *testing.T) {
	external := t.TempDir()
	keys := []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "TMPDIR", "TMP", "TEMP"}
	if runtime.GOOS == "windows" {
		keys = append(keys, "tmp", "Home")
	}
	for _, key := range keys {
		var queries atomic.Int32
		counting := func(name string) (string, bool) {
			queries.Add(1)
			return lookup(name)
		}
		d, out := childDefinition(t, "serve", "search", map[string]string{key: external, "SECRET": "${TEST_VALUE}"})
		_, err := transport.Open(t.Context(), d, counting)
		assertFailure(t, err, transport.StageLookup, transport.IsolationConflict)
		var failure *transport.Failure
		errors.As(err, &failure)
		if failure.Variable != key || strings.Contains(err.Error(), external) {
			t.Errorf("%s：冲突报告未只报键名：%v", key, err)
		}
		if queries.Load() != 0 {
			t.Errorf("%s：冲突后仍查询变量", key)
		}
		if _, err := os.Stat(out + ".report"); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s：冲突后仍启动进程", key)
		}
	}
	if entries, _ := os.ReadDir(external); len(entries) != 0 {
		t.Error("外部目录被写入")
	}
	d, out := childDefinition(t, "serve", "search", nil)
	s, err := transport.Open(t.Context(), d, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := readReport(t, out)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	assertReleased(t, r, out)
}

// connTracker 在对端记录连接建立与关闭，用于确认请求、事件流和空闲连接都已释放。
type connTracker struct {
	mu     sync.Mutex
	active map[net.Conn]bool
}

func (c *connTracker) state(conn net.Conn, state http.ConnState) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch state {
	case http.StateNew:
		c.active[conn] = true
	case http.StateClosed, http.StateHijacked:
		delete(c.active, conn)
	}
}

func (c *connTracker) waitIdle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c.mu.Lock()
		n := len(c.active)
		c.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("对端仍有 %d 条连接未关闭", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func trackedServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *connTracker) {
	tracker := &connTracker{active: map[net.Conn]bool{}}
	server := httptest.NewUnstartedServer(handler)
	server.Config.ConnState = tracker.state
	server.Start()
	t.Cleanup(server.Close)
	return server, tracker
}

func TestM05S2RemoteRelease(t *testing.T) {
	t.Run("http", func(t *testing.T) {
		var calls atomic.Int32
		server, tracker := trackedServer(t, func(w http.ResponseWriter, r *http.Request) {
			var req message
			_ = json.NewDecoder(r.Body).Decode(&req)
			switch req.Method {
			case "initialize":
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", reply(req.ID, initialized(current)))
			case "notifications/initialized":
				w.WriteHeader(202)
			case "tools/list":
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, reply(req.ID, `{"tools":[`+tool+`]}`))
			default:
				calls.Add(1)
				w.WriteHeader(400)
			}
		})
		s, err := transport.Open(t.Context(), definition.Definition{Link: definition.HTTP{URL: server.URL}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if tools, err := s.ListTools(t.Context()); err != nil || len(tools) != 1 {
			t.Fatalf("列举失败：%v", err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		tracker.waitIdle(t)
		if calls.Load() != 0 {
			t.Error("列举会话发出了额外请求")
		}
	})
	t.Run("sse", func(t *testing.T) {
		responses := make(chan string, 1)
		server, tracker := trackedServer(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "event: endpoint\ndata: /inbox\n\n")
				w.(http.Flusher).Flush()
				for {
					select {
					case result := <-responses:
						fmt.Fprintf(w, "event: message\ndata: %s\n\n", result)
						w.(http.Flusher).Flush()
					case <-r.Context().Done():
						return
					}
				}
			}
			var req message
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(202)
			switch req.Method {
			case "initialize":
				responses <- reply(req.ID, initialized(legacy))
			case "tools/list":
				responses <- reply(req.ID, `{"tools":[`+tool+`]}`)
			}
		})
		s, err := transport.Open(t.Context(), definition.Definition{Link: definition.SSE{URL: server.URL + "/events"}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ListTools(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		tracker.waitIdle(t)
	})
	t.Run("sse-missing-endpoint", func(t *testing.T) {
		server, tracker := trackedServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": no endpoint\n\n")
		})
		_, err := transport.Open(t.Context(), definition.Definition{Link: definition.SSE{URL: server.URL}}, nil)
		assertFailure(t, err, transport.StageConnect, transport.MissingEndpoint)
		var cleanup *transport.Cleanup
		if errors.As(err, &cleanup) {
			t.Fatalf("已释放仍返回凭据：%v", cleanup)
		}
		tracker.waitIdle(t)
	})
}
