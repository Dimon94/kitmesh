package library

// Discovery 汇总四端个人事实，按名称精确分组，并叠加资源库登记的只读状态。
// 只有全部来源都是已核实个人直连、定义一致、且库中无同名登记的组才可导入。
// 复核组只存于进程内，每次 Sources 清空上一轮选择。不写登记，不写宿主。

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var _ mcp.NewDiscovery = NewDiscovery

type discovery struct {
	source mcp.SourceProjection
	lib    mcp.Library
	mu     sync.Mutex
	round  uint64
	groups map[mcp.SelectionID]mcp.ConfirmedGroup
}

func NewDiscovery(_ personal.Locations, source mcp.SourceProjection, lib mcp.Library) mcp.Discovery {
	return &discovery{source: source, lib: lib}
}

type sighting struct {
	host  mcp.AgentHost
	path  string
	entry mcp.PersonalEntry
}

func (d *discovery) Sources(scope mcp.PersonalScope) mcp.Report {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.round++
	d.groups = map[mcp.SelectionID]mcp.ConfirmedGroup{}
	var report mcp.Report
	seen := map[string][]sighting{}
	for _, host := range scope.Hosts {
		read, _ := d.source.Enumerate(host)
		report.Hosts = append(report.Hosts, mcp.HostRead{Host: host, State: read.State, Problem: read.Problem})
		for _, e := range read.Entries {
			seen[e.Key] = append(seen[e.Key], sighting{host, read.Path, e})
		}
	}
	snap, err := d.lib.Read()
	for _, name := range slicesSortedKeys(seen) {
		report.Rows = append(report.Rows, d.row(scope, name, seen[name], snap, err))
	}
	return report
}

func (d *discovery) Confirm(id mcp.SelectionID) (mcp.ConfirmedGroup, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	group, ok := d.groups[id]
	if !ok {
		return mcp.ConfirmedGroup{}, &mcp.Failure{Code: mcp.SourceChanged, Reason: "该选择已失效。", Remedy: "请重新扫描后再选择。"}
	}
	return group, nil
}

func slicesSortedKeys(m map[string][]sighting) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func (d *discovery) row(scope mcp.PersonalScope, name string, group []sighting, snap mcp.Snapshot, readErr error) mcp.SourceRow {
	row := mcp.SourceRow{Name: name, Capability: mcp.ReadOnlySource}
	stored := storedEntry(snap, name)
	var def *definition.Definition
	for _, s := range group {
		origin := s.entry.Origin
		if stored != nil {
			if _, assigned := stored.Server.Assignments[s.host]; assigned {
				switch stored.Hosts[s.host].State {
				case mcp.Managed:
					origin = mcp.KitMeshManaged
				case mcp.Drifted:
					origin = mcp.KitMeshDrifted
				}
			}
		}
		row.Sources = append(row.Sources, mcp.RowSource{Host: s.host, Origin: origin, Enabled: s.entry.Enabled, Manager: s.entry.Manager, Plugin: s.entry.Plugin})
		if row.Reason == nil && s.entry.Problem != nil {
			row.Reason = s.entry.Problem
		}
		if row.Reason == nil && origin != mcp.DirectPersonal {
			row.Reason = &mcp.Failure{Code: mcp.SourceUnverified, Reason: "该入口不是已核实的个人直连，只能查看。", Remedy: "可在原处查看。"}
		}
		if s.entry.Definition == nil {
			continue
		}
		if def == nil {
			def = s.entry.Definition
		} else if row.Reason == nil && !sameConnection(*def, *s.entry.Definition) {
			row.Reason = &mcp.Failure{Code: mcp.NameConflict, Field: name, Reason: "同名入口在不同宿主的定义不同。", Remedy: "先在宿主中统一定义或改名，再重新扫描。"}
		}
	}
	if def != nil {
		summarize(&row, *def)
	}
	if readErr != nil {
		row.Reason = &mcp.Failure{Code: mcp.ReadFailed, Reason: "资源库读取失败，无法核对。", Remedy: "修复资源库后重新扫描。"}
		return row
	}
	if pendingTouches(snap.Pending, name) {
		row.Reason = &mcp.Failure{Code: mcp.RegistrationChanged, Field: name, Reason: "资源库有未完成的同名改动。", Remedy: "先处理待办，再重新扫描。"}
		return row
	}
	if stored != nil {
		if row.Reason == nil && def != nil && sameConnection(stored.Server.Definition, *def) && settled(*stored) {
			row.Capability = mcp.AlreadyInLibrary
			return row
		}
		if row.Reason == nil {
			row.Reason = &mcp.Failure{Code: mcp.NameConflict, Field: name, Reason: "资源库已有同名登记。", Remedy: "可在资源库中查看或改名后重新扫描。"}
		}
		return row
	}
	if row.Reason != nil || def == nil {
		return row
	}
	row.Capability = mcp.Importable
	row.Selection = mcp.SelectionID(fmt.Sprintf("scan-%d/%s", d.round, name))
	confirmed := mcp.ConfirmedGroup{Selection: row.Selection, Scope: mcp.PersonalScope{Hosts: slices.Clone(scope.Hosts)}, Definition: *def}
	for _, s := range group {
		confirmed.Sources = append(confirmed.Sources, mcp.SourceBinding{Host: s.host, Path: s.path, Key: s.entry.Key, Origin: s.entry.Origin, Digest: s.entry.Digest})
	}
	d.groups[row.Selection] = confirmed
	return row
}

// storedEntry 按库名精确查找；Pi 另按连字符与下划线等价查找占位。
func storedEntry(snap mcp.Snapshot, name string) *mcp.Entry {
	for i := range snap.Entries {
		stored := snap.Entries[i].Server.Name
		if stored == name || strings.ReplaceAll(stored, "-", "_") == strings.ReplaceAll(name, "-", "_") {
			return &snap.Entries[i]
		}
	}
	return nil
}

func pendingTouches(p *mcp.Pending, name string) bool {
	if p == nil {
		return false
	}
	for _, e := range []*mcp.Entry{p.Change.Before, p.Change.After} {
		if e != nil && e.Server.Name == name {
			return true
		}
	}
	return false
}

// settled 要求各宿主无未核实、争议或失败标记。
func settled(e mcp.Entry) bool {
	for _, status := range e.Hosts {
		if status.Unverified || status.Problem != nil || status.State == mcp.Occupied || status.State == mcp.Drifted {
			return false
		}
	}
	return true
}

// sameConnection 用 M03 规范化比较连接，忽略库内备注与扩展。
func sameConnection(a, b definition.Definition) bool {
	a.Notes, b.Notes, a.Extra, b.Extra = "", "", nil, nil
	x, errA := definition.Render(a, definition.JSON)
	y, errB := definition.Render(b, definition.JSON)
	return errA == nil && errB == nil && x.(definition.JSONInput) == y.(definition.JSONInput)
}

func summarize(row *mcp.SourceRow, def definition.Definition) {
	switch link := def.Link.(type) {
	case definition.Stdio:
		row.Transport, row.Arguments, row.References = "stdio", len(link.Args), len(link.Env)
	case definition.HTTP:
		row.Transport, row.Headers = "http", len(link.Headers)
	case definition.SSE:
		row.Transport, row.Headers = "sse", len(link.Headers)
	}
}
