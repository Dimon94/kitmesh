package audit

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Dimon94/kitmesh/internal/personal"
)

type TakeoverOutcome string

const (
	TakeoverComplete TakeoverOutcome = "complete"
	TakeoverPartial  TakeoverOutcome = "partial"
	TakeoverFailed   TakeoverOutcome = "failed"
	TakeoverSuccess  TakeoverOutcome = "success"
)

var _ personal.RecordOneClickTakeover[TakeoverOutcome] = (*Audit)(nil).RecordOneClickTakeover

// RecordOneClickTakeover 只追加已核实的接管或撤销摘要。历史写入失败只返回独立错误，不改变业务结果。
func (a *Audit) RecordOneClickTakeover(summary personal.TakeoverSummary, outcome TakeoverOutcome) error {
	if !validTakeoverRecord(summary, outcome) {
		return errors.New("操作记录只接受已核实的接管或撤销结果")
	}
	err := a.append(record{
		Action:  "one-click-takeover",
		Outcome: string(outcome),
		Takeover: &takeoverSummary{
			ToolName:   summary.ToolName,
			Succeeded:  new(summary.SucceededCount),
			Failed:     new(summary.FailedCount),
			BackupPath: summary.BackupPath,
			IsUndo:     new(summary.IsUndo),
		},
	})
	if err != nil {
		if summary.IsUndo {
			return fmt.Errorf("撤销操作记录未保存，请检查 %s 的内容和写入权限：%w", a.path, err)
		}
		return fmt.Errorf("接管操作记录未保存，请检查 %s 的内容和写入权限：%w", a.path, err)
	}
	return nil
}

func validTakeoverRecord(summary personal.TakeoverSummary, outcome TakeoverOutcome) bool {
	if strings.TrimSpace(summary.ToolName) == "" ||
		summary.SucceededCount < 0 || summary.FailedCount < 0 ||
		!absolute(summary.BackupPath) {
		return false
	}
	if summary.IsUndo {
		return outcome == TakeoverSuccess
	}
	switch outcome {
	case TakeoverComplete:
		return summary.FailedCount == 0
	case TakeoverPartial:
		return summary.SucceededCount > 0 && summary.FailedCount > 0
	case TakeoverFailed:
		return summary.SucceededCount == 0 && summary.FailedCount > 0
	default:
		return false
	}
}
