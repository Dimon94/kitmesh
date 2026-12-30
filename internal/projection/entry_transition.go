package projection

import (
	"bytes"
	"cmp"
	"os"
	"path/filepath"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func entryRecovery(dir string) string {
	return "请把整个入口文件夹 " + dir + " 移到所有 AI 的技能目录之外，保留其中的文件。重新扫描后再次选择目标档位。"
}

func expectedPaths(files []artifact) map[string]bool {
	expected := make(map[string]bool, len(files))
	for _, file := range files {
		expected[file.path] = true
	}
	return expected
}

func inspectEntryNames(dir string, expected map[string]bool, rejectForeign bool) error {
	agents := filepath.Join(dir, "agents")
	for _, parent := range []string{dir, agents} {
		children, err := os.ReadDir(parent)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, child := range children {
			path := filepath.Join(parent, child.Name())
			if path == agents || expected[path] {
				continue
			}
			if strings.HasSuffix(child.Name(), ".kitmesh-new") {
				return blocked(path, "临时文件归属未知。请核对并移走该文件后重选。")
			}
			if rejectForeign {
				return blocked(path, "入口包含外部文件。请核对并移走该文件后重选。")
			}
		}
	}
	return nil
}

func planTransition(dir string, old, target entryFiles, plan *entryPlan, recovery string) error {
	previous := make(map[string]artifact, len(old.files))
	expected := expectedPaths(target.files)
	for _, a := range old.files {
		previous[a.path], expected[a.path] = a, true
	}
	if err := inspectEntryNames(dir, expected, true); err != nil {
		return err
	}
	plan.before = make(map[string]artifact)
	for _, want := range target.files {
		prior, had := previous[want.path]
		delete(previous, want.path)
		missing, err := want.missing()
		if err == nil && !missing {
			if !had || prior.link != want.link || !bytes.Equal(prior.data, want.data) {
				plan.completed = append(plan.completed, want.path)
			}
			continue
		}
		if missing && !had {
			plan.write = append(plan.write, want)
			continue
		}
		if had {
			absent, oldErr := prior.missing()
			if oldErr == nil && !absent {
				plan.before[want.path] = prior
				plan.write = append(plan.write, want)
				continue
			}
		}
		return blocked(want.path, "文件与受管旧档或新档均不符。"+cmp.Or(recovery, "请保留手工内容，恢复受管文件后重选。"))
	}
	// 只有旧档独有的隔离策略会被删去。已经撤掉的策略不重放。
	for _, prior := range old.files {
		if _, remove := previous[prior.path]; !remove {
			continue
		}
		missing, err := prior.missingWithRecovery(recovery)
		if err != nil {
			return err
		}
		if missing {
			plan.completed = append(plan.completed, prior.path)
			continue
		}
		plan.before[prior.path] = prior
		plan.remove = append(plan.remove, prior.path)
	}
	return nil
}

func entryDirectories(path string) (entryPlan, error) {
	var plan entryPlan
	id, err := entryDirectory(path)
	if err != nil || id == "" {
		return plan, err
	}
	plan.directory = id
	plan.agents, err = entryDirectory(filepath.Join(path, "agents"))
	return plan, err
}

func entryDirectory(path string) (p.FileID, error) {
	exists, err := directory(path)
	if err != nil || !exists {
		return "", err
	}
	id, err := discovery.DirectoryID(path)
	if err != nil {
		return "", issueError{Path: path, Reason: "无法核实入口的物理目录。请重新检查后重选。", RawErr: err.Error()}
	}
	return id, nil
}
