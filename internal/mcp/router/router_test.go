package router

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

func TestRoutePeer(t *testing.T) {
	file := os.Getenv("ROUTE_LOG")
	if file == "" {
		return
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, os.Getpid())
	f.Close()
	var req struct {
		ID     json.RawMessage
		Method string
		Params struct {
			Name      string
			Arguments json.RawMessage
		}
	}
	dec := json.NewDecoder(os.Stdin)
	for dec.Decode(&req) == nil {
		var out any
		switch req.Method {
		case "initialize":
			out = map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{"tools": map[string]any{}}}
		case "tools/list":
			if os.Getenv("ROUTE_TOOLS") == "broken" {
				fmt.Printf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"synthetic-private"}}`+"\n", req.ID)
				continue
			}
			if data, err := os.ReadFile(file + ".tools"); err == nil {
				out = map[string]any{"tools": json.RawMessage(data)}
				break
			}
			var tools []any
			for _, name := range strings.Split(os.Getenv("ROUTE_TOOLS"), ",") {
				tools = append(tools, map[string]any{"name": name, "inputSchema": map[string]string{"type": "object"}})
			}
			out = map[string]any{"tools": tools}
		case "tools/call":
			switch req.Params.Name {
			case "search", "plain", "drop":
				f, err := os.OpenFile(file+".calls", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintln(f, req.Params.Name)
				f.Close()
				out = map[string]any{"content": []any{}, "structuredContent": req.Params.Arguments}
				break
			case "rpc":
				fmt.Printf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"bad input","data":{"field":7}}}`+"\n", req.ID)
				continue
			case "slow":
				if err := os.WriteFile(file+".busy", nil, 0600); err != nil {
					t.Fatal(err)
				}
				time.Sleep(3 * time.Second)
			case "exit":
				child := exec.Command(os.Args[0], "-test.run=^TestHoldPipe$")
				child.Stdin, child.Stdout = os.Stdin, os.Stdout
				if err := child.Start(); err != nil {
					t.Fatal(err)
				}
				os.Exit(0)
			}
			if req.Params.Name == "fail" {
				out = json.RawMessage(`{"isError":true,"content":[{"type":"text","text":"synthetic failure"}],"_meta":{"detail":7}}`)
				break
			}
			if out != nil {
				break
			}
			var arg struct{ Value string }
			json.Unmarshal(req.Params.Arguments, &arg)
			value := req.Params.Name + "-" + arg.Value + "-" + os.Getenv("DO_NOT_TRACK") + "-" + os.Getenv("CODEGRAPH_TELEMETRY")
			out = map[string]any{"content": []any{map[string]string{"type": "text", "text": value}}}
		default:
			continue
		}
		json.NewEncoder(os.Stdout).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": out})
		if req.Method == "tools/call" && req.Params.Name == "last" {
			os.Exit(0)
		}
	}
	os.Exit(0)
}

type fixture struct {
	mcp.Library
	mcp.Snapshot
	t   *testing.T
	dir string
	r   *router
}

func (f *fixture) Read() (mcp.Snapshot, error) { return f.Snapshot, nil }
func (f *fixture) add(id, name, tools string, hosts ...mcp.AgentHost) {
	exe, err := os.Executable()
	if err != nil {
		f.t.Fatal(err)
	}
	link := definition.Stdio{Command: exe, Args: []string{"-test.run=^TestRoutePeer$", "codegraph"}, Env: map[string]string{"ROUTE_LOG": filepath.Join(f.dir, id), "ROUTE_TOOLS": tools}}
	s := mcp.LocalServer{ID: id, Enabled: true, Definition: definition.Definition{Name: name, Link: link}, Assignments: map[mcp.AgentHost]struct{}{}}
	for _, h := range hosts {
		s.Assignments[h] = struct{}{}
	}
	f.Entries = append(f.Entries, mcp.Entry{Server: s})
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("SHELL", "")
	for _, key := range []string{"DO_NOT_TRACK", "CODEGRAPH_TELEMETRY"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, dir: dir}
	f.Route = mcp.RouteSettings{On: true, Port: l.Addr().(*net.TCPAddr).Port}
	l.Close()
	f.add("a", "a", "echo", "claude", "codex")
	f.add("b", "b", "sum", "codex")
	f.r = New(f, transport.OpenRouted).(*router)
	t.Cleanup(func() {
		if err := f.r.Stop(); err != nil {
			t.Error(err)
		}
	})
	return f
}
func (f *fixture) start() {
	if err := f.r.Start(f.Route); err != nil {
		f.t.Fatal(err)
	}
}
func (f *fixture) starts(id string) []int {
	data, err := os.ReadFile(filepath.Join(f.dir, id))
	if err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	var pids []int
	for _, line := range strings.Fields(string(data)) {
		pid, err := strconv.Atoi(line)
		if err != nil {
			f.t.Fatal(err)
		}
		pids = append(pids, pid)
	}
	return pids
}

