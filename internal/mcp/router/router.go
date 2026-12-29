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
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
)

const prefix = mcp.RoutePrefix

var hosts = []mcp.AgentHost{personal.Claude, personal.Codex, personal.Pi, personal.Antigravity}
var _ mcp.NewRouter = New

type client struct {
	host   mcp.AgentHost
	listed map[string]Row
}

type router struct {
	owner     context.Context
	library   mcp.Library
	open      transport.Opener
	idle      time.Duration
	lifecycle sync.Mutex
	http      *http.Server
	serveDone chan struct{}
	ctx       context.Context
	cancel    context.CancelFunc

	// routes 串行交接登记。mu 保护登记快照、会话记录和工具映射，不跨上游调用。
	routes       sync.Mutex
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
	return NewWithContext(context.Background(), l, open)
}

// NewWithContext 允许退出时先取消预加载和上游请求，保留监听地址直到排队交付完成。
func NewWithContext(owner context.Context, l mcp.Library, open transport.Opener) mcp.Router {
	return &router{owner: owner, library: l, open: open, idle: 10 * time.Minute}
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
		return &mcp.Failure{Code: mcp.PortInUse, Reason: fmt.Sprintf("共享入口不可用：端口 %d 已被占用，请释放后重试。", settings.Port)}
	}
	if err != nil {
		return fmt.Errorf("路由端口不可用，请释放端口后重试。%w", err)
	}
	snap, err := r.library.Read()
	if err != nil {
		ln.Close()
		return err
	}
	r.routes.Lock()
	defer r.routes.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ctx, r.cancel = context.WithCancel(r.owner)
	r.addr = addr
	r.pool = make(map[string]*upstream)
	r.clients = make(map[string]*client)
	r.streams = make(map[chan struct{}]mcp.AgentHost)
	r.fingerprints = make(map[mcp.AgentHost]string)
	snap.Route = settings
	r.reload(snap)
	owner := r.ctx
	r.http = &http.Server{Handler: Guard(http.HandlerFunc(r.serve)), BaseContext: func(net.Listener) context.Context { return owner }}
	r.serveDone = make(chan struct{})
	go func() {
		defer close(r.serveDone)
		r.http.Serve(ln)
	}()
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
	// 立即退出时 Close 可能先于 Serve 登记监听器。等 Serve 交还端口后才完成停止。
	<-r.serveDone
	r.http = nil
	r.routes.Lock()
	defer r.routes.Unlock()
	r.mu.Lock()
	pool := r.pool
	r.addr = ""
	r.clients = nil
	r.servers = nil
	r.pool = nil
	r.mu.Unlock()
	for _, u := range pool {
		u.mu.Lock()
		err = errors.Join(err, u.close())
		u.mu.Unlock()
	}
	return err
}

