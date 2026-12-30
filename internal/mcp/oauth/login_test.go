package oauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type MemoryStore struct{ data Credentials }

func (m *MemoryStore) Load(context.Context) (Credentials, error)      { return m.data, nil }
func (m *MemoryStore) Replace(_ context.Context, c Credentials) error { m.data = c; return nil }

type fixture struct {
	base, code, access, refresh, secret string
	server                              Metadata
	redirect, challenge, verifier       atomic.Value
	registrations, revocations          atomic.Int32
	reject, failRevoke, omitPKCE        bool
}

func setup(t *testing.T) *fixture {
	f := &fixture{code: rand.Text(), access: rand.Text(), refresh: rand.Text(), secret: rand.Text()}
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	f.base = srv.URL
	f.server = Metadata{Issuer: f.base + "/as", Authorization: f.base + "/authorize", Token: f.base + "/token", Registration: f.base + "/register", Revocation: f.base + "/revoke", Challenges: []string{"S256"}}
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"resource": f.base + "/mcp", "authorization_servers": []string{f.base + "/as"}})
	})
	mux.HandleFunc("GET /.well-known/oauth-authorization-server/as", func(w http.ResponseWriter, r *http.Request) {
		if f.omitPKCE {
			json.NewEncoder(w).Encode(map[string]string{"issuer": f.server.Issuer, "authorization_endpoint": f.server.Authorization, "token_endpoint": f.server.Token})
			return
		}
		json.NewEncoder(w).Encode(f.server)
	})
	mux.HandleFunc("POST /register", func(w http.ResponseWriter, r *http.Request) {
		var d struct {
			URIs   []string `json:"redirect_uris"`
			Method string   `json:"token_endpoint_auth_method"`
		}
		if json.NewDecoder(r.Body).Decode(&d) != nil || len(d.URIs) != 1 || !strings.HasPrefix(d.URIs[0], "http://127.0.0.1:") || d.Method != "none" {
			t.Error("DCR 参数错误")
			w.WriteHeader(400)
			return
		}
		f.registrations.Add(1)
		f.redirect.Store(d.URIs[0])
		w.WriteHeader(201)
		fmt.Fprint(w, `{"client_id":"dynamic"}`)
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("resource") != f.base+"/mcp" || q.Get("code_challenge_method") != "S256" || q.Get("state") == "" || q.Get("response_type") != "code" || q.Has("client_secret") {
			t.Error("授权参数错误")
		}
		if q.Get("client_id") == "dynamic" && f.redirect.Load() != q.Get("redirect_uri") {
			t.Error("注册回调不匹配")
		}
		f.challenge.Store(q.Get("code_challenge"))
		state := q.Get("state")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code="+f.code+"&state="+state, 302)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		v := r.FormValue("code_verifier")
		f.verifier.Store(v)
		hash := sha256.Sum256([]byte(v))
		if len(v) < 43 || base64.RawURLEncoding.EncodeToString(hash[:]) != f.challenge.Load() || r.FormValue("resource") != f.base+"/mcp" || r.FormValue("code") != f.code || r.FormValue("grant_type") != "authorization_code" {
			t.Error("换取令牌参数错误")
		}
		id, secret, ok := r.BasicAuth()
		if r.FormValue("client_id") != "dynamic" && (!ok || id != "own" || secret != f.secret) {
			t.Error("客户端认证失败")
		}
		if f.reject {
			http.Error(w, v+f.secret+f.access+f.refresh+f.code, 400)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"access_token": f.access, "refresh_token": f.refresh, "token_type": "Bearer", "expires_in": 3600})
	})
	mux.HandleFunc("POST /revoke", func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("token") != f.refresh || r.FormValue("token_type_hint") != "refresh_token" {
			t.Error("撤销令牌错误")
		}
		f.revocations.Add(1)
		if f.failRevoke {
			w.WriteHeader(503)
		}
	})
	return f
}

func (f *fixture) session(t *testing.T, m CredentialStore) *Session {
	return New(f.base+"/mcp", filepath.Join(t.TempDir(), "lock"), m)
}
func browser(raw string) error {
	resp, err := http.Get(raw)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}

