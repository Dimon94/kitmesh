package audit

import (
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Dimon94/kitmesh/internal/personal"
)

// History 仅用于呈现当时记录。定位须在当前目录重新核对身份和检出，历史不授予执行权限。
type History struct {
	Items []Item
}

type Item struct {
	ID              string
	RecordedAt      time.Time
	Action, Outcome string
	Path            personal.CanonicalPath
	Target          personal.SkillID
	Scope           *CheckRunScope
	Takeover        *TakeoverSummary
	Update          *Update
}

type CheckRunScope struct {
	Checkable, Succeeded, Failed, Skipped int
}

type TakeoverSummary struct {
	ToolName          string
	Succeeded, Failed int
	BackupPath        string
	IsUndo            bool
}

// History 按追加逆序返回。终态占自己的位置，单独留下的开始表示结果未知（已中断）。
func (a *Audit) History() (History, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	_, entries, err := a.read()
	if err != nil {
		return History{}, a.quarantine(err)
	}
	// 终态优先，即使同一次运行的开始更晚落盘。
	byRun := make(map[string]string)
	for _, item := range entries {
		if u := item.Update; u != nil && (item.Outcome != "interrupted-unknown" || byRun[u.RunID] == "") {
			byRun[u.RunID] = item.ID
		}
	}
	var history History
	for i := len(entries) - 1; i >= 0; i-- {
		item := entries[i]
		if u := item.Update; u == nil || byRun[u.RunID] == item.ID {
			history.Items = append(history.Items, item)
		}
	}
	return history, nil
}

// ClearHistory 由 App 在确认后调用。持锁沿用历史读取边界，核对成功后原子写入空集合。
func (a *Audit) ClearHistory() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, _, err := a.read(); err != nil {
		return fmt.Errorf("未能确认清空操作记录，请检查原文件 %s 后重新打开：%w", a.path, err)
	}
	if err := a.replace(document{Version: 1}); err != nil {
		return fmt.Errorf("未能确认清空操作记录，请检查 %s 的空间和写入权限后重新打开：%w", a.path, err)
	}
	return nil
}

func (a *Audit) quarantine(cause error) error {
	info, err := os.Lstat(a.path)
	if err == nil && info.Mode().IsRegular() {
		dest := filepath.Join(filepath.Dir(a.path), "audit-history.corrupt-"+rand.Text()+".json")
		if err = os.Rename(a.path, dest); err == nil {
			return fmt.Errorf("历史不可用，请检查已隔离的原文件 %s：%w", dest, cause)
		}
	}
	return fmt.Errorf("历史不可用，请检查原文件 %s 和目录权限：%w", a.path, errors.Join(cause, err))
}

var invalidHistory = errors.New("历史文件格式不受支持或记录损坏")

// 追加保留原始字段，读取只交付通过 v1 校验的摘要。解析错误可能包含原文，不带入诊断。
func (a *Audit) read() (document, []Item, error) {
	data, err := os.ReadFile(a.path)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(a.path); errors.Is(statErr, os.ErrNotExist) {
			return document{Version: 1}, nil, nil
		}
	}
	if err != nil {
		return document{}, nil, err
	}
	var doc document
	if json.Unmarshal(data, &doc) != nil || doc.Version != 1 || doc.Records == nil {
		return document{}, nil, invalidHistory
	}
	ids := make(map[string]bool)
	entries := make([]Item, 0, len(doc.Records))
	for _, raw := range doc.Records {
		var r storedRecord
		r.Action = "source-mapping"
		if json.Unmarshal(raw, &r) != nil || r.ID == "" || ids[r.ID] || r.RecordedAt.IsZero() {
			return document{}, nil, invalidHistory
		}
		ids[r.ID] = true
		item, ok := r.item()
		if !ok {
			return document{}, nil, invalidHistory
		}
		entries = append(entries, item)
	}
	return doc, entries, nil
}

type storedRecord struct {
	record
	RunID        string        `json:"updateRunID"`
	Phase        string        `json:"updateRunPhase"`
	UpdateTarget *updateTarget `json:"updateRunTarget"`
	Plan         *updatePlan   `json:"updateRunPlan"`
	Failure      string        `json:"updateFailureReason"`
	Takeover     *struct {
		ToolName   string `json:"toolName"`
		Succeeded  *int   `json:"succeededCount"`
		Failed     *int   `json:"failedCount"`
		BackupPath string `json:"backupPath"`
		IsUndo     *bool  `json:"isUndo"`
	} `json:"takeoverSummary"`
}

func (r storedRecord) item() (Item, bool) {
	it := Item{ID: r.ID, RecordedAt: r.RecordedAt, Action: r.Action, Outcome: r.Outcome}
	if r.Action != "source-mapping" && (r.Path != "" || r.Target != nil) ||
		r.Action != "check-run" && r.Scope != nil ||
		r.Action != "one-click-takeover" && r.Takeover != nil ||
		r.Action != "update-run" && (r.RunID != "" || r.Phase != "" || r.UpdateTarget != nil || r.Plan != nil || r.Failure != "") {
		return Item{}, false
	}
	switch r.Action {
	case "source-mapping":
		if r.Target == nil || !absolute(string(r.Path)) || r.Outcome != "created" && r.Outcome != "deleted" {
			return Item{}, false
		}
		it.Path = r.Path
		var ok bool
		it.Target, ok = r.Target.id()
		return it, ok
	case "check-run":
		s := r.Scope
		if s == nil || s.Checkable == nil || s.Succeeded == nil || s.Failed == nil || s.Skipped == nil {
			return Item{}, false
		}
		c := CheckRunScope{*s.Checkable, *s.Succeeded, *s.Failed, *s.Skipped}
		if c.Checkable < 0 || c.Succeeded < 0 || c.Failed < 0 || c.Skipped < 0 || c.Checkable != c.Succeeded+c.Failed {
			return Item{}, false
		}
		it.Scope = &c
		return it, r.Outcome == "complete" && c.Failed == 0 ||
			r.Outcome == "partial" && c.Succeeded > 0 && c.Failed > 0 ||
			r.Outcome == "failed" && c.Succeeded == 0 && c.Failed > 0
	case "one-click-takeover":
		s := r.Takeover
		if s == nil || strings.TrimSpace(s.ToolName) == "" || s.Succeeded == nil || *s.Succeeded < 0 || s.Failed == nil || *s.Failed < 0 || s.IsUndo == nil || !absolute(s.BackupPath) {
			return Item{}, false
		}
		it.Takeover = &TakeoverSummary{s.ToolName, *s.Succeeded, *s.Failed, s.BackupPath, *s.IsUndo}
		return it, r.Outcome == "complete" || r.Outcome == "partial" || r.Outcome == "failed" || r.Outcome == "success"
	case "update-run":
		return r.updateItem(it)
	}
	return Item{}, false
}
