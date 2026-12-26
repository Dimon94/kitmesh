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
	Checkable int `json:"checkableCount"`
	Succeeded int `json:"succeededCount"`
	Failed    int `json:"failedCount"`
	Skipped   int `json:"skippedCount"`
}

type record struct {
	ID         string           `json:"id"`
	RecordedAt time.Time        `json:"recordedAt"`
	Action     string           `json:"action"`
	Outcome    personal.Outcome `json:"outcome"`
	Scope      checkRunScope    `json:"checkRunScope"`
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
		Outcome: summary.Outcome,
		Scope: checkRunScope{
			Checkable: summary.Succeeded + summary.Failed,
			Succeeded: summary.Succeeded,
			Failed:    summary.Failed,
			Skipped:   summary.Skipped,
		},
	})
	if err != nil {
		return fmt.Errorf("历史不可用，请检查 %s 的内容和写入权限：%w", a.path, err)
	}
	return nil
}

type document struct {
	Version int `json:"schemaVersion"`
	// 旧映射可能没有 action。保留各动作自己的字段，不按本次检查的结构重编码。
	Records []jsontext.Value `json:"records"`
}

func (a *Audit) append(entry record) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	var doc document
	data, err := os.ReadFile(a.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		doc.Version = 1
	case err != nil:
		return err
	default:
		if err := json.Unmarshal(data, &doc); err != nil {
			return err
		}
		if doc.Version != 1 || doc.Records == nil {
			return errors.New("历史文件格式不受支持")
		}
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
