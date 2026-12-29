package oauth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Config struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RedirectPort uint16 `json:"redirect_port,omitempty"`
}

var ErrPort = errors.New("无法监听本机回调端口，请检查端口占用")
var ErrCallback = errors.New("授权回调无效，请重新登录")

func register(ctx context.Context, m Metadata, redirect string) (Config, error) {
	body, _ := json.Marshal(map[string]any{
		"redirect_uris": []string{redirect}, "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "token_endpoint_auth_method": "none", "client_name": "KitMesh",
	})
	req, err := request(ctx, "POST", m.Registration, "application/json", bytes.NewReader(body))
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := exchange(req, &c); err != nil {
		return Config{}, err
	}
	if c.ClientID == "" || c.RedirectPort != 0 {
		return Config{}, ErrProtocol
	}
	return c, nil
}

func callback(ctx context.Context, l net.Listener, state, issuer string) <-chan string {
	result := make(chan string, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/callback" || r.Host != l.Addr().String() {
			w.WriteHeader(404)
			return
		}
		q, err := url.ParseQuery(r.URL.RawQuery)
		// 只有匹配本次登录的回调才能结束等待。
		if len(q["state"]) != 1 || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		code := q.Get("code")
		if err != nil || len(q["code"]) != 1 || q.Has("error") ||
			(q.Has("iss") && (len(q["iss"]) != 1 || q.Get("iss") != issuer)) {
			code = ""
		}
		if code == "" {
			w.WriteHeader(400)
		} else {
			w.WriteHeader(200)
		}
		select {
		case result <- code:
		default:
		}
	})
	go func() {
		if server.Serve(l) != nil && ctx.Err() == nil {
			select {
			case result <- "":
			default:
			}
		}
	}()
	context.AfterFunc(ctx, func() { server.Shutdown(context.Background()) })
	return result
}

// open 只负责启动浏览器。调用方通过 context.CancelFunc 取消登录。
func (s *Session) Login(ctx context.Context, metadataURL string, c Config, open func(string) error) error {
	dynamic := c.ClientID == ""
	if dynamic && (c.ClientSecret != "" || c.RedirectPort != 0) {
		return ErrProtocol
	}
	m, err := Discover(ctx, s.resource, metadataURL)
	if err != nil {
		return err
	}
	l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(int(c.RedirectPort)))
	if err != nil {
		return ErrPort
	}
	defer l.Close()
	listening, stop := context.WithCancel(ctx)
	defer stop()
	context.AfterFunc(listening, func() { l.Close() })
	redirect := "http://" + l.Addr().String() + "/callback"
	if dynamic {
		c, err = register(ctx, m, redirect)
		if err != nil {
			return err
		}
	}
	state := rand.Text()
	var entropy [32]byte
	rand.Read(entropy[:])
	verifier := base64.RawURLEncoding.EncodeToString(entropy[:])
	digest := sha256.Sum256([]byte(verifier))
	u, _ := url.Parse(m.Authorization)
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", c.ClientID)
	q.Set("state", state)
	q.Set("redirect_uri", redirect)
	q.Set("resource", s.resource)
	q.Set("code_challenge_method", "S256")
	q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(digest[:]))
	u.RawQuery = q.Encode()
	result := callback(listening, l, state, m.Issuer)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := open(u.String()); err != nil {
		return ErrProtocol
	}
	var code string
	select {
	case <-ctx.Done():
		return ctx.Err()
	case code = <-result:
		if code == "" {
			return ErrCallback
		}
	}
	stop()
	record := Credentials{Config: c, Dynamic: dynamic, Metadata: m}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect}}
	if err := s.grant(ctx, &record, form); err != nil {
		return err
	}
	return s.update(ctx, func(*Credentials) error { return s.save(ctx, record) })
}
