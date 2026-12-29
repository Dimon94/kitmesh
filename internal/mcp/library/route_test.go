package library_test

import (
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	projpkg "github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/mcp/router"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func routedLibrary(t *testing.T, loc personal.Locations) (mcp.Library, mcp.Router, mcp.RouteSettings) {
	t.Helper()
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PI_CODING_AGENT_DIR", "")
	p := projpkg.New(loc)
	reader := library.New(loc, p)
	r := router.New(reader, nil)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	route := read(t, reader).Route
	route.On, route.Port = true, ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if err := r.Start(route); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Stop(); err != nil {
			t.Error(err)
		}
	})
	return library.NewWithRouter(loc, p, r), r, route
}

func TestM06LibraryRouteLifecycle(t *testing.T) {
	loc := isolated(t)
	l, r, route := routedLibrary(t, loc)
	paths := map[personal.Host]string{
		personal.Claude:      filepath.Join(loc.Home, ".claude.json"),
		personal.Codex:       filepath.Join(loc.Home, ".codex", "config.toml"),
		personal.Pi:          filepath.Join(loc.Home, ".pi", "agent", "mcp.json"),
		personal.Antigravity: filepath.Join(loc.Home, ".gemini", "config", "mcp_config.json"),
	}
	c := add("demo", false)
	c.Draft.Input = definition.FormInput{Name: "demo", CommandLine: "demo-mcp"}
	for h := range paths {
		c.Draft.Assigned[h] = struct{}{}
	}
	s := save(t, l, c)
	check := func(direct bool) {
		t.Helper()
		got := read(t, library.New(loc, projpkg.New(loc)))
		if !reflect.DeepEqual(got.Route, route) || got.Entries[0].Server.Direct != direct {
			t.Fatal("重开丢失路由登记")
		}
		for h, path := range paths {
			_, connected := route.Connected[h]
			connected = connected && route.On
			raw, err := os.ReadFile(path)
			status := got.Entries[0].Hosts[h]
			if err != nil || status.Problem != nil || s.Entries[0].Hosts[h].Problem != nil ||
				strings.Contains(string(raw), r.Endpoint(h)) != connected ||
				strings.Contains(string(raw), route.Name) != connected ||
				strings.Contains(string(raw), "demo-mcp") != (direct || !connected) ||
				(direct || !connected) && status.State != mcp.Managed {
				t.Fatalf("%s %+v %s", h, status, raw)
			}
		}
	}
	set := func() {
		t.Helper()
		s = save(t, l, mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &s.Route, Route: route})
		check(false)
	}
	route.Connected = maps.Clone(c.Draft.Assigned)
	set()
	route.Name = "alternate"
	set()
	for _, direct := range []bool{true, false} {
		change := action(mcp.SetServerRoute, s.Entries[0])
		change.Direct = direct
		s = save(t, l, change)
		check(direct)
	}
	route.Connected = maps.Clone(route.Connected)
	delete(route.Connected, personal.Pi)
	set()
	route.On = false
	set()
	route.On = true
	set()
	if err := os.Remove(filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "projection", "receipt.json")); err != nil {
		t.Fatal(err)
	}
	change := action(mcp.SetServerRoute, s.Entries[0])
	change.Direct = true
	got, err := l.Save(change)
	failure(t, err, mcp.ReceiptFailed)
	if b, err := os.ReadFile(paths[personal.Codex]); err != nil || strings.Contains(string(b), "demo-mcp") {
		t.Fatal("部分失败后 Codex 仍有直连入口")
	}
	for _, snapshot := range []mcp.Snapshot{got, read(t, l)} {
		if snapshot.Entries[0].Server.Direct || snapshot.Entries[0].Version != s.Entries[0].Version {
			t.Fatal("缺回执时提交了单项直连登记")
		}
	}
	if err := os.Remove(paths[personal.Pi]); err != nil {
		t.Fatal(err)
	}
	_, err = l.Read()
	failure(t, err, mcp.TargetChanged)
}

func TestM06RouteFailurePreservesRegistration(t *testing.T) {
	loc := isolated(t)
	l, _, route := routedLibrary(t, loc)
	initial := read(t, l).Route
	route.Connected = map[personal.Host]struct{}{personal.Claude: {}}
	path := filepath.Join(loc.Home, ".claude.json")
	const original = `{"mcpServers":{"kitmesh":{"command":"local"}}}`
	testkit.Write(t, path, original)
	change := mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &initial, Route: route}
	got, err := l.Save(change)
	failure(t, err, mcp.NameConflict)
	if b, err := os.ReadFile(path); err != nil || string(b) != original || !reflect.DeepEqual(got.Route, initial) || !reflect.DeepEqual(read(t, l).Route, initial) {
		t.Fatal("同名冲突改变了配置或登记")
	}
	change.Route.Name = "alternate"
	s := save(t, l, change)
	if err := os.Remove(filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "projection", "receipt.json")); err != nil {
		t.Fatal(err)
	}
	got, err = l.Save(mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &s.Route, Route: initial})
	failure(t, err, mcp.ReceiptFailed)
	if b, err := os.ReadFile(path); err != nil || !strings.Contains(string(b), "alternate") || !reflect.DeepEqual(got.Route, s.Route) || !reflect.DeepEqual(read(t, l).Route, s.Route) {
		t.Fatal("缺回执时撤除了路由或改变了登记")
	}
}

type observedRouter struct {
	mcp.Router
	last mcp.Snapshot
}

func (r *observedRouter) Reload(s mcp.Snapshot) {
	r.Router.Reload(s)
	r.last = s
}

