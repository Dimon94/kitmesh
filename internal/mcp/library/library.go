package library

import (
	"errors"
	"reflect"
	"regexp"
	"slices"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var hostOrder = [...]mcp.AgentHost{personal.Claude, personal.Codex, personal.Pi, personal.Antigravity}

var routeName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func validRoute(route mcp.RouteSettings) bool {
	for h := range route.Connected {
		if !supports(h) {
			return false
		}
	}
	return route.Port > 0 && route.Port <= 65535 && routeName.MatchString(route.Name)
}

func supports(host mcp.AgentHost) bool { return slices.Contains(hostOrder[:], host) }

func registrationChanged() *mcp.Failure {
	return &mcp.Failure{Code: mcp.RegistrationChanged, Reason: "关联的服务器登记或操作已改变。", Remedy: "请点「重新核对」，确认最新登记后再操作。"}
}

func unverified() *mcp.Failure {
	return &mcp.Failure{Code: mcp.TargetChanged, Reason: "个人入口的归属未核实。", Remedy: "请先在对应宿主中处理争议名称，再向空位分配。"}
}

func unsupportedHost() *mcp.Failure {
	return fieldError("Host", "分配使用了不支持的宿主。", "请选择 Claude Code、Codex、Pi 或 Antigravity。")
}

func hostProblem(err error) *mcp.Failure {
	var f *mcp.Failure
	if errors.As(err, &f) {
		return f
	}
	return &mcp.Failure{Code: mcp.ReadbackFailed, Reason: "无法核对个人入口。", Remedy: "请检查个人配置后重新加载。"}
}

func wants(e *mcp.Entry, host mcp.AgentHost) bool {
	if e == nil || !e.Server.Enabled || e.Hosts[host].Unverified {
		return false
	}
	_, assigned := e.Server.Assignments[host]
	return assigned
}

func sameEntry(a, b *mcp.Entry) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Version != b.Version || !sameServer(a.Server, b.Server) {
		return false
	}
	for _, host := range hostOrder {
		if a.Hosts[host].Unverified != b.Hosts[host].Unverified {
			return false
		}
	}
	return true
}

func target(server mcp.LocalServer, host mcp.AgentHost, current placement) mcp.PersonalTarget {
	name := current.Name
	if name == "" {
		name = server.Name
	}
	return mcp.PersonalTarget{ServerID: server.ID, Host: host, Name: name, Ownership: current.Ownership}
}

func (l *library) Read() (mcp.Snapshot, error) {
	operations.Lock()
	defer operations.Unlock()
	db, f := l.load()
	if f != nil {
		return mcp.Snapshot{}, f
	}
	return l.snapshot(db)
}

func (l *library) Save(c mcp.Change) (mcp.Snapshot, error) {
	operations.Lock()
	defer operations.Unlock()
	var added definition.Definition
	var invalid *mcp.Failure
	if c.Kind == mcp.Add {
		added, invalid = parse(c.Draft.Input)
		for host := range c.Draft.Assigned {
			if !supports(host) {
				invalid = unsupportedHost()
			}
		}
	} else if (c.Kind == mcp.Assign || c.Kind == mcp.Revoke) && !supports(c.Host) {
		invalid = unsupportedHost()
	}

	if invalid == nil {
		lock, f := l.lockWriter(c.Kind == mcp.Add || c.Kind == mcp.SetRoute)
		if f != nil {
			return mcp.Snapshot{}, f
		}
		defer lock.Close()
	}
	db, f := l.load()
	if f != nil {
		return mcp.Snapshot{}, f
	}
	if db.Pending != nil {
		return l.blocked(db, registrationChanged())
	}
	if invalid != nil {
		return db.entries(), invalid
	}
	if c.Kind == mcp.SetRoute {
		if c.BeforeRoute == nil || !reflect.DeepEqual(*c.BeforeRoute, db.Route) {
			return db.entries(), registrationChanged()
		}
		if !validRoute(c.Route) {
			return db.entries(), fieldError("route", "路由端口、名称或宿主无效。", "请核对路由设置。")
		}
		for h := range c.Route.Connected {
			if _, exists := db.Route.Connected[h]; exists {
				continue
			}
			if !c.Route.On {
				return db.entries(), fieldError("route", "总路由未开启。", "请先开启总路由。")
			}
		}
		if err := l.syncRoutes(db, c.Route, nil); err != nil {
			return db.entries(), err
		}
		db.Route = c.Route
		return l.flush(db, nil)
	}
	change, f := db.plan(c, added)
	if f != nil {
		return db.entries(), f
	}
	before, after := change.Before, change.After
	if before != nil {
		if err := l.verifyDisputes(db.find(before.Server.ID), c); err != nil {
			return db.entries(), err
		}
		if after != nil && sameServer(before.Server, after.Server) &&
			before.Hosts[c.Host].Unverified == after.Hosts[c.Host].Unverified {
			return l.snapshot(db)
		}
	}
	if c.Kind == mcp.SetServerRoute && before.Server.Direct != after.Server.Direct && db.Route.On && len(db.Route.Connected) > 0 {
		if err := l.syncRoutes(db, db.Route, after); err != nil {
			return db.entries(), err
		}
	}
	plan := planIntent(db, change)
	for _, host := range hostOrder {
		if plan.Hosts[host] != nil && wants(after, host) {
			if issue := mcp.HostDefinitionFailure(host, after.Server.Definition); issue != nil {
				return db.entries(), issue
			}
		}
	}
	db.Pending = plan
	if len(db.Pending.Hosts) == 0 {
		p := db.Pending
		rec := db.set(p.Change.After, p.id())
		if c.Kind == mcp.Assign && before.Hosts[c.Host].Unverified {
			delete(rec.Personal, c.Host)
		}
		db.Pending = nil
		return l.flush(db, nil)
	}
	return l.deliver(db, hostOrder[:], false)
}

