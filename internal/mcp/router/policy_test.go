package router

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
)

func TestM09Policy(t *testing.T) {
	f := setup(t)
	f.Entries = nil
	f.add("a", "a", "echo,drop", "claude", "codex", "pi", "antigravity")
	f.start()
	a, b := f.agent("claude"), f.agent("codex")
	a.list("a__echo", "a__drop")
	b.list("a__echo", "a__drop")
	event, other := a.watch(), b.watch()
	s := &f.Entries[0].Server
	s.ToolPolicy = mcp.ToolPolicy{Tools: map[string]mcp.ToolRule{"drop": {Disabled: true}}}
	f.r.Reload(f.Snapshot)
	event()
	other()
	for _, agent := range []*agent{a, b} {
		agent.list("a__echo")
		if !strings.Contains(agent.rpc("tools/call", "a__drop", nil, 200), "已禁用") {
			t.Fatal("未拒绝禁用工具")
		}
		agent.call("a__echo", "echo-challenge-1-0")
	}
	path := filepath.Join(f.dir, "a")
	schema := `[{"name":"echo","inputSchema":{"type":"object"}},{"name":"drop","inputSchema":{"type":"object"}},{"name":"plain","inputSchema":{"type":"object"}},{"name":"search","inputSchema":{"type":"object","properties":{"limit":{"type":"integer"},"include_draft":{"type":"boolean"},"prefix":{"type":"string"},"client":{"type":"string"},"arr":{"type":"array"},"obj":{"type":"object"},"n":{"type":["string","null"]}},"required":["limit","other"]}}]`
	publish := func(data string) {
		t.Helper()
		if err := os.WriteFile(path+".tools", []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	publish(schema)
	list := func(c *agent) string { return c.list("a__echo", "a__plain", "a__search") }
	list(a)
	event()
	other()
	var defaults map[string]json.RawMessage
	if err := json.Unmarshal([]byte(`{"limit":10,"include_draft":true,"prefix":"km","client":"fallback","arr":[1],"obj":{"x":1},"n":"ok"}`), &defaults); err != nil {
		t.Fatal(err)
	}
	s.ToolPolicy.ClientNameParam = "client"
	s.ToolPolicy.Tools["search"] = mcp.ToolRule{Defaults: defaults}
	f.r.Reload(f.Snapshot)
	event()
	other()
	body := list(a)
	if !strings.Contains(body, `"required":["other"]`) || !strings.Contains(body, `"default":10`) {
		t.Fatal("未展示必填字段缺省值")
	}
	call := func(c *agent, name, args string) string {
		return c.post(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"a__`+name+`","clientInfo":{"name":"fake"},"arguments":`+args+`}}`, nil, 200)
	}
	for _, h := range hosts {
		c := f.agent(h)
		list(c)
		got := call(c, "search", `{"other":1}`)
		if !strings.Contains(got, `"structuredContent":{"arr":[1],"client":"`+string(h)+`","include_draft":true,"limit":10,"n":"ok","obj":{"x":1},"other":1,"prefix":"km"}`) {
			t.Fatal("缺省值或入口身份错误")
		}
	}
	for _, client := range []string{"", "custom"} {
		args := `{"arr":[],"client":"` + client + `","include_draft":false,"limit":0,"n":null,"obj":{},"other":1,"prefix":""}`
		if !strings.Contains(call(a, "search", args), `"structuredContent":`+args) {
			t.Fatal("显式参数被覆盖")
		}
	}
	if !strings.Contains(call(a, "plain", "{}"), `"structuredContent":{}`) {
		t.Fatal("向未声明字段注入了客户端名")
	}
	drift := strings.Replace(schema, `"integer"`, `"string"`, 1)
	publish(drift)
	if !strings.Contains(list(a), "kitmesh/warnings") {
		t.Fatal("缺少漂移提示")
	}
	before, err := os.ReadFile(path + ".calls")
	if err != nil || strings.Contains(string(before), "drop") {
		t.Fatal("禁用工具被转发或缺少调用记录")
	}
	if !strings.Contains(call(a, "search", `{"other":1}`), "必填") {
		t.Fatal("未拒绝残缺调用")
	}
	after, err := os.ReadFile(path + ".calls")
	if err != nil || string(before) != string(after) {
		t.Fatal("残缺调用被转发")
	}
	publish(strings.Replace(drift, `"limit","other"`, `"other"`, 1))
	list(a)
	got := call(a, "search", `{"other":1}`)
	if !strings.Contains(got, "kitmesh/warnings") || strings.Contains(got, `"limit":`) {
		t.Fatal("漂移字段未跳过或无调用提示")
	}
	s.ToolPolicy = mcp.ToolPolicy{}
	f.r.Reload(f.Snapshot)
	if !strings.Contains(call(a, "search", `{"other":1}`), `"structuredContent":{"other":1}`) || len(f.starts("a")) != 1 {
		t.Fatal("清除策略未生效或进程重启")
	}
}
