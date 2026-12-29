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

	// 请求持登记读锁直到转发完成。mu 保护会话记录和工具映射，不跨上游调用。
	routes       sync.RWMutex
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
	r.routes.Lock()
	defer r.routes.Unlock()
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
	r.routes.Lock()
	defer r.routes.Unlock()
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
				r.mu.Unlock()
				r.prepare(r.ctx, u, false)
				r.mu.Lock()
				break
			}
		}
	}
	r.notify()
}

type upstream struct {
	// 同一连接的列举、调用和闲置回收串行，保持请求与响应一一对应。
	mu      sync.Mutex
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
		r.routes.RLock()
		defer r.routes.RUnlock()
		u.mu.Lock()
		defer u.mu.Unlock()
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
			r.mu.Lock()
			u.tools = nil
			r.mu.Unlock()
			return err
		}
		u.session = session
		refresh = true
	}
	if refresh {
		tools, err := u.session.ListTools(ctx)
		if err != nil {
			u.close()
			r.mu.Lock()
			u.tools = nil
			r.mu.Unlock()
			return err
		}
		r.mu.Lock()
		u.tools = tools
		r.mu.Unlock()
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

func (r *router) tools(ctx context.Context, c *client, m message) (any, error) {
	defer func() {
		r.mu.Lock()
		r.notify()
		r.mu.Unlock()
	}()
	if m.Method == "tools/list" {
		failures := map[string]string{}
		for _, s := range r.servers {
			if !eligible(s, c.host) {
				continue
			}
			u := r.pool[s.ID]
			u.mu.Lock()
			err := r.prepare(ctx, u, true)
			u.mu.Unlock()
			if err != nil {
				failures[s.Name] = string(transport.ConnectionFailed)
				var f *transport.Failure
				if errors.As(err, &f) {
					failures[s.Name] = string(f.Stage) + "/" + string(f.Category)
				}
			}
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		list := r.catalog(c.host)
		if len(failures) > 0 {
			if list.Meta == nil {
				list.Meta = map[string]any{}
			}
			list.Meta["kitmesh/failures"] = failures
		}
		c.listed = list.rows
		return list, nil
	}
	name := m.Params.Name
	r.mu.Lock()
	old, listed := c.listed[name]
	r.mu.Unlock()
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
		if listed {
			u := r.pool[s.ID]
			u.mu.Lock()
			defer u.mu.Unlock()
			if r.prepare(ctx, u, false) != nil && s.ID == old.ServerID {
				return nil, errors.New("无法连接工具服务器，请检查连接。")
			}
		}
	}
	if known && !assigned {
		return nil, errors.New("未获配")
	}
	r.mu.Lock()
	current := r.catalog(c.host).rows[name]
	r.mu.Unlock()
	if !listed || current != old {
		return nil, errors.New(changed)
	}
	u := r.pool[old.ServerID]
	result, err := u.session.CallTool(ctx, old.Tool, m.Params.Arguments)
	var rpc *transport.RPCError
	if err != nil && !errors.As(err, &rpc) {
		u.close()
		return nil, errors.New("工具调用失败，请检查参数和连接。")
	}
	u.last = time.Now()
	r.arm(u)
	if rpc != nil {
		return nil, rpc
	}
	if result.ErrorResult != nil {
		return result.ErrorResult, nil
	}
	return result, nil
}
