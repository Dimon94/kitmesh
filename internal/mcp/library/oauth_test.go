package library_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
)

type isolatedStore struct {
	c      oauth.Credentials
	locked bool
}

func (s *isolatedStore) Load(context.Context) (oauth.Credentials, error) { return s.c, nil }
func (s *isolatedStore) Replace(_ context.Context, c oauth.Credentials) error {
	if s.locked {
		return oauth.ErrStore
	}
	s.c = c
	return nil
}
func TestOAuthRegistration(t *testing.T) {
	for _, mode := range []string{"remove", "url", "disable", "locked"} {
		t.Run(mode, func(t *testing.T) {
			loc := isolated(t)
			stores := map[string]*isolatedStore{}
			open := func() mcp.OAuthLibrary {
				return library.NewWithStore(loc, nil, nil, func(key string) oauth.CredentialStore {
					if stores[key] == nil {
						stores[key] = &isolatedStore{}
					}
					return stores[key]
				})
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.FormValue("token") != "synthetic-refresh" {
					t.Error("未撤销原刷新令牌")
				}
				if mode == "disable" {
					w.WriteHeader(503)
				}
			}))
			defer srv.Close()
			cfg := mcp.OAuthSettings{Enabled: true, ClientID: "own"}
			input := definition.FormInput{Name: "sample", Type: "http", URL: srv.URL + "/mcp"}
			lib := open()
			save(t, lib, mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: input, OAuth: &cfg}})
			lib = open()
			snap, err := lib.Read()
			if err != nil || len(snap.Entries) != 1 || snap.Entries[0].Server.OAuth != cfg {
				t.Fatal("配置未持久化")
			}
			e := snap.Entries[0]
			session := lib.OAuthSession(e.Server)
			var store *isolatedStore
			for _, v := range stores {
				store = v
			}
			store.c = oauth.Credentials{Config: oauth.Config{ClientID: "own", ClientSecret: "synthetic-secret"}, AccessToken: "synthetic-access", RefreshToken: "synthetic-refresh", Metadata: oauth.Metadata{Revocation: srv.URL}}
			if _, err := session.Access(t.Context(), ""); err != nil {
				t.Fatal(err)
			}
			input.Notes = "edited"
			e = save(t, lib, mcp.Change{Kind: mcp.Edit, ServerID: e.Server.ID, Before: &e, Draft: mcp.Draft{Input: input}}).Entries[0]
			if e.Server.OAuth != cfg || store.c.AccessToken == "" {
				t.Fatal("普通编辑丢失授权")
			}
			raw, err := os.ReadFile(filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json"))
			if err != nil {
				t.Fatal(err)
			}
			for _, bad := range []string{"synthetic-", "client_secret", "access_token", "refresh_token", "Authorization"} {
				if strings.Contains(string(raw), bad) {
					t.Fatal("登记泄露凭据")
				}
			}
			change := mcp.Change{Kind: mcp.Remove, ServerID: e.Server.ID, Before: &e}
			if mode == "url" || mode == "disable" {
				change.Kind = mcp.Edit
				if mode == "url" {
					input.URL = srv.URL + "/other"
				} else {
					change.Draft.OAuth = &mcp.OAuthSettings{}
				}
				change.Draft.Input = input
			}
			store.locked = mode == "locked"
			result := save(t, lib, change)
			c := result.OAuthCleanup
			if c == nil || c.LocalCleared == store.locked || c.RemoteMayRemainValid != (mode == "disable") || c.Revoked == (mode == "disable") {
				t.Fatal("未报告清理结果")
			}
			if !store.locked && (store.c.Config.ClientSecret != "" || store.c.AccessToken != "" || store.c.RefreshToken != "") {
				t.Fatal("旧凭据残留")
			}
			if change.Kind == mcp.Remove && len(result.Entries) != 0 {
				t.Fatal("未删除登记")
			}
			if mode == "url" {
				lib.OAuthSession(result.Entries[0].Server)
				if len(stores) != 2 {
					t.Fatal("改源未隔离凭据")
				}
			}
		})
	}
}
