package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
)

// TokenProvider 在首次发送前接收空串，401 后接收本次遭拒的令牌。
type TokenProvider interface {
	Access(context.Context, string) (string, error)
}

// OpenOAuth 只为共享路由的 Streamable HTTP 连接启用授权。
func OpenOAuth(ctx context.Context, d definition.Definition, lookup func(string) (string, bool), tokens TokenProvider) (Session, error) {
	link, ok := d.Link.(definition.HTTP)
	if !ok || tokens == nil || !oauth.ValidResource(link.URL) {
		return nil, failure(ctx, StageConnect, ProtocolError)
	}
	for key := range link.Headers {
		if strings.EqualFold(key, "Authorization") {
			return nil, failure(ctx, StageConnect, Authentication)
		}
	}
	return open(ctx, d, lookup, false, tokens)
}

type remoteWire struct {
	tokens             TokenProvider
	cancel             context.CancelFunc
	client             *http.Client
	transport          *http.Transport
	headers            http.Header
	url                string
	legacy             bool
	body               io.ReadCloser
	events             *bufio.Reader
	version, sessionID string
	conns              *connCount
	unclosed           []io.ReadCloser
}

// connCount 记录本会话拨出且尚未关闭的连接数，用于确认请求和空闲连接已释放。
type connCount struct {
	mu   sync.Mutex
	open int
}

type countedConn struct {
	net.Conn
	once  sync.Once
	count *connCount
}

func (c *countedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(func() {
		c.count.mu.Lock()
		c.count.open--
		c.count.mu.Unlock()
	})
	return err
}

func (c *connCount) dial(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, network, address)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.open++
	c.mu.Unlock()
	return &countedConn{Conn: conn, count: c}, nil
}

func (c *connCount) idle() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.open == 0
}

func dialRemote(step, owner context.Context, cancel context.CancelFunc, address string, values map[string]string, legacy bool) (*remoteWire, error) {
	if err := step.Err(); err != nil {
		return nil, err
	}
	base, err := url.Parse(address)
	if err != nil || base.Hostname() == "" || (base.Scheme != "http" && base.Scheme != "https") || base.User != nil {
		return nil, ProtocolError
	}
	headers := make(http.Header)
	for key, value := range values {
		if strings.ContainsAny(value, "\r\n") {
			return nil, ProtocolError
		}
		headers.Set(key, value)
	}
	conns := &connCount{}
	transport := &http.Transport{ForceAttemptHTTP2: true, DialContext: conns.dial}
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	w := &remoteWire{cancel: cancel, client: client, transport: transport, headers: headers, url: address, legacy: legacy, conns: conns}
	if !legacy {
		return w, nil
	}
	stop := context.AfterFunc(step, cancel)
	defer stop()
	if err := w.connectEvents(owner, base); err != nil {
		return w, err
	}
	return w, nil
}

func (w *remoteWire) connectEvents(ctx context.Context, base *url.URL) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, w.url, nil)
	if err != nil {
		return err
	}
	req.Header = w.headers.Clone()
	req.Header.Set("Accept", "text/event-stream")
	reply, err := w.client.Do(req)
	if err != nil {
		return err
	}
	w.body = reply.Body
	if err := protocolStatus(reply.StatusCode); err != nil {
		return err
	}
	if mediaType(reply) != "text/event-stream" {
		return ProtocolError
	}
	w.events = bufio.NewReader(reply.Body)
	for {
		kind, raw, err := nextEvent(w.events)
		if err == io.EOF {
			return MissingEndpoint
		}
		if err != nil {
			return err
		}
		if kind != "endpoint" {
			continue
		}
		path, err := url.Parse(string(raw))
		if err != nil || raw == nil || string(raw) == "" {
			return MissingEndpoint
		}
		endpoint := base.ResolveReference(path)
		if endpoint.User != nil || endpoint.Fragment != "" || !sameOrigin(base, endpoint) {
			return Redirect
		}
		w.url = endpoint.String()
		return nil
	}
}

