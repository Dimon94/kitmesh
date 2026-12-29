package app

import (
	"errors"
	"fmt"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

// PreviewExposure 只预览已接管的个人原件。确认时只提交本次预览通过的目标。
func (a *App) PreviewExposure(items []p.Selection) (p.Impact, error) {
	m := a.model.Peek()
	return a.projector().PreviewExposure(p.SelectionSet{Operation: p.PersonalLevel, Items: items}, m.Catalog, m.Records)
}

func (a *App) ConfirmExposure(impact p.Impact) error {
	m := a.model.Peek()
	if m.Loading || m.Blocked != nil || m.Progress != nil || a.exiting {
		return errors.New("当前无法更改档位。请等待扫描或检查结束后重试。")
	}
	claims := make([]p.Claim, len(impact.Targets))
	for i, t := range impact.Targets {
		claims[i] = t.Claim
	}
	records, err := a.registry.Commit(registry.SetExposure(claims))
	if err != nil {
		return err
	}
	results := a.projector().Reconcile(impact, records)
	a.Rescan()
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
