package takeover

import (
	legacyjson "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type journal struct {
	p.Batch
	Approval          string                          `json:"approval,omitempty"`
	Disclosures       map[p.DistributionID]disclosure `json:"disclosures,omitempty"`
	UndoRegistrations map[string]undoRegistration     `json:"undoRegistrations,omitempty"`
	UndoCleanup       map[string]bool                 `json:"undoCleanup,omitempty"`
	HistoryFailure    string                          `json:"historyFailure,omitempty"`
}

type disclosure struct {
	Disabled      bool                       `json:"disabled,omitempty"`
	Unselected    bool                       `json:"unselected,omitempty"`
	Skipped       []p.Skip                   `json:"skipped,omitempty"`
	Readers       []p.Reach                  `json:"readers,omitempty"`
	RetainedPaths []string                   `json:"retainedPaths,omitempty"`
	Retained      string                     `json:"retained,omitempty"`
	Projects      map[string]string          `json:"projects,omitempty"`
	Placements    string                     `json:"placements,omitempty"`
	Levels        map[p.Host]p.ExposureLevel `json:"levels,omitempty"`
	siblingPaths  []string
}

// kept 保留原披露入口。已登记组的其他可写目标会由 Projection 单独核实。
func (d disclosure) kept(facts []placement, revoked []p.Host) []placement {
	return slices.DeleteFunc(preserved(facts, revoked), func(f placement) bool {
		path := f.entry.AsFound
		return slices.Contains(d.siblingPaths, path) && !slices.Contains(d.RetainedPaths, path)
	})
}

func (d disclosure) excluded() bool { return d.Disabled || d.Unselected }

func (t *Takeover) journalPath() string {
	return filepath.Join(t.supportDir, "magpie-takeover-journal.json")
}

func (t *Takeover) readJournal() (journal, error) {
	path := t.journalPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
			return journal{}, nil
		}
	}
	var j journal
	if err == nil {
		err = json.Unmarshal(data, &j)
	}
	if err == nil && !validJournal(j.Batch) {
		err = errors.New("批次或逐项阶段无效")
	}
	if err != nil {
		return journal{}, fmt.Errorf("无法读取接管进度 %s。请核对文件和权限：%w", path, err)
	}
	return j, nil
}

func validJournal(batch p.Batch) bool {
	if batch.BatchID == "" || batch.ToolName != "Magpie" || !filepath.IsAbs(batch.BackupDirectory) ||
		batch.CreatedAt.IsZero() || batch.UpdatedAt.IsZero() || len(batch.Skills) == 0 {
		return false
	}
	switch batch.Status {
	case p.BatchRunning, p.BatchInterrupted, p.BatchCompleted, p.BatchUndoing, p.BatchUndone:
	default:
		return false
	}
	seen := make(map[p.DistributionID]bool)
	for _, d := range batch.Skills {
		if !distributionName(string(d.SkillName)) || seen[d.SkillName] {
			return false
		}
		seen[d.SkillName] = true
		switch d.Phase {
		case p.PhasePlanned, p.PhaseOriginalSecured, p.PhaseLegacyRevoked, p.PhaseProjectionInstalled,
			p.PhaseCompleted, p.PhaseFailed, p.PhaseUndone:
		default:
			return false
		}
	}
	return true
}

func (t *Takeover) saveJournal(j *journal) error {
	j.UpdatedAt = journalTime()
	path := t.journalPath()
	if err := t.writeJournal(path, j); err != nil {
		return fmt.Errorf("无法保存接管进度 %s。请检查路径及写入权限后重开：%w", path, err)
	}
	return nil
}

func journalTime() time.Time { return time.Now().UTC().Truncate(time.Second) }

func (t *Takeover) writeJournal(path string, j *journal) error {
	if err := os.MkdirAll(t.supportDir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(t.supportDir, ".magpie-takeover-journal-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	// 保留必需数组、整秒时间和根技能的空 managedRelativePath。
	err = json.MarshalWrite(file, j, jsontext.WithIndent("  "), json.Deterministic(true), legacyjson.OmitEmptyWithLegacySemantics(true))
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return replaceJournal(file.Name(), path)
}
