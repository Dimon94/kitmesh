package projection

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/personal"
)

// routeWrite 是分组待办。整份文档只替换一次，写入证明仍由同一宿主的单槽与回执提供。
type routeWrite struct {
	Request mcp.PersonalTarget
	Direct  map[string]mcp.PersonalTarget
}

func NewRoute(loc personal.Locations) mcp.RouteProjection { return New(loc).(projections) }

// InspectRoutes 只核对分组、原件、回执和当前入口。刷新不能重放交付或清除待办。
func (hosts projections) InspectRoutes(route mcp.RouteSettings) map[mcp.AgentHost]mcp.RouteGroup {
	out := make(map[mcp.AgentHost]mcp.RouteGroup, len(hosts))
	for h, p := range hosts {
		out[h] = p.inspectRoute(route)
	}
	return out
}

func (p *projection) inspectRoute(route mcp.RouteSettings) mcp.RouteGroup {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, connected := route.Connected[p.host]
	var old routeWrite
	err := p.load("route", &old)
	if os.IsNotExist(err) && !(route.On && connected) {
		return mcp.RouteGroup{State: mcp.RouteDisconnected}
	}
	uncertain := mcp.RouteGroup{State: mcp.RouteUncertain, Problem: &mcp.Failure{Code: mcp.ReceiptFailed, Field: string(p.host), Reason: "上次写入结果尚未确认。", Remedy: "请重新检查宿主配置。"}}
	if err != nil || !route.On || !connected {
		return uncertain
	}
	last, err := p.receipt()
	if err != nil || last.Request != old.Request || last.Result.Name != route.Name || last.Result.Ownership == "" {
		return uncertain
	}
	doc, _, _, err := p.restoreSource(last)
	if err != nil {
		return uncertain
	}
	endpoint := fmt.Sprintf("http://127.0.0.1:%d%s%s", route.Port, mcp.RoutePrefix, p.host)
	_, expected, err := p.routeEntry(doc.raw, last.Result, route.Name, endpoint)
	if err != nil || expected != last.Result {
		return uncertain
	}
	return mcp.RouteGroup{State: mcp.RouteVerified}
}

func (hosts projections) SyncRoutes(s mcp.Snapshot, r mcp.Router) map[mcp.AgentHost]mcp.RouteGroup {
	out := make(map[mcp.AgentHost]mcp.RouteGroup)
	for h, p := range hosts {
		_, connect := s.Route.Connected[h]
		endpoint := ""
		if s.Route.On && connect {
			if s.Route.Name == "" {
				out[h] = mcp.RouteGroup{State: mcp.RouteUncertain, Problem: &mcp.Failure{Code: mcp.InvalidField, Field: "route", Reason: "共享路由名称为空。", Remedy: "填写路由名称后重试。"}}
				continue
			}
			if r != nil {
				endpoint = r.Endpoint(h)
			}
			if endpoint == "" {
				out[h] = mcp.RouteGroup{State: mcp.RouteUncertain, Problem: &mcp.Failure{Code: mcp.InvalidField, Field: "route", Reason: "共享路由尚未运行。", Remedy: "启动路由后重新连接。"}}
				continue
			}
		}
		group := mcp.RouteGroup{Direct: map[string]mcp.PersonalTarget{}}
		state, err := p.syncRoute(s, endpoint, group.Direct)
		group.State = state
		if err != nil {
			group.Problem = err.(*mcp.Failure)
		}
		out[h] = group
	}
	return out
}

func (p *projection) syncRoute(s mcp.Snapshot, endpoint string, direct map[string]mcp.PersonalTarget) (mcp.RouteState, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var old routeWrite
	err := p.load("route", &old)
	active := !os.IsNotExist(err)
	if !active && endpoint == "" {
		return mcp.RouteDisconnected, nil
	}
	var doc document
	target := mcp.PersonalTarget{ServerID: "kitmesh-route", Host: p.host, Name: s.Route.Name}
	if active {
		last, e := p.receipt()
		if err != nil || e != nil || last.Request != old.Request {
			_, err = p.unknown(old.Request)
			return mcp.RouteUncertain, err
		}
		// 必须在同一把锁内使用核对过的文件。重新读入会把并发外改误当成新的写入基线。
		confirmed := s.ConfirmedDisconnect == p.host && endpoint == "" && last.Result.Ownership != "" && last.Result.Name == s.Route.Name
		doc, _, _, err = p.checkedSource(last, confirmed)
		target = last.Result
		if err == nil && target.Ownership == "" {
			// 断开已提交，但进程在清除待办前退出。读回成功后不再重放恢复。
			if err = p.clearRoute(); err != nil {
				return mcp.RouteUncertain, err
			}
			if endpoint == "" {
				maps.Copy(direct, old.Direct)
				return mcp.RouteDisconnected, nil
			}
			active = false
			target.Name = s.Route.Name
		}
	} else {
		doc, err = p.read()
	}
	if err != nil {
		return mcp.RouteUncertain, err
	}
	if s.Pending != nil {
		if _, pending := s.Pending.Hosts[p.host]; pending {
			return mcp.RouteUncertain, &mcp.Failure{Code: mcp.RegistrationChanged, Reason: "资源库仍有待处理的写入。", Remedy: "先处理待办，再重新检查。"}
		}
	}
	target.Operation = mcp.OperationID{ID: rand.Text()}
	next := routeWrite{Request: target, Direct: direct}
	raw, result, err := p.routeEntry(doc.raw, target, s.Route.Name, endpoint)
	if f, ok := err.(*mcp.Failure); ok && f.Code == mcp.NameConflict {
		f.Field = string(p.host)
	}
	if err != nil {
		return mcp.RouteUncertain, err
	}
	raw, err = p.directEntries(raw, s.Entries, old.Direct, next.Direct, active, endpoint != "")
	if err != nil {
		return mcp.RouteUncertain, err
	}
	if bytes.Equal(raw, doc.raw) {
		return mcp.RouteVerified, nil
	}
	if p.save("route", next) != nil {
		return mcp.RouteUncertain, p.writeFailure()
	}
	fact, err := p.commit(doc, mcp.HostFact{Target: target}, result, raw)
	if err != nil {
		if fact.Evidence == mcp.NotWritten {
			if active {
				if p.save("route", old) != nil {
					return mcp.RouteUncertain, p.writeFailure()
				}
			} else {
				if e := p.clearRoute(); e != nil {
					return mcp.RouteUncertain, e
				}
			}
		}
		return mcp.RouteUncertain, err
	}
	if endpoint == "" {
		if err := p.clearRoute(); err != nil {
			return mcp.RouteUncertain, err
		}
		return mcp.RouteDisconnected, nil
	}
	return mcp.RouteVerified, nil
}

