package library

// Import 把一组已核实的个人直连定义登记进资源库，每次一组。
// 在 Save 共用的进程锁和登记文件锁内重读登记与各宿主个人配置，用 Discovery 的同一分组裁决复核。
// 只走 Add 的仅入库路径：分配为空、Personal 为空、启用沿用新增约定。
// 不调用 Apply、Inspect 认领或 RestoreLastWrite，不写宿主，不改 LastWrite 与待办。

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

var _ mcp.SourceLibrary = (*library)(nil)

func sourceChanged() *mcp.Failure {
	return &mcp.Failure{Code: mcp.SourceChanged, Reason: "确认后来源或资源库已变化，本组未登记。", Remedy: "请重新扫描，核对后再选择。"}
}

func rejected(f *mcp.Failure) (mcp.ImportResult, error) {
	return mcp.ImportResult{Status: mcp.Rejected}, f
}

func (l *library) Import(g mcp.ConfirmedGroup) (mcp.ImportResult, error) {
	operations.Lock()
	defer operations.Unlock()
	source, ok := l.host.(mcp.SourceProjection)
	if !ok || len(g.Sources) == 0 || g.Before != nil ||
		!slices.Equal(g.Scope.Hosts, hostOrder[:]) || !slices.Equal(g.Sources, confirmations[g.Selection]) {
		return rejected(sourceChanged())
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0700); err != nil {
		return rejected(l.writeFailure())
	}
	lock, err := lockFile(l.path + ".lock")
	if lockBusy(err) {
		return mcp.ImportResult{Status: mcp.Busy}, &mcp.Failure{Code: mcp.RegistrationBusy, Path: l.path, Reason: "另一个 KitMesh 窗口正在写入资源库，本组未登记。", Remedy: "请等待对方完成后重新扫描，再选择。"}
	}
	if err != nil {
		return rejected(l.writeFailure())
	}
	defer lock.Close()

	db, f := l.load()
	if f != nil {
		return rejected(f)
	}
	if db.Pending != nil {
		return rejected(registrationChanged())
	}
	snap, snapErr := l.snapshot(db)

	name := g.Sources[0].Key
	var group []sighting
	// 全部键名供 row 判定 Pi 等价名，与列表一致。
	seen := map[string][]sighting{}
	for _, host := range hostOrder {
		read, _ := source.Enumerate(host)
		for _, e := range read.Entries {
			seen[e.Key] = append(seen[e.Key], sighting{host, read.Path, e})
			if e.Key == name {
				group = append(group, sighting{host, read.Path, e})
			}
		}
	}
	// 与列表共用 row 的裁决；临时实例只为承接 row 记下的复核组，不影响任何扫描轮次。
	probe := &discovery{groups: map[mcp.SelectionID]mcp.ConfirmedGroup{}}
	row := probe.row(name, group, slicesSortedKeys(seen), snap, snapErr)
	if !sameGroup(g, group) {
		return rejected(sourceChanged())
	}
	switch row.Capability {
	case mcp.AlreadyInLibrary:
		stored, _ := storedEntry(snap, name)
		return mcp.ImportResult{Status: mcp.Existing, ServerID: stored.Server.ID}, nil
	case mcp.Importable:
	default:
		if row.Reason == nil {
			return rejected(sourceChanged())
		}
		return rejected(row.Reason)
	}

	change, f := db.plan(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Assigned: map[mcp.AgentHost]struct{}{}}}, g.Definition)
	if f != nil {
		return rejected(f)
	}
	rec := db.set(change.After, change.After.Server.ID)
	if f := l.store(db); f != nil {
		return rejected(f)
	}
	// 锁内读回整条登记，新增字段也必须原样落盘。
	stored, f := l.load()
	if f != nil {
		return rejected(f)
	}
	if !reflect.DeepEqual(stored.find(rec.Server.ID), rec) {
		return rejected(&mcp.Failure{Code: mcp.ReadFailed, Reason: "写入后的登记与确认内容不一致。", Remedy: "请重新加载资源库并核对登记。"})
	}
	return mcp.ImportResult{Status: mcp.Created, ServerID: rec.Server.ID}, nil
}

// sameGroup 要求现场与确认时的宿主、位置、键、来源、摘要逐项一致，定义逐字段一致。
func sameGroup(g mcp.ConfirmedGroup, group []sighting) bool {
	var now []mcp.SourceBinding
	var def *definition.Definition
	for _, s := range group {
		now = append(now, mcp.SourceBinding{Host: s.host, Path: s.path, Key: s.entry.Key, Origin: s.entry.Origin, Digest: s.entry.Digest})
		if def == nil {
			def = s.entry.Definition
		}
	}
	return def != nil && slices.Equal(now, g.Sources) && reflect.DeepEqual(*def, g.Definition)
}
