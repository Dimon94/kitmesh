package panel_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/egoist/mygo/ui"
)

func TestM09Peer(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		return
	}
	dec := json.NewDecoder(os.Stdin)
	for {
		var msg struct {
			ID     int
			Method string
			Params struct {
				Cursor    string
				Arguments json.RawMessage
			}
		}
		if dec.Decode(&msg) != nil {
			os.Exit(0)
		}
		result := `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`
		switch msg.Method {
		case "initialize":
		case "tools/call":
			result = fmt.Sprintf(`{"content":[],"structuredContent":%s}`, msg.Params.Arguments)
		case "tools/list":
			result = `{"tools":[{"name":"drop","inputSchema":{"type":"object"}}],"nextCursor":"more"}`
			if msg.Params.Cursor == "more" {
				result = `{"tools":[{"name":"search","inputSchema":{"type":"object","properties":{"limit":{"type":"integer","minimum":1},"client":{"type":"string"},"draft":{"type":"boolean"}},"required":["limit"]}}]}`
				if _, err := os.Stat(os.Args[len(os.Args)-1]); err == nil {
					result = strings.Replace(result, `"minimum":1`, `"minimum":20`, 1)
					result = strings.Replace(result, `"tools":[`, `"tools":[{"name":"a","inputSchema":{}},{"name":"b","inputSchema":{}},{"name":"c","inputSchema":{}},{"name":"d","inputSchema":{}},{"name":"e","inputSchema":{}},{"name":"f","inputSchema":{}},{"name":"g","inputSchema":{}},`, 1)
				}
			}
		default:
			continue
		}
		fmt.Printf(`{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", msg.ID, result)
	}
}

func TestM09Panel(t *testing.T) {
	u := newRouteUI(t, false)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(t.TempDir(), "drift")
	drift := false
	command := fmt.Sprintf(`"%s" -test.run=^TestM09Peer$ -- "%s"`, exe, marker)
	_, err = u.lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "sample", CommandLine: command}, Assigned: map[mcp.AgentHost]struct{}{"claude": {}, "codex": {}}}})
	if err != nil {
		t.Fatal(err)
	}
	u.ctrl.Reload()
	open := func() {
		waitEditReady(t, u.view, "编辑 sample")
		u.click("编辑 sample")
		u.click("工具策略")
		u.click("刷新工具")
		if drift {
			waitText(t, u.view, "8/9")
			waitText(t, u.view, "工具参数有变化")
			waitFor(t, u.view, func() bool { a, ok := u.view.AccessNamed("下一页"); return ok && !a.Disabled })
			u.click("下一页")
		}
		waitText(t, u.view, "search")
		if !drift {
			waitText(t, u.view, "直连时工具开关和默认值不生效")
			waitFor(t, u.view, func() bool { a, ok := u.view.AccessNamed("启用工具 drop"); return ok && !a.Disabled })
		}
	}
	open()
	u.toggle("启用工具 drop", false)
	u.click("配置 search")
	fill := func(key, value string) {
		u.click("search 的 " + key + " 默认值")
		u.view.Key(ui.Cmd, ui.KeyA)
		u.view.Type(value)
	}
	fill("limit", "abc")
	u.click("保存策略")
	waitText(t, u.view, "limit 与工具参数类型或范围不符")
	if u.read().Entries[0].Server.ToolPolicy.Tools != nil {
		t.Fatal("错误策略已保存")
	}
	fill("limit", "10")
	waitText(t, u.view, "模型无需重复填写")
	fill("client", "Bearer synthetic")
	u.click("保存策略")
	waitText(t, u.view, "默认值不能保存密钥或凭据")
	fill("client", "fallback")
	u.click("search 的 draft 默认值")
	u.click("服务器客户端名参数")
	u.click("client")
	u.click("保存策略")
	waitText(t, u.view, "1/2 工具")
	p := u.read().Entries[0].Server.ToolPolicy
	d := p.Tools["search"].Defaults
	if !p.Tools["drop"].Disabled || p.ClientNameParam != "client" || string(d["limit"]) != "10" || string(d["client"]) != `"fallback"` || string(d["draft"]) != "true" {
		t.Fatal("工具策略未完整保存")
	}
	u.click("管理路由")
	u.toggle("接入 Claude Code", true)
	u.toggle("接入 Codex", true)
	u.click("完成")
	for _, host := range []string{"claude", "codex"} {
		request := `[{"jsonrpc":"2.0","method":"initialize","id":1},{"jsonrpc":"2.0","method":"tools/list","id":2},{"jsonrpc":"2.0","method":"tools/call","id":3,"params":{"name":"sample__search","arguments":{}}}]`
		res, err := http.Post("http://"+u.addr+mcp.RoutePrefix+host, "application/json", strings.NewReader(request))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		var replies []struct {
			Result struct {
				Tools             []struct{ Name string }
				StructuredContent struct {
					Client string
					Draft  bool
					Limit  int
				}
			}
		}
		if err != nil || res.StatusCode != http.StatusOK || json.Unmarshal(body, &replies) != nil || len(replies) != 3 {
			t.Fatal("路由回执错误", host, res.StatusCode)
		}
		listed, got := replies[1].Result.Tools, replies[2].Result.StructuredContent
		if len(listed) != 1 || listed[0].Name != "sample__search" || got.Client != host || !got.Draft || got.Limit != 10 {
			t.Fatal("路由未应用面板策略", host)
		}
	}
	drift = true
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	open()
	u.click("配置 search")
	waitText(t, u.view, "缺少必填参数时会拦截调用")
	u.click("清除 search 的 limit 默认值")
	u.click("保存策略")
	waitText(t, u.view, "8/9 工具")
	waitEditReady(t, u.view, "编辑 sample")
	p = u.read().Entries[0].Server.ToolPolicy
	if len(p.Tools["search"].Defaults) != 2 || p.Tools["search"].Defaults["limit"] != nil || !p.Tools["drop"].Disabled {
		t.Fatal("清除影响了其他策略")
	}
}
