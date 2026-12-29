package router

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
)

const prefix = "/mcp/kitmesh/route/"

var hosts = []mcp.AgentHost{personal.Claude, personal.Codex, personal.Pi, personal.Antigravity}
var _ mcp.NewRouter = New

type client struct {
	host   mcp.AgentHost
	listed map[string]Row
}

type router struct {
	library   mcp.Library
	open      transport.Opener
	idle      time.Duration
	lifecycle sync.Mutex
	http      *http.Server
	ctx       context.Context
	cancel    context.CancelFunc

	// 同一份登记负责列举、逐行授权和上游交接。事件流写入不持锁。
	mu           sync.Mutex
	addr         string
	telemetry    bool
	servers      []mcp.LocalServer
	pool         map[string]*upstream
	clients      map[string]*client
	streams      map[chan struct{}]mcp.AgentHost
	fingerprints map[mcp.AgentHost]string
}

func New(l mcp.Library, open transport.Opener) mcp.Router {
	return &router{library: l, open: open, idle: 10 * time.Minute}
}

func (r *router) Start(settings mcp.RouteSettings) error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if !settings.On {
		return errors.New("总路由未开启，请先开启总路由。")
	}
	if r.http != nil {
		return errors.New("路由已启动，请先停止。")
	}
	if settings.Port == 0 {
		settings.Port = mcp.DefaultRoutePort
	}
	addr := fmt.Sprintf("127.0.0.1:%d", settings.Port)
	ln, err := net.Listen("tcp4", addr)
	// Windows 的 bind 返回 Winsock 错误码，与 syscall.EADDRINUSE 不同。
	const wsaAddrInUse = syscall.Errno(10048)
	if errors.Is(err, syscall.EADDRINUSE) || runtime.GOOS == "windows" && errors.Is(err, wsaAddrInUse) {
		return fmt.Errorf("共享入口不可用：端口 %d 已被占用，请释放后重试。", settings.Port)
	}
	if err != nil {
		return fmt.Errorf("路由端口不可用，请释放端口后重试。%w", err)
	}
	snap, err := r.library.Read()
	if err != nil {
		ln.Close()
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ctx, r.cancel = context.WithCancel(context.Background())
	r.addr = addr
	r.pool = make(map[string]*upstream)
	r.clients = make(map[string]*client)
	r.streams = make(map[chan struct{}]mcp.AgentHost)
	r.fingerprints = make(map[mcp.AgentHost]string)
	snap.Route = settings
	r.reload(snap)
	owner := r.ctx
	r.http = &http.Server{Handler: Guard(http.HandlerFunc(r.serve)), BaseContext: func(net.Listener) context.Context { return owner }}
	go r.http.Serve(ln)
	return nil
}

func (r *router) Endpoint(host mcp.AgentHost) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.addr == "" || !slices.Contains(hosts, host) {
		return ""
	}
	return "http://" + r.addr + prefix + string(host)
}

func (r *router) Stop() error {
	r.lifecycle.Lock()
	defer r.lifecycle.Unlock()
	if r.http == nil {
		return nil
	}
	r.cancel()
	err := r.http.Close()
	r.http = nil
	r.mu.Lock()
	defer r.mu.Unlock()
	r.addr = ""
	for _, u := range r.pool {
		err = errors.Join(err, u.close())
	}
	r.clients = nil
	r.pool = nil
	return err
}

