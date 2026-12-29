//go:build !darwin || !cgo

package oauth

import (
	"context"
	"fmt"
)

type unavailableStore struct{}

var unavailable = fmt.Errorf("%w，当前构建不支持 macOS 钥匙串", ErrStore)

func NewKeychainStore(string) CredentialStore                       { return unavailableStore{} }
func (unavailableStore) Load(context.Context) (Credentials, error)  { return Credentials{}, unavailable }
func (unavailableStore) Replace(context.Context, Credentials) error { return unavailable }
