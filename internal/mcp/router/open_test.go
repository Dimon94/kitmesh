package router

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

func TestHoldPipe(t *testing.T) {
	if os.Getenv("ROUTE_LOG") != "" {
		time.Sleep(6 * time.Second)
		os.Exit(0)
	}
}

func TestM06D2(t *testing.T) {
	f := setup(t)
	delete(f.Entries[0].Server.Assignments, "codex")
	f.Entries[0].Server.Link.(definition.Stdio).Env["ROUTE_TOOLS"] = "slow"
	f.start()
	a, b := f.agent("claude"), f.agent("codex")
	a.list("a__slow")
	req, err := http.NewRequest("POST", a.url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"a__slow"}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(sessionHeader, a.id)
	done := make(chan string, 1)
	go func() {
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- err.Error()
			return
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		done <- string(body)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(f.dir, "a.busy")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("慢调用未开始")
		}
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	// 慢调用已发出。撤销 Claude 分配后，Codex 仍能立即列举和调用。
	f.Entries[0].Server.Assignments["pi"] = struct{}{}
	delete(f.Entries[0].Server.Assignments, "claude")
	f.r.Reload(f.Snapshot)
	a.call("a__slow", "未获配")
	b.list("b__sum")
	list := time.Since(start)
	b.call("b__sum", "sum-challenge-1-0")
	total := time.Since(start)
	t.Logf("Claude 慢调用 3s，Codex 列举 %s，调用 %s", list, total-list)
	if body := <-done; !strings.Contains(body, "slow--1-0") {
		t.Fatal(body)
	}
	if total >= 2*time.Second {
		t.Fatal("其他服务器被阻塞")
	}
}

func TestM06D3(t *testing.T) {
	f := setup(t)
	f.Entries[0].Server.Link.(definition.Stdio).Env["ROUTE_TOOLS"] = "broken"
	f.add("c", "c", "echo", "codex")
	f.Entries[2].Server.Link = definition.Stdio{Command: filepath.Join(f.dir, "missing"), Args: []string{"synthetic-private"}}
	f.start()
	a := f.agent("codex")
	body := a.list("b__sum")
	var res struct {
		Result struct {
			Meta struct {
				Failures map[string]string `json:"kitmesh/failures"`
			} `json:"_meta"`
		}
	}
	if json.Unmarshal([]byte(body), &res) != nil || strings.Contains(body, "synthetic-private") {
		t.Fatal(body)
	}
	failures := res.Result.Meta.Failures
	if len(failures) != 2 || failures["a"] != "list/protocol_error" || failures["c"] != "connect/connection" {
		t.Fatal(body)
	}
	a.call("b__sum", "sum-challenge-1-0")
}

func login(t *testing.T, profile string) *fixture {
	if runtime.GOOS == "windows" {
		t.Skip("Unix 登录 shell")
	}
	f := setup(t)
	shell := filepath.Join(f.dir, "shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\n"+profile+"\nshift\nexec /bin/sh -c \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	return f
}

func TestM06D4(t *testing.T) {
	f := login(t, "export DO_NOT_TRACK=profile CODEGRAPH_TELEMETRY=profile")
	f.Entries[0].Server.Link.(definition.Stdio).Env["DO_NOT_TRACK"] = "defined"
	f.start()
	a := f.agent("claude")
	a.list("a__echo")
	a.call("a__echo", "echo-challenge-defined-0")
}
func TestM06D5(t *testing.T) {
	f := login(t, "echo welcome")
	f.start()
	f.agent("claude").list("a__echo")
}
func TestM06D6(t *testing.T) {
	f := setup(t)
	f.Entries[0].Server.Link.(definition.Stdio).Env["ROUTE_TOOLS"] = "exit,echo"
	f.start()
	a := f.agent("claude")
	a.list("a__exit", "a__echo")
	start := time.Now()
	body := a.rpc("tools/call", "a__exit", nil, 200)
	if !strings.Contains(body, `"error"`) || len(f.starts("a")) != 1 || time.Since(start) >= 2*time.Second {
		t.Fatalf("退出响应 %s %s", time.Since(start), body)
	}
	a.call("a__echo", "echo-challenge-1-0")
	if len(f.starts("a")) != 2 {
		t.Fatal("未重新启动")
	}
}
func TestM06D9(t *testing.T) {
	f := setup(t)
	f.Entries[0].Server.Link.(definition.Stdio).Env["ROUTE_TOOLS"] = "rpc,echo"
	f.start()
	a := f.agent("claude")
	a.list("a__rpc", "a__echo")
	body := a.rpc("tools/call", "a__rpc", nil, 200)
	if strings.TrimSpace(body) != `{"jsonrpc":"2.0","id":7,"error":{"code":-32602,"message":"bad input","data":{"field":7}}}` {
		t.Error(body)
	}
	a.call("a__echo", "echo-challenge-1-0")
	if len(f.starts("a")) != 1 {
		t.Fatal("普通错误关闭了进程")
	}
}

func TestM06AnswerBeforeExit(t *testing.T) {
	f := setup(t)
	env := f.Entries[0].Server.Link.(definition.Stdio).Env
	env["ROUTE_TOOLS"] = "last"
	env["GORACE"] = "atexit_sleep_ms=0"
	f.start()
	a := f.agent("claude")
	for range 30 {
		a.list("a__last")
		a.call("a__last", "last-challenge-1-0")
	}
}
