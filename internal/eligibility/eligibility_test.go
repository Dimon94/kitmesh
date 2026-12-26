package eligibility_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/eligibility"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func behind(c p.Checkout, head, tip string) (p.Facts, p.Observation) {
	origin := string(c.Source)
	common := string(c.Root) + "/.git"
	f := p.Facts{
		Identity: p.Digest{CheckoutRoot: c.Root, CommonDirID: common, NormalizedRemoteURL: origin, Branch: "main", UpstreamRef: "origin/main"},
		Head:     head, TrackingSHA: tip, Upstream: p.GitUpstream{RemoteName: "origin", NormalizedRemoteURL: origin},
		Position: &p.Position{Behind: 1},
	}
	last := p.Observation{
		CheckoutRoot: c.Root, CommonDirID: common, NormalizedRemoteURL: origin, Branch: "main", UpstreamRef: "origin/main",
		CompletedAt: time.Unix(1700000000, 0), Succeeded: true, RemoteTipSHA: tip,
	}
	return f, last
}

func TestS5S10CheckoutPrecedence(t *testing.T) {
	c := p.Checkout{Source: "example.invalid/team/repo", Root: "/one"}
	catalog := p.Catalog{Checkouts: []p.Checkout{c}, Skills: []p.Skill{{ID: p.SkillID{Source: c.Source}, Checkouts: []p.Checkout{c}}}}
	for _, tc := range []struct {
		want   p.CheckoutState
		change func(*p.Facts)
		action string
	}{
		{p.InspectionFailed, func(f *p.Facts) { f.InspectionError = errors.New("无法读取仓库"); f.Identity = p.Digest{} }, "扫描"},
		{p.NoRemote, func(f *p.Facts) { f.Identity.NormalizedRemoteURL = ""; f.Identity.Branch = "" }, "origin"},
		{p.Detached, func(f *p.Facts) { f.Identity.Branch = ""; f.Identity.UpstreamRef = "" }, "分支"},
		{p.NoUpstream, func(f *p.Facts) { f.Identity.UpstreamRef = ""; f.Upstream = p.GitUpstream{} }, "上游"},
		{p.UpstreamMismatch, func(f *p.Facts) {
			f.Upstream.NormalizedRemoteURL = "example.invalid/fork/repo"
			f.SiblingConflict = true
		}, "上游"},
		{p.SiblingConflict, func(f *p.Facts) { f.SiblingConflict = true; f.Position = nil }, "分支"},
		{p.CheckUnknown, func(f *p.Facts) { f.Position = nil; f.Dirty = true }, "检查"},
		{p.Dirty, func(f *p.Facts) { f.Dirty = true; f.Position.Ahead = 1 }, "改动"},
		{p.Diverged, func(f *p.Facts) { f.Position.Ahead = 1 }, "分叉"},
		{p.AheadOnly, func(f *p.Facts) { f.Position = &p.Position{Ahead: 1} }, "提交"},
		{p.UpdateAvailable, func(f *p.Facts) {}, "更新"},
		{p.UpToDate, func(f *p.Facts) { f.Position.Behind = 0; f.Head = f.TrackingSHA }, "无需"},
	} {
		t.Run(string(tc.want), func(t *testing.T) {
			f, last := behind(c, "head", "tip")
			tc.change(&f)
			got := eligibility.Evaluate(c, f, &last)
			if got.State != tc.want || got.Name == "" || got.Reason == "" || !strings.Contains(got.Recovery, tc.action) || !reflect.DeepEqual(got.Facts, f) {
				t.Fatalf("主状态、处理方向或保留事实错误：%+v", got)
			}
			t.Log(got.Name, got.Reason, got.Recovery)
			candidates := eligibility.Candidates(p.Complete, catalog, map[p.CanonicalPath]p.Assessment{c.Root: got})
			if (len(candidates) > 0) != (tc.want == p.UpdateAvailable) {
				t.Fatalf("状态 %s 的候选错误：%+v", tc.want, candidates)
			}
		})
	}
}

