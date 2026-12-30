package oauth

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// CredentialStore 绑定单个服务器。未登录返回零值，Replace 原子替换整条记录，零值表示删除。
type CredentialStore interface {
	Load(context.Context) (Credentials, error)
	Replace(context.Context, Credentials) error
}

type Credentials struct {
	Config                    Config
	Dynamic                   bool
	Metadata                  Metadata
	AccessToken, RefreshToken string
	ExpiresAt                 time.Time
	RefreshAt                 time.Time
}

type Session struct {
	resource, lockPath string
	store              CredentialStore
	mu                 sync.Mutex
	pending            map[string]*flight
}

// 同一授权的所有进程使用相同的私有锁路径和安全存储。
func New(resource, lockPath string, store CredentialStore) *Session {
	return &Session{resource: resource, lockPath: lockPath, store: store, pending: make(map[string]*flight)}
}

func (s *Session) save(ctx context.Context, c Credentials) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.store.Replace(ctx, c) != nil {
		return ErrStore
	}
	return nil
}

// 持锁复读，避免用已轮换的刷新令牌再次请求，或在退出后恢复旧授权。
func (s *Session) update(ctx context.Context, fn func(*Credentials) error) error {
	const lockInterval = 10 * time.Millisecond
	if s.store == nil {
		return ErrStore
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := tryLock(s.lockPath)
		if err != nil {
			return ErrStore
		}
		if f != nil {
			defer f.Close()
			c, err := s.store.Load(ctx)
			if err != nil {
				return ErrStore
			}
			return fn(&c)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(lockInterval):
		}
	}
}

func post(ctx context.Context, raw string, c Credentials, form url.Values, out any) error {
	basic := c.Config.ClientSecret != "" && !slices.Contains(c.Metadata.AuthMethods, "client_secret_post")
	if !basic {
		form.Set("client_id", c.Config.ClientID)
		if c.Config.ClientSecret != "" {
			form.Set("client_secret", c.Config.ClientSecret)
		}
	}
	req, err := request(ctx, "POST", raw, "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	if basic {
		req.SetBasicAuth(url.QueryEscape(c.Config.ClientID), url.QueryEscape(c.Config.ClientSecret))
	}
	return exchange(req, out)
}

func (s *Session) grant(ctx context.Context, c *Credentials, form url.Values) error {
	form.Set("resource", s.resource)
	var tok struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Type    string `json:"token_type"`
		Seconds *int32 `json:"expires_in"`
	}
	if err := post(ctx, c.Metadata.Token, *c, form, &tok); err != nil {
		return err
	}
	if tok.Access == "" || !strings.EqualFold(tok.Type, "bearer") {
		return ErrProtocol
	}
	c.AccessToken = tok.Access
	if tok.Refresh != "" {
		c.RefreshToken = tok.Refresh
	}
	c.ExpiresAt = time.Time{}
	c.RefreshAt = time.Time{}
	if tok.Seconds != nil {
		if *tok.Seconds <= 0 {
			return ErrProtocol
		}
		lifetime := time.Duration(*tok.Seconds) * time.Second
		c.ExpiresAt = time.Now().Add(lifetime)
		c.RefreshAt = c.ExpiresAt
		if c.RefreshToken != "" {
			c.RefreshAt = c.ExpiresAt.Add(-min(time.Minute, lifetime/2))
		}
	}
	return nil
}

type flight struct {
	done  chan struct{}
	token string
	err   error
}

