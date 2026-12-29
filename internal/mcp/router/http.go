package router

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

const sessionHeader = "Mcp-Session-Id"

type message struct {
	JSONRPC string
	ID      json.RawMessage
	Method  string
	Params  struct {
		Name            string
		Arguments       json.RawMessage
		ProtocolVersion string
	}
}

type reply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   any             `json:"error,omitempty"`
}
type problem struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (r *router) serve(w http.ResponseWriter, req *http.Request) {
	path, ok := strings.CutPrefix(req.URL.EscapedPath(), prefix)
	h := mcp.AgentHost(path)
	if !ok || !slices.Contains(hosts, h) {
		http.NotFound(w, req)
		return
	}
	id := req.Header.Get(sessionHeader)
	r.mu.Lock()
	c := r.clients[id]
	r.mu.Unlock()
	if id != "" && (c == nil || c.host != h) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	stream := strings.Contains(req.Header.Get("Accept"), "text/event-stream")
	if req.Method == http.MethodGet && stream && c != nil {
		r.events(w, req, c)
		return
	}
	if req.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 4<<20))
	body = bytes.TrimSpace(body)
	batch := len(body) > 0 && body[0] == '['
	var msgs []message
	if err == nil {
		if batch {
			err = json.Unmarshal(body, &msgs)
		} else {
			msgs = make([]message, 1)
			err = json.Unmarshal(body, &msgs[0])
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if err != nil || len(msgs) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(reply{JSONRPC: "2.0", Error: &problem{-32700, "无法解析请求。"}})
		return
	}
	var answers []reply
	for _, m := range msgs {
		if len(m.ID) == 0 || string(m.ID) == "null" {
			continue
		}
		if c == nil {
			if m.Method != "initialize" || m.JSONRPC != "2.0" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			id = rand.Text()
			c = &client{host: h}
			r.mu.Lock()
			if req.Context().Err() != nil {
				r.mu.Unlock()
				return
			}
			r.clients[id] = c
			r.mu.Unlock()
			w.Header().Set(sessionHeader, id)
		}
		answers = append(answers, r.answer(req.Context(), c, m))
	}
	switch {
	case len(answers) == 0:
		w.WriteHeader(http.StatusAccepted)
	case batch:
		json.NewEncoder(w).Encode(answers)
	case stream:
		w.Header().Set("Content-Type", "text/event-stream")
		data, _ := json.Marshal(answers[0])
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
	default:
		json.NewEncoder(w).Encode(answers[0])
	}
}

func (r *router) answer(ctx context.Context, c *client, m message) reply {
	out := reply{JSONRPC: "2.0", ID: m.ID}
	if m.JSONRPC != "2.0" {
		out.Error = &problem{-32600, "请求格式无效。"}
		return out
	}
	switch m.Method {
	case "initialize":
		version := m.Params.ProtocolVersion
		switch version {
		case "2025-03-26", "2025-06-18":
		default:
			version = "2025-11-25"
		}
		out.Result = map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]bool{"listChanged": true}}, "serverInfo": map[string]string{"name": "KitMesh", "version": "1"}}
	case "ping":
		out.Result = struct{}{}
	case "tools/list", "tools/call":
		r.routes.RLock()
		defer r.routes.RUnlock()
		if ctx.Err() != nil {
			return out
		}
		result, err := r.tools(ctx, c, m)
		if rpc, ok := err.(*transport.RPCError); ok {
			out.Error = rpc.Raw
		} else if err != nil {
			out.Error = &problem{-32000, err.Error()}
		} else {
			out.Result = result
		}
	default:
		out.Error = &problem{-32601, "不支持该方法。"}
	}
	return out
}

func (r *router) events(w http.ResponseWriter, req *http.Request, c *client) {
	signal := make(chan struct{}, 1)
	r.mu.Lock()
	if req.Context().Err() != nil {
		r.mu.Unlock()
		return
	}
	r.streams[signal] = c.host
	r.fingerprints[c.host] = Fingerprint(slices.Collect(maps.Values(r.catalog(c.host).rows)))
	r.mu.Unlock()
	defer func() { r.mu.Lock(); delete(r.streams, signal); r.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	for rc.Flush() == nil {
		select {
		case <-req.Context().Done():
			return
		case <-signal:
			if _, err := io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"); err != nil {
				return
			}
		}
	}
}
