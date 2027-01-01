package personal_test

import (
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type magpieWindow = p.MagpieApp[app.PreviewID, app.SkillReadModel]
type takeover = p.MagpieTakeover

func TestMagpieSignatures(t *testing.T) {
	var (
		_ func(magpieWindow, p.MagpieSelection)                             = magpieWindow.PreviewMagpie
		_ func(magpieWindow, app.PreviewID)                                 = magpieWindow.ConfirmMagpie
		_ func(magpieWindow)                                                = magpieWindow.CancelPreview
		_ func(magpieWindow, p.BatchID)                                     = magpieWindow.ResumeMagpie
		_ func(magpieWindow, p.BatchID)                                     = magpieWindow.UndoMagpie
		_ func(magpieWindow, p.GroupID, p.CanonicalPath)                    = magpieWindow.SelectMagpieSource
		_ func(magpieWindow) app.SkillReadModel                             = magpieWindow.Model
		_ func(takeover, p.MagpieSelection) (p.MagpieScope, error)          = takeover.Preview
		_ func(takeover, p.MagpieScope) (p.Batch, error)                    = takeover.Start
		_ func(takeover) (p.Batch, error)                                   = takeover.Current
		_ func(takeover, p.BatchID) (p.Batch, error)                        = takeover.Resume
		_ func(takeover, p.BatchID) (p.Batch, error)                        = takeover.Undo
		_ func(takeover, p.GroupID, p.CanonicalPath) (p.Batch, error)       = takeover.SelectSource
		_ func(p.MagpieCLI, string, []string) error                         = p.MagpieCLI.SetAgents
		_ func(p.MagpieCLI, string) error                                   = p.MagpieCLI.Remove
		_ func(p.MagpieCLI, string) error                                   = p.MagpieCLI.TakeOver
		_ func(p.SkillID, p.Registration, []p.MagpieOption) registry.Change = p.SelectMagpieSource[registry.Change](nil)
		_ func(p.TakeoverSummary, p.Outcome) error                          = p.RecordOneClickTakeover[p.Outcome](nil)
		_ p.Available                                                       = hostprofile.Available
		_ p.HostReaders                                                     = hostprofile.Readers
		_ p.HostSupport                                                     = hostprofile.Support
		_ p.RegisterOriginals[registry.Change]                              = registry.RegisterOriginals
		_ p.FinishExit[registry.Change]                                     = registry.FinishExit
		_ p.Reconcile                                                       = (*projection.Projection)(nil).Reconcile
		_ p.InspectInstallation                                             = (*projection.Projection)(nil).InspectInstallation
		_ p.Withdraw                                                        = (*projection.Projection)(nil).Withdraw
	)
	var b p.Batch
	var row p.Distribution
	if b.Status == p.BatchCompleted || b.Status == p.BatchUndone || row.Phase == p.PhaseCompleted || row.Phase == p.PhaseUndone {
		t.Fatal("空批次和未执行项不能视为已完成或已撤销")
	}
}
