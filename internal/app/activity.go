package app

import (
	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

type Activity struct {
	audit.History
	Err               error
	Selected, Message string
	ConfirmClear      bool
}

func (h Activity) Detail() *audit.Item {
	for i := range h.Items {
		if h.Items[i].ID == h.Selected {
			return &h.Items[i]
		}
	}
	return nil
}

func (a *App) OpenHistory() {
	m := a.model.Peek()
	if m.Loading || m.Reader != nil || m.ConfirmReset {
		return
	}
	history, err := a.audit.History()
	h := &Activity{History: history, Err: err}
	if len(h.Items) > 0 {
		h.Selected = h.Items[0].ID
	}
	m.Activity = h
	a.model.Set(m)
}

func (a *App) SelectRecord(id string) {
	m := a.model.Peek()
	h := *m.Activity
	h.Selected, h.Message = id, ""
	m.Activity = &h
	a.model.Set(m)
}

func (a *App) CloseHistory() {
	m := a.model.Peek()
	m.Activity = nil
	a.model.Set(m)
}

func (a *App) RequestClear() {
	m := a.model.Peek()
	if m.Blocked != nil || m.Activity == nil || len(m.Activity.Items) == 0 {
		return
	}
	h := *m.Activity
	h.ConfirmClear = true
	m.Activity = &h
	a.model.Set(m)
}

// ClearHistory 只消费当前记录页的确认。写入失败后按盘面重读，保留错误。
func (a *App) ClearHistory(confirmed bool) {
	m := a.model.Peek()
	if m.Activity == nil || !m.Activity.ConfirmClear {
		return
	}
	h := *m.Activity
	h.ConfirmClear = false
	if confirmed {
		err := a.audit.ClearHistory()
		h = Activity{}
		if err != nil {
			h.History, h.Err = a.audit.History()
			h.Message = err.Error()
			if len(h.Items) > 0 {
				h.Selected = h.Items[0].ID
			}
		}
	}
	m.Activity = &h
	a.model.Set(m)
}

func (a *App) LocateSkill(recordID string) {
	m := a.model.Peek()
	if m.Activity == nil || m.Activity.ConfirmClear || m.Blocked != nil {
		return
	}
	h := *m.Activity
	item := h.Detail()
	if item == nil || item.ID != recordID || item.Target.Source == "" {
		return
	}
	var root p.CanonicalPath
	if item.Update != nil {
		root = item.Update.Checkout
	}
	m.Located, h.Message = readmodel.Locate(m.Catalog, item.Target, root)
	if m.Located == nil {
		m.Activity = &h
	} else {
		m.Activity = nil
	}
	a.model.Set(m)
}

func (a *App) CloseLocation() {
	m := a.model.Peek()
	m.Located = nil
	a.model.Set(m)
}
