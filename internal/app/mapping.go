package app

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
)

// MappingReceipt 只随实际提交后的本轮扫描发布。登记已保存，核实状态见 Catalog.Mappings。
type MappingReceipt struct {
	audit.MappingEvent
	HistoryError error
}

// CreateMapping 按当前安装和完整目标核对。沿用已打开的登记，写前由 Commit 检测外部改动。
func (a *App) CreateMapping(path p.CanonicalPath, target p.SkillID) error {
	return a.commitMapping(audit.MappingEvent{Path: path, Target: target, Outcome: audit.MappingCreated})
}

// RemoveMapping 只移除用户看到的登记对。安装消失或扫描失败时仍可操作。
func (a *App) RemoveMapping(path p.CanonicalPath, target p.SkillID) error {
	return a.commitMapping(audit.MappingEvent{Path: path, Target: target, Outcome: audit.MappingDeleted})
}

func (a *App) commitMapping(event audit.MappingEvent) error {
	m := a.model.Peek()
	path, target := event.Path, event.Target
	if m.Loading || m.Reader != nil || m.Blocked != nil {
		return fmt.Errorf("当前无法修改 %s 的来源映射。请返回技能列表后重新读取。", path)
	}
	change := registry.RemoveMapping(path, target)
	if event.Outcome == audit.MappingCreated {
		if _, claimed := m.Records.Mappings[path]; !claimed {
			current := a.scan(m.Records, nil).Catalog
			if !slices.ContainsFunc(current.BindableCopies, func(i p.Installation) bool { return i.Dir == path }) {
				return fmt.Errorf("安装位置 %s 已不可用。请核对复制目录后重新读取。", path)
			}
			if !slices.ContainsFunc(readmodel.MappingTargets(current, path), func(s p.Skill) bool { return s.ID == target }) {
				return fmt.Errorf("%s 所选的来源或技能路径已不可用。请在设置中添加项目文件夹，重新读取后再选择。", path)
			}
		}
		change = registry.AddMapping(path, target)
	}
	records, err := a.registry.Commit(change)
	if errors.Is(err, registry.ErrNoChange) {
		return err
	}
	if err != nil {
		return fmt.Errorf("%s 的来源映射未能确认保存。请重新读取后核对。%w", path, err)
	}
	receipt := &MappingReceipt{MappingEvent: event, HistoryError: a.audit.RecordMapping(event)}
	// 映射重扫不取回上游。保留最近一次核对的本地差异，后续检查回传仍可替换它。
	if m.Summary != nil || len(m.Copies) > 0 {
		a.afterScan = append(a.afterScan, func() {
			next := a.model.Peek()
			if next.CheckBlocked == "" {
				next.Summary, next.HistoryError = m.Summary, m.HistoryError
				next.Copies = m.Copies
				a.model.Set(next)
			}
		})
	}
	a.refresh(func() Scan {
		next := a.scan(records, nil)
		next.Mapping = receipt
		return next
	})
	return nil
}
