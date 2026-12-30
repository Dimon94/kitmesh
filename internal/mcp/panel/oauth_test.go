package panel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/mcp/router"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

type panelStore struct {
	sync.Mutex
	data            oauth.Credentials
	locked          bool
	capture, resume chan struct{}
}

func (s *panelStore) Load(context.Context) (oauth.Credentials, error) {
	s.Lock()
	if s.capture != nil {
		c, captured, resume := s.data, s.capture, s.resume
		s.capture = nil
		s.Unlock()
		close(captured)
		<-resume
		return c, nil
	}
	defer s.Unlock()
	if s.locked {
		return oauth.Credentials{}, oauth.ErrStore
	}
	return s.data, nil
}
func (s *panelStore) Replace(_ context.Context, c oauth.Credentials) error {
	s.Lock()
	defer s.Unlock()
	s.data = c
	return nil
}

func TestOAuthPanel(t *testing.T) {
	loc := testkit.New(t)
	t.Setenv("HOME", loc.Home)
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	resource := srv.URL + "/mcp"
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resource": resource, "authorization_servers": []string{srv.URL}})
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(oauth.Metadata{Issuer: srv.URL, Authorization: srv.URL + "/authorize", Token: srv.URL + "/token", Registration: srv.URL + "/register", Revocation: srv.URL + "/revoke", Challenges: []string{"S256"}})
	})
	mux.HandleFunc("/register", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(oauth.Config{ClientID: "dynamic"})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if user, pass, ok := r.BasicAuth(); ok && (user != "own" || pass != "synthetic-private") {
			t.Error("客户端认证错误")
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "synthetic", "token_type": "Bearer"})
	})
	store := &panelStore{locked: true}
	other := &panelStore{locked: true}
	own := &panelStore{}
	stores := map[string]*panelStore{}
	var mu sync.Mutex
	lib := library.NewWithStore(loc, projection.New(loc), nil, func(key string) oauth.CredentialStore {
		mu.Lock()
		defer mu.Unlock()
		if stores[key] == nil {
			stores[key] = []*panelStore{store, other, own}[len(stores)]
		}
		return stores[key]
	})
	_, err := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "demo", Type: "http", URL: resource}, OAuth: &mcp.OAuthSettings{Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController()
	ctrl.router = router.New(lib, nil)
	view := ui.NewTester(func() {
		v := &screen{api: panel{library: lib}, authLib: lib, ctrl: ctrl, uiCtx: ui.Current()}
		v.mount(true)
	}, 860, 640)
	defer view.Close()
	defer ctrl.Shutdown()
	wait := func(label string, ok func() bool) {
		t.Helper()
		end := time.Now().Add(3 * time.Second)
		for time.Now().Before(end) {
			view.Advance(50 * time.Millisecond)
			if ok() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("未出现", label)
	}
	expect := func(label string) {
		t.Helper()
		wait(label, func() bool { return slices.Contains(view.Texts(), label) })
	}
	expect("钥匙串不可用")
	store.Lock()
	store.locked = false
	store.Unlock()
	click(t, view, "重新检查")
	expect("需要登录")
	click(t, view, "登录")
	wait("授权入口", func() bool { return len(view.OpenedURLs()) == 1 })
	expect("取消登录")
	click(t, view, "取消登录")
	expect("登录已取消。")
	if c, _ := store.Load(t.Context()); c.AccessToken != "" || c.Config.ClientID != "" {
		t.Fatal("取消留下凭据")
	}
	wait("登录按钮恢复", func() bool { b, ok := view.AccessByRole(ui.RoleButton, "登录"); return ok && !b.Disabled })
	before, ok := view.Find("登录")
	if !ok {
		t.Fatal("未找到登录按钮")
	}
	click(t, view, "登录")
	wait("再次授权", func() bool { return len(view.OpenedURLs()) == 2 })
	if view.HasExactText("登录已取消。") {
		t.Error("新授权仍显示上次取消提示")
	}
	expect("取消登录")
	if during, ok := view.Find("登录"); !ok || before != during {
		t.Errorf("列表等待时登录按钮移动 %v → %v", before, during)
	}
	if !view.HasExactText("等待浏览器授权…") {
		t.Error("列表缺少浏览器等待提示")
	}
	authorize := func(index int, client string) {
		t.Helper()
		u, _ := url.Parse(view.OpenedURLs()[index])
		q := u.Query()
		if q.Get("client_id") != client || q.Get("code_challenge_method") != "S256" {
			t.Fatal("动态注册或授权参数错误")
		}
		resp, err := http.Get(q.Get("redirect_uri") + "?code=demo&state=" + url.QueryEscape(q.Get("state")))
		if err != nil {
			t.Fatal("合成回调失败")
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatal("合成回调被拒绝")
		}
	}
	// 刷新已读到未登录，授权完成后才返回。同一批新增的另一台服务器仍须显示真实状态。
	if _, err := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "zulu", Type: "http", URL: resource}, OAuth: &mcp.OAuthSettings{Enabled: true}}}); err != nil {
		t.Fatal(err)
	}
	captured, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	store.Lock()
	store.capture, store.resume = captured, resume
	store.Unlock()
	ctrl.Reload()
	wait("旧刷新采样", func() bool {
		select {
		case <-captured:
			return true
		default:
			return false
		}
	})
	authorize(1, "dynamic")
	expect("OAuth 已登录")
	release()
	expect("zulu")
	if !view.HasExactText("钥匙串不可用") {
		t.Fatal("同批刷新未更新另一台服务器的凭据状态")
	}
	if c, _ := store.Load(t.Context()); c.AccessToken == "" || !view.HasExactText("OAuth 已登录") || view.HasExactText("需要登录") {
		t.Fatal("旧刷新覆盖登录成功回执")
	}
	click(t, view, "编辑 demo")
	expect("退出登录")
	click(t, view, "退出登录")
	expect("本地已清理，远端令牌可能仍有效。")
	if c, _ := store.Load(t.Context()); c.AccessToken != "" {
		t.Fatal("退出未清除凭据")
	}

	expect("需要登录")
	click(t, view, "自有客户端配置（可选）")
	if err := view.Focus("Client ID"); err != nil {
		t.Fatal(err)
	}
	view.Type("own")
	expect("请先保存服务器，再登录。")
	click(t, view, "保存")
	wait("保存客户端", func() bool { return !view.HasExactText("保存") })
	snap, err := lib.Read()
	if err != nil || snap.Entries[0].Server.OAuth.ClientID != "own" {
		t.Fatal("自有客户端未保存")
	}
	wait("自有客户端登录入口", func() bool { b, ok := view.AccessByRole(ui.RoleButton, "登录"); return ok && !b.Disabled })
	click(t, view, "登录")
	expect("Client Secret · 钥匙串")
	view.Advance(time.Second)
	view.Scroll(ui.Point{X: 235, Y: 320}, 0, 230)
	view.Advance(time.Second)
	for _, field := range []string{"Client ID", "Client Secret"} {
		if r, ok := view.Find(field); !ok || r.Y < 150 || r.Y+r.H > 570 {
			t.Errorf("滚动后字段不可见 %s %v", field, r)
		}
	}
	if err := view.Focus("Client Secret"); err != nil {
		t.Fatal(err)
	}
	view.Type("synthetic-private")
	if strings.Contains(strings.Join(view.Texts(), ""), "synthetic-private") {
		t.Fatal("密钥未遮蔽")
	}
	click(t, view, "登录")
	wait("自有客户端授权", func() bool { return len(view.OpenedURLs()) == 3 })
	expect("等待浏览器授权…")
	authorize(2, "own")
	expect("OAuth 已登录")
	c, _ := own.Load(t.Context())
	if c.Config.ClientSecret != "synthetic-private" || c.Dynamic {
		t.Fatal("自有客户端凭据未隔离保存")
	}
	data, err := os.ReadFile(filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json"))
	if err != nil || strings.Contains(string(data), "synthetic") {
		t.Fatal("登记文件未通过隔离检查")
	}
	wait("退出可用", func() bool { b, ok := view.AccessByRole(ui.RoleButton, "退出登录"); return ok && !b.Disabled })
	click(t, view, "退出登录")
	expect("已保留自有客户端。若服务需要密钥，请重新输入。")
	click(t, view, "重新登录")
	wait("公有客户端授权", func() bool { return len(view.OpenedURLs()) == 4 })
	authorize(3, "own")
	expect("OAuth 已登录")
	c, _ = own.Load(t.Context())
	if c.Config.ClientSecret != "" || c.AccessToken == "" {
		t.Fatal("重登错误复用密钥或缺少凭据")
	}
	own.Lock()
	own.data.ExpiresAt = time.Now().Add(-time.Minute)
	own.Unlock()
	ctrl.Reload()
	expect("登录已过期")
	view.FailOpenURL(oauth.ErrProtocol)
	click(t, view, "重新登录")
	const failed = "登录失败。请核对服务器地址和客户端配置后重试。"
	expect(failed)
	view.Advance(5 * time.Second)
	if !view.HasExactText(failed) {
		t.Fatal("本次登录失败提示提前消失")
	}
	if len(view.OwnedWrites()) != 0 {
		t.Fatal("构建期间写入信号")
	}
}

