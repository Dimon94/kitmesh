// Package loadreport 维护用法历史，扫描本机启动时间，并计算近 30 天少加载。
// 只读会话文件的宿主和时间，不持有正文，不联网，不写登记或审计。
package loadreport

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Dimon94/kitmesh/internal/personal"
)

var _ personal.LoadHistory = (*History)(nil)

// History 唯一维护应用数据目录的 load-history.json，沿用 JSON 数组与 ISO 8601 整秒时间。
type History struct {
	path string
	mu   sync.Mutex
}

type historyIOError struct {
	message string
	cause   error
}

func (e historyIOError) Error() string { return e.message }
func (e historyIOError) Unwrap() error { return e.cause }

func NewHistory(locations personal.Locations) *History {
	return &History{path: filepath.Join(locations.ConfigDir, "com.dimon.kitmesh", "load-history.json")}
}

// 字段按名称排序，与旧版输出一致。
type skillRecord struct {
	Level  personal.ExposureLevel `json:"level"`
	Name   string                 `json:"name"`
	Tokens int                    `json:"tokens"`
}

type snapshotRecord struct {
	At          string        `json:"at"`
	Host        personal.Host `json:"host"`
	IndexTokens int           `json:"indexTokens"`
	Skills      []skillRecord `json:"skills"`
}

// Load 缺文件时返回空历史。损坏或不可读时返回错误，不改动原文件。解析错误不回显历史内容。
func (h *History) Load() ([]personal.LoadSnapshot, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.load()
}

func (h *History) load() ([]personal.LoadSnapshot, error) {
	data, err := os.ReadFile(h.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, historyIOError{fmt.Sprintf("无法读取用法历史 %s。请检查文件和读取权限，修复后重新扫描。", h.path), err}
	}
	var records []snapshotRecord
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("用法历史 %s 格式错误。请修复后重新扫描。", h.path)
	}
	snapshots := make([]personal.LoadSnapshot, 0, len(records))
	for _, r := range records {
		at, err := time.Parse(time.RFC3339, r.At)
		if err != nil {
			return nil, fmt.Errorf("用法历史 %s 的 at 字段时间无效。请修复后重新扫描。", h.path)
		}
		skills := make([]personal.SkillUsage, 0, len(r.Skills))
		for _, s := range r.Skills {
			skills = append(skills, personal.SkillUsage{Name: s.Name, Level: s.Level, Tokens: s.Tokens})
		}
		snapshots = append(snapshots, personal.LoadSnapshot{At: at, Host: r.Host, IndexTokens: r.IndexTokens, Skills: skills})
	}
	return snapshots, nil
}

// Append 跳过与该宿主窗口内上一条记录用法和索引估算都相同的项。无新增时不写文件。
func (h *History) Append(changes []personal.LoadSnapshot) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	existing, err := h.load()
	if err != nil {
		return err
	}
	result := existing
	for _, change := range changes {
		change.At = change.At.UTC().Truncate(time.Second)
		since := FirstDay(change.At.In(time.Local))
		if last, ok := lastOf(result, change.Host); ok &&
			!last.At.Before(since) && !last.At.After(change.At) &&
			last.IndexTokens == change.IndexTokens && slices.Equal(last.Skills, change.Skills) {
			continue
		}
		result = append(result, change)
	}
	if len(result) == len(existing) {
		return nil
	}
	if err := h.replace(result); err != nil {
		return historyIOError{fmt.Sprintf("无法保存用法历史 %s。请检查写入权限和磁盘空间，修复后重新扫描。", h.path), err}
	}
	return nil
}

func lastOf(history []personal.LoadSnapshot, host personal.Host) (personal.LoadSnapshot, bool) {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Host == host {
			return history[i], true
		}
	}
	return personal.LoadSnapshot{}, false
}

func (h *History) replace(history []personal.LoadSnapshot) error {
	records := make([]snapshotRecord, 0, len(history))
	for _, s := range history {
		skills := make([]skillRecord, 0, len(s.Skills))
		for _, u := range s.Skills {
			skills = append(skills, skillRecord{Level: u.Level, Name: u.Name, Tokens: u.Tokens})
		}
		records = append(records, snapshotRecord{
			At: s.At.UTC().Format(time.RFC3339), Host: s.Host, IndexTokens: s.IndexTokens, Skills: skills,
		})
	}
	dir := filepath.Dir(h.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".load-history-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = json.MarshalWrite(tmp, records); err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), h.path)
}
