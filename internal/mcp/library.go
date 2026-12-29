package mcp

import (
	"context"
	"encoding/json"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
)

type AgentHost = personal.Host

type NewProjection func(personal.Locations) Projection
type NewLibrary func(personal.Locations, Projection) Library
type NewPanel func(Library) Panel

const DefaultRoutePort = 3426
const RoutePrefix = "/mcp/kitmesh/route/"

type RouteSettings struct {
	On   bool
	Port int
	Name string
	// 只记录连接意图。连接开关依赖宿主能写 HTTP 入口和分组回执核实。
	// 应用退出或端口被占时，已连接的宿主无法使用经路由提供的工具，直连不受影响。
	Connected map[AgentHost]struct{}
	Telemetry bool
}

// Connected 只控制宿主配置交付。手动配置仍可访问按分配过滤的入口。
type Router interface {
	Start(RouteSettings) error
	Reload(Snapshot)
	// Logout 只释放当前授权目标。LocalCleared 与连接清理错误分别返回。
	Logout(context.Context, LocalServer) (oauth.LogoutResult, error)
	Endpoint(AgentHost) string
	Stop() error
}
type NewRouter func(Library, transport.Opener) Router

// ToolPolicy 按原工具名配置。缺省值只能保存非凭据 JSON。
type ToolPolicy struct {
	ClientNameParam string              `json:",omitempty"`
	Tools           map[string]ToolRule `json:",omitempty"`
}

type ToolRule struct {
	Disabled        bool                       `json:",omitempty"`
	ClientNameParam string                     `json:",omitempty"`
	Defaults        map[string]json.RawMessage `json:",omitempty"`
}

// DirectLimited 表示宿主的直连调用不经过工具策略执行点。
func (s LocalServer) DirectLimited(route RouteSettings, host AgentHost) bool {
	_, connected := route.Connected[host]
	return s.Direct || !route.On || !connected
}

// OAuthSettings 仅含公开配置。空 ClientID 表示动态注册。
type OAuthSettings struct {
	Enabled  bool
	ClientID string `json:",omitempty"`
}

// OAuthLibrary 让登录入口和共享路由使用同一授权目标、凭据与锁。
type OAuthLibrary interface {
	Library
	OAuthSession(LocalServer) *oauth.Session
}

type LocalServer struct {
	OAuth      OAuthSettings
	ToolPolicy ToolPolicy
	ID         string
	definition.Definition
	Enabled           bool
	Direct, KeepAlive bool
	Assignments       map[AgentHost]struct{}
}

type Panel interface {
	Submit(Action) (Snapshot, error)
	Reload() (Snapshot, error)
}

// Action 只提交其中一项。草稿输入和取消移除留在视图。
type Action struct {
	Change     *Change
	Resolution *Resolution
}

type Library interface {
	Save(Change) (Snapshot, error)
	Read() (Snapshot, error)
	Resolve(Resolution) (Snapshot, error)
}

type ChangeKind string

const (
	SetToolPolicy  ChangeKind = "setToolPolicy"
	SetRoute       ChangeKind = "setRoute"
	SetServerRoute ChangeKind = "setServerRoute"
	Add            ChangeKind = "add"
	Edit           ChangeKind = "edit"
	Assign         ChangeKind = "assign"
	Revoke         ChangeKind = "revoke"
	Pause          ChangeKind = "pause"
	Resume         ChangeKind = "resume"
	Remove         ChangeKind = "remove"
)

// Add 由 Library 分配 ID。SetRoute 比对 BeforeRoute，其余操作比对 Before。
// Assign、Revoke 必须指明一个 Host。登记已变化时返回 RegistrationChanged，
// 不写待办或个人入口。
type Change struct {
	// SetToolPolicy 整体替换策略。InputSchemas 按原工具名提供离线校验依据，不落盘。
	ToolPolicy   ToolPolicy
	InputSchemas map[string]json.RawMessage
	Kind         ChangeKind
	BeforeRoute  *RouteSettings
	// ConfirmedDisconnect 仅授权这次断开指定宿主时采用当前文件，仍核对受管入口。
	ConfirmedDisconnect AgentHost
	Route               RouteSettings
	Direct, KeepAlive   bool
	ServerID            string
	Before              *Entry
	Draft               Draft
	Host                AgentHost
}

// Input 保留当前表单或 JSON 草稿。Assigned 只用于新增，空集合表示仅入库。
type Draft struct {
	// 编辑时 nil 保留原配置，显式零值关闭授权。
	OAuth    *OAuthSettings
	Input    definition.DraftInput
	Assigned map[AgentHost]struct{}
}

type ResolutionKind string

const (
	Retry                ResolutionKind = "retry"
	Cancel               ResolutionKind = "cancel"
	CompleteRegistration ResolutionKind = "completeRegistration"
	KeepHost             ResolutionKind = "keepHost"
	Restore              ResolutionKind = "restore"
)

// Retry、CompleteRegistration 和 KeepHost 以 Host 和子操作定位交付。
// Cancel 和 Restore 的 Operation 分别指向整笔待办和上次写入。Library 执行前重查。
type Resolution struct {
	Kind      ResolutionKind
	Operation OperationID
	Host      AgentHost
}

type Snapshot struct {
	// 仅本次保存返回清理结果，不写入登记。
	OAuthCleanup *oauth.LogoutResult
	Route        RouteSettings
	// ConfirmedDisconnect 只在这次交付中传给 Projection，不进入登记或读回。
	ConfirmedDisconnect AgentHost `json:"-"`
	// RouteHosts 为只读核对的逐宿主共享路由状态，不写入登记。
	RouteHosts map[AgentHost]RouteGroup `json:"-"`
	Entries    []Entry
	Pending    *Pending
	LastWrite  *RegistrationChange
}

type Entry struct {
	Server  LocalServer
	Version uint64
	Hosts   map[AgentHost]HostStatus
}

type HostStatus struct {
	State      EntryState
	Unverified bool
	Problem    *Failure
}

// Before 或 After 为 nil 表示该 ID 在对应版本缺失。恢复仅核对并回退这一条。
type RegistrationChange struct {
	Operation     OperationID
	Before, After *Entry
	// LastWrite 按宿主记录每份实际替换的原请求，用于逐项核对恢复证据。
	Targets map[AgentHost]PersonalTarget `json:",omitempty"`
}

type Pending struct {
	Change RegistrationChange
	Hosts  map[AgentHost]Delivery
}

type Delivery struct {
	Target   PersonalTarget
	Evidence WriteEvidence
	Actions  []ResolutionKind
	Problem  *Failure
}

type FailureCode string

const (
	PortInUse           FailureCode = "portInUse"
	InvalidField        FailureCode = "invalidField"
	NameConflict        FailureCode = "nameConflict"
	TargetChanged       FailureCode = "targetChanged"
	FileChanged         FailureCode = "fileChanged"
	RegistrationChanged FailureCode = "registrationChanged"
	ReadFailed          FailureCode = "readFailed"
	BackupFailed        FailureCode = "backupFailed"
	WriteFailed         FailureCode = "writeFailed"
	ReceiptFailed       FailureCode = "receiptFailed"
	ReadbackFailed      FailureCode = "readbackFailed"
)

// Failure 只含可展示的定位、原因与下一步。调用失败仍返回非 nil error。
type Failure struct {
	Code           FailureCode
	Field, Path    string
	Reason, Remedy string
	Line, Column   int `json:",omitempty"`
}

func (f *Failure) Error() string { return f.Reason }