func TestLoginLogout(t *testing.T) {
	for _, dynamic := range []bool{true, false} {
		t.Run(map[bool]string{true: "DCR", false: "Own"}[dynamic], func(t *testing.T) {
			f := setup(t)
			f.failRevoke = !dynamic
			m := &MemoryStore{}
			s := f.session(t, m)
			c := Config{}
			if !dynamic {
				c = Config{ClientID: "own", ClientSecret: f.secret}
			}
			if err := s.Login(t.Context(), "", c, browser); err != nil {
				t.Fatal(err)
			}
			if (f.registrations.Load() == 1) != dynamic || m.data.Dynamic != dynamic || m.data.RefreshToken != f.refresh {
				t.Fatal("客户端或授权错误")
			}
			if got, err := s.Access(t.Context(), ""); err != nil || got != f.access {
				t.Fatal("授权不可用")
			}
			result, err := s.Logout(t.Context())
			if err != nil || !result.LocalCleared || result.Revoked != dynamic || result.RemoteMayRemainValid == dynamic || f.revocations.Load() != 1 {
				t.Fatal("撤销结果错误")
			}
			if m.data.Config != c || m.data.RefreshToken != "" || m.data.Dynamic {
				t.Fatal("退出清理错误")
			}
			if _, err := s.Access(t.Context(), ""); err != ErrLogin {
				t.Fatal("退出后仍可访问")
			}
			if s.Clear(t.Context()) != nil || m.data.Config != (Config{}) {
				t.Fatal("清除失败")
			}
		})
	}
}

func TestFixedPortAndCancel(t *testing.T) {
	f := setup(t)
	m := &MemoryStore{}
	s := f.session(t, m)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	c := Config{ClientID: "own", ClientSecret: f.secret, RedirectPort: uint16(l.Addr().(*net.TCPAddr).Port)}
	if s.Login(t.Context(), "", c, browser) != ErrPort {
		t.Fatal("端口冲突未拒绝")
	}
	l.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = s.Login(ctx, "", c, func(raw string) error {
		u, _ := url.Parse(raw)
		if u.Query().Get("redirect_uri") != "http://"+addr+"/callback" {
			t.Fatal("固定端口不匹配")
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || m.data.Config.ClientID != "" || m.data.AccessToken != "" {
		t.Fatal("取消失败")
	}
	again, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatal("端口未释放")
	}
	again.Close()
	if err := s.Login(t.Context(), "", c, browser); err != nil {
		t.Fatal(err)
	}
}

func TestCallbackState(t *testing.T) {
	f := setup(t)
	m := &MemoryStore{}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err := f.session(t, m).Login(ctx, "", Config{}, func(raw string) error {
		u, _ := url.Parse(raw)
		for _, query := range []string{"?state=wrong&code=x", "?error=denied"} {
			resp, err := http.Get(u.Query().Get("redirect_uri") + query)
			if err != nil {
				return err
			}
			resp.Body.Close()
			if resp.StatusCode != 400 {
				t.Fatal("无效 state 未返回 400")
			}
		}
		return browser(raw)
	})
	if err != nil || m.data.AccessToken != f.access {
		t.Fatalf("合法回调未完成登录 %v", err)
	}
}

func TestCallbackFailure(t *testing.T) {
	for _, suffix := range []string{"&error=access_denied", ""} {
		f := setup(t)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		err := f.session(t, &MemoryStore{}).Login(ctx, "", Config{}, func(raw string) error {
			u, _ := url.Parse(raw)
			q := u.Query()
			return browser(q.Get("redirect_uri") + "?state=" + q.Get("state") + suffix)
		})
		cancel()
		if err != ErrCallback || f.verifier.Load() != nil {
			t.Fatal("合法 state 的失败回调未终止登录")
		}
	}
}

type responseHook func(*http.Response)

func (hook responseHook) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil {
		hook(resp)
	}
	return resp, err
}

func TestResponseLimit(t *testing.T) {
	for _, path := range []string{"/.well-known/oauth-protected-resource/mcp", "/.well-known/oauth-authorization-server/as", "/register", "/token"} {
		t.Run(path, func(t *testing.T) {
			f := setup(t)
			m := &MemoryStore{}
			defer func() { client.Transport = nil }()
			client.Transport = responseHook(func(resp *http.Response) {
				if resp.Request.URL.Path == path {
					resp.Body = struct {
						io.Reader
						io.Closer
					}{io.MultiReader(resp.Body, strings.NewReader(strings.Repeat(" ", 1<<20))), resp.Body}
				}
			})
			err := f.session(t, m).Login(t.Context(), "", Config{}, browser)
			if !errors.Is(err, ErrProtocol) || !strings.Contains(err.Error(), "1 MiB") || m.data.AccessToken != "" {
				t.Fatalf("超限响应未明确拒绝 %v", err)
			}
		})
	}
}

func TestRedaction(t *testing.T) {
	f := setup(t)
	f.reject = true
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(old)
	err := f.session(t, &MemoryStore{}).Login(t.Context(), "", Config{ClientID: "own", ClientSecret: f.secret}, browser)
	if err != ErrProtocol || f.verifier.Load() == nil {
		t.Fatal("未触发换取令牌失败")
	}
	for _, value := range []string{f.code, f.access, f.refresh, f.secret, f.verifier.Load().(string)} {
		if strings.Contains(err.Error()+logs.String()+strings.Join(os.Args, " "), value) {
			t.Fatal("泄露凭据")
		}
	}
}

func TestDiscoveryRejected(t *testing.T) {
	for _, field := range []string{"issuer", "authorization", "token", "resource", "pkce", "missingPKCE"} {
		t.Run(field, func(t *testing.T) {
			f := setup(t)
			resource := f.base + "/mcp"
			switch field {
			case "issuer":
				f.server.Issuer += "/"
			case "authorization":
				f.server.Authorization = "http://example.invalid/"
			case "token":
				f.server.Token = "http://example.invalid/"
			case "resource":
				resource += "/other"
			case "missingPKCE":
				f.omitPKCE = true
			case "pkce":
				f.server.Challenges = []string{"plain"}
			}
			if _, err := Discover(t.Context(), resource, f.base+"/.well-known/oauth-protected-resource/mcp"); err != ErrProtocol {
				t.Fatal("未拒绝无效元数据")
			}
		})
	}
}

func TestCrossOriginRedirect(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	f := setup(t)
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, secret, ok := r.BasicAuth(); !ok || secret != f.secret || r.FormValue("code") != f.code {
			t.Error("缺少原始认证")
		}
		http.Redirect(w, r, other.URL, 307)
	}))
	defer redirect.Close()
	f.server.Token = redirect.URL
	if f.session(t, &MemoryStore{}).Login(t.Context(), "", Config{ClientID: "own", ClientSecret: f.secret}, browser) != ErrProtocol || hits.Load() != 0 {
		t.Fatal("跨源转发")
	}
}

