package personal

import (
	"path/filepath"
	"slices"
	"time"
)

// M06 跨票调用约定。Change、PreviewID 与 Report 由 Registry、App 和报表各自定义。
type PreviewExposure func(selection SelectionSet, catalog Catalog, records Records) (Impact, error)
type Reconcile func(approved Impact, committed Records) []Readback
type ApplyProject func(approved Impact, current Records) []Readback
type Withdraw func(approved ExitScope) Withdrawal
type InspectIndex func(host Host, selected IndexMode) IndexHealth
type HostSupport func(profile Profile, scope SurfaceScope) Support
type HostReaders func(profile Profile, entry Installation) []Reach
type NativeCommand func(host Host, name string) string
type SetExposure[Change any] func(items []Claim) Change
type SetProjectExposure[Change any] func(items []ProjectClaim) Change
type SetIndexMode[Change any] func(host Host, mode IndexMode) Change
type FinishExit[Change any] func(approved ExitScope, result Withdrawal) Change
type Surface[Inventory, Report any] func(catalog Catalog, scope SurfaceScope, facts Inventory, samples []SessionObservation) Report
type Startups func(home string, since time.Time) []StartupRecord
type StartupTokens func(name, description string) int
type MakeLoadReport[Report any] func(starts []StartupRecord, history []LoadSnapshot, now time.Time) Report

// LoadHistory 唯一维护用户应用数据目录的 load-history.json。
type LoadHistory interface {
	Load() ([]LoadSnapshot, error)
	Append(changes []LoadSnapshot) error
}

// Workspace 为空表示个人范围，否则是本机实际工作区。项目设置不影响个人同名技能。
type SurfaceScope struct {
	Workspace CanonicalPath
	Host      Host
}

// Location 按行、实际根、技能目录和文件身份定位一个物理目标。名称和展示代表不能代选。
type Location struct {
	Workspace   CanonicalPath
	RowID       RowID
	Root        CanonicalPath
	Dir         CanonicalPath
	DirectoryID FileID
	MarkdownID  FileID
}

type Operation string

const (
	PersonalLevel   Operation = "personal-level"
	ProjectLevel    Operation = "project-level"
	ReleaseManaged  Operation = "release"
	SelectIndexMode Operation = "select-index-mode"
	RepairIndex     Operation = "repair-index"
)

// Unselected 只表示本批不处理该项，与 Disabled 不同。
const Unselected ExposureLevel = ""

// IndexMode 的值与 Records.IndexModes 的登记字符串一致。
type IndexMode string

const (
	StaticIndex IndexMode = "catalog"
	CLIIndex    IndexMode = "cliTop5"
)

// 一次操作只授权 Items 中逐项明确的选择。Mode 仅用于模式选择与修复。
type SelectionSet struct {
	Operation Operation
	Scope     SurfaceScope
	Items     []Selection
	Mode      IndexMode
}

type Selection struct {
	Location Location
	ID       SkillID
	Original Original
	Host     Host
	Level    ExposureLevel
}

// Support 为空 Levels 时不能提交，Limit 说明原因。
type Support struct {
	Levels []ExposureLevel
	Limit  string
}

// ReachReader 才实际读取。ReachCandidate 是版本候选，不授予控制。
type ReachKind string

const (
	ReachReader    ReachKind = "reader"
	ReachCandidate ReachKind = "candidate"
)

type Reach struct {
	Host Host
	Path string
	Kind ReachKind
}

// Skip 是披露时已排除的项。Unchanged 表示当前状态无需本次变更。
type Skip struct {
	Location  Location
	Host      Host
	Unchanged bool
	Issue
}

// ExitScope 来自旧登记核实的主张与产物。Release 为真才移除接管关系。
type ExitScope struct {
	Scope     SurfaceScope
	ID        SkillID
	Claims    []Claim
	Release   bool
	Targets   []InstallTarget
	Preserved []Reach
}

// WithdrawalEntry 将核实过的个人入口绑定到技能和宿主。
type WithdrawalEntry struct {
	ID   SkillID
	Host Host
	Path string
}

// Entries 列出必须核实的专属入口。解除覆盖全部宿主，未选中的位置只读。
func (s ExitScope) Entries(roots PersonalRoots, slug string) []WithdrawalEntry {
	var entries []WithdrawalEntry
	for _, root := range roots {
		if len(root.Hosts) != 1 {
			continue
		}
		host := root.Hosts[0]
		if s.Release || slices.ContainsFunc(s.Claims, func(c Claim) bool { return c.Host == host }) {
			entries = append(entries, WithdrawalEntry{ID: s.ID, Host: host, Path: filepath.Join(root.Path, slug)})
		}
	}
	return entries
}

// 只有逐槽核实且 Failed 与 NotRun 都为空，撤回才算完成。
type Withdrawal struct {
	Verified                    []WithdrawalEntry
	Removed, Preserved, Missing []string
	Failed                      []Issue
	NotRun                      []string
}

// Count 的 Known 为假时显示 Unknown，不能当作零。
type Count struct {
	Value int
	Known bool
}

type IndexState string

const (
	IndexNotGenerated IndexState = "not-generated"
	IndexHealthy      IndexState = "healthy"
	IndexUnavailable  IndexState = "unavailable"
	IndexMismatch     IndexState = "mismatch"
	IndexFailed       IndexState = "failed"
)

// Selected 是偏好，Actual 是盘面模式。收录、命令与估算分列。
// Protected 为真表示盘面存在外部占位、归属不明内容或被改正文等写入保护条件，显式重建会整表拒写。
type IndexHealth struct {
	Host                Host
	Selected, Actual    IndexMode
	State               IndexState
	Rows                Count
	Command             Verification
	FirstTurn, OnDemand Count
	SuggestCLI          bool
	Protected           bool
	ToolUnavailable     bool // 应用自带的查询工具不可用，重建索引无法恢复。
	TablePath           string
	Issues              []Issue
}

type Dimension string

const (
	FirstTurn Dimension = "first-turn"
	OnDemand  Dimension = "on-demand"
	Explicit  Dimension = "explicit"
)

// 零值 Unknown 表示缺少合格证据。
type Verdict string

const (
	Unknown Verdict = ""
	Yes     Verdict = "yes"
	No      Verdict = "no"
)

// SessionObservation 只记录证据位置，不含会话正文。每个维度须来自独立会话。
type SessionObservation struct {
	// TargetDigest 是采样时原件的目录指纹。ControlSession 指向同批独立成功的正对照。
	TargetDigest                   string
	ControlSession                 string
	Platform, HostVersion, Runtime string
	Host                           Host
	Workspace                      CanonicalPath
	Target                         Location
	Level                          ExposureLevel
	Mode                           IndexMode
	Dimension                      Dimension
	Session                        string
	At                             time.Time
	Evidence                       string
	Verdict                        Verdict
	Deviation                      string
}

type SkillUsage struct {
	Name   string
	Level  ExposureLevel
	Tokens int
}

// Skills 按名称排序。最后一项退出管理后追加空 Skills 与零 IndexTokens。
type LoadSnapshot struct {
	At          time.Time
	Host        Host
	IndexTokens int
	Skills      []SkillUsage
}

type StartupRecord struct {
	Host Host
	At   time.Time
}
