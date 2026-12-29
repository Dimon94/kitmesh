package library_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
)

func TestM09Registration(t *testing.T) {
	loc := isolated(t)
	l := library.New(loc, nil)
	save(t, l, add("a", false))
	e := read(t, l).Entries[0]
	if len(e.Server.ToolPolicy.Tools) != 0 {
		t.Fatal("旧登记应默认启用")
	}
	c := action(mcp.SetToolPolicy, e)
	c.InputSchemas = map[string]json.RawMessage{"search": json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"},"api_key":{"type":"string"},"prefix":{"type":"string"},"nested":{"type":"object"}}}`)}
	for field, value := range map[string]string{"limit": `"private-sample"`, "api_key": `"private-sample"`, "nested": `{"password":"private-sample"}`, "unknown": "0", "prefix": `"Bearer private-sample"`} {
		c.ToolPolicy.Tools = map[string]mcp.ToolRule{"search": {Defaults: map[string]json.RawMessage{field: json.RawMessage(value)}}}
		_, err := l.Save(c)
		f := failure(t, err, mcp.InvalidField)
		if strings.Contains(f.Reason+f.Remedy+f.Field, "private-sample") {
			t.Fatal("错误包含缺省值")
		}
	}
	c.ToolPolicy = mcp.ToolPolicy{ClientNameParam: "client", Tools: map[string]mcp.ToolRule{"drop": {Disabled: true}, "search": {Defaults: map[string]json.RawMessage{"limit": json.RawMessage("10")}}}}
	save(t, l, c)
	_, err := l.Save(c)
	failure(t, err, mcp.RegistrationChanged)
	got := read(t, library.New(loc, nil)).Entries[0]
	route := mcp.RouteSettings{On: true, Connected: map[mcp.AgentHost]struct{}{"claude": {}}}
	if got.Server.DirectLimited(route, "claude") || !got.Server.DirectLimited(route, "pi") || !got.Server.DirectLimited(mcp.RouteSettings{}, "claude") {
		t.Fatal("直连状态错误")
	}
	direct := action(mcp.SetServerRoute, got)
	direct.Direct = true
	save(t, l, direct)
	s := read(t, library.New(loc, nil)).Entries[0]
	p := s.Server.ToolPolicy
	if !s.Server.DirectLimited(route, "claude") || p.ClientNameParam != "client" || !p.Tools["drop"].Disabled || string(p.Tools["search"].Defaults["limit"]) != "10" {
		t.Fatal("重开后策略或直连状态错误")
	}
	save(t, l, action(mcp.SetToolPolicy, s))
	if len(read(t, l).Entries[0].Server.ToolPolicy.Tools) != 0 {
		t.Fatal("策略未清除")
	}
}
