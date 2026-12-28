package personal

import "time"

type PreviewExposure func(selection SelectionSet, catalog Catalog, records Records) (Impact, error)
type Reconcile func(approved Impact, committed Records) []Readback
type ApplyProject func(approved Impact, current Records) []Readback
type Withdraw func(approved ExitScope) Withdrawal
type InspectIndex func(host Host, selected IndexMode) IndexHealth
type ReviewSession func(scope SurfaceScope, evidence []SessionObservation)

type SetExposure[Change any] func(items []Claim) Change
type SetProjectExposure[Change any] func(items []ProjectClaim) Change
type SetIndexMode[Change any] func(host Host, mode IndexMode) Change
type FinishExit[Change any] func(approved ExitScope, result Withdrawal) Change

// Workspace 为空表示个人范围。项目使用实际工作区，不使用展示代表。
type SurfaceScope struct {
	Host      Host
	Workspace CanonicalPath
}

type SurfaceOperation string

const (
	ChangeExposure    SurfaceOperation = "change-exposure"
	DisableExposure   SurfaceOperation = "disable"
	ReleaseManagement SurfaceOperation = "release"
	SelectIndexMode   SurfaceOperation = "select-index-mode"
	RepairIndex       SurfaceOperation = "repair-index"
)

type SelectionSet struct {
	Scope     SurfaceScope
	Operation SurfaceOperation
	Items     []ExposureSelection
	IndexMode IndexMode
}

// Entry 保留原见路径、实际目录、文件身份和指纹。空档位表示未选。
type ExposureSelection struct {
	RowID RowID
	Entry Entry
	Host  Host
	Level ExposureLevel
}

const Unselected ExposureLevel = ""

// IndexMode 沿用登记和首装目标的字符串值。空实际模式表示没有已核实的模式。
type IndexMode = string

const (
	IndexCatalog IndexMode = "catalog"
	IndexCLITop5 IndexMode = "cliTop5"
)

type IndexState string

const (
	IndexNotGenerated IndexState = "not-generated"
	IndexReady        IndexState = "ready"
	IndexUnavailable  IndexState = "unavailable"
)

// 未知的条数和估算用 nil，已知零保留数值。命令健康单独核实。
type IndexHealth struct {
	Host                     Host
	Path                     string
	SelectedMode, ActualMode IndexMode
	State                    IndexState
	CommandPath              string
	Command                  Verification
	RowCount                 *int
	StartupTokens            *int
	OnDemandTokens           *int
	Issues                   []Issue
}

// Before 和 After 保留完整已披露的索引行，含其他消费者。
type IndexChange struct {
	Host          Host
	Path          string
	Before, After IndexSnapshot
}

type IndexSnapshot struct {
	Mode IndexMode
	Rows []IndexRow
}

type IndexRow struct {
	Name, Description, Path string
}

// Targets 绑定退出前的主张。撤回只消费已披露的 Withdraw 和 IndexChanges。
// RegistryOnly 携带本轮唯一核实的失联原件锚点。
type ExitScope struct {
	Operation    SurfaceOperation
	Targets      []InstallTarget
	Managed      []ManagedSkill
	IndexChanges []IndexChange
	Withdraw     []ExitArtifact
	Preserve     []ExitArtifact
	Absent       []ExitArtifact
	RegistryOnly *Original
}

type ExitArtifactKind string

const (
	ExitEntry ExitArtifactKind = "entry"
	ExitIndex ExitArtifactKind = "index"
	ExitRule  ExitArtifactKind = "rule-segment"
)

type ExitArtifact struct {
	Host        Host
	Kind        ExitArtifactKind
	Path        string
	FileID      FileID
	Fingerprint string
}

type WithdrawalState string

const (
	WithdrawalNotExecuted WithdrawalState = ""
	WithdrawalRemoved     WithdrawalState = "removed"
	WithdrawalPreserved   WithdrawalState = "preserved"
	WithdrawalAbsent      WithdrawalState = "absent"
	WithdrawalFailed      WithdrawalState = "failed"
)

type Withdrawal struct {
	// Verified 表示本轮撤回已完整核实作用域。即使没有产物，也须明确核实。
	Verified bool
	Items    []WithdrawalItem
}

type WithdrawalItem struct {
	Host   Host
	Kind   ExitArtifactKind
	Path   string
	State  WithdrawalState
	Issues []Issue
}

type SessionDimension string

const (
	FirstRoundVisible SessionDimension = "first-round-visible"
	OnDemandFound     SessionDimension = "on-demand-found"
	NativeInvoked     SessionDimension = "native-invoked"
)

type SessionResult string

const (
	SessionUnknown SessionResult = ""
	SessionYes     SessionResult = "yes"
	SessionNo      SessionResult = "no"
)

type SessionProof string

const (
	FirstRequestIncluded SessionProof = "first-request-included"
	FirstRequestExcluded SessionProof = "first-request-excluded-with-control"
	IndexResourceRead    SessionProof = "index-resource-read"
	IndexCompleteMiss    SessionProof = "index-complete-miss"
	IndexExcluded        SessionProof = "index-excluded-with-control"
	NativeResourceRead   SessionProof = "native-resource-read"
	NativeRejected       SessionProof = "native-rejected"
)

// 每条证据只回答一个维度。证据位置可供定位，值中不含会话正文。
type SessionObservation struct {
	Scope                   SurfaceScope
	Dir                     CanonicalPath
	DirectoryID, MarkdownID FileID
	Platform, Version       string
	RuntimeForm             string
	Level                   ExposureLevel
	ActualMode              IndexMode
	Dimension               SessionDimension
	Result                  SessionResult
	Alias                   string
	At                      time.Time
	ValidUntil              time.Time
	EvidencePath            string
	TargetPath              string
	ObservedPath            CanonicalPath
	IndexPath               string
	ResourcePath            string
	ControlPath             string
	Proof                   SessionProof
	Reason                  string
}
