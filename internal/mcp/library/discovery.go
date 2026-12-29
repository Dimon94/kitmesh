package library

// Discovery 汇总四端个人事实，按名称精确分组，并叠加资源库登记的只读状态。
// 只有全部来源都是已核实个人直连、定义与启停一致、无 Pi 等价名、且库中无同名登记的组才可导入。
// 冲突行只报差异字段名和宿主，不带值。
// 复核组只存于进程内，每次 Sources 清空上一轮选择。不写登记，不写宿主。

import (
	"crypto/rand"
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var _ mcp.NewDiscovery = NewDiscovery

// 同一确认可跨窗口并发提交。只在进程内保留绑定，重扫与导入共用登记操作锁。
var confirmations = map[mcp.SelectionID][]mcp.SourceBinding{}

func forgetConfirmation(id mcp.SelectionID) {
	operations.Lock()
	defer operations.Unlock()
	delete(confirmations, id)
}

type discovery struct {
	source mcp.SourceProjection
	lib    mcp.Library
	mu     sync.Mutex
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
	for id := range d.groups {
		forgetConfirmation(id)
	}
	d.groups = map[mcp.SelectionID]mcp.ConfirmedGroup{}
	var report mcp.Report
	seen := map[string][]sighting{}
	for _, host := range hostOrder {
		read, _ := d.source.Enumerate(host)
		if slices.Contains(scope.Hosts, host) {
			report.Hosts = append(report.Hosts, mcp.HostRead{Host: host, State: read.State, Problem: read.Problem})
		}
		for _, e := range read.Entries {
			seen[e.Key] = append(seen[e.Key], sighting{host, read.Path, e})
		}
	}
	snap, err := d.lib.Read()
	names := slicesSortedKeys(seen)
	for _, name := range names {
		group := seen[name]
		if slices.ContainsFunc(group, func(s sighting) bool { return slices.Contains(scope.Hosts, s.host) }) {
			report.Rows = append(report.Rows, d.row(name, group, names, snap, err))
		}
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
	operations.Lock()
	defer operations.Unlock()
	if _, active := confirmations[id]; !active {
		confirmations[id] = slices.Clone(group.Sources)
		// 窗口关闭且最后一份确认释放后，清掉未被重扫撤销的绑定。
		runtime.AddCleanup(&group.Sources[0], forgetConfirmation, id)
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

var displayName = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// row 汇总一组同名来源。整组冲突先于逐项原因报告，避免只读来源掩盖差异。
// names 是本轮完整扫描的全部键，用于在筛选前检查 Pi 等价名。
func (d *discovery) row(name string, group []sighting, names []string, snap mcp.Snapshot, readErr error) mcp.SourceRow {
	row := mcp.SourceRow{Name: name, Capability: mcp.ReadOnlySource}
	stored, exact := storedEntry(snap, name)
	var def *definition.Definition
	var entryReason *mcp.Failure
	diff := map[string]bool{}
	for _, s := range group {
		origin := s.entry.Origin
		if exact {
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
		if entryReason == nil && s.entry.Problem != nil {
			entryReason = s.entry.Problem
		}
		if entryReason == nil && origin != mcp.DirectPersonal {
			entryReason = &mcp.Failure{Code: mcp.SourceUnverified, Reason: "该入口不是已核实的个人直连，只能查看。", Remedy: "可在原处查看。"}
		}
		if s.entry.Enabled != group[0].entry.Enabled {
			diff["enabled"] = true
		}
		if s.entry.Definition == nil {
			continue
		}
		if def == nil {
			def = s.entry.Definition
		} else {
			differences(*def, *s.entry.Definition, diff)
		}
	}
	if def != nil {
		summarize(&row, *def)
	}
	switch {
	case !displayName.MatchString(name):
		row.Name = "无效名称"
		row.Reason = &mcp.Failure{Code: mcp.SourceUnverified, Reason: "入口名称含不支持的字符。", Remedy: "请在宿主中改名后重新扫描。"}
		return row
	// Read 加载登记失败时返回空快照。已有登记的 Inspect 错误保留在对应 Hosts 中。
	case readErr != nil && len(snap.Entries) == 0:
		row.Reason = &mcp.Failure{Code: mcp.ReadFailed, Reason: "资源库读取失败，无法核对。", Remedy: "修复资源库后重新扫描。"}
		return row
	case pendingTouches(snap.Pending, name):
		row.Reason = &mcp.Failure{Code: mcp.RegistrationChanged, Field: name, Reason: "资源库有未完成的同名改动。", Remedy: "先处理待办，再重新扫描。"}
		return row
	case len(diff) != 0:
		row.Reason = &mcp.Failure{Code: mcp.NameConflict, Field: fieldList(diff), Reason: "同名入口在不同宿主的定义或启停不同。", Remedy: "先在宿主中统一定义或改名，再重新扫描。"}
		return row
	case slices.ContainsFunc(names, func(other string) bool { return other != name && piName(other) == piName(name) }):
		row.Reason = &mcp.Failure{Code: mcp.NameConflict, Field: name, Reason: "另有入口按 Pi 的连字符与下划线规则视为同名。", Remedy: "先在宿主中改用不同名称，再重新扫描。"}
		return row
	case stored != nil && !exact:
		row.Reason = &mcp.Failure{Code: mcp.NameConflict, Field: name, Reason: "资源库已有按 Pi 规则视为同名的登记。", Remedy: "可在资源库中查看或改名后重新扫描。"}
		return row
	case stored != nil && !stored.Server.Enabled:
		row.Reason = &mcp.Failure{Code: mcp.NameConflict, Field: "enabled", Reason: "资源库中的同名登记已暂停。", Remedy: "请先在资源库中核对开关，再重新扫描。"}
		return row
	case stored != nil:
		fields := map[string]bool{}
		if def != nil {
			differences(stored.Server.Definition, *def, fields)
			if len(fields) == 0 && entryReason == nil && settled(*stored) {
				row.Capability = mcp.AlreadyInLibrary
				return row
			}
		}
		row.Reason = entryReason
		if row.Reason == nil {
			field := name
			if len(fields) != 0 {
				field = fieldList(fields)
			}
			row.Reason = &mcp.Failure{Code: mcp.NameConflict, Field: field, Reason: "资源库已有同名登记，定义或状态不同。", Remedy: "可在资源库中查看或改名后重新扫描。"}
		}
		return row
	}
	row.Reason = entryReason
	if row.Reason != nil || def == nil {
		return row
	}
	row.Capability = mcp.Importable
	row.Selection = mcp.SelectionID(rand.Text())
	confirmed := mcp.ConfirmedGroup{Selection: row.Selection, Scope: mcp.PersonalScope{Hosts: slices.Clone(hostOrder[:])}, Definition: *def}
	for _, s := range group {
		confirmed.Sources = append(confirmed.Sources, mcp.SourceBinding{Host: s.host, Path: s.path, Key: s.entry.Key, Origin: s.entry.Origin, Digest: s.entry.Digest})
	}
	d.groups[row.Selection] = confirmed
	return row
}

// storedEntry 按库名精确查找；找不到时再按 Pi 的连字符与下划线等价查找占位，此时 exact 为假。
func storedEntry(snap mcp.Snapshot, name string) (*mcp.Entry, bool) {
	var similar *mcp.Entry
	for i := range snap.Entries {
		switch stored := snap.Entries[i].Server.Name; {
		case stored == name:
			return &snap.Entries[i], true
		case piName(stored) == piName(name):
			similar = &snap.Entries[i]
		}
	}
	return similar, false
}

// piName 是 Pi 判定同名的形式：连字符与下划线等价。
func piName(name string) string {
	return strings.ReplaceAll(name, "-", "_")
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

// differences 把两份定义的差异字段名记入 diff，只记字段名，不记值。
// 参数保留顺序与空串，映射与顺序无关，忽略库内备注与扩展。
func differences(a, b definition.Definition, diff map[string]bool) {
	if (a.TimeoutMS == nil) != (b.TimeoutMS == nil) || a.TimeoutMS != nil && *a.TimeoutMS != *b.TimeoutMS {
		diff["timeout"] = true
	}
	switch x := a.Link.(type) {
	case definition.Stdio:
		y, ok := b.Link.(definition.Stdio)
		if !ok {
			diff["type"] = true
			return
		}
		if x.Command != y.Command {
			diff["command"] = true
		}
		if !slices.Equal(x.Args, y.Args) {
			diff["args"] = true
		}
		if !maps.Equal(x.Env, y.Env) {
			diff["env"] = true
		}
	case definition.HTTP:
		y, ok := b.Link.(definition.HTTP)
		if !ok {
			diff["type"] = true
			return
		}
		remoteDifferences(x.URL, y.URL, x.Headers, y.Headers, diff)
	case definition.SSE:
		y, ok := b.Link.(definition.SSE)
		if !ok {
			diff["type"] = true
			return
		}
		remoteDifferences(x.URL, y.URL, x.Headers, y.Headers, diff)
	}
}

func remoteDifferences(urlA, urlB string, headersA, headersB map[string]string, diff map[string]bool) {
	if urlA != urlB {
		diff["url"] = true
	}
	if !maps.Equal(headersA, headersB) {
		diff["headers"] = true
	}
}

func fieldList(diff map[string]bool) string {
	return strings.Join(slices.Sorted(maps.Keys(diff)), ",")
}
