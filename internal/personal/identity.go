package personal

type Resolve func(scan ScanResult, records Records, evidence LocalEvidence) Catalog
type MappingTargets func(catalog Catalog, path CanonicalPath) []Skill

// ReadEvidence 在 Resolve 前读取本地证据。只有完成的交接才进入 Completed。
type ReadEvidence func(locations Locations, scan ScanResult, records Records) LocalEvidence

type LocalEvidence struct {
	Completed    []Takeover
	Associations map[CanonicalPath]Upstream
	History      map[CanonicalPath][]Upstream
	Issues       []Issue
	Magpie       []MagpieSkill
	// MagpieLinks 用扫描入口的原见路径定位 Magpie 中对应的名单条目。
	MagpieLinks map[string]int
}

type MagpieSkill struct {
	Name, LibraryPath string
	Original          CanonicalPath
	Agents            []string
	OffHere           bool
	Installations     []Installation
}

const MagpieReadOnlyMessage = "Magpie 当前无限定作用域的写入口，无法安全接管，请在 Magpie 内手动处理"

type Takeover struct {
	Original CanonicalPath
	Copy     CanonicalPath
	ID       SkillID
}

type RowID string

type Catalog struct {
	Projects      map[CanonicalPath]Project
	Magpie        []MagpieSkill
	Skills        []Skill
	Unattributed  []Row
	Installations []Installation
	// 失效和未核实的映射仍占用安装位置，显式移除后才能重新绑定。
	BindableCopies []Installation
	Checkouts      []Checkout
	Mappings       map[CanonicalPath]MappingResult
}

type Skill struct {
	Row
	ID        SkillID
	Checkouts []Checkout
}

// Dir 是本行的实际阅读目标，不能用展示名反查。
type Row struct {
	// 空值表示个人。项目行以实际工作区和阅读目录区分。
	Workspace         CanonicalPath
	RowID             RowID
	Dir               CanonicalPath
	DirectoryID       FileID
	Name, Description string
	Upstream          *Upstream
}

type Installation struct {
	Workspace CanonicalPath
	RowID     RowID
	// 内容相同的安装合组时，缺省名称仍取各自的目录名。
	Name          string
	Root, AsFound string
	Dir           CanonicalPath
	Hosts         []Host
}

type MappingState string

const (
	Valid      MappingState = "valid"
	Invalid    MappingState = "invalid"
	Unverified MappingState = "unverified"
)

type MappingResult struct {
	Target SkillID
	State  MappingState
	Reason string
}
