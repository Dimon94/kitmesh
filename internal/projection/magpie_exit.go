package projection

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

// 暂存放在专属根之外。按批次和原位定位，重开时仍须重新核对目录与标记。
func (s *Projection) undoTarget(batch p.Batch, a MagpieSlot, records p.Records) (p.InstallTarget, p.InstallTarget, error) {
	t, err := s.magpieTarget(a, records)
	if err != nil {
		return t, t, err
	}
	contains := func(item p.Distribution) bool {
		return slices.ContainsFunc(batch.Skills, func(d p.Distribution) bool { return reflect.DeepEqual(d, item) })
	}
	if batch.BatchID == "" || batch.Status != p.BatchUndoing || !contains(a.Distribution) || a.Prior != nil && !contains(*a.Prior) {
		return t, t, blocked(t.Path, "此入口不属于正在撤销的批次。请重新读取交接记录。")
	}
	m, owned := managed(records, t.Claim.ID)
	if owned {
		c, ok := claimFor(records, t.Claim.ID, a.Host)
		o, found := originalIn(records, m)
		if !ok || c != t.Claim || !found || !sameOriginal(o, a.Original) || m.DirectorySlug != a.Slug || m.CheckoutRoot != t.Root {
			return t, t, blocked(t.Path, "登记与本批入口不符。请核对宿主和原件。")
		}
	} else if a.ManagedSourceKey != t.Claim.ID.Source || a.ManagedRelativePath == nil {
		return t, t, blocked(t.Path, "未登记的旧入口缺少身份。请核对交接记录。")
	}
	staged := t
	staged.Path = filepath.Join(filepath.Dir(filepath.Dir(t.Path)), ".kitmesh-undo-"+bodyHash([]byte(string(batch.BatchID)+"\x00"+t.Path)))
	return t, staged, nil
}

func ownedMagpie(t p.InstallTarget) (bool, error) {
	exists, err := directory(t.Path)
	if err != nil || !exists {
		return false, err
	}
	path := filepath.Join(t.Path, markerName)
	owner, err := readMarker(path)
	if err != nil || !owner.matches(t) {
		return false, blocked(path, "无法核实本批入口。请保留现场并核对原标记。")
	}
	_, err = removeEntry(t, false)
	return err == nil, err
}

// StageMagpie 仅移动 undoing 批内匹配的目录，保留索引和规则直到官方分发恢复。
func (s *Projection) StageMagpie(batch p.Batch, a MagpieSlot) error {
	records, err := registry.New(s.locations).Load()
	if err != nil {
		return err
	}
	t, stage, err := s.undoTarget(batch, a, records)
	if err != nil {
		return err
	}
	staged, err := ownedMagpie(stage)
	if err != nil {
		return err
	}
	exists, err := ownedMagpie(t)
	if err != nil || !exists {
		return err
	}
	if staged {
		return blocked(stage.Path, "暂存和原位同时存在。请核对两处内容。")
	}
	return moveMagpie(t.Path, stage.Path)
}

// RestoreMagpie 仅在最新名单与保留项证明尚未交回时放回。排他移动不覆盖新占位。
func (s *Projection) RestoreMagpie(batch p.Batch, a MagpieSlot) error {
	records, err := registry.New(s.locations).Load()
	if err != nil {
		return err
	}
	t, stage, err := s.undoTarget(batch, a, records)
	if err != nil {
		return err
	}
	state, err := s.InspectMagpie(a)
	if err != nil {
		return err
	}
	if state != HandedOff {
		return blocked(t.Path, "原分发已恢复或仍有入口。请保留暂存并继续核对撤销。")
	}
	exists, err := ownedMagpie(stage)
	if err != nil || !exists {
		return err
	}
	if err := moveMagpie(stage.Path, t.Path); err != nil {
		return blocked(t.Path, "原位被占用或不可写。请保留暂存并核对原位。")
	}
	return nil
}

