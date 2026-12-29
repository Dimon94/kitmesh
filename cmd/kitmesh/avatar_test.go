package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

type avatarTransport func(*http.Request) (*http.Response, error)

func (f avatarTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSourceAvatar(t *testing.T) {
	config := t.TempDir()
	root := filepath.Join(config, "com.dimon.kitmesh", "Sources", "id")
	store := newAvatarStore(config)
	for _, tc := range []struct{ source, path, want string }{
		{"github.com/Ac-Me/team", root, "ac-me"},
		{"github.com/Ac-Me/team", root + "-other", "ac-me"},
		{"github.com/Ac-Me/team", config, ""},
		{"github.com/Ac-Me/team", filepath.Join(config, "com.dimon.kitmesh", "Sources-other", "id"), ""},
		{"gitlab.com/Ac-Me/team", root, ""},
		{"github.com/a?b/team", root, ""},
		{"github.com/../team", root, ""},
	} {
		id := p.SourceKey(tc.source)
		row := member{id: p.SkillID{Source: id}, Entry: readmodel.Entry{Checkouts: []p.Checkout{{Source: id, Root: p.CanonicalPath(tc.path)}}}}
		if got := store.owner([]member{row}); got != tc.want {
			t.Fatalf("%+v 得到 %q", tc, got)
		}
	}
	data, err := assets.ReadFile("assets/host-claude@2x.png")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	transport := avatarTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://github.com/ac-me.png?size=64" || req.Header.Get("Authorization") != "" || req.Header.Get("Cookie") != "" {
			t.Fatal("头像请求不是匿名的所有者地址")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	load := func() bool {
		fresh := newAvatarStore(config)
		fresh.client.Transport = transport
		return fresh.load("ac-me") != nil
	}
	if !load() || !load() || calls != 1 {
		t.Fatal("重开窗口未命中磁盘缓存", calls)
	}
	path := filepath.Join(config, "com.dimon.kitmesh", "avatar-cache", "ac-me.png")
	old := time.Now().Add(-7 * 24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if !load() || calls != 2 {
		t.Fatal("七天后未更新")
	}
	if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if !load() || calls != 3 {
		t.Fatal("无效缓存未更新")
	}
	data = []byte("not an image")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if load() {
		t.Fatal("无效响应不能作为头像")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("无效图片不应缓存")
	}
}
