package personal_test

import (
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type change struct{}
type report struct{}
type inventory struct{}

type history struct{}

func (history) Load() ([]p.LoadSnapshot, error) { return nil, nil }
func (history) Append([]p.LoadSnapshot) error   { return nil }

// TestExposureSignatures 从调用方编译 M06 的跨票签名。
func TestExposureSignatures(t *testing.T) {
	var (
		_ func(p.SelectionSet, p.Catalog, p.Records) (p.Impact, error)              = p.PreviewExposure(nil)
		_ func(p.Impact, p.Records) []p.Readback                                    = p.Reconcile(nil)
		_ func(p.Impact, p.Records) []p.Readback                                    = p.ApplyProject(nil)
		_ func(p.ExitScope) p.Withdrawal                                            = p.Withdraw(nil)
		_ func(p.Host, p.IndexMode) p.IndexHealth                                   = p.InspectIndex(nil)
		_ func(p.Profile, p.SurfaceScope) p.Support                                 = p.HostSupport(nil)
		_ func(p.Profile, p.Installation) []p.Reach                                 = p.HostReaders(nil)
		_ func(p.Host, string) string                                               = p.NativeCommand(nil)
		_ func([]p.Claim) change                                                    = p.SetExposure[change](nil)
		_ func([]p.ProjectClaim) change                                             = p.SetProjectExposure[change](nil)
		_ func(p.Host, p.IndexMode) change                                          = p.SetIndexMode[change](nil)
		_ func(p.ExitScope, p.Withdrawal) change                                    = p.FinishExit[change](nil)
		_ func(p.Catalog, p.SurfaceScope, inventory, []p.SessionObservation) report = p.Surface[inventory, report](nil)
		_ func(string, time.Time) []p.StartupRecord                                 = p.Startups(nil)
		_ func(string, string) int                                                  = p.StartupTokens(nil)
		_ func([]p.StartupRecord, []p.LoadSnapshot, time.Time) report               = p.MakeLoadReport[report](nil)
		_ p.LoadHistory                                                             = history{}
	)
	if (p.Impact{}).Skipped != nil {
		t.Fatal("Impact 零值不应带排除项")
	}
}

// TestExposureZeroValuesAreNotSuccess 核对未执行的结果不被当作成功或已知。
func TestExposureZeroValuesAreNotSuccess(t *testing.T) {
	var s p.SessionObservation
	if s.Verdict != p.Unknown {
		t.Fatalf("缺证据应为 Unknown %q", s.Verdict)
	}
	var h p.IndexHealth
	if h.Rows.Known || h.FirstTurn.Known || h.OnDemand.Known || h.Command != p.Unchecked || h.Selected != "" || h.Actual != "" {
		t.Fatalf("未读取的索引健康不应有结论 %+v", h)
	}
	var sel p.Selection
	if sel.Level != p.Unselected || p.Unselected == p.Disabled {
		t.Fatal("未选择与停用须可区分")
	}
	if p.StaticIndex == p.CLIIndex || string(p.StaticIndex) != "catalog" || string(p.CLIIndex) != "cliTop5" {
		t.Fatal("索引模式须对应登记字符串")
	}
	personal := p.SurfaceScope{Host: p.Codex}
	project := p.SurfaceScope{Workspace: "/work", Host: p.Codex}
	if personal == project {
		t.Fatal("个人与项目范围须可区分")
	}
	file := p.Location{Dir: "/a/demo", DirectoryID: "1", MarkdownID: "2"}
	dir := p.Location{Dir: "/a/demo", DirectoryID: "1", MarkdownID: "3"}
	if file == dir {
		t.Fatal("文件身份须参与定位")
	}
	if p.ReachReader == p.ReachCandidate {
		t.Fatal("读者与版本候选须可区分")
	}
}
