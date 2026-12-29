package app_test

import (
	"errors"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
)

var (
	_ func(*app.App, *run.Run) error = (*app.App).HoldMCP
	_ func(*app.App)                 = (*app.App).LeaveMCP
	_ func(*app.App) error           = (*app.App).WaitMCP
)

func TestM05AppRefusesUnimplemented(t *testing.T) {
	a := new(app.App)
	if err := a.HoldMCP(new(run.Run)); !errors.Is(err, run.ErrNotImplemented) {
		t.Fatalf("HoldMCP() = %v", err)
	}
	if err := a.WaitMCP(); !errors.Is(err, run.ErrNotImplemented) {
		t.Fatalf("WaitMCP() = %v，拒绝桩不能报告已释放", err)
	}
	defer func() {
		if !errors.Is(recover().(error), run.ErrNotImplemented) {
			t.Fatal("LeaveMCP 应明确失败")
		}
	}()
	a.LeaveMCP()
}
