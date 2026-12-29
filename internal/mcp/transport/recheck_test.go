package transport_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

func TestRecheckPhase(t *testing.T) {
	e := mcp.Entry{Server: mcp.LocalServer{ID: "x"}, Version: 1}
	released := make(chan struct{})
	c := &transport.Cleanup{Released: released, Resources: []string{transport.ResourceProcessTree}}
	read := func() (mcp.Snapshot, error) { return mcp.Snapshot{Entries: []mcp.Entry{e}}, nil }
	open := func(context.Context, definition.Definition, func(string) (string, bool)) (transport.Session, error) {
		return nil, errors.Join(&transport.Failure{Category: transport.ProtocolError}, c)
	}
	r := run.New(read, open, nil)
	checked := false
	transport.WithCheck(c, func() {
		checked = true
		if row := r.Rows()[0]; row.Phase != run.Cleaning || row.Cleanup != nil {
			t.Errorf("重查期间 %v", row.Phase)
		}
	})
	if err := r.Start(run.Selection{Targets: []run.Target{{Server: e.Server, Version: e.Version}}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for r.Rows()[0].Phase != run.Blocked && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	err := r.CheckRelease("x")
	row := r.Rows()[0]
	close(released)
	if !checked || err != c || row.Phase != run.Blocked || row.Cleanup != c {
		t.Fatal(err, row.Phase)
	}
	select {
	case <-r.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("自然释放未完成")
	}
	if r.Rows()[0].Phase != run.Failed {
		t.Fatal(r.Rows())
	}
}
