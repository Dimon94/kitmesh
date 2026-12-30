package projection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type entryStep struct {
	path string
	file *artifact
}

func (e entryPlan) steps(dir string, initial bool) []entryStep {
	var steps []entryStep
	var marker, isolation *artifact
	for _, file := range e.write {
		switch {
		case file.path == filepath.Join(dir, markerName):
			marker = &file
		case file.path == filepath.Join(dir, "agents", "openai.yaml") && file.link == "":
			isolation = &file
		default:
			steps = append(steps, entryStep{file.path, &file})
		}
	}
	if isolation != nil {
		steps = slices.Insert(steps, 0, entryStep{isolation.path, isolation})
	}
	for _, path := range e.remove {
		steps = append(steps, entryStep{path: path})
	}
	if marker != nil {
		step := entryStep{marker.path, marker}
		if initial {
			// 新目录先绑定归属。已有入口的标记只在正文和策略完成后更新。
			steps = slices.Insert(steps, 0, step)
		} else {
			steps = append(steps, step)
		}
	}
	return steps
}

func publishEntry(ctx context.Context, t p.InstallTarget, plan entryPlan, r *p.Readback, verify func() error) error {
	id, agentsID := plan.directory, plan.agents
	agents := filepath.Join(t.Path, "agents")
	check := func() error {
		current, err := entryDirectory(t.Path)
		if err != nil || current != id {
			return blocked(t.Path, "确认的入口目录已移走、替换或改指。请核对当前位置后重选。")
		}
		current, err = entryDirectory(agents)
		if err != nil || current != agentsID {
			return blocked(agents, "确认的策略目录已移走、替换、改指或新增。请核对当前位置后重选。")
		}
		return nil
	}
	steps := plan.steps(t.Path, id == "")
	r.EntryCompleted = slices.Clone(plan.completed)
	for _, step := range steps {
		r.EntryPending = append(r.EntryPending, step.path)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	if id == "" && len(steps) != 0 {
		if err := os.MkdirAll(filepath.Dir(t.Path), 0755); err != nil {
			return err
		}
		if err := os.Mkdir(t.Path, 0755); err != nil {
			return err
		}
		var err error
		id, err = entryDirectory(t.Path)
		if err != nil || id == "" {
			return blocked(t.Path, "新入口目录未能核实。请核对实际位置后重选。")
		}
	}
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		if filepath.Dir(step.path) == agents && agentsID == "" {
			if err := os.Mkdir(agents, 0755); err != nil {
				return err
			}
			var err error
			agentsID, err = entryDirectory(agents)
			if err != nil || agentsID == "" {
				return blocked(agents, "新策略目录未能核实。请核对实际位置后重选。")
			}
		}
		old, existed := plan.before[step.path]
		validate := func() error {
			if err := check(); err != nil {
				return err
			}
			if existed {
				if missing, err := old.missing(); err == nil && !missing {
					return nil
				}
			} else if _, err := os.Lstat(step.path); errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return blocked(step.path, "文件与确认时的内容不符或出现新占位。请保留当前文件并核对后重选。")
		}
		if err := publishEntryStep(filepath.Dir(t.Path), step, existed, validate); err != nil {
			return err
		}
		r.EntryCompleted = append(r.EntryCompleted, step.path)
		r.EntryPending = r.EntryPending[1:]
	}
	if err := check(); err != nil {
		return err
	}
	readErr := verify()
	if err := check(); err != nil {
		return err
	}
	return readErr
}

func publishEntryStep(stageDir string, step entryStep, existed bool, validate func() error) error {
	if step.file == nil || step.file.link != "" {
		if err := validate(); err != nil {
			return err
		}
		if step.file == nil {
			if err := os.Remove(step.path); err != nil {
				return issueError{Path: step.path, Reason: "无法撤回文件。请核对权限后重新选择。", RawErr: err.Error()}
			}
			return nil
		}
		return os.Symlink(step.file.link, step.path)
	}
	tmp, err := os.CreateTemp(stageDir, ".kitmesh-*")
	if err != nil {
		return err
	}
	owned, err := tmp.Stat()
	if err != nil {
		_ = tmp.Close()
		return err
	}
	stage := tmp.Name()
	defer func() {
		if current, err := os.Lstat(stage); err == nil && os.SameFile(owned, current) {
			_ = os.Remove(stage)
		}
	}()
	_, writeErr := tmp.Write(step.file.data)
	if err := errors.Join(writeErr, tmp.Chmod(0644), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	if err := validate(); err != nil {
		return err
	}
	if current, err := os.Lstat(stage); err != nil || !os.SameFile(owned, current) {
		return blocked(stage, "暂存文件已变化。请核对实际位置后重选。")
	}
	if !existed {
		// 以不覆盖的方式发布新文件。暂存名由本进程清理。
		err = os.Link(stage, step.path)
	} else {
		err = os.Rename(stage, step.path)
	}
	if err != nil {
		return issueError{Path: step.path, Reason: "无法发布文件。请核对技能根和目标权限与卷位置后重选。", RawErr: err.Error()}
	}
	return nil
}
