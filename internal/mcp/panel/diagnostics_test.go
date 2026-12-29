package panel_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/panel"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestM05ConfirmListAndInvalidate(t *testing.T) {
	loc := testkit.New(t)
	t.Chdir(t.TempDir())
	t.Setenv("HOME", loc.Home)
	var requests atomic.Int32
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			ID     int
			Method string
		}
		json.NewDecoder(r.Body).Decode(&q)
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		var result string
		switch q.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"sample","version":"1"}}`
		case "notifications/initialized":
			w.WriteHeader(202)
			return
		case "tools/list":
			result = `{"tools":[{"name":"search","inputSchema":{"type":"object","properties":{"query":{"type":"string","default":"hidden"},"limit":{"type":"integer"}},"required":["query"]}}]}`
		default:
			t.Error("意外请求")
			w.WriteHeader(400)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, q.ID, result)
	}))
	defer peer.Close()
	api := panel.New(library.New(loc, projection.New(loc)))
	state, err := api.Submit(mcp.Action{Change: &mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "demo", Type: "http", URL: peer.URL}}}})
	if err != nil {
		t.Fatal(err)
	}
	view := ui.NewTester(func() { ui.Column().Children(func() { panel.View(loc) }) }, 980, 800)
	defer view.Close()
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(label, err)
		}
	}
	expect := func(label string) {
		t.Helper()
		if _, ok := view.Find(label); !ok {
			t.Fatal("未显示", label)
		}
	}
	click("全部测试")
	expect("demo · HTTP · 已启用 · 仅入库 · 将访问远端")
	click("返回")
	click("测试")
	if requests.Load() != 0 {
		t.Fatal("确认前已连接")
	}
	click("开始测试")
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); {
		view.Frame()
		if _, ok := view.Find("测试通过 · 1 个工具"); ok {
			break
		}
	}
	click("测试通过 · 1 个工具")
	expect("未提供描述")
	expect("limit · integer · 可选\nquery · string · 必填")
	click("重新连接")
	entry := state.Entries[0]
	if _, err := api.Submit(mcp.Action{Change: &mcp.Change{Kind: mcp.Pause, ServerID: entry.Server.ID, Before: &entry}}); err != nil {
		t.Fatal(err)
	}
	click("开始测试")
	expect("测试范围已变化，请重新选择")
	expect("测试通过 · 1 个工具")
	click("重新核对")
	expect("未测试")
	if requests.Load() != 3 {
		t.Fatal("意外重发或调用", requests.Load())
	}
}