func (r *router) Reload(s mcp.Snapshot) {
	if !s.Route.On {
		r.Stop()
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.addr != "" {
		r.reload(s)
	}
}

func (r *router) reload(s mcp.Snapshot) {
	pool := make(map[string]*upstream)
	r.servers = nil
	for _, e := range s.Entries {
		server := e.Server
		server.Assignments = maps.Clone(server.Assignments)
		r.servers = append(r.servers, server)
		if !server.Enabled || server.Direct || len(server.Assignments) == 0 {
			continue
		}
		u := r.pool[server.ID]
		if u == nil || !reflect.DeepEqual(u.server.Definition, server.Definition) || r.telemetry != s.Route.Telemetry {
			u = &upstream{}
		} else {
			delete(r.pool, server.ID)
		}
		u.server = server
		pool[server.ID] = u
	}
	for _, old := range r.pool {
		old.close()
	}
	r.pool = pool
	r.telemetry = s.Route.Telemetry
	// 只有已有订阅的入口需要立即算出新增行。其他入口等第一次列举。
	for _, u := range pool {
		if u.session != nil {
			r.arm(u)
			continue
		}
		for _, h := range r.streams {
			if eligible(u.server, h) && u.tools == nil {
				r.prepare(r.ctx, u, false)
				break
			}
		}
	}
	r.notify()
}

type upstream struct {
	server  mcp.LocalServer
	session transport.Session
	tools   []transport.Tool
	timer   *time.Timer
	last    time.Time
}

// 交还 ID 前等进程树和连接全部释放，打开失败也可能带有清理凭据。
func released(err error) error {
	var cleanup *transport.Cleanup
	if errors.As(err, &cleanup) {
		<-cleanup.Released
		return nil
	}
	return err
}

func (u *upstream) close() error {
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	if u.session == nil {
		return nil
	}
	err := released(u.session.Close())
	u.session = nil
	return err
}

func (r *router) arm(u *upstream) {
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
	if u.server.KeepAlive {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(time.Until(u.last.Add(r.idle)), func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if u.timer == timer {
			u.close()
		}
	})
	u.timer = timer
}

func (r *router) prepare(ctx context.Context, u *upstream, refresh bool) error {
	if done, ok := u.session.(interface{ Done() <-chan struct{} }); ok {
		select {
		case <-done.Done():
			u.close()
		default:
		}
	}
	if u.session == nil {
		d := u.server.Definition
		if !r.telemetry {
			d = optOut(d)
		}
		session, err := r.open(r.ctx, d, os.LookupEnv)
		if err != nil {
			released(err)
			u.tools = nil
			return err
		}
		u.session = session
		refresh = true
	}
	if refresh {
		tools, err := u.session.ListTools(ctx)
		if err != nil {
			u.close()
			u.tools = nil
			return err
		}
		u.tools = tools
	}
	u.last = time.Now()
	r.arm(u)
	return nil
}

func (r *router) notify() {
	for h := range r.fingerprints {
		fp := Fingerprint(slices.Collect(maps.Values(r.catalog(h).rows)))
		if fp == r.fingerprints[h] {
			continue
		}
		r.fingerprints[h] = fp
		for stream, host := range r.streams {
			if host == h {
				select {
				case stream <- struct{}{}:
				default:
				}
			}
		}
	}
}

const changed = "工具列表已变化，请重新列举"

func (r *router) tools(ctx context.Context, c *client, m message) (any, string) {
	defer r.notify()
	if m.Method == "tools/list" {
		for _, s := range r.servers {
			if eligible(s, c.host) && r.prepare(ctx, r.pool[s.ID], true) != nil {
				return nil, "无法列举工具，请检查服务器连接。"
			}
		}
		list := r.catalog(c.host)
		c.listed = list.rows
		return list, ""
	}
	name := m.Params.Name
	old, listed := c.listed[name]
	assigned, known := false, false
	for _, s := range r.servers {
		if !strings.HasPrefix(name, s.Name+"__") {
			continue
		}
		known = true
		if !eligible(s, c.host) {
			continue
		}
		assigned = true
		// 只刷新可能产生该公开名的服务器。无关变更不影响这一行。
		if listed && r.prepare(ctx, r.pool[s.ID], false) != nil {
			return nil, "无法连接工具服务器，请检查连接。"
		}
	}
	if known && !assigned {
		return nil, "未获配"
	}
	if !listed || r.catalog(c.host).rows[name] != old {
		return nil, changed
	}
	u := r.pool[old.ServerID]
	result, err := u.session.CallTool(ctx, old.Tool, m.Params.Arguments)
	if err != nil {
		u.close()
		return nil, "工具调用失败，请检查参数和连接。"
	}
	u.last = time.Now()
	r.arm(u)
	if result.ErrorResult != nil {
		return result.ErrorResult, ""
	}
	return result, ""
}
