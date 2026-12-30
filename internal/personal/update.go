package personal

import "context"

// UpdateSelection 只定位实际目录。确认与取消只接受本轮 ReviewID。
type UpdateSelection struct {
	Roots, Originals []CanonicalPath
}

type ReviewID string

type CheckoutPlan struct {
	Candidate Candidate
	Behind    int
	Impact    Impact
	Readers   []Reach
}

type CopyPlan struct {
	Copy     CopyAssessment
	Anchor   DirectoryAnchor
	Upstream Upstream
	Impact   Impact
	Readers  []Reach
}

// StagedTree 的 Dir 只含选定技能的完整目录。Version 同时指定提交与该目录的树。
type StagedTree struct {
	Dir     CanonicalPath
	Version TreeVersion
}

type Review struct {
	ID        ReviewID
	Roots     []CheckoutPlan
	Originals []CopyPlan
	Excluded  []Result
}

type UpdateStage string

const (
	UpdateReview    UpdateStage = "review"
	UpdateFetch     UpdateStage = "fetch"
	UpdateForward   UpdateStage = "fast-forward"
	UpdateStageCopy UpdateStage = "stage-copy"
	UpdateReplace   UpdateStage = "replace-copy"
	UpdateVerify    UpdateStage = "verify"
	UpdateRefresh   UpdateStage = "refresh"
)

type UpdateOutcome string

const (
	UpdateSuccess   UpdateOutcome = "success"
	UpdateFailed    UpdateOutcome = "failed"
	UpdateCancelled UpdateOutcome = "cancelled"
	UpdateSkipped   UpdateOutcome = "skipped"
)

// Result 按单项目标和阶段发布。历史追加错误与实际结果分列。
type Result struct {
	RunID            string
	Path             CanonicalPath
	Stage            UpdateStage
	Outcome          UpdateOutcome
	FailureReason    UpdateFailure
	Reason, Recovery string
	Facts            *Facts
	Readbacks        []Readback
	HistoryErr       error
}

type UpdateFailure string

const (
	LockBusy                 UpdateFailure = "lock-busy"
	IdentityChanged          UpdateFailure = "identity-changed"
	FetchFailure             UpdateFailure = "fetch-failure"
	PreconditionChanged      UpdateFailure = "precondition-changed"
	TipChanged               UpdateFailure = "tip-changed"
	FFRejected               UpdateFailure = "ff-rejected"
	CommandFailure           UpdateFailure = "command-failure"
	UpdateVerificationFailed UpdateFailure = "verification-failed"
	InterruptedUnknown       UpdateFailure = "interrupted-unknown"
)

type UpdatePhase string

const (
	UpdateStarted  UpdatePhase = "started"
	UpdateTerminal UpdatePhase = "terminal"
)

// UpdateEvent 只传历史可读字段。副本用原件键定位，Branch 是仓库，Upstream 是文件。
// 核对受阻时 Plan 为空。每个目标的开始与终态共用一个 RunID。
type UpdateEvent struct {
	RunID            string
	Phase            UpdatePhase
	Outcome          UpdateOutcome
	FailureReason    UpdateFailure
	Target           SkillID
	Checkout         CanonicalPath
	Branch, Upstream string
	Plan             *UpdatePlan
	// Noop 仅在成功且已是最新时为真。
	Noop bool
}

type UpdatePlan struct {
	CurrentHeadSHA, TargetSHA string
	BehindCount               int
	AffectedSkills            []SkillID
}

type FastForward func(context.Context, CheckoutPlan) (Facts, error)
type StageCopy func(context.Context, CopyAssessment) (StagedTree, error)
type ReplaceCopy[Change any] func(CopyPlan, StagedTree) Change
type RecordUpdate func(UpdateEvent) error
type ReviewUpdates func(context.Context, UpdateSelection) (Review, error)
type ApplyUpdates func(context.Context, ReviewID, func(Result)) error
type CancelUpdates func(ReviewID) error

type UpdateApp[ModelType any] interface {
	ReviewUpdates(UpdateSelection)
	ConfirmUpdates(ReviewID)
	CancelUpdates(ReviewID)
	Model() ModelType
	TerminateInFlight()
}
