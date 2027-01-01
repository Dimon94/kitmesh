package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestPersonalReadbackRetainsConfirmedSaveWhenLaterRegistryStateIsUnknown(t *testing.T) {
	issue := p.Issue{Reason: "登记状态未知。"}
	r := p.Readback{RegistryUnknown: true, Entry: p.VerificationFailed, Issues: []p.Issue{issue}}
	got := mergePersonalReadback(p.Readback{ClaimSaved: true}, r)
	if !got.ClaimSaved || got.RegistryUnknown || got.Entry != p.VerificationFailed || !slices.Equal(got.Issues, r.Issues) {
		t.Fatalf("较晚登记变化覆盖了已保存的事实：%+v", got)
	}
}

func TestExposureReadbackDoesNotRepeatListedRegistryLoadFailure(t *testing.T) {
	path := "/synthetic/registry.json"
	err := &registry.LoadError{Path: path, Reason: registry.Unreadable, Err: &os.PathError{Op: "open", Path: path, Err: os.ErrPermission}}
	reason, raw := registry.ErrorDetails(err)
	issue := p.Issue{Path: path, Reason: reason, RawErr: raw}
	r := p.Readback{Issues: []p.Issue{issue}}
	listed := readbackError(r)
	report := &ExposureOutcomeReport{Err: listed, Outcomes: []ExposureTargetOutcome{{Readback: r, Err: listed}}}
	report.addUnlistedLoadFailure(err)
	if report.Err != listed || report.UnlistedErr != nil {
		t.Fatalf("逐项结果已列出的读取失败又出现在汇总：%v，%v", report.Err, report.UnlistedErr)
	}
}

func TestExitWithdrawalReportsEachFailureAtSameEntry(t *testing.T) {
	l := testkit.New(t)
	a := Open(l)
	entry := filepath.Join(l.Home, ".codex", "skills", "one")
	first, second := filepath.Join(entry, "SKILL.md"), filepath.Join(entry, "agents", "openai.yaml")
	const raw = "permission denied \t\n"
	report := &ExposureOutcomeReport{Exit: &ExitReport{
		Items: []ExitItem{
			{Kind: ExitEntry, Host: p.Codex, Status: ExitNotRun, Path: entry},
			{Kind: ExitEntry, Host: p.Pi, Status: ExitNotRun, Path: entry},
		},
	}}
	a.recordExitWithdrawal(report, p.Withdrawal{Failed: []p.Issue{
		{Path: first, Reason: "无法处理此位置。请恢复读取权限。", RawErr: raw},
		{Path: second, Reason: "个人规则已变化。请重新确认。"},
	}})
	want := []ExitItem{
		{Kind: ExitEntry, Host: p.Codex, Status: ExitFailed, Path: entry, FailedPath: first, Reason: "无法处理此位置。请恢复读取权限。", RawErr: raw},
		{Kind: ExitEntry, Host: p.Codex, Status: ExitFailed, Path: entry, FailedPath: second, Reason: "个人规则已变化。请重新确认。"},
	}
	for _, item := range slices.Clone(want) {
		item.Host = p.Pi
		want = append(want, item)
	}
	if !slices.Equal(report.Exit.Items, want) || report.Err == nil || !strings.Contains(report.Err.Error(), raw) || report.UnlistedErr != nil {
		t.Fatalf("两条已结构化失败应分别定位并保留原文：%+v %v", report.Exit.Items, report.Err)
	}
}

func TestExitWithdrawalReportsUnlistedFailureOnce(t *testing.T) {
	a := &App{}
	report := &ExposureOutcomeReport{Exit: &ExitReport{}}
	a.recordExitWithdrawal(report, p.Withdrawal{NotRun: []string{"/synthetic/entry"}})
	if report.UnlistedErr == nil || report.Err != report.UnlistedErr || len(report.Exit.Items) != 0 {
		t.Fatalf("无失败卡片的撤回错误应单独暴露：%+v", report)
	}
}

func TestExposureRegistryUnknownDistinguishesCommitCauses(t *testing.T) {
	a := Open(testkit.New(t))
	for _, tc := range []struct {
		reason  registry.Reason
		unknown bool
	}{
		{registry.WriteFailed, false}, {registry.DurabilityUnconfirmed, true}, {registry.ExternallyModified, true},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			err := &registry.CommitError{Reason: tc.reason, Err: &os.PathError{Op: "open", Path: "/synthetic", Err: errors.New("原因 \n")}}
			outcome := a.claimSaveFailure(p.Readback{}, err)
			report := &ExposureOutcomeReport{Exit: &ExitReport{Stage: ExitCommit, Items: []ExitItem{{Kind: ExitRegistry}}}}
			a.failExitRegistry(report, err)
			if outcome.RegistryUnknown != tc.unknown || outcome.ClaimSaved || report.Exit.RegistryUnknown != tc.unknown ||
				report.Exit.Items[0].FailedPath != "/synthetic" || report.UnlistedErr != nil || !errors.Is(report.Err, err) {
				t.Fatalf("登记失败状态不符：%+v %+v", outcome, report.Exit)
			}
		})
	}
}

func TestRecheckPersonalAndProjectLabels(t *testing.T) {
	l := testkit.New(t)
	a := Open(l)
	path := filepath.Join(l.Home, "codex", "pi", "direct")
	o := ExposureTargetOutcome{Host: p.Codex, Name: "lint", Level: p.Disabled, Target: p.InstallTarget{Path: path, Claim: p.Claim{Host: p.Codex, Level: p.Disabled}}}
	scan := Scan{Records: p.Records{Claims: []p.Claim{{Host: p.Codex, Level: p.Disabled}}}}
	if got := a.recheckOutcome(o, scan); !strings.Contains(got, "lint · Codex 入口已撤回且记录已停用") {
		t.Error(got)
	}
	o.Level = p.Direct
	o.Target.Claim.Level = p.Direct
	if got := a.recheckOutcome(o, scan); !strings.HasPrefix(got, "lint · Codex ") || !strings.Contains(got, path) {
		t.Error(got)
	}
	o.Workspace = p.CanonicalPath(l.Home)
	o.Dir = p.CanonicalPath(path)
	key := projection.ProjectTarget{SurfaceScope: p.SurfaceScope{Host: o.Host, Workspace: o.Workspace}, Dir: o.Dir}
	scan.projectUses = &readmodel.ProjectUses{key: {ProjectConfig: projection.ProjectConfig{Level: p.Direct}}}
	if got := a.recheckOutcome(o, scan); !strings.Contains(got, "Codex") || !strings.Contains(got, "无需重复执行") || strings.Count(got, "常驻自动") != 1 || strings.Contains(got, "direct") {
		t.Error(got)
	}
}
