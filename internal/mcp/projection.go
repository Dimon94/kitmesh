package mcp

type Projection interface {
	Inspect(PersonalTarget) (HostFact, error)
	Apply(PersonalChange) (HostFact, error)
	RestoreLastWrite(AgentHost, OperationID) (HostFact, error)
}

// HostProfile 只核对或合并单个宿主的文档字节。文件与回执由 Projection 持有。
type HostProfile interface {
	Inspect([]byte, PersonalTarget) (HostFact, error)
	Merge([]byte, PersonalChange) ([]byte, error)
}

// 每次恢复有新 ID。RestoreOf 只指向要恢复的单槽与回执所属的写入 ID。
type OperationID struct {
	ID        string
	RestoreOf string
}

// Ownership 由 Projection 签发，绑定条目、宿主、个人范围、名称和受管内容。
// Library 随登记保存。空值不授权修改已有键，普通操作不绑定文件身份。
type Ownership string

// Inspect 的 Operation 为空时核对普通归属，有 ID 时核对本次交付。
// 以原写入的请求为目标，仅填 RestoreOf 时，只读核对该宿主原写入的回执、
// 单槽和当前文件。证据全符才返回 Written，任一不符返回 WriteUnknown 和错误。
// 此结果只证明原写入可恢复。RestoreLastWrite 以新 ID 执行并再次核对。
type PersonalTarget struct {
	ServerID  string
	Host      AgentHost
	Name      string
	Ownership Ownership
	Operation OperationID
}

// Target 指向旧键，首次分配指向空位。Desired 为 nil 时撤除旧键。
// 改名由 Projection 在同一次替换中移旧建新。
type PersonalChange struct {
	Target  PersonalTarget
	Desired *LocalServer
}

type EntryState string

const (
	Missing  EntryState = "missing"
	Managed  EntryState = "managed"
	Occupied EntryState = "occupied"
	Drifted  EntryState = "drifted"
)

type WriteEvidence string

const (
	WriteUnknown WriteEvidence = ""
	NotWritten   WriteEvidence = "notWritten"
	Written      WriteEvidence = "written"
)

// Target 返回读回的目标及归属。只有 Projection 核对提交身份和摘要
// 或已成功移除且仍缺失后，才可返回 Written。错误不能代替 Evidence。
type HostFact struct {
	Target   PersonalTarget
	State    EntryState
	Evidence WriteEvidence
}

// RouteProjection 按宿主独立交付。调用方先启动或重载 Router，再传入同一登记快照。
// 关闭或断开时只恢复回执与现场一致的分组。再次调用会重新核对待核实项。
type RouteProjection interface {
	SyncRoutes(Snapshot, Router) map[AgentHost]RouteGroup
}

// RouteInspector 只读核对各宿主共享路由分组的回执与现场状态，零写入。
type RouteInspector interface {
	InspectRoutes(RouteSettings) map[AgentHost]RouteGroup
}

type RouteState string

const (
	RouteVerified     RouteState = "verified"
	RouteUncertain    RouteState = "uncertain"
	RouteDisconnected RouteState = "disconnected"
)

type RouteGroup struct {
	// Direct 按服务器 ID 返回本组核实的直连归属，供登记后续核对。
	Direct  map[string]PersonalTarget
	State   RouteState
	Problem *Failure
}