type agent struct {
	t       *testing.T
	url, id string
}

func (f *fixture) agent(h mcp.AgentHost) *agent {
	a := &agent{t: f.t, url: f.r.Endpoint(h)}
	res := a.rpc("initialize", "", nil, 200)
	if a.id == "" || !strings.Contains(res, `"listChanged":true`) {
		f.t.Fatal(res)
	}
	return a
}
func (a *agent) rpc(method, name string, headers map[string]string, status int) string {
	a.t.Helper()
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":7,"method":%q,"params":{"name":%q,"arguments":{"value":"challenge"}}}`, method, name)
	return a.post(body, headers, status)
}
func (a *agent) post(body string, headers map[string]string, status int) string {
	a.t.Helper()
	req, err := http.NewRequest("POST", a.url, strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if a.id != "" {
		req.Header.Set(sessionHeader, a.id)
	}
	for k, v := range headers {
		if k == "Host" {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	res, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer res.Body.Close()
	if id := res.Header.Get(sessionHeader); id != "" {
		a.id = id
	}
	data, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != status {
		a.t.Fatalf("%d %s %v", res.StatusCode, data, err)
	}
	return string(data)
}
func (a *agent) list(names ...string) string {
	a.t.Helper()
	body := a.rpc("tools/list", "", nil, 200)
	var res struct {
		Result struct{ Tools []transport.Tool }
	}
	if json.Unmarshal([]byte(body), &res) != nil || res.Result.Tools == nil {
		a.t.Fatal(body)
	}
	var got []string
	for _, tool := range res.Result.Tools {
		got = append(got, tool.Name)
	}
	if !slices.Equal(got, names) {
		a.t.Fatal(body)
	}
	return body
}
func (a *agent) call(name, want string) {
	a.t.Helper()
	body := a.rpc("tools/call", name, nil, 200)
	var res struct {
		Result struct{ Content []struct{ Text string } }
		Error  *problem
	}
	if json.Unmarshal([]byte(body), &res) != nil {
		a.t.Fatal(body)
	}
	if want == "未获配" || want == changed {
		if res.Error == nil || res.Error.Message != want || len(res.Result.Content) != 0 {
			a.t.Fatal(body)
		}
	} else if res.Error != nil || len(res.Result.Content) != 1 || res.Result.Content[0].Text != want {
		a.t.Fatal(body)
	}
}

func TestM06S1(t *testing.T) {
	f := setup(t)
	f.start()
	a := f.agent("claude")
	a.list("a__echo")
	f.agent("codex").list("a__echo", "b__sum")
	f.Entries[0].Server.Direct = true
	f.r.Reload(f.Snapshot)
	a.call("a__echo", "未获配")
	a.list()
}
func TestM06S2(t *testing.T) {
	f := setup(t)
	f.start()
	a := f.agent("claude")
	a.call("a__echo", changed)
	a.list("a__echo")
	a.call("b__sum", "未获配")
	if len(f.starts("b")) != 0 {
		t.Fatal("启动了未分配的服务器")
	}
}
func TestM06S3(t *testing.T) {
	f := setup(t)
	f.start()
	a, b := f.agent("claude"), f.agent("codex")
	a.list("a__echo")
	b.list("a__echo", "b__sum")
	for range 3 {
		a.call("a__echo", "echo-challenge-1-0")
		b.call("a__echo", "echo-challenge-1-0")
	}
	if len(f.starts("a")) != 1 {
		t.Fatal(f.starts("a"))
	}
}
func TestM06S4(t *testing.T) {
	f := setup(t)
	f.start()
	a := f.agent("claude")
	for _, h := range []map[string]string{{"Origin": "null"}, {"Sec-Fetch-Site": ""}, {"Host": "evil.localhost"}, {"Host": "example.com"}, {"X-Forwarded-For": "127.0.0.1"}, {"Via": ""}} {
		a.rpc("tools/list", "", h, 403)
	}
	if len(f.starts("a")) != 0 {
		t.Fatal("拒绝前启动了上游")
	}
	if body := a.rpc("tools/list", "", map[string]string{"Sec-Fetch-Mode": "cors"}, 200); !strings.Contains(body, `"name":"a__echo"`) {
		t.Fatal(body)
	}
}

func (a *agent) watch() func() {
	req, _ := http.NewRequest("GET", a.url, nil)
	req.Header.Set(sessionHeader, a.id)
	req.Header.Set("Accept", "text/event-stream")
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { res.Body.Close() })
	reader := bufio.NewReader(res.Body)
	return func() {
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				a.t.Fatal(err)
			}
			if strings.HasPrefix(line, "data: ") {
				if !strings.Contains(line, `"method":"notifications/tools/list_changed"`) {
					a.t.Fatal(line)
				}
				return
			}
		}
	}
}
func TestM06S5(t *testing.T) {
	f := setup(t)
	f.start()
	a := f.agent("claude")
	a.list("a__echo")
	event := a.watch()
	f.Entries[0].Server.Name = "new"
	f.r.Reload(f.Snapshot)
	a.call("a__echo", changed)
	event()
	a.list("new__echo")
	a.call("new__echo", "echo-challenge-1-0")
	b := f.agent("claude")
	b.list("new__echo")
	next := b.watch()
	f.add("c", "c", "sum", "claude")
	f.r.Reload(f.Snapshot)
	next()
	b.call("new__echo", "echo-challenge-1-0")
	f.Entries[0].Server.ID = "replacement"
	f.r.Reload(f.Snapshot)
	next()
	b.call("new__echo", changed)
}
func TestM06S6(t *testing.T) {
	f := setup(t)
	f.add("x", "a__part", "name", "claude")
	link := f.Entries[0].Server.Link.(definition.Stdio)
	link.Env["ROUTE_TOOLS"] = "echo,part__name,bad.name," + strings.Repeat("x", 62)
	f.start()
	if body := f.agent("claude").list("a__echo"); !strings.Contains(body, "名称冲突") {
		t.Fatal(body)
	}
}
func TestM06S7(t *testing.T) {
	f := setup(t)
	f.start()
	a := f.agent("claude")
	a.list("a__echo")
	if err := f.r.Stop(); err != nil {
		t.Fatal(err)
	}
	f.start()
	if body := a.rpc("tools/call", "a__echo", nil, 404); body != "" {
		t.Fatal(body)
	}
	b := f.agent("claude")
	b.list("a__echo")
	b.call("a__echo", "echo-challenge-1-0")
}
func alive(t *testing.T, pid int) bool {
	t.Helper()
	running, err := processAlive(pid)
	if err != nil {
		t.Fatalf("查询进程 %d 状态失败：%v", pid, err)
	}
	return running
}

