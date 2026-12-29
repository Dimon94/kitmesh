//go:build cgo

package oauth

import (
	"crypto/rand"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestIsolatedKeychain(t *testing.T) {
	s, lock, remove, err := temporaryChain(filepath.Join(t.TempDir(), "test.keychain"), rand.Text())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !remove() {
			t.Error("无法删除临时钥匙串")
		}
	})
	ctx := t.Context()
	check := func(want Credentials) {
		t.Helper()
		got, err := s.Load(ctx)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatal("钥匙串读回不符", err)
		}
	}
	check(Credentials{})
	c := Credentials{AccessToken: "synthetic", RefreshToken: "first", Config: Config{ClientID: "client", ClientSecret: "private"}}
	for _, v := range []Credentials{c, {AccessToken: "next"}, {}, c} {
		if err := s.Replace(ctx, v); err != nil {
			t.Fatal(err)
		}
		check(v)
	}
	if !lock() {
		t.Fatal("临时钥匙串锁定失败")
	}
	_, err = s.Load(ctx)
	for _, e := range []error{err, s.Replace(ctx, c), s.Replace(ctx, Credentials{})} {
		if !errors.Is(e, ErrStore) {
			t.Fatal("未拒绝锁定的钥匙串")
		}
	}
}