func TestS9ObservationFollowsCurrentFacts(t *testing.T) {
	c := p.Checkout{Source: "example.invalid/team/repo", Root: "/one"}
	f, last := behind(c, "head", "tip")
	saved := last
	for _, tc := range []struct {
		name   string
		change func(*p.Facts)
	}{
		{"检出路径", func(f *p.Facts) { f.Identity.CheckoutRoot = "/other" }},
		{"公共目录", func(f *p.Facts) { f.Identity.CommonDirID = "other" }},
		{"远程", func(f *p.Facts) { f.Identity.NormalizedRemoteURL = "example.invalid/other" }},
		{"分支", func(f *p.Facts) { f.Identity.Branch = "next" }},
		{"上游", func(f *p.Facts) { f.Identity.UpstreamRef = "origin/next" }},
		{"跟踪提交", func(f *p.Facts) { f.TrackingSHA = "moved" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := f
			tc.change(&changed)
			if got := eligibility.Evaluate(c, changed, &last); got.State != p.CheckUnknown || got.Last != nil {
				t.Fatalf("沿用了旧成功：%+v", got)
			}
			if got := eligibility.Evaluate(c, f, &last); got.State != p.UpdateAvailable || got.Last == nil || *got.Last != saved || last != saved {
				t.Fatalf("事实恢复后未沿用原观察：%+v", got)
			}
		})
	}
	f.Dirty = true
	if got := eligibility.Evaluate(c, f, nil); got.State != p.CheckUnknown {
		t.Fatalf("缺失观察应优先于脏状态：%+v", got)
	}
	if got := eligibility.Evaluate(c, f, &last); got.State != p.Dirty || got.Last == nil || *got.Last != saved {
		t.Fatalf("脏且落后应保留观察并阻断更新：%+v", got)
	}
	f.Dirty, f.Head, f.Position = false, "tip", &p.Position{}
	if got := eligibility.Evaluate(c, f, &last); got.State != p.UpToDate || got.Last == nil || *got.Last != saved {
		t.Fatalf("HEAD 追平后应重算并保留观察：%+v", got)
	}
}

func TestS2S6S10CandidatesByPhysicalRoot(t *testing.T) {
	repos := testkit.NewCheckouts(t)
	scan := discovery.Scan(discovery.Roots(repos.Home), nil)
	catalog := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
	first, second := repos.First, repos.Second
	shared := p.SkillID{Source: first.Source}
	extra := p.SkillID{Source: first.Source, RelativeDir: "extra"}
	firstOnly := p.Skill{ID: extra, Checkouts: []p.Checkout{first}}
	catalog.Skills = append([]p.Skill{firstOnly}, catalog.Skills...)
	catalog.Skills = append(catalog.Skills, firstOnly)
	byRoot := make(map[p.CanonicalPath]p.Assessment)
	check := func(c p.Checkout, remote string, skills ...p.SkillID) p.Candidate {
		t.Helper()
		head := strings.TrimSpace(testkit.Git(t, string(c.Root), "rev-parse", "HEAD"))
		tip := strings.TrimSpace(testkit.Git(t, remote, "rev-parse", "HEAD"))
		f, last := behind(c, head, tip)
		target := p.Target{Checkout: c, Identity: f.Identity, Upstream: f.Upstream}
		if err := testkit.NewTransport(remote).Fetch(t.Context(), target); err != nil {
			t.Fatal(err)
		}
		f.TrackingSHA = strings.TrimSpace(testkit.Git(t, string(c.Root), "rev-parse", "origin/main"))
		byRoot[c.Root] = eligibility.Evaluate(c, f, &last)
		return p.Candidate{Target: target, Skills: skills, Head: head, Tip: tip}
	}
	a := check(first, string(second.Root), extra, shared)
	b := check(second, repos.Remote, shared)
	for _, outcome := range []p.ScanOutcome{p.Partial, p.Failed} {
		if got := eligibility.Candidates(outcome, catalog, byRoot); len(got) != 0 {
			t.Fatalf("扫描 %s 不应有候选：%+v", outcome, got)
		}
	}
	want := func(candidates ...p.Candidate) {
		t.Helper()
		got := eligibility.Candidates(scan.Outcome, catalog, byRoot)
		if !reflect.DeepEqual(got, candidates) {
			t.Fatalf("候选为 %+v，预期 %+v", got, candidates)
		}
		t.Logf("逐根候选 %+v", got)
	}
	want(a, b)
	f, last := byRoot[first.Root].Facts, *byRoot[first.Root].Last
	failure := last
	failure.Succeeded, failure.RemoteTipSHA = false, ""
	failure.CompletedAt = last.CompletedAt.Add(time.Hour)
	byRoot[first.Root] = eligibility.Evaluate(first, f, &failure)
	if got := byRoot[first.Root]; got.State != p.CheckUnknown || got.Last == nil || *got.Last != failure || !strings.Contains(got.Recovery, "重新检查") {
		t.Fatalf("新失败应替代旧成功：%+v", got)
	}
	want(b)
	f.Dirty = true
	if got := eligibility.Evaluate(first, f, &failure); got.State != p.CheckUnknown {
		t.Fatalf("检查失败应优先于脏状态：%+v", got)
	}
	last.CompletedAt = failure.CompletedAt.Add(time.Hour)
	byRoot[first.Root] = eligibility.Evaluate(first, f, &last)
	want(b)
	f.Dirty = false
	byRoot[first.Root] = eligibility.Evaluate(first, f, &last)
	want(a, b)
	catalog.Skills = nil
	catalog.Unattributed = []p.Row{{Dir: first.Root}}
	catalog.Mappings = map[p.CanonicalPath]p.MappingResult{second.Root: {Target: shared, State: p.Invalid}}
	if got := eligibility.Candidates(p.Complete, catalog, byRoot); len(got) != 0 {
		t.Fatalf("无归因安装和失效映射不能产生候选：%+v", got)
	}
}
