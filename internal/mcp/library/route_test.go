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