// 常规调用传空串。收到 401 时传入该次请求使用的访问令牌。
func (s *Session) Access(ctx context.Context, rejected string) (string, error) {
	var p *flight
	for {
		s.mu.Lock()
		p = s.pending[rejected]
		if p == nil {
			p = &flight{done: make(chan struct{}), err: ErrStore}
			s.pending[rejected] = p
			s.mu.Unlock()
			break
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-p.done:
			if err := ctx.Err(); err != nil {
				return "", err
			}
			// 仅在上一位发起者取消或超时时重新竞争。每轮等待不同的请求。
			if p.err != context.Canceled && p.err != context.DeadlineExceeded {
				return p.token, p.err
			}
		}
	}
	// 异常退出时保留初始错误，唤醒等待者并让 panic 继续传播。
	defer func() {
		s.mu.Lock()
		delete(s.pending, rejected)
		close(p.done)
		s.mu.Unlock()
	}()
	p.err = s.update(ctx, func(c *Credentials) error {
		if c.AccessToken == "" {
			return ErrLogin
		}
		due := !c.ExpiresAt.IsZero() && !time.Now().Before(c.RefreshAt)
		if rejected == c.AccessToken || (rejected == "" && due) {
			if err := s.refresh(ctx, c); err != nil {
				return err
			}
		}
		p.token = c.AccessToken
		return nil
	})
	return p.token, p.err
}

func (s *Session) refresh(ctx context.Context, c *Credentials) error {
	err := ErrLogin
	if c.RefreshToken != "" {
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {c.RefreshToken}}
		err = s.grant(ctx, c, form)
	}
	// 服务端已轮换或判定授权失效，调用方取消也要完成本地写入。
	switch err {
	case nil:
		return s.save(context.WithoutCancel(ctx), *c)
	case ErrLogin:
		if saveErr := s.save(context.WithoutCancel(ctx), c.signedOut()); saveErr != nil {
			return saveErr
		}
	}
	return err
}

func (c Credentials) signedOut() Credentials {
	if c.Dynamic {
		return Credentials{}
	}
	return Credentials{Config: c.Config}
}

type LogoutResult struct {
	LocalCleared         bool
	Revoked              bool
	RemoteMayRemainValid bool
}

func (s *Session) Logout(ctx context.Context) (LogoutResult, error) {
	return s.logout(ctx, false)
}

// RevokeAndClear 在同一把刷新锁内撤销并删除整条授权，包括自有客户端。
func (s *Session) RevokeAndClear(ctx context.Context) (LogoutResult, error) {
	return s.logout(ctx, true)
}

func (s *Session) logout(ctx context.Context, clear bool) (LogoutResult, error) {
	var result LogoutResult
	err := s.update(ctx, func(c *Credentials) error {
		token, hint := c.RefreshToken, "refresh_token"
		if token == "" {
			token, hint = c.AccessToken, "access_token"
		}
		if token != "" && c.Metadata.Revocation != "" {
			form := url.Values{"token": {token}, "token_type_hint": {hint}}
			result.Revoked = post(ctx, c.Metadata.Revocation, *c, form, nil) == nil
		}
		result.RemoteMayRemainValid = token != "" && !result.Revoked
		next := c.signedOut()
		if clear {
			next = Credentials{}
		}
		err := s.save(context.WithoutCancel(ctx), next)
		result.LocalCleared = err == nil
		return err
	})
	return result, err
}

// Clear 用于清除自有客户端或删除服务器，同时删除依赖该客户端的令牌。
func (s *Session) Clear(ctx context.Context) error {
	return s.update(ctx, func(*Credentials) error { return s.save(ctx, Credentials{}) })
}

// LocalStatus 只描述本机凭据。零值表示无法读取，不能据此判断远端授权。
type LocalStatus uint8

const (
	SignedOut LocalStatus = iota + 1
	ClientRetained
	SignedIn
	Expired
)

// LocalStatus 只读一次原子记录，不触发续期或网络请求。
func (s *Session) LocalStatus(ctx context.Context) (LocalStatus, error) {
	if s.store == nil {
		return 0, ErrStore
	}
	c, err := s.store.Load(ctx)
	if err != nil {
		return 0, ErrStore
	}
	if c.AccessToken == "" {
		if !c.Dynamic && c.Config.ClientID != "" {
			return ClientRetained, nil
		}
		return SignedOut, nil
	}
	if !c.ExpiresAt.IsZero() && !time.Now().Before(c.ExpiresAt) {
		return Expired, nil
	}
	return SignedIn, nil
}
