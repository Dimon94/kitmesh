package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

var (
	ErrProtocol = errors.New("OAuth 请求失败，请检查服务器配置")
	ErrLogin    = errors.New("授权已失效，请重新登录")
	ErrStore    = errors.New("无法访问安全凭据，请检查本机凭据服务")
)

var client = &http.Client{
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func endpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.Contains(raw, "#") {
		return nil, ErrProtocol
	}
	if u.Scheme == "https" {
		return u, nil
	}
	if u.Scheme == "http" {
		switch strings.ToLower(u.Hostname()) {
		case "127.0.0.1", "::1", "localhost":
			return u, nil
		}
	}
	return nil, ErrProtocol
}

func request(ctx context.Context, method, raw, content string, body io.Reader) (*http.Request, error) {
	if _, err := endpoint(raw); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, raw, body)
	if err != nil {
		return nil, ErrProtocol
	}
	if content != "" {
		req.Header.Set("Content-Type", content)
	}
	return req, nil
}

// 响应正文、重定向地址与底层网络错误都可能包含凭据。
func exchange(req *http.Request, out any) error {
	resp, err := client.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		return ErrProtocol
	}
	defer resp.Body.Close()
	if resp.StatusCode == 400 {
		var e struct{ Error string }
		if json.NewDecoder(resp.Body).Decode(&e) == nil && e.Error == "invalid_grant" {
			return ErrLogin
		}
	}
	if resp.StatusCode != 200 && !(resp.StatusCode == 201 && req.Header.Get("Content-Type") == "application/json") {
		return ErrProtocol
	}
	if out != nil && json.NewDecoder(resp.Body).Decode(out) != nil {
		return ErrProtocol
	}
	return nil
}

type Metadata struct {
	Issuer        string   `json:"issuer"`
	Authorization string   `json:"authorization_endpoint"`
	Token         string   `json:"token_endpoint"`
	Registration  string   `json:"registration_endpoint"`
	Revocation    string   `json:"revocation_endpoint"`
	Challenges    []string `json:"code_challenge_methods_supported"`
	AuthMethods   []string `json:"token_endpoint_auth_methods_supported"`
}

func wellKnown(u *url.URL, name string) string {
	return u.Scheme + "://" + u.Host + "/.well-known/" + name + strings.TrimSuffix(u.EscapedPath(), "/")
}

func get(ctx context.Context, raw string, out any) error {
	req, err := request(ctx, "GET", raw, "", nil)
	if err != nil {
		return err
	}
	return exchange(req, out)
}

// metadataURL 接受 Bearer 挑战中的 resource_metadata。缺省按资源路径发现。
func Discover(ctx context.Context, resource, metadataURL string) (Metadata, error) {
	u, err := endpoint(resource)
	if err != nil {
		return Metadata{}, err
	}
	if metadataURL == "" {
		metadataURL = wellKnown(u, "oauth-protected-resource")
	}
	var doc struct {
		Resource string
		Servers  []string `json:"authorization_servers"`
	}
	if err := get(ctx, metadataURL, &doc); err != nil {
		return Metadata{}, err
	}
	if doc.Resource != resource || len(doc.Servers) == 0 {
		return Metadata{}, ErrProtocol
	}
	issuer, err := endpoint(doc.Servers[0])
	if err != nil || issuer.RawQuery != "" || issuer.ForceQuery {
		return Metadata{}, ErrProtocol
	}
	var m Metadata
	if err := get(ctx, wellKnown(issuer, "oauth-authorization-server"), &m); err != nil {
		return Metadata{}, err
	}
	if m.Authorization == "" || m.Token == "" || m.Issuer != doc.Servers[0] || (m.Challenges != nil && !slices.Contains(m.Challenges, "S256")) {
		return Metadata{}, ErrProtocol
	}
	for _, raw := range []string{m.Authorization, m.Token, m.Registration, m.Revocation} {
		if raw == "" {
			continue
		}
		if _, err := endpoint(raw); err != nil {
			return Metadata{}, err
		}
	}
	return m, nil
}