// Logout 与重载串行交接目标。只锁当前服务器，凭据清除到旧连接释放之间不允许打开新连接。
func (r *router) Logout(ctx context.Context, server mcp.LocalServer) (oauth.LogoutResult, error) {
	lib, ok := r.library.(mcp.OAuthLibrary)
	if !ok {
		return oauth.LogoutResult{}, oauth.ErrStore
	}
	r.routes.Lock()
	defer r.routes.Unlock()
	r.mu.Lock()
	u := r.pool[server.ID]
	r.mu.Unlock()
	session := lib.OAuthSession(server)
	if session == nil {
		return oauth.LogoutResult{}, oauth.ErrLogin
	}
	if u == nil || u.server.OAuth != server.OAuth || u.server.Link.(definition.HTTP).URL != server.Link.(definition.HTTP).URL {
		return session.Logout(ctx)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	result, err := session.Logout(ctx)
	if err != nil {
		return result, err
	}
	r.mu.Lock()
	u.tools = nil
	r.notify()
	r.mu.Unlock()
	u.stopTimer()
	if u.session != nil {
		// Close 返回后同时核对会话终态。清理异常不得把旧连接留给下一次授权。
		err = u.session.Close()
		if err == nil && !u.exited() {
			err = errors.New("无法确认上游连接已关闭")
		}
		u.session = nil
	}
	return result, err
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
	old := r.pool
	pool := make(map[string]*upstream)
	var rearm, preload []*upstream
	r.servers = nil
	for _, e := range s.Entries {
		server := e.Server
		server.ToolPolicy = clonePolicy(server.ToolPolicy)
		server.Assignments = maps.Clone(server.Assignments)
		r.servers = append(r.servers, server)
		if !server.Enabled || server.Direct || len(server.Assignments) == 0 {
			continue
		}
		u := old[server.ID]
		if u == nil || u.server.OAuth != server.OAuth || !reflect.DeepEqual(u.server.Definition, server.Definition) || r.telemetry != s.Route.Telemetry {
			u = &upstream{}
			// 同一登记的所有入口、空闲重连共用一个授权会话。
			if server.OAuth.Enabled {
				if l, ok := r.library.(mcp.OAuthLibrary); ok {
					u.auth = l.OAuthSession(server)
				}
			}
			// 先发布新登记，同 ID 的新连接等旧进程树释放。
			if old[server.ID] != nil {
				u.mu.Lock()
			}
		} else if u.server.KeepAlive != server.KeepAlive {
			rearm = append(rearm, u)
		}
		u.server = server
		pool[server.ID] = u
		if u.tools == nil {
			for _, h := range r.streams {
				if eligible(server, h) {
					preload = append(preload, u)
					break
				}
			}
		}
	}
	r.pool = pool
	r.telemetry = s.Route.Telemetry
	r.mu.Unlock()
	for id, u := range old {
		if pool[id] == u {
			continue
		}
		u.mu.Lock()
		u.close()
		u.mu.Unlock()
		if next := pool[id]; next != nil {
			next.mu.Unlock()
		}
	}
	for _, u := range rearm {
		u.mu.Lock()
		if u.session != nil {
			r.arm(u)
		}
		u.mu.Unlock()
	}
	for _, u := range preload {
		u.mu.Lock()
		r.prepare(r.ctx, u, false)
		u.mu.Unlock()
	}
	r.mu.Lock()
	r.notify()
}

type upstream struct {
	// 同一连接的列举、调用和闲置回收串行，保持请求与响应一一对应。
	mu      sync.Mutex
	server  mcp.LocalServer
	session transport.Session
	auth    *oauth.Session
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

func (u *upstream) stopTimer() {
	if u.timer != nil {
		u.timer.Stop()
		u.timer = nil
	}
}

func (u *upstream) close() error {
	u.stopTimer()
	if u.session == nil {
		return nil
	}
	err := released(u.session.Close())
	u.session = nil
	return err
}

func (r *router) arm(u *upstream) {
	u.stopTimer()
	r.mu.Lock()
	keep := u.server.KeepAlive
	r.mu.Unlock()
	if keep {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(time.Until(u.last.Add(r.idle)), func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.timer == timer {
			u.close()
		}
	})
	u.timer = timer
}

func (r *router) prepare(ctx context.Context, u *upstream, refresh bool) error {
	if u.exited() {
		u.close()
	}
	// 上次应答可能先于 EOF 到达。只对复用连接上因退出失败的只读列举重新打开一次。
	if refresh && u.session != nil {
		err := r.list(ctx, u)
		if err == nil {
			return nil
		}
		exited := u.exited()
		u.close()
		if !exited || ctx.Err() != nil {
			return err
		}
	}
	if u.session == nil {
		r.mu.Lock()
		d, telemetry, authorized := u.server.Definition, r.telemetry, u.server.OAuth.Enabled
		r.mu.Unlock()
		if !telemetry {
			d = optOut(d)
		}
		var session transport.Session
		var err error
		if authorized {
			if u.auth == nil {
				return &transport.Failure{Stage: transport.StageConnect, Category: transport.StoreUnavailable, Remedy: "请检查系统凭据服务。"}
			}
			session, err = transport.OpenOAuth(r.ctx, d, os.LookupEnv, u.auth)
		} else {
			session, err = r.open(r.ctx, d, os.LookupEnv)
		}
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
		err := r.list(ctx, u)
		if err != nil {
			u.close()
		}
		return err
	}
	u.last = time.Now()
	r.arm(u)
	return nil
}

func (u *upstream) exited() bool {
	if done, ok := u.session.(interface{ Done() <-chan struct{} }); ok {
		select {
		case <-done.Done():
			return true
		default:
		}
	}
	return false
}

func (r *router) list(ctx context.Context, u *upstream) error {
	tools, err := u.session.ListTools(ctx)
	r.mu.Lock()
	u.tools = tools
	r.mu.Unlock()
	if err != nil {
		return err
	}
	u.last = time.Now()
	r.arm(u)
	return nil
}

func (r *router) notify() {
	for h := range r.fingerprints {
		fp := r.fingerprint(h)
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

var errDisabled = errors.New("工具已禁用，请在工具策略中启用。")

const changed = "工具列表已变化，请重新列举"

func authProblem(err error) error {
	var f *transport.Failure
	if errors.As(err, &f) && (f.Category == transport.LoginRequired || f.Category == transport.StoreUnavailable) {
		return f
	}
	return nil
}

func (r *router) tools(ctx context.Context, c *client, m message) (any, error) {
	defer func() {
		r.mu.Lock()
		r.notify()
		r.mu.Unlock()
	}()
	r.mu.Lock()
	servers, pool := r.servers, r.pool
	r.mu.Unlock()
	if m.Method == "tools/list" {
		failures := map[string]string{}
		for _, s := range servers {
			if !eligible(s, c.host) {
				continue
			}
			u := pool[s.ID]
			u.mu.Lock()
			if !r.assigned(u, c.host) {
				u.mu.Unlock()
				continue
			}
			err := r.prepare(ctx, u, true)
			u.mu.Unlock()
			if err != nil {
				failures[s.Name] = string(transport.ConnectionFailed)
				var f *transport.Failure
				if errors.As(err, &f) {
					failures[s.Name] = string(f.Stage) + "/" + string(f.Category)
					if problem := authProblem(err); problem != nil {
						failures[s.Name] = problem.Error()
					}
				}
			}
		}
		r.mu.Lock()
		list := r.catalog(c.host)
		c.listed = list.rows
		r.mu.Unlock()
		list.describe(c.host)
		if len(failures) > 0 {
			if list.Meta == nil {
				list.Meta = map[string]any{}
			}
			list.Meta["kitmesh/failures"] = failures
		}
		return list, nil
	}
	name := m.Params.Name
	r.mu.Lock()
	old, listed := c.listed[name]
	r.mu.Unlock()
	assigned, known, needsAuth := false, false, false
	for _, s := range servers {
		if !strings.HasPrefix(name, s.Name+"__") {
			continue
		}
		known = true
		if !eligible(s, c.host) {
			continue
		}
		assigned = true
		needsAuth = needsAuth || s.OAuth.Enabled
		if (!listed || old.ServerID == s.ID) && s.ToolPolicy.Tools[strings.TrimPrefix(name, s.Name+"__")].Disabled {
			return nil, errDisabled
		}
		// 只刷新可能产生该公开名的服务器。无关变更不影响这一行。
		if listed && s.ID != old.ServerID {
			other := pool[s.ID]
			other.mu.Lock()
			if r.assigned(other, c.host) {
				r.prepare(ctx, other, false)
			}
			other.mu.Unlock()
		}
	}
	if known && !assigned {
		return nil, errors.New("未获配")
	}
	u := pool[old.ServerID]
	if !listed && needsAuth {
		return nil, errors.New("请先在 KitMesh 中登录此服务器，再重新列举工具。")
	}
	if !listed || u == nil {
		return nil, errors.New(changed)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if !r.assigned(u, c.host) {
		return nil, errors.New(changed)
	}
	if err := r.prepare(ctx, u, false); err != nil {
		if problem := authProblem(err); problem != nil {
			return nil, problem
		}
		return nil, errors.New("无法连接工具服务器，请检查连接。")
	}
	// 排队或打开连接期间可能撤销分配或替换连接。通过本次核对后允许在途调用完成。
	r.mu.Lock()
	current := r.catalog(c.host)
	same := r.pool[old.ServerID] == u && c.listed[name] == old && current.rows[name] == old
	disabled := u.server.ToolPolicy.Tools[old.Tool].Disabled
	r.mu.Unlock()
	if !same && disabled {
		return nil, errDisabled
	}
	if !same {
		return nil, errors.New(changed)
	}
	plan := resolve(current.policies[name], old.Tool, c.host, current.schemas[name])
	args, injected, err := plan.arguments(m.Params.Arguments)
	if err != nil {
		return nil, err
	}
	result, err := u.session.CallTool(ctx, old.Tool, args)
	var rpc *transport.RPCError
	if err != nil && !errors.As(err, &rpc) {
		u.close()
		if problem := authProblem(err); problem != nil {
			r.mu.Lock()
			u.tools = nil
			r.mu.Unlock()
			return nil, problem
		}
		return nil, errors.New("工具调用失败，请检查参数和连接。")
	}
	u.last = time.Now()
	r.arm(u)
	// 上游错误可能原样回显注入参数。
	if injected && (rpc != nil || result.ErrorResult != nil) {
		return nil, errors.New("工具调用失败，请核对参数和工具策略。")
	}
	if rpc != nil {
		return nil, rpc
	}
	if result.ErrorResult != nil {
		return result.ErrorResult, nil
	}
	if len(plan.skipped) > 0 {
		return struct {
			transport.ToolResult
			Meta map[string]any `json:"_meta"`
		}{result, map[string]any{"kitmesh/warnings": plan.skipped}}, nil
	}
	return result, nil
}

func (r *router) assigned(u *upstream, h mcp.AgentHost) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pool[u.server.ID] == u && eligible(u.server, h)
}
