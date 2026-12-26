package transport_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

var (
	_ func(context.Context, definition.Definition, func(string) (string, bool)) (transport.Session, error) = transport.Open
	_ func(transport.Session, context.Context) ([]transport.Tool, error)                                   = transport.Session.ListTools
	_ func(transport.Session, context.Context, string, json.RawMessage) (transport.ToolResult, error)      = transport.Session.CallTool
	_ func(transport.Session) error                                                                        = transport.Session.Close
)

const (
	current = "2025-11-25"
	legacy  = "2024-11-05"
	tool    = `{"name":"echo","inputSchema":{"type":"object"}}`
)

type message struct {
	Method string
	ID     json.RawMessage
	Params json.RawMessage
}

func reply(id json.RawMessage, payload string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, id, payload)
}

func initialized(version string) string {
	return fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"synthetic","version":"1"}}`, version)
}

func lookup(key string) (string, bool) { return "synthetic-value", key == "TEST_VALUE" }

func assertFailure(t *testing.T, err error, stage transport.Stage, category transport.Category) {
	t.Helper()
	var failure *transport.Failure
	if !errors.As(err, &failure) || failure.Stage != stage || failure.Category != category || failure.Remedy == "" || strings.Contains(err.Error(), "synthetic-value") {
		t.Fatalf("预期错误 %s/%s，实际 %v", stage, category, err)
	}
}

func call(t *testing.T, session transport.Session, challenge string) {
	t.Helper()
	tools, err := session.ListTools(t.Context())
	if err != nil || len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("目标工具未真实列举，错误 %v", err)
	}
	result, err := session.CallTool(t.Context(), "echo", json.RawMessage(fmt.Sprintf(`{"challenge":%q}`, challenge)))
	var answer struct{ Challenge string }
	if err != nil || json.Unmarshal(result.StructuredContent, &answer) != nil || answer.Challenge != challenge {
		t.Fatalf("未得到本轮回执，错误 %v", err)
	}
}

func TestS1S7Stdio(t *testing.T) {
	cmd, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "invoked")
	d := definition.Definition{Name: "echo", Link: definition.Stdio{
		Command: cmd, Args: []string{"-test.run=^TestSyntheticChild$", "--", marker, "blue sky", "", `say "hi"`},
		Env: map[string]string{"READY": "${TEST_VALUE}"},
	}}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("构造定义启动了命令")
	}
	if session, err := transport.Open(t.Context(), d, nil); session != nil {
		t.Fatal("缺少变量时建立了会话")
	} else {
		assertFailure(t, err, transport.StageLookup, transport.MissingVariable)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("缺少变量时启动了命令")
	}
	s, err := transport.Open(t.Context(), d, lookup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	call(t, s, "fresh-stdio")
	if b, err := os.ReadFile(marker); err != nil || string(b) != "ok" {
		t.Fatal("子进程未收到独立参数和环境")
	}
}

func TestSyntheticChild(t *testing.T) {
	if os.Getenv("READY") != "synthetic-value" {
		return
	}
	args := os.Args
	if len(args) < 6 || !reflect.DeepEqual(args[len(args)-3:], []string{"blue sky", "", `say "hi"`}) {
		os.Exit(3)
	}
	if err := os.WriteFile(args[len(args)-4], []byte("ok"), 0600); err != nil {
		os.Exit(4)
	}
	fmt.Fprintln(os.Stderr, `{"jsonrpc":"2.0","id":1,"error":{"message":"伪造标准错误"}}`)
	scan := bufio.NewScanner(os.Stdin)
	for scan.Scan() {
		var req message
		if json.Unmarshal(scan.Bytes(), &req) != nil {
			os.Exit(5)
		}
		switch req.Method {
		case "initialize":
			fmt.Println(reply(req.ID, initialized(current)))
		case "tools/list":
			fmt.Println(reply(req.ID, `{"tools":[`+tool+`]}`))
		case "tools/call":
			fmt.Println(reply(json.RawMessage("1"), `{"structuredContent":{"challenge":"stale"}}`))
			fmt.Println(reply(req.ID, echo(req.Params)))
		}
	}
	os.Exit(0)
}

func echo(params json.RawMessage) string {
	var input struct{ Arguments json.RawMessage }
	_ = json.Unmarshal(params, &input)
	return fmt.Sprintf(`{"content":[],"structuredContent":%s}`, input.Arguments)
}

func TestS2HTTP(t *testing.T) {
	for _, format := range []string{"application/json", "text/event-stream"} {
		t.Run(format, func(t *testing.T) {
			var step int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				step++
				var req message
				if r.URL.Path != "/mcp" || r.Method != "POST" ||
					r.Header.Get("Authorization") != "Bearer synthetic-value" ||
					!strings.Contains(r.Header.Get("Accept"), "text/event-stream") ||
					!strings.Contains(r.Header.Get("Accept"), "application/json") ||
					json.NewDecoder(r.Body).Decode(&req) != nil {
					t.Error("HTTP 请求头、方法或端点不符")
					w.WriteHeader(400)
					return
				}
				if step != 1 && (r.Header.Get("Mcp-Session-Id") != "http-session" || r.Header.Get("Mcp-Protocol-Version") != current) {
					t.Error("后续消息未发送协商会话及版本")
					w.WriteHeader(400)
					return
				}
				w.Header().Set("Content-Type", format)
				var body string
				switch step {
				case 1:
					if req.Method != "initialize" || !strings.Contains(string(req.Params), current) {
						t.Error("未发当前版本初始化")
					}
					w.Header().Set("Mcp-Session-Id", "http-session")
					body = initialized(current)
				case 2:
					if req.Method != "notifications/initialized" || req.ID != nil {
						t.Error("通知格式不符")
					}
					w.WriteHeader(202)
					return
				case 3:
					if req.Method != "tools/list" || req.Params != nil {
						t.Error("未列举工具")
					}
					body = `{"tools":[],"nextCursor":"next"}`
				case 4:
					if req.Method != "tools/list" || string(req.Params) != `{"cursor":"next"}` {
						t.Error("未读取分页")
					}
					body = `{"tools":[` + tool + `]}`
				case 5:
					if req.Method != "tools/call" {
						t.Error("未调用工具")
					}
					body = echo(req.Params)
				default:
					t.Error("发送多余请求")
					w.WriteHeader(400)
					return
				}
				result := reply(req.ID, body)
				if format == "text/event-stream" {
					fmt.Fprintf(w, ": keepalive\n\nevent: message\ndata: %s\n\n", result)
					return
				}
				fmt.Fprint(w, result)
			}))
			t.Cleanup(server.Close)
			s, err := transport.Open(t.Context(), definition.Definition{Link: definition.HTTP{URL: server.URL + "/mcp", Headers: map[string]string{"Authorization": "Bearer ${TEST_VALUE}"}}}, lookup)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			if _, err := s.CallTool(t.Context(), "echo", nil); err == nil {
				t.Fatal("未列举的工具得到成功")
			}
			call(t, s, "fresh-http")
		})
	}
}

func TestS3LegacySSE(t *testing.T) {
	responses := make(chan string, 1)
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer synthetic-value" {
			t.Error("握手或消息缺少认证头")
			w.WriteHeader(401)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/events/start":
			defer close(closed)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: endpoint\ndata: inbox?run=ok\n\n")
			flusher := w.(http.Flusher)
			flusher.Flush()
			for {
				select {
				case result := <-responses:
					fmt.Fprintf(w, "event: message\ndata: %s\n\n", result)
					flusher.Flush()
				case <-r.Context().Done():
					return
				}
			}
		case r.Method == "POST" && r.URL.Path == "/events/inbox" && r.URL.Query().Get("run") == "ok":
			var req message
			_ = json.NewDecoder(r.Body).Decode(&req)
			w.WriteHeader(202)
			switch req.Method {
			case "initialize":
				responses <- reply(req.ID, initialized(legacy))
			case "tools/list":
				responses <- reply(req.ID, `{"tools":[`+tool+`]}`)
			case "tools/call":
				responses <- reply(req.ID, echo(req.Params))
			}
		default:
			t.Error("旧版消息路径不符")
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(server.Close)
	s, err := transport.Open(t.Context(), definition.Definition{Link: definition.SSE{URL: server.URL + "/events/start", Headers: map[string]string{"Authorization": "Bearer ${TEST_VALUE}"}}}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	call(t, s, "fresh-sse")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close 未关闭原事件流")
	}
}

func TestS4S7ConnectionFailures(t *testing.T) {
	var hits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	t.Cleanup(target.Close)
	for _, sample := range []struct {
		name     string
		link     func(string) definition.Connection
		status   int
		body     string
		category transport.Category
		stage    transport.Stage
	}{
		{"auth", func(u string) definition.Connection { return definition.HTTP{URL: u} }, 401, "synthetic-value", transport.Authentication, transport.StageInitialize},
		{"redirect", func(u string) definition.Connection { return definition.HTTP{URL: u} }, 307, "", transport.Redirect, transport.StageInitialize},
		{"missing-endpoint", func(u string) definition.Connection { return definition.SSE{URL: u} }, 200, ": ignored\n\n", transport.MissingEndpoint, transport.StageConnect},
		{"cross-origin-endpoint", func(u string) definition.Connection { return definition.SSE{URL: u} }, 200, "event: endpoint\ndata: " + target.URL + "\n\n", transport.Redirect, transport.StageConnect},
		{"wrong-id", func(u string) definition.Connection { return definition.HTTP{URL: u} }, 200, `{"jsonrpc":"2.0","id":99,"result":{}}`, transport.ProtocolError, transport.StageInitialize},
	} {
		t.Run(sample.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					w.Header().Set("Content-Type", "text/event-stream")
				} else {
					w.Header().Set("Content-Type", "application/json")
				}
				w.Header().Set("Location", target.URL)
				w.WriteHeader(sample.status)
				fmt.Fprint(w, sample.body)
			}))
			t.Cleanup(server.Close)
			s, err := transport.Open(t.Context(), definition.Definition{Link: sample.link(server.URL)}, lookup)
			if s != nil {
				t.Cleanup(func() { _ = s.Close() })
				t.Fatal("失败时不应返回会话")
			}
			assertFailure(t, err, sample.stage, sample.category)
		})
	}
	if hits.Load() != 0 {
		t.Fatal("错误源收到了请求")
	}
}

func TestS7CallErrors(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req message
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			fmt.Fprint(w, reply(req.ID, initialized(current)))
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			fmt.Fprint(w, reply(req.ID, `{"tools":[`+tool+`]}`))
		case "tools/call":
			attempts.Add(1)
			if strings.Contains(string(req.Params), "timeout") {
				_, _ = io.Copy(io.Discard, r.Body)
				<-r.Context().Done()
				return
			}
			fmt.Fprint(w, reply(req.ID, `{"isError":true,"content":[{"text":"synthetic-value"}]}`))
		}
	}))
	t.Cleanup(server.Close)
	s, err := transport.Open(t.Context(), definition.Definition{Link: definition.HTTP{URL: server.URL}}, lookup)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.ListTools(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err = s.CallTool(t.Context(), "echo", json.RawMessage("{}"))
	assertFailure(t, err, transport.StageCall, transport.ToolError)
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	_, err = s.CallTool(ctx, "echo", json.RawMessage(`{"challenge":"timeout"}`))
	assertFailure(t, err, transport.StageCall, transport.Timeout)
	if attempts.Load() != 2 {
		t.Fatal("工具调用被重发或未发出")
	}
}