func port(u *url.URL) string {
	if value := u.Port(); value != "" {
		return value
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func protocolStatus(code int) error {
	switch {
	case code == http.StatusUnauthorized || code == http.StatusForbidden:
		return Authentication
	case code >= 300 && code < 400:
		return Redirect
	case code < 200 || code >= 300:
		return ProtocolError
	default:
		return nil
	}
}

func mediaType(reply *http.Response) string {
	header, _, _ := mime.ParseMediaType(reply.Header.Get("Content-Type"))
	return header
}

// 仅明确的 401 可重发一次。保留原始请求 ID 和会话头，禁止 HTTP 客户端自行重放。
func (w *remoteWire) send(req *http.Request, message []byte) (*http.Response, error) {
	if w.tokens == nil {
		return w.client.Do(req)
	}
	rejected := ""
	for {
		token, err := w.tokens.Access(req.Context(), rejected)
		if errors.Is(err, oauth.ErrLogin) {
			return nil, LoginRequired
		}
		if errors.Is(err, oauth.ErrStore) {
			return nil, StoreUnavailable
		}
		if err != nil || token == "" {
			return nil, Authentication
		}
		req.Header.Set("Authorization", "Bearer "+token)
		reply, err := w.client.Do(req)
		if err != nil || reply.StatusCode != http.StatusUnauthorized {
			return reply, err
		}
		w.closeBody(reply.Body)
		if rejected != "" {
			return nil, LoginRequired
		}
		rejected = token
		req = req.Clone(req.Context())
		req.Body = io.NopCloser(bytes.NewReader(message))
	}
}

func (w *remoteWire) exchange(ctx context.Context, call rpcRequest) (json.RawMessage, error) {
	message, err := json.Marshal(call)
	if err != nil {
		return nil, ProtocolError
	}
	if w.legacy {
		stop := context.AfterFunc(ctx, w.cancel)
		defer stop()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(message))
	if err != nil {
		return nil, err
	}
	req.GetBody = nil
	req.Header = w.headers.Clone()
	req.Header.Set("Content-Type", "application/json")
	if !w.legacy {
		req.Header.Set("Accept", "application/json, text/event-stream")
		if w.version != "" {
			req.Header.Set("Mcp-Protocol-Version", w.version)
		}
		if w.sessionID != "" {
			req.Header.Set("Mcp-Session-Id", w.sessionID)
		}
	}
	reply, err := w.send(req, message)
	if err != nil {
		return nil, err
	}
	defer w.closeBody(reply.Body)
	if err := protocolStatus(reply.StatusCode); err != nil {
		return nil, err
	}
	if w.legacy {
		if call.ID == 0 {
			return nil, nil
		}
		return awaitResponse(func() ([]byte, error) { return nextMessage(w.events) }, call.ID)
	}
	if call.Method == "initialize" {
		w.sessionID = reply.Header.Get("Mcp-Session-Id")
	}
	if call.ID == 0 {
		raw, err := io.ReadAll(reply.Body)
		if err != nil {
			return nil, err
		}
		if len(raw) != 0 {
			return nil, ProtocolError
		}
		return nil, nil
	}
	switch mediaType(reply) {
	case "text/event-stream":
		stream := bufio.NewReader(reply.Body)
		return awaitResponse(func() ([]byte, error) { return nextMessage(stream) }, call.ID)
	case "application/json":
		raw, err := io.ReadAll(reply.Body)
		if err != nil {
			return nil, err
		}
		result, matched, err := response(raw, call.ID)
		if err != nil {
			return nil, err
		}
		if !matched {
			return nil, ProtocolError
		}
		return result, nil
	default:
		return nil, ProtocolError
	}
}

// closeBody 逐响应关闭响应体。关闭失败的响应体留给会话关闭时继续释放。
func (w *remoteWire) closeBody(body io.ReadCloser) {
	if err := body.Close(); err != nil {
		w.unclosed = append(w.unclosed, body)
	}
}

// close 释放事件流、未关闭的响应体、在途请求和空闲连接。只确认本地释放，不推断远端状态。
func (w *remoteWire) close() []release {
	streams := w.unclosed
	if w.body != nil {
		streams = append(streams, w.body)
	}
	var releases []release
	for _, body := range streams {
		releases = append(releases, release{ResourceStream, func() bool { return body.Close() == nil }})
	}
	return append(releases, release{ResourceRequest, func() bool {
		w.transport.CloseIdleConnections()
		return w.conns.idle()
	}})
}
