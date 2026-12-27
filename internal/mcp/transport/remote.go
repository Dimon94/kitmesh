package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
)

type remoteWire struct {
	cancel             context.CancelFunc
	client             *http.Client
	transport          *http.Transport
	headers            http.Header
	url                string
	legacy             bool
	body               io.ReadCloser
	events             *bufio.Reader
	version, sessionID string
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
	transport := &http.Transport{ForceAttemptHTTP2: true}
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	w := &remoteWire{cancel: cancel, client: client, transport: transport, headers: headers, url: address, legacy: legacy}
	if !legacy {
		return w, nil
	}
	stop := context.AfterFunc(step, cancel)
	defer stop()
	if err := w.connectEvents(owner, base); err != nil {
		w.close()
		return nil, err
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
	reply, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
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

func (w *remoteWire) close() {
	if w.body != nil {
		_ = w.body.Close()
	}
	w.transport.CloseIdleConnections()
}
