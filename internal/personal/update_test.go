package personal_test

import (
	"context"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type updateWindow = p.UpdateApp[report]

var (
	_ func(updateWindow, p.UpdateSelection)                         = updateWindow.ReviewUpdates
	_ func(updateWindow, p.ReviewID)                                = updateWindow.ConfirmUpdates
	_ func(updateWindow, p.ReviewID)                                = updateWindow.CancelUpdates
	_ func(updateWindow) report                                     = updateWindow.Model
	_ func(updateWindow)                                            = updateWindow.TerminateInFlight
	_                                                               = audit.Plan(p.UpdatePlan{})
	_ func(context.Context, p.CheckoutPlan) (p.Facts, error)        = p.FastForward(nil)
	_ func(context.Context, p.CopyAssessment) (p.StagedTree, error) = p.StageCopy(nil)
	_ func(p.CopyPlan, p.StagedTree) registry.Change                = p.ReplaceCopy[registry.Change](nil)
	_ func(registry.Change) (p.Records, error)                      = (*registry.Registry)(nil).Commit
	_ func(p.UpdateEvent) error                                     = p.RecordUpdate(nil)
	_ func(context.Context, p.UpdateSelection) (p.Review, error)    = p.ReviewUpdates(nil)
	_ func(context.Context, p.ReviewID, func(p.Result)) error       = p.ApplyUpdates(nil)
	_ func(p.ReviewID) error                                        = p.CancelUpdates(nil)
	_ p.PreviewExposure                                             = (*projection.Projection)(nil).PreviewExposure
	_ p.Reconcile                                                   = (*projection.Projection)(nil).Reconcile
	_ p.InspectInstallation                                         = (*projection.Projection)(nil).InspectInstallation
)

func TestUpdateUnknown(t *testing.T) {
	var result p.Result
	var event p.UpdateEvent
	if result.Outcome == p.UpdateSuccess || event.Outcome == p.UpdateSuccess || event.Phase == p.UpdateTerminal {
		t.Fatal("未执行的更新没有成功事实或终态")
	}
}
