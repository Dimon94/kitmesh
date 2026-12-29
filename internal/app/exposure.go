package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

// ExposureReview 按技能保留预览时的旧主张，供撤回时核对。
type ExposureReview struct {
	p.Impact
	Origin  string
	version uint64
	exits   []p.ExitScope
}

// PreviewExposure 只预览已接管的个人原件。确认时只提交本次预览通过的目标。
func (a *App) PreviewExposure(items []p.Selection) (ExposureReview, error) {
	m := a.model.Peek()
	impact, err := a.projector().PreviewExposure(p.SelectionSet{Operation: p.PersonalLevel, Items: items}, m.Catalog, m.Records)
	review := ExposureReview{Impact: impact}
	for _, target := range impact.Targets {
		c := target.Claim
		if c.Level != p.Disabled {
			continue
		}
		i := slices.IndexFunc(review.exits, func(s p.ExitScope) bool { return s.ID == c.ID })
		if i < 0 {
			i = len(review.exits)
			review.exits = append(review.exits, p.ExitScope{Scope: impact.Scope, ID: c.ID})
		}
		exit := &review.exits[i]
		for _, old := range m.Records.Claims {
			if old.ID == c.ID && old.Host == c.Host {
				exit.Claims = append(exit.Claims, old)
				exit.Targets = append(exit.Targets, target)
				break
			}
		}
	}
	return review, err
}

type ExposureResult struct {
	Origin string
	Err    error
}

func (a *App) ConfirmExposure(review ExposureReview) error {
	m := a.model.Peek()
	if m.Loading || m.Blocked != nil || a.inFlight != nil || m.Progress != nil || a.exiting {
		return errors.New("当前无法更改档位。请等待扫描或检查结束后重试。")
	}
	for _, pending := range m.PendingExposure {
		for _, target := range pending.Targets {
			if slices.ContainsFunc(review.Targets, func(t p.InstallTarget) bool { return t.Claim.ID == target.Claim.ID }) {
				return nil
			}
		}
	}
	previous := a.exposureTail
	done := make(chan struct{})
	a.exposureTail = done
	a.exposureVersion++
	review.version = a.exposureVersion
	m.PendingExposure = append(slices.Clone(m.PendingExposure), &review)
	a.model.Set(m)
	// 上一轮投递后才开始下一轮。退出时可直接等队尾，不依赖主线程继续处理消息。
	run := func() error {
		defer close(done)
		if previous != nil {
			<-previous
		}
		err := a.writeExposure(review)
		ctx := context.Background()
		scan := a.scan(ctx, a.registry.Load)
		view := a.inspect(ctx, scan)
		err = errors.Join(err, scan.Blocked)
		publish := func() {
			if a.exiting {
				return
			}
			current := a.model.Peek()
			current.PendingExposure = slices.DeleteFunc(slices.Clone(current.PendingExposure), func(v *ExposureReview) bool { return v == &review })
			if review.version > a.publishedExposure {
				a.publishedExposure = review.version
				current.Scan, current.CheckView = scan, view
			}
			current.Exposure = &ExposureResult{Origin: review.Origin, Err: err}
			a.publish(current)
			a.checkOnOpen()
		}
		if a.post == nil {
			publish()
		} else {
			a.post(publish)
		}
		return err
	}
	if a.post == nil {
		return run()
	}
	go run()
	return nil
}

func (a *App) applyExposure(review ExposureReview) error {
	// 一次菜单操作只选一个档位。停用先撤回入口，核实后才写登记。
	if len(review.exits) > 0 {
		projector := a.projector()
		for _, exit := range review.exits {
			if _, err := a.registry.Commit(registry.FinishExit(exit, projector.Withdraw(exit))); err != nil {
				return err
			}
		}
		return nil
	}
	impact := review.Impact
	claims := make([]p.Claim, len(impact.Targets))
	for i, t := range impact.Targets {
		claims[i] = t.Claim
	}
	records, err := a.registry.Commit(registry.SetExposure(claims))
	if err != nil {
		return err
	}
	results := a.projector().Reconcile(impact, records)
	var failures []error
	for _, r := range results {
		for _, issue := range r.Issues {
			failures = append(failures, fmt.Errorf("%s　%s", issue.Path, issue.Reason))
		}
		if len(r.Issues) == 0 && !Installed(r) {
			failures = append(failures, fmt.Errorf("%s 未能核实宿主入口。请重新扫描。", r.Target.Path))
		}
	}
	return errors.Join(failures...)
}
