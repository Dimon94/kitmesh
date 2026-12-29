package run_test

import (
	"context"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/panel"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
)

func TestPanelStartReload(t *testing.T) {
	l := new(library)
	p, r := panel.Open(l)
	if _, err := p.Reload(); err != nil {
		t.Fatal(err)
	}
	if err := r.Start(run.Selection{All: true}); err != run.ErrEmpty {
		t.Fatal(err)
	}
	a := entry("a", true, false)
	l.set(a)
	if err := r.Start(run.Selection{Targets: targets(a)}); err != nil {
		t.Fatal(err)
	}
	done(t, r)
	if l.reads != 3 || phases(r)["a"] != run.Failed {
		t.Fatal(l.reads, phases(r))
	}
}

func TestStartDuringRead(t *testing.T) {
	a := entry("a", true, false)
	for _, test := range []struct {
		name  string
		event func(*run.Run)
		want  error
	}{
		{"cancel", (*run.Run).Cancel, context.Canceled},
		{"remove", func(r *run.Run) { r.Sync(nil) }, run.ErrChanged},
		{"replace", func(r *run.Run) { r.Sync([]mcp.Entry{entry("a", false, false)}) }, run.ErrChanged},
	} {
		t.Run(test.name, func(t *testing.T) {
			entered, resume := make(chan struct{}), make(chan struct{})
			p := newPeers("a")
			p.gates["a"] <- outcome{}
			r := run.New(func() (mcp.Snapshot, error) {
				close(entered)
				<-resume
				return mcp.Snapshot{Entries: []mcp.Entry{a}}, nil
			}, p.Open, nil)
			result := make(chan error)
			go func() { result <- r.Start(run.Selection{Targets: targets(a)}) }()
			<-entered
			test.event(r)
			close(resume)
			err := <-result
			done(t, r)
			if err != test.want || p.total() != 0 || len(r.Rows()) != 0 {
				t.Fatal(err, p.total(), phases(r))
			}
		})
	}
}
