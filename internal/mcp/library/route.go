package library

import (
	"maps"
	"slices"

	"github.com/Dimon94/kitmesh/internal/mcp"
)

func connected(route mcp.RouteSettings, host mcp.AgentHost) bool {
	_, ok := route.Connected[host]
	return route.On && ok
}

func (l *library) syncRoutes(s mcp.Snapshot) (map[mcp.AgentHost]mcp.RouteGroup, *mcp.Failure) {
	projection, ok := l.host.(mcp.RouteProjection)
	if !ok || s.Route.On && len(s.Route.Connected) > 0 && l.router == nil {
		return nil, fieldError("route", "共享路由尚未接入。", "请启动路由后重新连接。")
	}
	groups := projection.SyncRoutes(s, l.router)
	for _, host := range hostOrder {
		group := groups[host]
		if group.Problem != nil {
			return groups, group.Problem
		}
		expected := mcp.RouteDisconnected
		if connected(s.Route, host) {
			expected = mcp.RouteVerified
		}
		if group.State != expected {
			return groups, &mcp.Failure{Code: mcp.ReceiptFailed, Field: string(host), Reason: "无法核实宿主的共享路由配置。", Remedy: "请重新检查宿主配置。"}
		}
	}
	return groups, nil
}

func (db *registry) rememberDirect(groups map[mcp.AgentHost]mcp.RouteGroup) {
	for host, group := range groups {
		if group.Problem != nil || group.State == mcp.RouteUncertain {
			continue
		}
		for id, target := range group.Direct {
			rec := db.find(id)
			if rec == nil {
				continue
			}
			if rec.Personal == nil {
				rec.Personal = map[mcp.AgentHost]placement{}
			}
			rec.Personal[host] = placement{Name: target.Name, Ownership: target.Ownership}
		}
	}
}

func (l *library) setRoute(db *registry, route mcp.RouteSettings, confirmed mcp.AgentHost) (mcp.Snapshot, error) {
	s, _ := l.snapshot(db)
	s.Route = route
	if connected(db.Route, confirmed) && !connected(route, confirmed) {
		s.ConfirmedDisconnect = confirmed
	}
	groups, failure := l.syncRoutes(s)
	if failure != nil {
		// 部分关闭时保持总开关开启，只保留尚未核实断开的宿主。
		actual := make(map[mcp.AgentHost]struct{})
		progress := false
		for _, host := range hostOrder {
			was := connected(db.Route, host)
			now := was
			group := groups[host]
			if group.Problem == nil {
				switch group.State {
				case mcp.RouteVerified:
					now = true
				case mcp.RouteDisconnected:
					now = false
				}
			}
			if now {
				actual[host] = struct{}{}
			}
			progress = progress || now != was
		}
		if !progress {
			return l.blocked(db, failure)
		}
		if !route.On {
			route = db.Route
		}
		route.Connected = actual
	}
	db.Route = route
	db.rememberDirect(groups)
	db.LastWrite = nil
	return l.flush(db, failure)
}

// 同一条登记只有一个 Direct 值。部分交付失败时按原登记回退已核实的分组。
func (l *library) syncChange(db *registry, plan *intent) *mcp.Failure {
	next := *db
	next.Records = slices.Clone(db.Records)
	next.set(plan.Change.After, plan.id())
	groups, failure := l.syncRoutes(next.entries())
	if failure != nil {
		var rollback map[mcp.AgentHost]mcp.RouteGroup
		for h, group := range groups {
			if group.State != mcp.RouteVerified {
				continue
			}
			if rollback == nil {
				rollback, _ = l.syncRoutes(db.entries())
			}
			if rollback[h].State != mcp.RouteVerified || rollback[h].Problem != nil {
				return &mcp.Failure{Code: mcp.ReceiptFailed, Field: string(h), Reason: "无法核实共享路由回退结果。", Remedy: "请检查宿主配置后重新提交。"}
			}
		}
		return failure
	}
	db.Records = next.Records
	db.retired = next.retired
	db.LastWrite = nil
	plan.Expected = plan.Change.After
	if rec := db.find(plan.id()); rec != nil {
		maps.DeleteFunc(rec.Personal, func(h mcp.AgentHost, _ placement) bool { return connected(db.Route, h) })
	}
	db.rememberDirect(groups)
	return nil
}
