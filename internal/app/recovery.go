package app

import (
	"errors"

	"github.com/Dimon94/kitmesh/internal/legacyresidue"
	"github.com/Dimon94/kitmesh/internal/registry"
)

type Residue struct {
	legacyresidue.Report
	Open          bool
	Failure       *legacyresidue.UninstallError
	registryReady func() bool
}

func (m SkillReadModel) CanReset() bool {
	var e *registry.LoadError
	return !m.Loading && len(m.PendingExposure) == 0 && m.Progress == nil && m.Activity == nil && m.ResetError == nil && errors.As(m.Blocked, &e) && e.Reason != registry.Unreadable
}

func (a *App) RequestReset() {
	m := a.model.Peek()
	if m.CanReset() {
		m.ConfirmReset = true
		a.model.Set(m)
	}
}

// ResetRegistry 只消费受限页本轮的披露。重读和取消均撤销确认，失败不进入扫描。
func (a *App) ResetRegistry(confirmed bool) {
	m := a.model.Peek()
	if !m.ConfirmReset {
		return
	}
	m.ConfirmReset = false
	if confirmed && m.CanReset() {
		m.Preserved, m.ResetError = a.registry.Reset(true)
		if m.ResetError == nil {
			a.model.Set(m)
			a.refresh(a.registry.Load, nil)
			return
		}
	}
	a.model.Set(m)
}

func (a *App) ToggleResidue() {
	m := a.model.Peek()
	if m.Loading || m.Blocked != nil || (m.Residue.Empty() && m.Residue.Failure == nil) {
		return
	}
	m.Residue.Open = !m.Residue.Open
	m.Residue.registryReady = a.registry.Ready
	a.model.Set(m)
}

func (a *App) RecheckResidue() {
	m := a.model.Peek()
	if !m.Residue.Open || m.Loading || m.Activity != nil {
		return
	}
	report := legacyresidue.Inspect(a.locations.Home)
	m.Residue.Report, m.Residue.Open, m.Residue.Failure = report, !report.Empty(), nil
	a.model.Set(m)
}

func (r Residue) NeedsReload() bool {
	return r.Open && !r.registryReady()
}

func (m SkillReadModel) CanUninstall() bool {
	return m.Residue.Open && len(m.Residue.VerifiedPiArtifacts) > 0 &&
		!m.Loading && len(m.PendingExposure) == 0 && m.Blocked == nil && m.Progress == nil && m.Reader == nil && m.Activity == nil &&
		!m.Residue.NeedsReload()
}

// UninstallLegacyPi 原样交回展开时披露的文件身份，不接受路径或从历史恢复范围。
func (a *App) UninstallLegacyPi() {
	m := a.model.Peek()
	if !m.CanUninstall() {
		a.model.Set(m)
		return
	}
	report, err := legacyresidue.UninstallLegacyPi(a.locations.Home, m.Residue.VerifiedPiArtifacts)
	m.Residue.Report, m.Residue.Open, m.Residue.Failure = report, !report.Empty() || err != nil, nil
	errors.As(err, &m.Residue.Failure)
	a.model.Set(m)
}
