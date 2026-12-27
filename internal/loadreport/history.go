package loadreport

import (
	json "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var ErrInvalidHistory = errors.New("用法历史格式损坏")

type LoadHistory struct {
	path string
	mu   sync.Mutex
}

// New 接收应用数据目录，与现有 load-history.json 同目录。
func New(dataDir string) *LoadHistory {
	return &LoadHistory{path: filepath.Join(dataDir, "load-history.json")}
}

func (h *LoadHistory) Load() ([]p.LoadSnapshot, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.load()
}

// Append 接收已核实的个人用法。空技能表示已确认解除该宿主的最后一项。
func (h *LoadHistory) Append(changes []p.LoadSnapshot) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	history, err := h.load()
	if err != nil {
		return err
	}
	before := len(history)
	for _, change := range changes {
		latest, exists := latestSnapshot(history, change.Host, change.At)
		if len(change.Skills) == 0 {
			if !exists {
				continue
			}
			change.IndexTokens = 0
			change.Skills = []p.SkillUsage{}
		} else {
			change.Skills = slices.Clone(change.Skills)
			sortUsage(change.Skills)
		}
		if exists && !latest.At.Before(FirstDay(change.At)) &&
			latest.IndexTokens == change.IndexTokens && slices.Equal(latest.Skills, change.Skills) {
			continue
		}
		change.At = change.At.UTC().Truncate(time.Second)
		history = append(history, change)
	}
	if len(history) == before {
		return nil
	}
	if err := h.save(history); err != nil {
		return fmt.Errorf("无法保存用法历史，请检查目录空间和写入权限：%w", err)
	}
	return nil
}

type storedSnapshot struct {
	At          time.Time      `json:"at"`
	Host        p.Host         `json:"host"`
	IndexTokens *int           `json:"indexTokens"`
	Skills      *[]storedSkill `json:"skills"`
}

type storedSkill struct {
	Name   *string         `json:"name"`
	Level  p.ExposureLevel `json:"level"`
	Tokens *int            `json:"tokens"`
}

func (h *LoadHistory) load() ([]p.LoadSnapshot, error) {
	data, err := os.ReadFile(h.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("无法读取用法历史，请检查文件和读取权限：%w", err)
	}

	var stored []storedSnapshot
	invalid := fmt.Errorf("无法读取用法历史，请检查原文件 %s：%w", h.path, ErrInvalidHistory)
	if json.Unmarshal(data, &stored) != nil || stored == nil {
		return nil, invalid
	}
	history := make([]p.LoadSnapshot, 0, len(stored))
	for _, record := range stored {
		if record.At.IsZero() || !slices.Contains(reportHosts[:], record.Host) ||
			record.IndexTokens == nil || *record.IndexTokens < 0 || record.Skills == nil {
			return nil, invalid
		}
		skills := make([]p.SkillUsage, 0, len(*record.Skills))
		for _, skill := range *record.Skills {
			if skill.Name == nil || skill.Tokens == nil || *skill.Tokens < 0 {
				return nil, invalid
			}
			switch skill.Level {
			case p.Direct, p.Indexed, p.ManualOnly, p.Disabled:
				skills = append(skills, p.SkillUsage{Name: *skill.Name, Level: skill.Level, Tokens: *skill.Tokens})
			default:
				return nil, invalid
			}
		}
		sortUsage(skills)
		history = append(history, p.LoadSnapshot{
			At: record.At, Host: record.Host, IndexTokens: *record.IndexTokens, Skills: skills,
		})
	}
	return history, nil
}

func sortUsage(skills []p.SkillUsage) {
	slices.SortStableFunc(skills, func(a, b p.SkillUsage) int {
		return strings.Compare(a.Name, b.Name)
	})
}

func (h *LoadHistory) save(history []p.LoadSnapshot) error {
	dir := filepath.Dir(h.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".load-history-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.MarshalWrite(tmp, history)
	if err == nil {
		err = tmp.Sync()
	}
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), h.path)
}
