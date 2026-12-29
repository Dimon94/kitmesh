package router

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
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
		var msg struct {
			ID     int
			Method string
		}
		json.NewDecoder(r.Body).Decode(&msg)
		want := "Bearer synthetic-old"
		if reject.Load() {
			want = "Bearer synthetic-new"
		}
		if r.Header.Get("Authorization") != want {
			w.WriteHeader(401)
			return
		}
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
	})
	f.Entries = f.Entries[:1]
	s := &f.Entries[0].Server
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
	if _, err := auth.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, a := range agents {
		if body := a.rpc("tools/call", "a__whoami", nil, 200); !strings.Contains(body, "重新登录") || strings.Contains(body, "synthetic") {
			t.Fatal("退出后未要求重新登录")
		}
	}
}