func TestCancelAfterRegistration(t *testing.T) {
	f := setup(t)
	m := &MemoryStore{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := f.session(t, m).Login(ctx, "", Config{}, func(string) error { cancel(); return nil })
	if err != context.Canceled || f.registrations.Load() != 1 || m.data.Config.ClientID != "" || m.data.AccessToken != "" {
		t.Fatal("取消后残留动态客户端或令牌")
	}
}

type statusStore struct {
	MemoryStore
	fail   bool
	writes int
}

func (s *statusStore) Load(ctx context.Context) (Credentials, error) {
	if s.fail {
		return Credentials{}, errors.New("synthetic-private")
	}
	return s.MemoryStore.Load(ctx)
}
func (s *statusStore) Replace(ctx context.Context, c Credentials) error {
	s.writes++
	return s.MemoryStore.Replace(ctx, c)
}

func TestLocalStatus(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	defer srv.Close()
	store := &statusStore{}
	session := New(srv.URL, filepath.Join(t.TempDir(), "lock"), store)
	check := func(want LocalStatus) {
		t.Helper()
		before := store.writes
		got, err := session.LocalStatus(t.Context())
		if err != nil || got != want || store.writes != before || calls.Load() != 0 {
			t.Fatal("本地状态错误或产生副作用")
		}
	}
	check(SignedOut)
	for _, dynamic := range []bool{false, true} {
		store.data = Credentials{Dynamic: dynamic, Config: Config{ClientID: "id", ClientSecret: "synthetic-private"}, Metadata: Metadata{Token: srv.URL}, AccessToken: "synthetic-access", RefreshToken: "synthetic-refresh", ExpiresAt: time.Now().Add(-time.Minute)}
		check(Expired)
		store.data.ExpiresAt = time.Now().Add(time.Minute)
		check(SignedIn)
		if _, err := session.Logout(t.Context()); err != nil {
			t.Fatal("退出失败")
		}
		if dynamic {
			check(SignedOut)
		} else {
			check(ClientRetained)
		}
	}
	store.fail = true
	before := store.writes
	if status, err := session.LocalStatus(t.Context()); status != 0 || err != ErrStore || store.writes != before || calls.Load() != 0 {
		t.Fatal("读取失败未隔离")
	}
}
