package mcp

import (
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
)

// M04 来源合同分四层：逐端个人事实、进程内复核组、视图摘要和逐组结果。
// 新方法放在独立接口里，原 Projection、Library、Panel 的实现无需迁移即可编译。
// 各实现票接入时把对应接口并入原实现，签名保持不变。

// NewDiscovery 复用 Projection 的个人枚举和 Library 的只读登记，不持有第二份来源库。
type NewDiscovery func(personal.Locations, SourceProjection, Library) Discovery

// SourceProjection 只读枚举一个宿主的个人配置。不执行配置命令、不联网、不展开变量。
// 确认时重读同一位置，不签发 Ownership，不调用 Merge、Apply 或 RestoreLastWrite。
type SourceProjection interface {
	Enumerate(AgentHost) (PersonalEntries, error)
}

// Discovery 汇总四端事实并分组。单端失败只记入该端，不抹去其他端结果。
// Confirm 只接受本轮 Sources 发出的选择。重扫后旧选择返回错误。
type Discovery interface {
	Sources(PersonalScope) Report
	Confirm(SelectionID) (ConfirmedGroup, error)
}

// SourceLibrary 在原登记锁内复核整组，只登记新定义，不认领、不分配、不写宿主。
type SourceLibrary interface {
	Import(ConfirmedGroup) (ImportResult, error)
}

// SourcePanel 每次导入一组，直传 Library 结果。视图只填 ConfirmedGroup.Selection，
// Panel 经 Discovery.Confirm 换出进程内复核组后交给 Library。
type SourcePanel interface {
	Sources() Report
	Import(ConfirmedGroup) (ImportResult, error)
}

// PersonalScope 只列要读取的个人宿主。项目根留给 M11 的独立范围类型。
type PersonalScope struct {
	Hosts []AgentHost
}

type HostReadState string

const (
	HostNotConfigured HostReadState = "notConfigured"
	HostReadFailed    HostReadState = "readFailed"
	HostListed        HostReadState = "listed"
)

type SourceOrigin string

const (
	DirectPersonal  SourceOrigin = "directPersonal"
	KitMeshManaged  SourceOrigin = "kitmeshManaged"
	KitMeshDrifted  SourceOrigin = "kitmeshDrifted"
	ExternalManager SourceOrigin = "externalManager"
	RoutedSource    SourceOrigin = "routed"
	PluginSource    SourceOrigin = "plugin"
	UnknownSource   SourceOrigin = "unknown"
)

// PersonalEntries 是一个宿主的个人事实。Path 是实际读取的位置。
// 缺文件或缺服务器表为 HostNotConfigured。整份文件不可读或无法解析为 HostReadFailed 并带 Problem。
type PersonalEntries struct {
	Host    AgentHost
	Path    string
	State   HostReadState
	Entries []PersonalEntry
	Problem *Failure
}

// PersonalEntry 是原文中的一个键。Definition 仅在可无损还原时非 nil，引用保留原文不取值。
// Digest 绑定键和内容，只供进程内复核，不进入视图。Problem 非 nil 时该行只读。
type PersonalEntry struct {
	Key        string
	Definition *definition.Definition
	Enabled    bool
	Origin     SourceOrigin
	// Manager 和 Plugin 只在有可证声明时填写。名称相似不算证据。
	Manager, Plugin string
	Digest          string
	Problem         *Failure
}

type SelectionID string

// SourceBinding 绑定本轮所见的宿主、位置、键、来源和内容摘要。
type SourceBinding struct {
	Host   AgentHost
	Path   string
	Key    string
	Origin SourceOrigin
	Digest string
}

// ConfirmedGroup 是同名同定义的一组个人直连入口。Before 是扫描时同名登记，nil 表示库中无此名。
// Library 锁内重读各 Sources 并比对 Before，任一变化整组 Rejected。
type ConfirmedGroup struct {
	Selection  SelectionID
	Scope      PersonalScope
	Definition definition.Definition
	Sources    []SourceBinding
	Before     *Entry
}

type Capability string

const (
	Importable       Capability = "importable"
	AlreadyInLibrary Capability = "alreadyInLibrary"
	ReadOnlySource   Capability = "readOnly"
)

// Report 只含可展示的摘要，不含原文、内容摘要或凭据。
type Report struct {
	Hosts []HostRead
	Rows  []SourceRow
}

type HostRead struct {
	Host    AgentHost
	State   HostReadState
	Problem *Failure
}

// SourceRow 是一组的脱敏摘要。只有 Importable 行带 Selection。
// Arguments、References、Headers 只计数量，不带值。
type SourceRow struct {
	Selection  SelectionID
	Name       string
	Sources    []RowSource
	Transport  string
	Arguments  int
	References int
	Headers    int
	Capability Capability
	Reason     *Failure
}

type RowSource struct {
	Host            AgentHost
	Origin          SourceOrigin
	Enabled         bool
	Manager, Plugin string
}

type ImportStatus string

const (
	Created  ImportStatus = "created"
	Existing ImportStatus = "existing"
	Rejected ImportStatus = "rejected"
	Busy     ImportStatus = "busy"
)

// Created 和 Existing 带稳定 ServerID 且 error 为 nil。
// Rejected 和 Busy 的 ServerID 为空，同时返回非 nil error。Busy 提示重新扫描，不自动重试。
type ImportResult struct {
	Status   ImportStatus
	ServerID string
}

const (
	SourceChanged    FailureCode = "sourceChanged"
	SourceUnverified FailureCode = "sourceUnverified"
	RegistrationBusy FailureCode = "registrationBusy"
)
