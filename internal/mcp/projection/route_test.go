package projection

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/router"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type routeLibrary struct {
	mcp.Library
	mcp.Snapshot
}

func (l routeLibrary) Read() (mcp.Snapshot, error) { return l.Snapshot, nil }

type echoSession struct{ transport.Session }

func (echoSession) Close() error { return nil }
func (echoSession) ListTools(context.Context) ([]transport.Tool, error) {
	return []transport.Tool{{Name: "echo", InputSchema: []byte(`{"type":"object"}`)}}, nil
}

var routeHosts = []personal.Host{personal.Claude, personal.Codex, personal.Pi, personal.Antigravity}

func routeFixture(t *testing.T) (personal.Locations, mcp.Snapshot, mcp.Router) {
	loc := testkit.New(t)
	t.Setenv("HOME", loc.Home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	settings := mcp.RouteSettings{On: true, Port: ln.Addr().(*net.TCPAddr).Port, Name: "kitmesh", Connected: map[personal.Host]struct{}{}}
	ln.Close()
	a := mcp.LocalServer{ID: "A", Enabled: true, Definition: definition.Definition{Name: "demo", Link: definition.Stdio{Command: "demo-mcp"}}, Assignments: map[personal.Host]struct{}{}}
	for _, h := range routeHosts {
		settings.Connected[h] = struct{}{}
		a.Assignments[h] = struct{}{}
	}
	s := mcp.Snapshot{Route: settings, Entries: []mcp.Entry{{Server: a, Hosts: map[personal.Host]mcp.HostStatus{}}}}
	r := router.New(routeLibrary{Snapshot: s}, func(context.Context, definition.Definition, func(string) (string, bool)) (transport.Session, error) {
		return echoSession{}, nil
	})
	if err := r.Start(settings); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Stop(); err != nil {
			t.Error(err)
		}
	})
	return loc, s, r
}

func routeList(t *testing.T, url string) string {
	t.Helper()
	var id, body string
	for _, method := range []string{"initialize", "tools/list"} {
		req, err := http.NewRequest("POST", url, strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","method":%q,"id":1,"params":{}}`, method)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if id != "" {
			req.Header.Set("Mcp-Session-Id", id)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		id = res.Header.Get("Mcp-Session-Id")
		b, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 || !strings.Contains(string(b), `"result"`) {
			t.Fatalf("%s %v", b, err)
		}
		body = string(b)
	}
	return body
}

func TestM06S11S12(t *testing.T) {
	loc, s, r := routeFixture(t)
	p := New(loc)
	paths := p.(projections)
	testkit.Write(t, paths[personal.Codex].path, "# keep\n")
	for _, h := range routeHosts {
		a := s.Entries[0].Server
		apply(t, p, request(mcp.PersonalTarget{Host: h, Name: a.Name, ServerID: a.ID}, "setup", &a))
		s.Entries[0].Hosts[h] = mcp.HostStatus{State: mcp.Managed}
	}
	for _, direct := range []bool{false, true, false} {
		s.Entries[0].Server.Direct = direct
		r.Reload(s)
		groups := NewRoute(loc).SyncRoutes(s, r)
		for _, h := range routeHosts {
			raw := read(t, paths[h].path)
			if g := groups[h]; g.State != mcp.RouteVerified || g.Problem != nil || strings.Count(raw, r.Endpoint(h)) != 1 || strings.Contains(raw, "demo-mcp") != direct {
				t.Fatalf("%s %+v %s", h, g, raw)
			}
			if h == personal.Codex && !strings.Contains(raw, "# keep") || h == personal.Antigravity && !strings.Contains(raw, "serverUrl") {
				t.Fatal(raw)
			}
			if list := routeList(t, r.Endpoint(h)); strings.Contains(list, "demo__echo") == direct {
				t.Fatal(list)
			}
		}
	}
	delete(s.Route.Connected, personal.Codex)
	if g := NewRoute(loc).SyncRoutes(s, r)[personal.Codex]; g.State != mcp.RouteDisconnected || !strings.Contains(read(t, paths[personal.Claude].path), r.Endpoint(personal.Claude)) || !strings.Contains(read(t, paths[personal.Codex].path), "demo-mcp") || strings.Contains(read(t, paths[personal.Codex].path), "kitmesh") {
		t.Fatal(g)
	}
}

func TestM06S13(t *testing.T) {
	for n := 0; n < 81; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			loc, s, r := routeFixture(t)
			paths := New(loc).(projections)
			groups := NewRoute(loc).SyncRoutes(s, r)
			before := map[personal.Host]os.FileInfo{}
			contents := map[personal.Host]string{}
			cases := map[personal.Host]int{}
			code := n
			for _, h := range routeHosts {
				if groups[h].State != mcp.RouteVerified {
					t.Fatal(h, groups[h])
				}
				p := paths[h]
				cases[h] = code % 3
				code /= 3
				switch cases[h] {
				case 1:
					if err := os.Remove(filepath.Join(p.dir, "receipt.json")); err != nil {
						t.Fatal(err)
					}
				case 2:
					testkit.Write(t, p.path, strings.ReplaceAll(read(t, p.path), "127.0.0.1", "localhost"))
				}
				before[h] = info(t, p.path)
				contents[h] = read(t, p.path)
			}
			s.Route.On = false
			groups = NewRoute(loc).SyncRoutes(s, r)
			for _, h := range routeHosts {
				path := paths[h].path
				g := groups[h]
				same := os.SameFile(before[h], info(t, path))
				raw := read(t, path)
				if cases[h] == 0 {
					if same || g.State != mcp.RouteDisconnected || !strings.Contains(raw, "demo-mcp") || strings.Contains(raw, "kitmesh") {
						t.Fatalf("%s %+v %s", h, g, raw)
					}
				} else if !same || raw != contents[h] || g.State != mcp.RouteUncertain || g.Problem == nil {
					t.Fatalf("%s %+v", h, g)
				}
			}
		})
	}
}

