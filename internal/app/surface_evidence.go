package app

import (
	"encoding/json/v2"
	"fmt"
	"os"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

var _ p.ReviewSession = (*App)(nil).ReviewSession

func (a *App) ReviewSession(scope p.SurfaceScope, observations []p.SessionObservation) {
	m := a.model.Peek()
	if m.SurfaceView == nil || m.SurfaceView.Location == nil || m.SurfaceView.Location.Scope != scope {
		return
	}
	a.publishSession(m, m.SurfaceView.Session.SessionRuntime, observations, nil)
}

func (a *App) SelectSessionRuntime(runtime readmodel.SessionRuntime) {
	m := a.model.Peek()
	if m.SurfaceView != nil && m.SurfaceView.Location != nil {
		a.publishSession(m, runtime, nil, nil)
	}
}

func (a *App) ReadSessionEvidence(path string) {
	m := a.model.Peek()
	if m.SurfaceView == nil || m.SurfaceView.Location == nil {
		return
	}
	data, err := os.ReadFile(path)
	var observations []p.SessionObservation
	if err == nil {
		err = json.Unmarshal(data, &observations, json.RejectUnknownMembers(true))
	}
	if err != nil {
		a.publishSession(m, m.SurfaceView.Session.SessionRuntime, nil,
			fmt.Errorf("无法读取证据索引 %s。请选择只含证据元数据的 JSON 文件。", path))
		return
	}
	a.ReviewSession(m.SurfaceView.Location.Scope, observations)
}

func (a *App) publishSession(m SkillReadModel, runtime readmodel.SessionRuntime, observations []p.SessionObservation, err error) {
	view := *m.SurfaceView
	report := m.Inventory.ReviewSession(*view.Location, runtime, observations, a.now())
	view.Session, view.EvidenceError = &report, err
	m.SurfaceView = &view
	a.model.Set(m)
}

func (a *App) ReadAntigravityRequest(path string) {
	m := a.model.Peek()
	if m.SurfaceView == nil {
		return
	}
	view := *m.SurfaceView
	scope := projection.RequestScope{
		SurfaceScope: p.SurfaceScope{Host: p.Antigravity}, RuntimeForm: projection.AntigravityNative,
	}
	if view.Location != nil {
		scope.SurfaceScope, scope.Mode = view.Location.Scope, view.Location.Mode
	} else {
		for _, host := range m.Inventory.Hosts {
			if host.Profile.Host == p.Antigravity {
				scope.Mode = host.ActualMode
			}
		}
	}
	evidence := a.projector().InspectAntigravityRequest(scope, path)
	view.Request = new(evidence.For(scope))
	m.SurfaceView = &view
	a.model.Set(m)
}