func TestM06S8(t *testing.T) {
	f := setup(t)
	f.r.idle = time.Second
	f.Entries[1].Server.KeepAlive = true
	f.start()
	a := f.agent("codex")
	a.list("a__echo", "b__sum")
	a.call("a__echo", "echo-challenge-1-0")
	a.call("b__sum", "sum-challenge-1-0")
	// 真实进程树使用系统时钟，按 S8 留一秒完成回收。
	time.Sleep(2 * time.Second)
	if alive(t, f.starts("a")[0]) || !alive(t, f.starts("b")[0]) {
		t.Fatal("闲置进程状态不符")
	}
	a.call("a__echo", "echo-challenge-1-0")
	if len(f.starts("a")) != 2 || len(f.starts("b")) != 1 {
		t.Fatal("重开次数不符")
	}
}
func TestM06S9(t *testing.T) {
	f := setup(t)
	f.Entries[0].Server.Link.(definition.Stdio).Env["DO_NOT_TRACK"] = "0"
	f.start()
	a := f.agent("codex")
	a.list("a__echo", "b__sum")
	a.call("a__echo", "echo-challenge-0-0")
	a.call("b__sum", "sum-challenge-1-0")
	f.Route.Telemetry = true
	f.r.Reload(f.Snapshot)
	a.call("b__sum", "sum-challenge--")
}
func TestM06S10(t *testing.T) {
	f := setup(t)
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", f.Route.Port))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	err = f.r.Start(f.Route)
	if err == nil || err.Error() != fmt.Sprintf("共享入口不可用：端口 %d 已被占用，请释放后重试。", f.Route.Port) {
		t.Errorf("端口冲突提示不符：%v", err)
	}
	if f.r.Endpoint("claude") != "" {
		t.Fatal("端口冲突后仍在服务")
	}
	if files, err := os.ReadDir(f.dir); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func TestM06SharedToolError(t *testing.T) {
	f := setup(t)
	f.Entries[0].Server.Link.(definition.Stdio).Env["ROUTE_TOOLS"] = "echo,fail"
	f.start()
	a, b := f.agent("claude"), f.agent("codex")
	a.list("a__echo", "a__fail")
	b.list("a__echo", "a__fail", "b__sum")
	pid := f.starts("a")[0]
	body := a.rpc("tools/call", "a__fail", nil, 200)
	var res struct {
		Result struct {
			IsError bool
			Content []struct{ Type, Text string }
			Meta    struct{ Detail int } `json:"_meta"`
		}
		Error *problem
	}
	if json.Unmarshal([]byte(body), &res) != nil || res.Error != nil || !res.Result.IsError || len(res.Result.Content) != 1 || res.Result.Content[0].Text != "synthetic failure" || res.Result.Content[0].Type != "text" || res.Result.Meta.Detail != 7 {
		t.Errorf("工具错误未原样返回：%s", body)
	}
	b.call("a__echo", "echo-challenge-1-0")
	if got := f.starts("a"); !slices.Equal(got, []int{pid}) {
		t.Fatalf("共享进程改变：%v", got)
	}
}
