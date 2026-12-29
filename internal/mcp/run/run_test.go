package run_test

import (
	"errors"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ func(*run.Run, run.Selection) error = (*run.Run).Start
	_ func(*run.Run)                      = (*run.Run).Cancel
	_ func(*run.Run, string) error        = (*run.Run).CheckRelease
	_ func(*run.Run) <-chan struct{}      = (*run.Run).Done
	_ func(*run.Run) []run.Row            = (*run.Run).Rows
)

func TestM05RunRefusesUnimplemented(t *testing.T) {
	paused := run.Target{Version: 3, Server: mcp.LocalServer{
		ID:          "synthetic-local",
		Definition:  definition.Definition{Name: "synthetic-local", Link: definition.Stdio{Command: "./synthetic-echo"}},
		Assignments: map[mcp.AgentHost]struct{}{personal.Pi: {}},
	}}
	libraryOnly := run.Target{Version: 1, Server: mcp.LocalServer{
		ID:          "synthetic-remote",
		Definition:  definition.Definition{Name: "synthetic-remote", Link: definition.HTTP{URL: "http://127.0.0.1:0/mcp"}},
		Enabled:     true,
		Assignments: map[mcp.AgentHost]struct{}{},
	}}
	single := run.Selection{Targets: []run.Target{paused}}
	all := run.Selection{All: true, Targets: []run.Target{paused, libraryOnly}}
	row := run.Row{Target: paused, Phase: run.Blocked,
		Problem: &transport.Failure{Stage: transport.StageInitialize, Category: transport.ProtocolError},
		Cleanup: &transport.Cleanup{Resources: []string{transport.ResourceProcessTree}}}
	if row.Problem == nil || row.Cleanup.Check() == nil {
		t.Fatal("受阻行应同时保留失败与未释放凭据")
	}

	var r run.Run
	for _, shown := range []run.Selection{single, all} {
		if err := r.Start(shown); !errors.Is(err, run.ErrNotImplemented) {
			t.Fatalf("Start() = %v", err)
		}
	}
	if err := r.CheckRelease(paused.Server.ID); !errors.Is(err, run.ErrNotImplemented) {
		t.Fatalf("CheckRelease() = %v", err)
	}
	for _, row := range r.Rows() {
		if row.Phase == run.Passed {
			t.Fatal("拒绝桩不能给出通过")
		}
	}
	select {
	case <-r.Done():
		t.Fatal("拒绝桩不能报告已释放")
	default:
	}
	defer func() {
		if !errors.Is(recover().(error), run.ErrNotImplemented) {
			t.Fatal("Cancel 应明确失败")
		}
	}()
	r.Cancel()
}
