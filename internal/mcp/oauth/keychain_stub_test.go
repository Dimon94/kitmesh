//go:build !darwin || !cgo

package oauth

import (
	"errors"
	"testing"
)

func TestUnavailableStore(t *testing.T) {
	s := NewKeychainStore("synthetic")
	_, err := s.Load(t.Context())
	for _, e := range []error{err, s.Replace(t.Context(), Credentials{AccessToken: "synthetic"}), s.Replace(t.Context(), Credentials{})} {
		if !errors.Is(e, ErrStore) {
			t.Fatal("未拒绝不可用的凭据存储")
		}
	}
}
