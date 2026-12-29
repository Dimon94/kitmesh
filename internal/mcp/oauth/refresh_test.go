package oauth

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 只在临时目录保存合成令牌，子进程通过同目录原子替换共享记录。
type diskStore string

func (d diskStore) Load(context.Context) (Credentials, error) {
	var c Credentials
	b, err := os.ReadFile(string(d))
	if err != nil {
		return c, err
	}
	err = json.Unmarshal(b, &c)
	return c, err
}
func (d diskStore) Replace(_ context.Context, c Credentials) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(string(d)), "record")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), string(d))
}

func TestRefresh(t *testing.T) {
	if dir := os.Getenv("KITMESH_OAUTH_TEST_DIR"); dir != "" {
		d := diskStore(filepath.Join(dir, "record"))
		old, err := d.Load(t.Context())
		if err != nil {
			t.Fatal("无法读取共享授权")
		}
		s := New(old.Metadata.Issuer+"/mcp", filepath.Join(dir, "lock"), d)
		fmt.Print("!")
		var gate [1]byte
		if _, err := io.ReadFull(os.Stdin, gate[:]); err != nil {
			t.Fatal("同步失败")
		}
		rejected := ""
		if gate[0] == 1 {
			rejected = old.AccessToken
		}
		got, err := s.Access(t.Context(), rejected)
		if err != nil || got == "" || got == old.AccessToken {
			t.Fatal("子进程未取得新令牌")
		}
		return
	}
	for _, mode := range []string{"Expiry", "401"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			d := diskStore(filepath.Join(dir, "record"))
			old := Credentials{AccessToken: rand.Text(), RefreshToken: rand.Text(), Config: Config{ClientID: "own"}, ExpiresAt: time.Now().Add(time.Hour)}
			nextAccess, nextRefresh := rand.Text(), rand.Text()
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := calls.Add(1)
				if r.Method != "POST" || r.FormValue("grant_type") != "refresh_token" || r.FormValue("resource") != "http://"+r.Host+"/mcp" || r.FormValue("client_id") != "own" {
					t.Error("刷新请求错误")
				}
				if n == 1 && r.FormValue("refresh_token") == old.RefreshToken {
					json.NewEncoder(w).Encode(map[string]any{"access_token": nextAccess, "refresh_token": nextRefresh, "token_type": "Bearer", "expires_in": 30})
					return
				}
				if r.FormValue("refresh_token") != nextRefresh {
					t.Error("重用旧刷新令牌")
				}
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":"invalid_grant"}`)
			}))
			defer srv.Close()
			old.Metadata = Metadata{Issuer: srv.URL, Token: srv.URL + "/token"}
			rejected := old.AccessToken
			gate := byte(1)
			if mode == "Expiry" {
				old.ExpiresAt = time.Now().Add(time.Second)
				rejected = ""
				gate = 0
			}
			old.RefreshAt = old.ExpiresAt.Add(-time.Minute)
			if d.Replace(t.Context(), old) != nil {
				t.Fatal("初始化失败")
			}
			s := New(srv.URL+"/mcp", filepath.Join(dir, "lock"), d)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRefresh$")
			cmd.Env = append(os.Environ(), "KITMESH_OAUTH_TEST_DIR="+dir)
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			var ready [1]byte
			if _, err := io.ReadFull(out, ready[:]); err != nil || ready[0] != '!' {
				t.Fatal("子进程未就绪")
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			for range 10 {
				wg.Go(func() {
					<-start
					got, err := s.Access(ctx, rejected)
					if err != nil || got != nextAccess {
						t.Error("并发刷新未返回新令牌")
					}
				})
			}
			if _, err := in.Write([]byte{gate}); err != nil {
				t.Fatal(err)
			}
			close(start)
			in.Close()
			wg.Wait()
			io.Copy(io.Discard, out)
			if cmd.Wait() != nil {
				t.Fatal("子进程刷新失败")
			}
			saved, err := d.Load(ctx)
			if err != nil || saved.AccessToken != nextAccess || saved.RefreshToken != nextRefresh || calls.Load() != 1 {
				t.Fatal("单飞或轮换失败")
			}
			if _, err := s.Access(ctx, nextAccess); err != ErrLogin {
				t.Fatal("失效未要求重新登录")
			}
			if _, err := s.Access(ctx, ""); err != ErrLogin || calls.Load() != 2 {
				t.Fatal("失效后重复刷新")
			}
		})
	}
}

// 等待者进入 select 时才取消首个请求。
type waiterContext struct {
	context.Context
	cancel context.CancelFunc
}

func (w waiterContext) Done() <-chan struct{} {
	w.cancel()
	return w.Context.Done()
}

func TestCanceledLeader(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	leader, stop := context.WithCancel(ctx)
	defer stop()
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
			return
		}
		fmt.Fprint(w, `{"access_token":"new","token_type":"Bearer"}`)
	}))
	defer srv.Close()
	defer close(release)
	m := &MemoryStore{Credentials{Metadata: Metadata{Token: srv.URL}, AccessToken: "old", RefreshToken: rand.Text()}}
	s := New(srv.URL, filepath.Join(t.TempDir(), "lock"), m)
	done := make(chan error, 1)
	go func() { _, err := s.Access(leader, "old"); done <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("刷新未开始")
	}
	got, err := s.Access(waiterContext{ctx, stop}, "old")
	if <-done != context.Canceled || err != nil || got != "new" || calls.Load() != 2 {
		t.Fatalf("等待者未接手刷新 %v", err)
	}
}

type panicStore struct{ MemoryStore }

func (m *panicStore) Load(context.Context) (Credentials, error) {
	panic("load")
}

func TestPanicReleasesFlight(t *testing.T) {
	s := New("https://example.invalid", filepath.Join(t.TempDir(), "lock"), &panicStore{})
	func() {
		defer func() {
			if recover() != "load" {
				t.Fatal("未传播存储异常")
			}
		}()
		s.Access(t.Context(), "")
	}()
	s.store = &MemoryStore{}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := s.Access(ctx, ""); err != ErrLogin {
		t.Fatalf("异常后仍阻塞 %v", err)
	}
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelBody) Close() error {
	b.cancel()
	return b.ReadCloser.Close()
}

func TestCanceledInvalidGrant(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		fmt.Fprint(w, `{"error":"invalid_grant"}`)
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	defer func() { client.Transport = nil }()
	client.Transport = responseHook(func(resp *http.Response) { resp.Body = cancelBody{resp.Body, cancel} })
	c := Config{ClientID: "own"}
	m := &MemoryStore{Credentials{Config: c, Metadata: Metadata{Token: srv.URL}, AccessToken: "old", RefreshToken: rand.Text()}}
	s := New(srv.URL, filepath.Join(t.TempDir(), "lock"), m)
	if _, err := s.Access(ctx, "old"); err != ErrLogin || ctx.Err() != context.Canceled || m.data.Config != c || m.data.AccessToken != "" || m.data.RefreshToken != "" {
		t.Fatalf("取消后未清除失效授权 %v", err)
	}
}