// WithdrawMagpie 接收本批新增槽。先核实全部交回事实，再撤本批索引行、末位指引和暂存。
// Release 的其他宿主只读核对，不删除未选入口。
func (s *Projection) WithdrawMagpie(batch p.Batch, scope p.ExitScope, slots []MagpieSlot) p.Withdrawal {
	var w p.Withdrawal
	records, err := registry.New(s.locations).Load()
	m, ok := managed(records, scope.ID)
	if err != nil {
		w.Failed = append(w.Failed, issue(s.locations.ConfigDir, err))
		return w
	}
	if scope.Scope.Workspace != "" || len(scope.Claims) == 0 || len(slots) != len(scope.Claims) || ok && !currentClaims(records, scope) {
		w.Failed = append(w.Failed, p.Issue{Path: string(scope.ID.Source), Reason: "撤销范围与登记不一致。请重读本批新增主张。"})
		return w
	}
	// 旧 projectionInstalled 可能尚未保存登记，由 undoTarget 核实账本身份。
	if !ok {
		m = p.ManagedSkill{ID: scope.ID, CheckoutRoot: slots[0].Original.Path, DirectorySlug: slots[0].Slug}
	}
	stages := map[p.Host]p.InstallTarget{}
	for _, a := range slots {
		t, stage, e := s.undoTarget(batch, a, records)
		if e == nil && (a.Slug != m.DirectorySlug || !slices.Contains(scope.Claims, t.Claim) || t.Claim.ID != scope.ID || stages[a.Host].Path != "") {
			e = blocked(t.Path, "此宿主不属于本次撤销。请核对本批新增主张。")
		}
		if e == nil {
			e = s.restoredMagpie(a, t)
		}
		if e == nil {
			_, e = ownedMagpie(stage)
		}
		if e != nil {
			w.Failed = append(w.Failed, issue(t.Path, e))
			return w
		}
		stages[a.Host] = stage
	}
	for _, entry := range scope.Entries(discovery.Roots(s.locations.Home), m.DirectorySlug) {
		stage, selected := stages[entry.Host]
		t := stage
		if !selected {
			t.Claim = p.Claim{ID: m.ID, Host: entry.Host, Level: p.Disabled}
			t.Root = m.CheckoutRoot
		}
		t.Path = entry.Path
		t.IndexPath = filepath.Join(filepath.Dir(t.Path), indexName)
		if err := s.finishMagpieEntry(&w, t, stage, records, selected); err != nil {
			w.Failed = append(w.Failed, issue(t.Path, err))
			return w
		}
		w.Verified = append(w.Verified, entry)
		w.Missing = append(w.Missing, t.Path)
	}
	return w
}

func (s *Projection) restoredMagpie(a MagpieSlot, t p.InstallTarget) error {
	state, err := s.InspectMagpie(a)
	if err != nil {
		return err
	}
	if a.Prior != nil {
		a.Distribution = *a.Prior
	}
	if state != Distributing || !slices.Equal(a.Agents, a.OriginalAgents) {
		return blocked(t.Path, "原名单或入口尚未恢复。请继续撤销。")
	}
	if a.Slug != string(a.SkillName) {
		if _, err := os.Lstat(t.Path); !errors.Is(err, os.ErrNotExist) {
			return blocked(t.Path, "原位已有其他入口。请核对来源后继续撤销。")
		}
	}
	return nil
}

func (s *Projection) finishMagpieEntry(w *p.Withdrawal, t, stage p.InstallTarget, records p.Records, selected bool) error {
	if !selected {
		if m, err := readMarker(filepath.Join(t.Path, markerName)); err == nil && m.matches(t) {
			return blocked(t.Path, "未选宿主仍有受管入口。请核对登记。")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	var expected *p.Entry
	rule := exitRuleKeep
	if selected && t.Claim.Level == p.Indexed {
		rule = exitRuleCurrent
		origins := sources{ctx: context.Background()}
		entry, err := origins.entry(t.Original, t.Root, t.Claim.ID)
		if err != nil {
			return err
		}
		expected = &entry
	}
	t.Claim.Level = p.Disabled
	now, patch, err := s.prepareExitArtifacts(t, records, rule, expected)
	if err != nil {
		return err
	}
	if selected {
		if now.Work.AddIndexRow && stage.Claim.Level != p.Indexed {
			return blocked(t.IndexPath, "非按需入口仍有索引行。请核对原行归属。")
		}
		if err := patch.apply(w); err != nil {
			return err
		}
		if _, err := removeEntry(stage, true); err != nil {
			return err
		}
		if _, err := os.Lstat(stage.Path); !errors.Is(err, os.ErrNotExist) {
			return blocked(stage.Path, "暂存尚未撤回。请检查目录权限。")
		}
		now, _, err = s.prepareExitArtifacts(t, records, rule, expected)
		if err != nil {
			return err
		}
	}
	if now.Work.AddIndexRow || selected && now.Work.AppendRule {
		return blocked(t.IndexPath, "仍有索引行或个人指引。请核对后继续撤销。")
	}
	return nil
}
