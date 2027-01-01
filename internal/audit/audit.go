package audit

import (
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/Dimon94/kitmesh/internal/personal"
)

type Audit struct {
	path string
	mu   sync.Mutex
}

func New(locations personal.Locations) *Audit {
	return &Audit{path: filepath.Join(locations.ConfigDir, "com.dimon.kitmesh", "audit-history.json")}
}

type checkRunScope struct {
	Checkable *int `json:"checkableCount"`
	Succeeded *int `json:"succeededCount"`
	Failed    *int `json:"failedCount"`
	Skipped   *int `json:"skippedCount"`
}

type mappingTarget struct {
	Source      personal.SourceKey `json:"skillSourceKey"`
	RelativeDir *string            `json:"repositoryRelativePath"`
}

type takeoverSummary struct {
	ToolName   string `json:"toolName"`
	Succeeded  *int   `json:"succeededCount"`
	Failed     *int   `json:"failedCount"`
	BackupPath string `json:"backupPath"`
	IsUndo     *bool  `json:"isUndo"`
}

type record struct {
	Noop         bool          `json:"updateRunNoop,omitzero"`
	RunID        string        `json:"updateRunID,omitzero"`
	Phase        string        `json:"updateRunPhase,omitzero"`
	UpdateTarget *updateTarget `json:"updateRunTarget,omitzero"`
	Plan         *updatePlan   `json:"updateRunPlan,omitzero"`
	Failure      string        `json:"updateFailureReason,omitzero"`

	ID         string                 `json:"id"`
	RecordedAt time.Time              `json:"recordedAt"`
	Action     string                 `json:"action"`
	Outcome    string                 `json:"outcome,omitzero"`
	Scope      *checkRunScope         `json:"checkRunScope,omitzero"`
	Takeover   *takeoverSummary       `json:"takeoverSummary,omitzero"`
	Path       personal.CanonicalPath `json:"installationCanonicalPath,omitzero"`
	Target     *mappingTarget         `json:"target,omitzero"`
}

// RecordCheckRun 只接收正常收尾的摘要。返回的错误只表示历史不可用，不改变检查结果。
func (a *Audit) RecordCheckRun(summary personal.Summary) error {
	switch summary.Outcome {
	case personal.RunComplete, personal.RunPartial, personal.RunFailed:
	default:
		return errors.New("历史不可用，检查尚无终态")
	}
	err := a.append(record{
		Action:  "check-run",
		Outcome: string(summary.Outcome),
		Scope: &checkRunScope{
			Checkable: new(summary.Succeeded + summary.Failed),
			Succeeded: new(summary.Succeeded),
			Failed:    new(summary.Failed),
			Skipped:   new(summary.Skipped),
		},
	})
	if err != nil {
		return fmt.Errorf("历史不可用，请检查 %s 的内容和写入权限：%w", a.path, err)
	}
	return nil
}

type MappingOutcome string

const (
	MappingCreated MappingOutcome = "created"
	MappingDeleted MappingOutcome = "deleted"
)

// MappingEvent 的 Target 是新建时选中的目标或删除时实际移除的旧目标。
type MappingEvent struct {
	Outcome MappingOutcome
	Path    personal.CanonicalPath
	Target  personal.SkillID
}

// RecordMapping 只在登记确认变更后调用一次。历史写入失败时保留登记，不重交。
func (a *Audit) RecordMapping(event MappingEvent) error {
	if event.Outcome != MappingCreated && event.Outcome != MappingDeleted {
		return errors.New("操作记录只接受来源映射的创建或删除")
	}
	err := a.append(record{
		Action:  "source-mapping",
		Outcome: string(event.Outcome),
		Path:    event.Path,
		Target:  &mappingTarget{Source: event.Target.Source, RelativeDir: new(event.Target.RelativeDir)},
	})
	if err != nil {
		return fmt.Errorf("来源映射已更改，操作记录未保存。请检查 %s 的内容和写入权限：%w", a.path, err)
	}
	return nil
}

type document struct {
	Version int `json:"schemaVersion"`
	// 旧映射可能没有 action。保留各动作自己的字段，不按本次追加的结构重编码。
	Records []jsontext.Value `json:"records"`
}

func (a *Audit) append(entry record) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	doc, _, err := a.read()
	if err != nil {
		return err
	}
	entry.ID = rand.Text()
	entry.RecordedAt = time.Now().UTC().Truncate(time.Second)
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	doc.Records = append(doc.Records, raw)
	const limit = 200
	if len(doc.Records) > limit {
		doc.Records = doc.Records[len(doc.Records)-limit:]
	}
	return a.replace(doc)
}

func (a *Audit) replace(doc document) error {
	dir := filepath.Dir(a.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".audit-history-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = json.MarshalWrite(tmp, doc); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), a.path); err != nil {
		return err
	}
	// Windows 的只读目录句柄不支持 FlushFileBuffers。
	if runtime.GOOS == "windows" {
		return nil
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