func (p *projection) clearRoute() error {
	if os.Remove(filepath.Join(p.dir, "route.json")) != nil {
		return p.writeFailure()
	}
	return nil
}

func (p profile) directEntries(raw []byte, entries []mcp.Entry, previous, next map[string]mcp.PersonalTarget, active, connected bool) ([]byte, error) {
	var err error
	remaining := maps.Clone(previous)
	for _, e := range entries {
		server := e.Server
		_, assigned := server.Assignments[p.host]
		placed := server.Enabled && assigned
		t, found := remaining[server.ID]
		if !placed && !found {
			continue
		}
		if e.Hosts[p.host].Unverified {
			return nil, &mcp.Failure{Code: mcp.TargetChanged, Path: p.path, Field: p.location(server.Name), Reason: "直连入口的归属待核实。", Remedy: "先核对个人配置，再重新检查。"}
		}
		if !found {
			t = mcp.PersonalTarget{ServerID: server.ID, Host: p.host, Name: server.Name}
			// 首次连接只接管登记已核实且受管内容仍与该定义完全一致的直连。
			if !active && e.Hosts[p.host].State == mcp.Managed {
				_, t, _, err = p.edit(nil, mcp.PersonalChange{Target: t, Desired: &server})
				if err != nil {
					return nil, err
				}
			}
		}
		c := mcp.PersonalChange{Target: t}
		if placed && (!connected || server.Direct) {
			c.Desired = &server
		}
		_, after, b, err := p.edit(raw, c)
		if err != nil {
			return nil, err
		}
		raw = b
		if c.Desired != nil {
			next[server.ID] = after
		}
		delete(remaining, server.ID)
	}
	for _, t := range remaining {
		_, _, raw, err = p.edit(raw, mcp.PersonalChange{Target: t})
		if err != nil {
			return nil, err
		}
	}
	return raw, nil
}

// RouteConfig 用宿主交付时的编码生成独立配置片段，不读取个人文件。
func RouteConfig(host mcp.AgentHost, name, endpoint string) (string, error) {
	p := profile{host: host}
	raw, _, err := p.routeEntry(nil, mcp.PersonalTarget{Host: host, Name: name}, name, endpoint)
	return string(raw), err
}

// 路由只写 Router.Endpoint 提供的固定入口，不扩展普通服务器的 HTTP 字段合同。
func (p profile) routeEntry(raw []byte, t mcp.PersonalTarget, name, endpoint string) ([]byte, mcp.PersonalTarget, error) {
	doc, err := p.decode(raw)
	if err != nil {
		return nil, t, err
	}
	if _, err = p.check(doc, t); err != nil {
		return nil, t, err
	}
	result := t
	if endpoint == "" {
		result.Ownership = ""
		return doc.replace(t.Name, nil), result, nil
	}
	if _, occupied := doc.entry(name, t.Name); occupied {
		return nil, t, p.conflict(name)
	}
	result.Name = name
	if p.host == personal.Codex {
		url, _ := json.Marshal(endpoint)
		fields := tomlFields{"url": string(url)}
		result.Ownership = p.ownership(result, fields.canonical())
		if result != t {
			raw = doc.(tomlDocument).replaceFields(t.Name, name, fields)
		}
	} else {
		fields := map[string]string{"url": endpoint}
		switch p.host {
		case personal.Claude:
			fields["type"] = "http"
		case personal.Antigravity:
			fields = map[string]string{"serverUrl": endpoint}
		}
		entry, _ := json.Marshal(fields)
		result.Ownership = p.ownership(result, entry)
		if result != t {
			raw = doc.(jsonConfiguration).replaceEntry(t.Name, name, entry)
		}
	}
	return raw, result, nil
}