func TestOAuthPanelLogout(t *testing.T) {
	loc := testkit.New(t)
	t.Setenv("HOME", loc.Home)
	closed := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m struct {
			ID     int
			Method string
		}
		json.NewDecoder(r.Body).Decode(&m)
		result := `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`
		if m.Method == "tools/list" {
			result = `{"tools":[{"name":"demo","inputSchema":{"type":"object"}}]}`
		} else if m.Method != "initialize" {
			w.WriteHeader(202)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, m.ID, result)
	}))
	signal := sync.OnceFunc(func() { close(closed) })
	srv.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			signal()
		}
	}
	srv.Start()
	defer srv.Close()
	store := &panelStore{data: oauth.Credentials{AccessToken: "synthetic"}}
	lib := library.NewWithStore(loc, projection.New(loc), nil, func(string) oauth.CredentialStore { return store })
	snap, err := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "demo", Type: "http", URL: srv.URL}, OAuth: &mcp.OAuthSettings{Enabled: true}, Assigned: map[mcp.AgentHost]struct{}{"claude": {}}}})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	route := snap.Route
	route.On, route.Port = true, ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if _, err = lib.Save(mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &snap.Route, Route: route}); err != nil {
		t.Fatal(err)
	}
	ctrl := NewController()
	ctrl.router = router.New(lib, nil)
	view := ui.NewTester(func() {
		v := &screen{api: panel{library: lib}, authLib: lib, ctrl: ctrl, uiCtx: ui.Current()}
		v.mount(true)
	}, 860, 640)
	defer view.Close()
	defer ctrl.Shutdown()
	wait := func(label string) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
			view.Advance(50 * time.Millisecond)
			if view.HasExactText(label) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("未出现", label)
	}
	wait("OAuth 已登录")
	endpoint := ctrl.router.Endpoint("claude")
	res, err := http.Post(endpoint, "application/json", strings.NewReader(`[{"jsonrpc":"2.0","method":"initialize","id":1},{"jsonrpc":"2.0","method":"tools/list","id":2}]`))
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || !strings.Contains(string(body), "demo__demo") {
		t.Fatal("未建立授权上游")
	}
	select {
	case <-closed:
		t.Fatal("退出前连接已关闭")
	default:
	}
	click(t, view, "编辑 demo")
	wait("退出登录")
	click(t, view, "退出登录")
	wait("需要登录")
	if c, _ := store.Load(t.Context()); c.AccessToken != "" || ctrl.router.Endpoint("claude") != endpoint {
		t.Fatal("凭据未清除或监听改变")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("面板退出后原 HTTP 上游未关闭")
	}
}