// 先按原登记核实直连归属。只有各组都达到目标状态，Save 才提交新登记。
func (l *library) syncRoutes(db *registry, route mcp.RouteSettings, after *mcp.Entry) error {
	projection, ok := l.host.(mcp.RouteProjection)
	if !ok || route.On && len(route.Connected) > 0 && l.router == nil {
		return fieldError("route", "共享路由尚未接入。", "请启动路由后重新连接。")
	}
	s, _ := l.snapshot(db)
	s.Route = route
	if after != nil {
		for i := range s.Entries {
			if s.Entries[i].Server.ID == after.Server.ID {
				s.Entries[i].Server = after.Server
				s.Entries[i].Version = after.Version
				break
			}
		}
	}
	groups := projection.SyncRoutes(s, l.router)
	for _, host := range hostOrder {
		group := groups[host]
		if group.Problem != nil {
			return group.Problem
		}
		expected := mcp.RouteDisconnected
		if _, connected := route.Connected[host]; route.On && connected {
			expected = mcp.RouteVerified
		}
		if group.State != expected {
			return &mcp.Failure{Code: mcp.ReceiptFailed, Field: string(host), Reason: "无法核实宿主的共享路由配置。", Remedy: "请重新检查宿主配置。"}
		}
	}
	return nil
}

func (l *library) verifyDisputes(r *record, c mcp.Change) error {
	for host, status := range r.Hosts {
		if !status.Unverified || (c.Kind == mcp.Assign || c.Kind == mcp.Revoke) && c.Host != host {
			continue
		}
		if c.Kind != mcp.Assign {
			return unverified()
		}
		old := r.Personal[host]
		for _, name := range []string{old.Name, old.Alternate} {
			if name == "" {
				continue
			}
			probe := target(r.Server, host, placement{Name: name})
			fact, err := l.host.Inspect(probe)
			if err != nil || fact.Target != probe || fact.State != mcp.Missing {
				return unverified()
			}
		}
	}
	return nil
}

func (db *registry) entries() mcp.Snapshot {
	s := mcp.Snapshot{Route: db.Route}
	if db.Pending == nil && db.LastWrite != nil {
		last := mcp.RegistrationChange(*db.LastWrite)
		s.LastWrite = &last
	}
	for _, r := range db.Records {
		e := r.Entry
		e.Hosts = make(map[mcp.AgentHost]mcp.HostStatus, len(hostOrder))
		for _, host := range hostOrder {
			status := r.Hosts[host]
			if status.Unverified {
				status.Problem = unverified()
			} else if _, placed := r.Personal[host]; !placed && !wants(&r.Entry, host) {
				status.State = mcp.Missing
			}
			e.Hosts[host] = status
		}
		s.Entries = append(s.Entries, e)
	}
	return s
}

func (l *library) snapshot(db *registry) (mcp.Snapshot, error) {
	s := db.entries()
	var issue error
	if db.Pending != nil {
		s.Pending, _ = l.assess(db)
	}
	for i := range s.Entries {
		e := &s.Entries[i]
		r := db.Records[i]
		for _, host := range hostOrder {
			status := e.Hosts[host]
			_, placed := r.Personal[host]
			if !placed && db.Pending != nil && db.Pending.id() == e.Server.ID {
				item := db.Pending.Hosts[host]
				if item != nil && item.Done && !wants(db.Pending.Change.After, host) {
					status.State = mcp.Missing
					e.Hosts[host] = status
					continue
				}
			}
			if status.Unverified || !placed && !wants(e, host) {
				continue
			}
			if _, connected := db.Route.Connected[host]; db.Route.On && connected && !e.Server.Direct {
				continue
			}
			req := target(e.Server, host, r.Personal[host])
			fact, err := l.host.Inspect(req)
			status.State = fact.State
			var delivery mcp.Delivery
			var pending bool
			if s.Pending != nil && db.Pending.id() == e.Server.ID {
				delivery, pending = s.Pending.Hosts[host]
			}
			switch {
			case pending:
				status.Problem = delivery.Problem
			case err != nil:
				status.Problem = hostProblem(err)
			case fact.Target != req || fact.State != mcp.Managed && wants(e, host):
				status.Problem = &mcp.Failure{Code: mcp.TargetChanged, Reason: "个人入口已更改或缺失。", Remedy: "请核对宿主配置后重新载入。"}
			}
			e.Hosts[host] = status
			if !pending && issue == nil && status.Problem != nil {
				issue = status.Problem
			}
		}
	}
	return s, issue
}

func (l *library) blocked(db *registry, f *mcp.Failure) (mcp.Snapshot, error) {
	s, _ := l.snapshot(db)
	return s, f
}

func (l *library) flush(db *registry, cause *mcp.Failure) (mcp.Snapshot, error) {
	if f := l.store(db); f != nil {
		return l.failedStore(f)
	}
	s, _ := l.snapshot(db)
	if cause != nil {
		return s, cause
	}
	return s, nil
}

func (l *library) failedStore(f *mcp.Failure) (mcp.Snapshot, error) {
	original, readErr := l.load()
	if readErr != nil {
		return mcp.Snapshot{}, readErr
	}
	return l.blocked(original, f)
}
