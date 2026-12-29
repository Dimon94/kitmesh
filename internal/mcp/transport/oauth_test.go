package transport_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

type accessFunc func(context.Context, string) (string, error)

func (f accessFunc) Access(ctx context.Context, rejected string) (string, error) {
	return f(ctx, rejected)
}

func TestOAuthHTTP(t *testing.T) {
	for _, mode := range []string{"refresh", "denied", "login", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := hits.Add(1)
				want := "Bearer synthetic-old"
				if n > 1 {
					want = "Bearer synthetic-new"
				}
				if r.Header.Get("Authorization") != want {
					t.Error("授权头错误")
				}
				if mode == "redirect" {
					http.Redirect(w, r, "/other", 307)
					return
				}
				if n == 1 || mode == "denied" {
					http.Error(w, want, 401)
					return
				}
				if n == 2 {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-11-25","capabilities":{"tools":{}}}}`)
				}
			}))
			defer srv.Close()
			count := 0
			tokens := accessFunc(func(_ context.Context, rejected string) (string, error) {
				count++
				if count == 1 {
					return "synthetic-old", nil
				}
				if count == 2 && rejected != "synthetic-old" {
					t.Error("未传入被拒令牌")
				}
				if mode == "login" {
					return "", fmt.Errorf("synthetic-old %w", oauth.ErrLogin)
				}
				return "synthetic-new", nil
			})
			s, err := transport.OpenOAuth(t.Context(), definition.Definition{Link: definition.HTTP{URL: srv.URL}}, nil, tokens)
			if mode == "refresh" {
				if err != nil || hits.Load() != 3 || count != 3 {
					t.Fatal("刷新后握手失败")
				}
				s.Close()
				return
			}
			want, requests := transport.LoginRequired, int32(2)
			if mode == "login" {
				requests = 1
			}
			if mode == "redirect" {
				want, requests = transport.Redirect, 1
			}
			var f *transport.Failure
			if !errors.As(err, &f) || f.Category != want || strings.Contains(err.Error(), "synthetic-") || hits.Load() != requests {
				t.Fatal("错误分类、脱敏或重试次数不符")
			}
		})
	}
}
