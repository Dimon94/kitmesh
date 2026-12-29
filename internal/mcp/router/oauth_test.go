package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
)

type routeCredentials struct{ c oauth.Credentials }

func (s *routeCredentials) Load(context.Context) (oauth.Credentials, error)      { return s.c, nil }
func (s *routeCredentials) Replace(_ context.Context, c oauth.Credentials) error { s.c = c; return nil }

type authorizedFixture struct {
	*fixture
	store    routeCredentials
	sessions int
}

func (f *authorizedFixture) OAuthSession(s mcp.LocalServer) *oauth.Session {
	f.sessions++
	return oauth.New(s.Link.(definition.HTTP).URL, filepath.Join(f.dir, "auth.lock"), &f.store)
}
func TestOAuthSharedRoute(t *testing.T) {
	f := &authorizedFixture{fixture: setup(t)}
	var logins, refreshes, opens atomic.Int32
	var reject atomic.Bool
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"resource":"%s/mcp","authorization_servers":[%q]}`, srv.URL, srv.URL)
	})
	mux.HandleFunc("/.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(oauth.Metadata{Issuer: srv.URL, Authorization: srv.URL + "/authorize", Token: srv.URL + "/token", Challenges: []string{"S256"}})
	})
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
		logins.Add(1)
		q := r.URL.Query()
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=synthetic&state="+q.Get("state"), 302)
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("grant_type") == "refresh_token" {
			refreshes.Add(1)
			if r.FormValue("refresh_token") != "synthetic-refresh" {
				t.Error("刷新凭据不符")
			}
			fmt.Fprint(w, `{"access_token":"synthetic-new","refresh_token":"rotated","token_type":"Bearer"}`)
			return
		}
		fmt.Fprint(w, `{"access_token":"synthetic-old","refresh_token":"synthetic-refresh","token_type":"Bearer"}`)
	})
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		want := "Bearer synthetic-old"
		if reject.Load() {
			want = "Bearer synthetic-new"
		}
		if r.Header.Get("Authorization") != want {
			w.WriteHeader(401)
			return
		}
		serveWhoami(w, r, &opens)
	})
	f.Entries = f.Entries[:1]
	s := &f.Entries[0].Server
	s.KeepAlive = true
	s.Link = definition.HTTP{URL: srv.URL + "/mcp"}
	s.OAuth = mcp.OAuthSettings{Enabled: true, ClientID: "own"}
	f.r.library = f
	f.start()
	agents := []*agent{f.agent("claude"), f.agent("codex")}
	for _, a := range agents {
		if body := a.list(); !strings.Contains(body, "重新登录") || strings.Contains(body, "synthetic") {
			t.Fatal("缺少登录指引")
		}
		if body := a.rpc("tools/call", "a__whoami", nil, 200); !strings.Contains(body, "登录") {
			t.Fatal("未登录调用缺少指引")
		}
	}
	auth := f.r.pool["a"].auth
	err := auth.Login(t.Context(), "", oauth.Config{ClientID: "own"}, func(raw string) error {
		res, err := http.Get(raw)
		if err != nil {
			return err
		}
		return res.Body.Close()
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		a.list("a__whoami")
	}
	reject.Store(true)
	var wg sync.WaitGroup
	for i := range 10 {
		a := *agents[i%2]
		wg.Go(func() {
			if body := a.rpc("tools/call", "a__whoami", nil, 200); !strings.Contains(body, `"text":"shared"`) {
				t.Error("共享调用失败")
			}
		})
	}
	wg.Wait()
	if f.sessions != 1 || logins.Load() != 1 || refreshes.Load() != 1 || opens.Load() != 1 {
		t.Fatal("重复创建授权、登录、刷新或连接")
	}
	old := f.r.pool["a"].session.(interface{ Done() <-chan struct{} }).Done()
	if _, err := f.r.Logout(t.Context(), *s); err != nil {
		t.Fatal(err)
	}
	select {
	case <-old:
	default:
		t.Fatal("退出返回时旧会话 Done 尚未关闭")
	}
	f.r.Reload(f.Snapshot)
	if f.r.pool["a"].session != nil || len(f.r.pool["a"].tools) != 0 {
		t.Fatal("KeepAlive 重载后仍保留旧会话或工具")
	}
	for _, a := range agents {
		if body := a.rpc("tools/call", "a__whoami", nil, 200); !strings.Contains(body, "重新登录") || strings.Contains(body, "synthetic") {
			t.Fatal("退出后未要求重新登录")
		}
	}
}

func serveWhoami(w http.ResponseWriter, r *http.Request, opens *atomic.Int32) {
	var msg struct {
		ID     int
		Method string
	}
	json.NewDecoder(r.Body).Decode(&msg)
	var result string
	switch msg.Method {
	case "initialize":
		opens.Add(1)
		result = `{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}`
	case "tools/list":
		result = `{"tools":[{"name":"whoami","inputSchema":{"type":"object"}}]}`
	case "tools/call":
		result = `{"content":[{"type":"text","text":"shared"}]}`
	default:
		return
	}
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, msg.ID, result)
}

type reloadLibrary struct {
	mcp.OAuthLibrary
	snapshot mcp.Snapshot
}

func (l reloadLibrary) Read() (mcp.Snapshot, error) { return l.snapshot, nil }

func TestOAuthSharedRouteReload(t *testing.T) {
	for _, change := range []string{"URL", "ClientID", "Disable", "Enable"} {
		t.Run(change, func(t *testing.T) {
			f := setup(t)
			f.Entries = f.Entries[:1]
			s := &f.Entries[0].Server
			var opens atomic.Int32
			type target struct{ server, authorization string }
			var expected atomic.Value
			upstream := func(name string) definition.HTTP {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					want := expected.Load().(target)
					if name != want.server || r.Header.Get("Authorization") != want.authorization {
						t.Errorf("请求命中 %s，目标或授权头与当前配置不符", name)
					}
					serveWhoami(w, r, &opens)
				}))
				t.Cleanup(srv.Close)
				return definition.HTTP{URL: srv.URL + "/mcp"}
			}
			s.Link = upstream("A")
			if err := os.MkdirAll(filepath.Join(f.dir, "com.dimon.kitmesh", "mcp", "library"), 0700); err != nil {
				t.Fatal(err)
			}
			// 保留旧分区的令牌，只有切换凭据键才能读到新令牌。
			stores := map[string]*routeCredentials{}
			current := &routeCredentials{c: oauth.Credentials{AccessToken: "synthetic-old"}}
			lib := library.NewWithStore(personal.Locations{ConfigDir: f.dir}, nil, nil, func(key string) oauth.CredentialStore {
				if stores[key] == nil {
					stores[key] = current
				}
				return stores[key]
			})
			cfg := mcp.OAuthSettings{Enabled: true, ClientID: "first"}
			if change == "Enable" {
				expected.Store(target{"A", ""})
			} else {
				s.OAuth = cfg
				expected.Store(target{"A", "Bearer synthetic-old"})
			}
			f.r.library = reloadLibrary{lib, f.Snapshot}
			f.start()
			a := f.agent("codex")
			a.list("a__whoami")
			a.call("a__whoami", "shared")
			if opens.Load() != 1 {
				t.Fatal("重载前应只初始化一次")
			}

			current = &routeCredentials{c: oauth.Credentials{AccessToken: "synthetic-new"}}
			next := target{"A", "Bearer synthetic-new"}
			switch change {
			case "URL":
				s.Link = upstream("B")
				next.server = "B"
			case "ClientID":
				s.OAuth.ClientID = "second"
			case "Disable":
				s.OAuth = mcp.OAuthSettings{}
				next.authorization = ""
			case "Enable":
				s.OAuth = cfg
				current = &routeCredentials{}
				next = target{}
			}
			expected.Store(next)
			f.r.Reload(f.Snapshot)
			if change == "Enable" {
				if body := a.rpc("tools/call", "a__whoami", nil, 200); !strings.Contains(body, "重新登录") {
					t.Fatalf("开启授权后未要求登录：%s", body)
				}
				current.c.AccessToken = "synthetic-new"
				expected.Store(target{"A", "Bearer synthetic-new"})
			}
			a.call("a__whoami", "shared")
			if opens.Load() != 2 {
				t.Fatal("重载后应重新初始化上游会话")
			}
		})
	}
}

// 用关闭屏障把新授权和下一次连接排在退出清理期间。
type logoutBarrier struct {
	transport.Session
	entered, resume chan struct{}
}

func (s *logoutBarrier) Close() error { close(s.entered); <-s.resume; return s.Session.Close() }
func (s *logoutBarrier) Done() <-chan struct{} {
	return s.Session.(interface{ Done() <-chan struct{} }).Done()
}

type unconfirmedClose struct{ transport.Session }

func (s unconfirmedClose) Close() error          { return nil }
func (s unconfirmedClose) Done() <-chan struct{} { return nil }

func TestLogoutHandoff(t *testing.T) {
	f := &authorizedFixture{fixture: setup(t)}
	var opens atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { serveWhoami(w, r, &opens) }))
	defer srv.Close()
	for i := range f.Entries {
		f.Entries[i].Server.Link = definition.HTTP{URL: srv.URL}
	}
	s := f.Entries[0].Server
	s.OAuth.Enabled = true
	s.KeepAlive = true
	f.Entries[0].Server = s
	f.store.c = oauth.Credentials{AccessToken: "first"}
	f.r.library = f
	f.start()
	a := f.agent("codex")
	a.list("a__whoami", "b__whoami")
	addr := f.r.Endpoint("codex")
	u, b := f.r.pool["a"], f.r.pool["b"].session
	barrier := &logoutBarrier{u.session, make(chan struct{}), make(chan struct{})}
	u.session = barrier
	resume := sync.OnceFunc(func() { close(barrier.resume) })
	defer resume()
	done := make(chan error, 1)
	go func() { _, err := f.r.Logout(t.Context(), s); done <- err }()
	select {
	case <-barrier.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("未启动旧连接清理")
	}
	if f.store.c.AccessToken != "" {
		t.Fatal("未清除旧授权")
	}
	f.store.c = oauth.Credentials{AccessToken: "second"}
	listed := make(chan struct{})
	go func() { defer close(listed); a.list("a__whoami", "b__whoami") }()
	resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	<-listed
	if u.session == nil || u.session == barrier || u.exited() || opens.Load() != 3 || f.r.pool["b"].session != b || f.r.Endpoint("codex") != addr {
		t.Fatal("退出影响重登、其他连接或监听")
	}
	live := u.session
	u.session = unconfirmedClose{live}
	result, err := f.r.Logout(t.Context(), s)
	if err == nil || !result.LocalCleared {
		t.Fatal("未区分本地已退出和上游清理失败")
	}
	live.Close()
}
