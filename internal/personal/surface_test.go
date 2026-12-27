package personal_test

import (
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

var (
	_ func(p.Host, p.IndexMode) p.IndexHealth                      = p.InspectIndex(nil)
	_ func(p.SurfaceScope, []p.SessionObservation)                 = p.ReviewSession(nil)
	_ func(p.SelectionSet, p.Catalog, p.Records) (p.Impact, error) = p.PreviewExposure(nil)
	_ func(p.Impact, p.Records) []p.Readback                       = p.Reconcile(nil)
	_ func(p.Impact, p.Records) []p.Readback                       = p.ApplyProject(nil)
	_ func(p.ExitScope) p.Withdrawal                               = p.Withdraw(nil)
	_ func([]p.Claim) registry.Change                              = p.SetExposure[registry.Change](nil)
	_ func([]p.ProjectClaim) registry.Change                       = p.SetProjectExposure[registry.Change](nil)
	_ func(p.Host, p.IndexMode) registry.Change                    = p.SetIndexMode[registry.Change](nil)
	_ func(p.ExitScope, p.Withdrawal) registry.Change              = p.FinishExit[registry.Change](nil)
)

func TestSurfaceValueContract(t *testing.T) {
	scope := p.SurfaceScope{Host: p.Pi, Workspace: "/project"}
	selection := p.SelectionSet{
		Scope: scope, Operation: p.ChangeExposure,
		Items: []p.ExposureSelection{
			{Entry: p.Entry{Workspace: scope.Workspace, Dir: "/project/alpha"}, Host: p.Pi},
			{Entry: p.Entry{Workspace: scope.Workspace, Dir: "/project/beta"}, Host: p.Pi, Level: p.Disabled},
		},
	}
	unselected, disabled := selection.Items[0], selection.Items[1]
	if unselected.Level != p.Unselected || disabled.Level != p.Disabled || unselected.Level == disabled.Level ||
		(p.SurfaceScope{Host: p.Pi}) == selection.Scope {
		t.Fatalf("选择必须区分个人、项目、未选与停用 %+v", selection)
	}

	zero := 0
	index := p.IndexHealth{
		Host: p.Pi, SelectedMode: p.IndexCLITop5, ActualMode: p.IndexCatalog,
		State: p.IndexUnavailable, RowCount: &zero,
		Issues: []p.Issue{{Path: "/index/search", Reason: "请核对实际索引模式"}},
	}
	if index.SelectedMode == index.ActualMode || index.RowCount == nil || *index.RowCount != 0 || index.OnDemandTokens != nil {
		t.Fatalf("应区分所选与实际模式、已知零与未知估算 %+v", index)
	}

	var skipped p.WithdrawalItem
	if skipped.State != p.WithdrawalNotExecuted || skipped.State == p.WithdrawalRemoved {
		t.Fatalf("未执行不能表示撤回成功 %+v", skipped)
	}

	usage := p.LoadSnapshot{
		Host: p.Pi, IndexTokens: p.EstimateTokens(17),
		Skills: []p.SkillUsage{{Name: "alpha", Level: p.Indexed, Tokens: p.EstimateTokens(9)}},
	}
	if usage.IndexTokens != 5 || usage.Skills[0].Tokens != 3 || p.EstimateTokens(0) != 0 || p.EstimateTokens(4) != 1 {
		t.Fatalf("索引与技能复用同一向上取整估算 %+v", usage)
	}
}
