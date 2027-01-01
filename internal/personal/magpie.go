package personal

import "time"

type DistributionID string
type BatchID string

// Hosts 按原分发名选择。Sources 只指定同名组内生效的物理来源。
type MagpieSelection struct {
	Hosts   map[DistributionID][]Host
	Sources map[GroupID]CanonicalPath
}

type MagpieScope struct {
	Selection       MagpieSelection
	BackupDirectory string
	Items           []MagpieItem
	Impact          Impact
}

// 读者不授予写权限。OffHere 与停用主张分列，原名单始终保留 Magpie 标识。
type MagpieItem struct {
	Distribution
	Group    GroupID
	Original Original
	Options  []MagpieOption
	Readers  []Reach
	OffHere  bool
	Claims   []Claim
}

type MagpieOption struct {
	Name             DistributionID
	Path             CanonicalPath
	Repository, File string
	Directory        *DirectoryAnchor
	Upstream         *Upstream
}

type BatchStatus string

const (
	BatchRunning     BatchStatus = "running"
	BatchInterrupted BatchStatus = "interrupted"
	BatchCompleted   BatchStatus = "completed"
	BatchUndoing     BatchStatus = "undoing"
	BatchUndone      BatchStatus = "undone"
)

type DistributionPhase string

const (
	PhasePlanned             DistributionPhase = "planned"
	PhaseOriginalSecured     DistributionPhase = "originalSecured"
	PhaseLegacyRevoked       DistributionPhase = "legacyRevoked"
	PhaseProjectionInstalled DistributionPhase = "projectionInstalled"
	PhaseCompleted           DistributionPhase = "completed"
	PhaseFailed              DistributionPhase = "failed"
	PhaseUndone              DistributionPhase = "undone"
)

// Batch 沿用 Swift 账本。running 重开待继续，undoing 只能续撤。
type Batch struct {
	BatchID         BatchID        `json:"batchID"`
	ToolName        string         `json:"toolName"`
	CreatedAt       time.Time      `json:"createdAt"`
	UpdatedAt       time.Time      `json:"updatedAt"`
	BackupDirectory string         `json:"backupDirectory"`
	Status          BatchStatus    `json:"status"`
	Skills          []Distribution `json:"skills"`
}

// GroupName 非空时，仅生效项有 GroupHosts。空相对路径表示根技能，须与缺失区分。
// legacyRevoked 可能已登记。旧 projectionInstalled 只按实物补登记。
type Distribution struct {
	SkillName             DistributionID    `json:"skillName"`
	Phase                 DistributionPhase `json:"phase"`
	OriginalSourcePath    CanonicalPath     `json:"originalSourcePath,omitempty"`
	RelocatedSourcePath   CanonicalPath     `json:"relocatedSourcePath,omitempty"`
	BackupSourcePath      string            `json:"backupSourcePath,omitempty"`
	OriginalContentSHA256 string            `json:"originalContentSHA256,omitempty"`
	OriginalAgents        []string          `json:"originalAgents"`
	RevokedAgentNames     []string          `json:"revokedAgentNames"`
	RevokedHosts          []Host            `json:"revokedHosts"`
	RemainingAgents       []string          `json:"remainingAgents"`
	WasRemovedFromMagpie  bool              `json:"wasRemovedFromMagpie"`
	DefaultLevel          ExposureLevel     `json:"defaultLevel"`
	ManagedSourceKey      SourceKey         `json:"managedSourceKey,omitempty"`
	ManagedRelativePath   *string           `json:"managedRelativePath,omitempty"`
	FailureReason         string            `json:"failureReason,omitempty"`
	GitHubRepository      string            `json:"githubRepository,omitempty"`
	GitHubFile            string            `json:"githubFile,omitempty"`
	GroupName             string            `json:"groupName,omitempty"`
	GroupHosts            []Host            `json:"groupHosts,omitempty"`
}

// TakeoverSummary 按原分发记录计数，停用与未选不计失败。
type TakeoverSummary struct {
	ToolName       string `json:"toolName"`
	SucceededCount int    `json:"succeededCount"`
	FailedCount    int    `json:"failedCount"`
	BackupPath     string `json:"backupPath"`
	IsUndo         bool   `json:"isUndo"`
}

type MagpieCLI interface {
	SetAgents(name string, agents []string) error
	Remove(name string) error
	TakeOver(name string) error
}

type MagpieTakeover interface {
	Preview(MagpieSelection) (MagpieScope, error)
	Start(MagpieScope) (Batch, error)
	Current() (Batch, error)
	Resume(BatchID) (Batch, error)
	Undo(BatchID) (Batch, error)
	SelectSource(GroupID, CanonicalPath) (Batch, error)
}

type MagpieApp[PreviewID, ModelType any] interface {
	PreviewMagpie(MagpieSelection)
	ConfirmMagpie(PreviewID)
	CancelPreview()
	ResumeMagpie(BatchID)
	UndoMagpie(BatchID)
	SelectMagpieSource(GroupID, CanonicalPath)
	Model() ModelType
}

type SelectMagpieSource[Change any] func(previous SkillID, selected Registration, options []MagpieOption) Change
type RecordOneClickTakeover[Outcome any] func(summary TakeoverSummary, outcome Outcome) error