func TestM06ConnectedChanges(t *testing.T) {
	for _, mode := range []string{"shared", "direct"} {
		t.Run(mode, func(t *testing.T) {
			loc := isolated(t)
			_, active, route := routedLibrary(t, loc)
			r := &observedRouter{Router: active}
			l := library.NewWithRouter(loc, projpkg.New(loc), r)
			initial := read(t, l).Route
			route.Connected = map[personal.Host]struct{}{personal.Claude: {}}
			save(t, l, mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &initial, Route: route})
			path := filepath.Join(loc.Home, ".claude.json")
			check := func(c mcp.Change, want bool) mcp.Entry {
				t.Helper()
				r.last = mcp.Snapshot{}
				if saved := save(t, l, c); !reflect.DeepEqual(saved, r.last) {
					t.Fatal("路由未重载最新登记", c.Kind)
				}
				got := read(t, library.New(loc, projpkg.New(loc)))
				raw, err := os.ReadFile(path)
				if err != nil || strings.Contains(string(raw), "probe") != want || !strings.Contains(string(raw), "kitmesh") {
					t.Fatalf("%s %s %v", c.Kind, raw, err)
				}
				if c.Kind == mcp.Remove {
					if len(got.Entries) != 0 {
						t.Fatal("移除后仍有登记")
					}
					return mcp.Entry{}
				}
				return got.Entries[0]
			}
			e := check(add("first", true), false)
			direct := mode == "direct"
			if direct {
				c := action(mcp.SetServerRoute, e)
				c.Direct = true
				e = check(c, true)
			}
			e = check(edit(e, "second", "probe-new"), direct)
			e = check(action(mcp.Pause, e), false)
			e = check(action(mcp.Resume, e), direct)
			e = check(action(mcp.Revoke, e), false)
			e = check(action(mcp.Assign, e), direct)
			check(remove(e), false)
			check(add("remaining", true), false)
			save(t, l, mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &route, Route: initial})
			if read(t, l).Entries[0].Hosts[personal.Claude].State != mcp.Managed {
				t.Fatal("断开后未恢复直连归属")
			}
		})
	}
}

func TestM06PartialRouteRetry(t *testing.T) {
	loc := isolated(t)
	l, _, route := routedLibrary(t, loc)
	c := add("demo", true)
	c.Draft.Input = definition.FormInput{Name: "demo", CommandLine: "probe"}
	c.Draft.Assigned[personal.Codex] = struct{}{}
	s := save(t, l, c)
	path := filepath.Join(loc.Home, ".codex", "config.toml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, path, string(raw)+"\n[mcp_servers.kitmesh]\ncommand = \"local\"\n")
	route.Connected = maps.Clone(c.Draft.Assigned)
	got, err := l.Save(mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &s.Route, Route: route})
	failure(t, err, mcp.NameConflict)
	for _, saved := range []mcp.Snapshot{got, read(t, l)} {
		if _, ok := saved.Route.Connected[personal.Claude]; !ok || len(saved.Route.Connected) != 1 || !saved.Route.On {
			t.Fatal(saved.Route)
		}
	}
	testkit.Write(t, path, string(raw))
	s = save(t, l, mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &got.Route, Route: route})
	receipt := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "projection", "codex", "receipt.json")
	if err := os.Rename(receipt, receipt+".held"); err != nil {
		t.Fatal(err)
	}
	change := action(mcp.SetServerRoute, s.Entries[0])
	change.Direct = true
	_, err = l.Save(change)
	failure(t, err, mcp.ReceiptFailed)
	b, err := os.ReadFile(filepath.Join(loc.Home, ".claude.json"))
	if err != nil || strings.Contains(string(b), "probe") || read(t, l).Entries[0].Server.Direct {
		t.Fatal("直连切换部分失败后未回退")
	}
	if err := os.Rename(receipt+".held", receipt); err != nil {
		t.Fatal(err)
	}
	save(t, l, change)
	for h := range route.Connected {
		if read(t, l).Entries[0].Hosts[h].State != mcp.Managed {
			t.Fatal(h)
		}
	}
}

func TestM06PartialDisconnect(t *testing.T) {
	loc := isolated(t)
	l, _, route := routedLibrary(t, loc)
	initial := read(t, l).Route
	route.Connected = map[personal.Host]struct{}{personal.Claude: {}, personal.Codex: {}}
	save(t, l, mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &initial, Route: route})
	c := add("mixed", true)
	c.Draft.Input = definition.FormInput{Name: "mixed", CommandLine: "probe"}
	c.Draft.Assigned[personal.Pi] = struct{}{}
	c.Draft.Assigned[personal.Codex] = struct{}{}
	s := save(t, l, c)
	if s.Entries[0].Hosts[personal.Pi].State != mcp.Managed {
		t.Fatal("未连接的 Pi 缺少直连")
	}
	receipt := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "projection", "codex", "receipt.json")
	if err := os.Rename(receipt, receipt+".held"); err != nil {
		t.Fatal(err)
	}
	_, err := l.Save(mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &route, Route: initial})
	failure(t, err, mcp.ReceiptFailed)
	s = read(t, l)
	if !s.Route.On || len(s.Route.Connected) != 1 || !maps.Equal(s.Route.Connected, map[personal.Host]struct{}{personal.Codex: {}}) || s.Entries[0].Hosts[personal.Claude].State != mcp.Managed {
		t.Fatal(s.Route)
	}
	if err := os.Rename(receipt+".held", receipt); err != nil {
		t.Fatal(err)
	}
	save(t, l, mcp.Change{Kind: mcp.SetRoute, BeforeRoute: &s.Route, Route: initial})
	if read(t, l).Entries[0].Hosts[personal.Codex].State != mcp.Managed {
		t.Fatal("重试后未恢复 Codex 直连")
	}
}
