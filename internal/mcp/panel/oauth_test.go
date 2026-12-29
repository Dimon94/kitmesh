package panel

import (
	"context"
	"encoding/json"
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
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

type panelStore struct {
	sync.Mutex
	data   oauth.Credentials
	locked bool
}

func (s *panelStore) Load(context.Context) (oauth.Credentials, error) {
	s.Lock()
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
	lib := library.NewWithStore(loc, projection.New(loc), nil, func(string) oauth.CredentialStore { return store })
	_, err := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.FormInput{Name: "demo", Type: "http", URL: resource}, OAuth: &mcp.OAuthSettings{Enabled: true}}})
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController()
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
	click(t, view, "登录")
	wait("再次授权", func() bool { return len(view.OpenedURLs()) == 2 })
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
	authorize(1, "dynamic")
	expect("OAuth 已登录")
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
	click(t, view, "登录")
	expect("Client Secret · 钥匙串")
	if err := view.Focus("Client Secret"); err != nil {
		t.Fatal(err)
	}
	view.Type("synthetic-private")
	if strings.Contains(strings.Join(view.Texts(), ""), "synthetic-private") {
		t.Fatal("密钥未遮蔽")
	}
	click(t, view, "登录")
	wait("自有客户端授权", func() bool { return len(view.OpenedURLs()) == 3 })
	authorize(2, "own")
	expect("OAuth 已登录")
	c, _ := store.Load(t.Context())
	if c.Config.ClientSecret != "synthetic-private" || c.Dynamic {
		t.Fatal("自有客户端凭据未隔离保存")
	}
	data, err := os.ReadFile(filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json"))
	if err != nil || strings.Contains(string(data), "synthetic") {
		t.Fatal("登记文件未通过隔离检查")
	}
	click(t, view, "退出登录")
	expect("已保留自有客户端。若服务需要密钥，请重新输入。")
	click(t, view, "重新登录")
	wait("公有客户端授权", func() bool { return len(view.OpenedURLs()) == 4 })
	authorize(3, "own")
	expect("OAuth 已登录")
	c, _ = store.Load(t.Context())
	if c.Config.ClientSecret != "" || c.AccessToken == "" {
		t.Fatal("重登错误复用密钥或缺少凭据")
	}
	if len(view.OwnedWrites()) != 0 {
		t.Fatal("构建期间写入信号")
	}
}