func TestM06S14(t *testing.T) {
	loc, s, r := routeFixture(t)
	path := filepath.Join(loc.Home, ".claude.json")
	const original = `{"mcpServers":{"kitmesh":{"command":"user-owned"}}}`
	testkit.Write(t, path, original)
	p := NewRoute(loc)
	if g := p.SyncRoutes(s, r)[personal.Claude]; g.Problem == nil || g.Problem.Code != mcp.NameConflict || read(t, path) != original {
		t.Fatal(g)
	}
	s.Route.Name = "alternate"
	if g := p.SyncRoutes(s, r)[personal.Claude]; g.State != mcp.RouteVerified || !strings.Contains(read(t, path), "alternate") || !strings.Contains(read(t, path), "user-owned") {
		t.Fatal(g)
	}
}

func TestM06ReconnectAfterCommittedDisconnect(t *testing.T) {
	loc, s, r := routeFixture(t)
	hosts := New(loc).(projections)
	p := hosts[personal.Claude]
	if g := hosts.SyncRoutes(s, r)[personal.Claude]; g.State != mcp.RouteVerified {
		t.Fatal(g)
	}
	// 保存断开回执已落盘、待办尚未清除时的分组请求。
	var pending routeWrite
	p.at = func(step string) {
		if step == "recorded" {
			if err := p.load("route", &pending); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.Route.On = false
	if g := hosts.SyncRoutes(s, r)[personal.Claude]; g.State != mcp.RouteDisconnected || pending.Request.Operation.ID == "" {
		t.Fatal(g)
	}
	if err := p.save("route", pending); err != nil {
		t.Fatal(err)
	}
	hosts = New(loc).(projections)
	p = hosts[personal.Claude]
	p.at = func(step string) {
		if step == "replacing" {
			testkit.Write(t, p.path, "{}")
		}
	}
	s.Route.On = true
	s.Route.Name = "renamed"
	g := hosts.SyncRoutes(s, r)[personal.Claude]
	if g.State != mcp.RouteUncertain || g.Problem == nil || g.Problem.Code != mcp.FileChanged {
		t.Fatal(g)
	}
	if _, err := os.Stat(filepath.Join(p.dir, "route.json")); !os.IsNotExist(err) || read(t, p.path) != "{}" {
		t.Fatal("重连未写入时复活了已清除的断开请求或覆盖外改")
	}
}

func TestM06EmptyRouteName(t *testing.T) {
	loc, s, r := routeFixture(t)
	hosts := New(loc).(projections)
	s.Route.Name = ""
	groups := hosts.SyncRoutes(s, r)
	for _, h := range routeHosts {
		g := groups[h]
		if g.State != mcp.RouteUncertain || g.Problem == nil || g.Problem.Code != mcp.InvalidField || g.Problem.Field != "route" {
			t.Fatal(h, g)
		}
		if _, err := os.Stat(hosts[h].path); !os.IsNotExist(err) {
			t.Fatal("空名称写入个人配置", h)
		}
	}
}

func TestM06DisconnectWithoutName(t *testing.T) {
	loc, s, r := routeFixture(t)
	p := NewRoute(loc)
	if g := p.SyncRoutes(s, r)[personal.Claude]; g.State != mcp.RouteVerified {
		t.Fatal(g)
	}
	s.Route.On, s.Route.Name = false, ""
	if g := p.SyncRoutes(s, nil)[personal.Claude]; g.State != mcp.RouteDisconnected || g.Problem != nil {
		t.Fatal(g)
	}
	s.Route.On, s.Route.Name = true, "shared"
	if g := p.SyncRoutes(s, nil)[personal.Claude]; g.Problem == nil || g.Problem.Code != mcp.InvalidField {
		t.Fatal(g)
	}
}
