package registry

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	"github.com/Dimon94/kitmesh/internal/personal"
)

type Registry struct {
	mu              sync.Mutex
	home, path      string
	loaded          bool
	writeBlocked    error
	known           []byte
	observations    map[personal.CanonicalPath]personal.Observation
	restricted      os.FileInfo
	failedResetPath string
	move            func(from, to string) error
	replace         func(from, to string) (bool, error)
}

var _ personal.Registry = (*Registry)(nil)

func New(locations personal.Locations) *Registry {
	return &Registry{home: locations.Home, replace: replaceFile, move: moveDirectory, path: filepath.Join(locations.ConfigDir, "com.dimon.kitmesh", "registry.json")}
}

type Reason string

const (
	Corrupt       Reason = "corrupt"
	Unreadable    Reason = "unreadable"
	FutureVersion Reason = "unknownFutureVersion"
)

type LoadError struct {
	Path   string
	Reason Reason
	Err    error
}

func (e *LoadError) Unwrap() error { return e.Err }

func (e *LoadError) Error() string {
	switch e.Reason {
	case FutureVersion:
		return "登记版本过高，请升级 KitMesh 后重新扫描。文件位置为 " + e.Path
	case Unreadable:
		return "无法读取登记，请检查文件和读取权限后重新扫描。文件位置为 " + e.Path
	default:
		return "登记已损坏，请修复文件后重新扫描。文件位置为 " + e.Path
	}
}

// Load 每次读取当前文件。保留来源版本，只在内存中转换旧档位。受限恢复时不返回部分记录。
func (r *Registry) Load() (personal.Records, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loaded, r.known, r.restricted, r.observations = false, nil, nil, nil
	r.writeBlocked = nil
	data, info, err := r.read()
	if err != nil {
		return personal.Records{}, &LoadError{r.path, Unreadable, err}
	}
	var records personal.Records
	if data == nil && r.failedResetPath != "" {
		return records, fmt.Errorf("重置未完成，原件保留在 %s。请修复 %s 后重新读取。%w",
			r.failedResetPath, r.path, &LoadError{r.path, Unreadable, fs.ErrNotExist})
	}
	if data != nil {
		support, err := filepath.EvalSymlinks(filepath.Dir(r.path))
		if err != nil {
			return personal.Records{}, &LoadError{r.path, Unreadable, err}
		}
		records, err = r.decode(data, support)
		if err != nil {
			if info.Mode().IsRegular() {
				r.known, r.restricted = data, info
			}
			return personal.Records{}, err
		}
	}
	r.known, r.loaded, r.failedResetPath, r.observations = data, true, "", records.Observations
	return records, nil
}

// Ready 只读取本实例的写入依据。发现登记漂移后，须重新 Load 才能恢复。
func (r *Registry) Ready() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loaded
}

// VerifyCurrent 在跨文件操作写入实物前核对本实例仍持有当前登记字节。
func (r *Registry) VerifyCurrent() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.loaded {
		return r.notReady()
	}
	return r.checkCurrent()
}

func (r *Registry) notReady() error {
	if r.writeBlocked != nil {
		return r.writeBlocked
	}
	return fmt.Errorf("登记尚未就绪。请重新读取 %s 后再操作。", r.path)
}

func (r *Registry) invalidateWrite(err error) error {
	r.loaded, r.writeBlocked = false, err
	return err
}

// Observation 返回本次读取以来确认过的槽。后续拒写只撤销写入依据，不撤销已提交项。
func (r *Registry) Observation(root personal.CanonicalPath) (personal.Observation, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.observations[root]
	return value, ok
}

func (r *Registry) read() ([]byte, os.FileInfo, error) {
	file, err := os.Open(r.path)
	if errors.Is(err, fs.ErrNotExist) {
		// Open 也会跟随失联链接。只有目录项本身不存在才允许首次建档。
		if _, statErr := os.Lstat(r.path); errors.Is(statErr, fs.ErrNotExist) {
			return nil, nil, nil
		}
	}
	if err != nil {
		return nil, nil, err
	}
	defer file.Close()
	// Windows 的路径查询可能延迟取得文件身份。用读取原字节的句柄固定身份。
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return nil, nil, err
	}
	return data, info, nil
}

func (r *Registry) decode(data []byte, support string) (personal.Records, error) {
	var err error
	var header struct {
		Version int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return personal.Records{}, &LoadError{r.path, Corrupt, err}
	}
	if header.Version > 3 {
		return personal.Records{}, &LoadError{r.path, FutureVersion, nil}
	}

	var doc v3
	doc.Modes = make(map[personal.Host]string)
	doc.ProjectClaims = []projectClaim{}
	switch header.Version {
	case 1:
		err = json.Unmarshal(data, &doc.v1)
	case 2:
		err = doc.decodeV2(data)
	case 3:
		err = json.Unmarshal(data, &doc)
	default:
		err = errors.New("schemaVersion")
	}
	if err != nil {
		return personal.Records{}, &LoadError{r.path, Corrupt, err}
	}
	records, err := doc.records(header.Version, support)
	if err != nil {
		return personal.Records{}, &LoadError{r.path, Corrupt, err}
	}
	return records, nil
}

type v1 struct {
	Roots        []rootRecord                                 `json:"projectScanRoots"`
	Mappings     map[personal.CanonicalPath]skill             `json:"sourceMappings"`
	Observations map[personal.CanonicalPath]observationRecord `json:"checkoutObservations"`
}

type rootRecord struct {
	Path        personal.CanonicalPath `json:"canonicalPath"`
	AsFound     string                 `json:"asFoundPath"`
	Local       *directoryAnchor       `json:"localSkillDirectory,omitzero"`
	ReleasedGit *skill                 `json:"releasedGitOriginal,omitzero"`
}

type directoryAnchor struct {
	Volume  *uint64  `json:"volume"`
	Inode   *uint64  `json:"inode"`
	Created *float64 `json:"created"`
}

func (a *directoryAnchor) value() personal.DirectoryAnchor {
	return personal.DirectoryAnchor{Volume: *a.Volume, Inode: *a.Inode, Created: *a.Created}
}

type observationRecord struct {
	Result      string     `json:"result"`
	CompletedAt *time.Time `json:"completedAt"`
	RemoteTip   *string    `json:"remoteTipSHA,omitzero"`
	Digest      struct {
		Root        personal.CanonicalPath `json:"checkoutCanonicalPath"`
		CommonDirID string                 `json:"gitCommonDirIdentifier"`
		Remote      string                 `json:"normalizedRemoteURL"`
		Branch      string                 `json:"branchName"`
		Upstream    string                 `json:"upstreamRefName"`
		Extra       jsontext.Value         `json:",embed"`
	} `json:"identityDigest"`
	Extra jsontext.Value `json:",embed"`
}

type skill struct {
	Source   personal.SourceKey `json:"skillSourceKey"`
	Relative *string            `json:"repositoryRelativePath"`
}

type claimFields struct {
	skill
	Host  personal.Host          `json:"host"`
	Level personal.ExposureLevel `json:"exposureLevel"`
}

type visibilityClaim struct {
	claimFields
	Previous *personal.ExposureLevel `json:"previousLevel,omitzero"`
	Extra    jsontext.Value          `json:",embed"`
}

type v3 struct {
	v1
	Claims        []visibilityClaim        `json:"visibilityClaims"`
	Managed       []managedSkill           `json:"managedSkills"`
	ProjectClaims []projectClaim           `json:"projectVisibilityClaims"`
	Modes         map[personal.Host]string `json:"indexModes"`
}

type projectClaim struct {
	Path  personal.CanonicalPath `json:"canonicalSkillPath"`
	Host  personal.Host          `json:"host"`
	Level personal.ExposureLevel `json:"exposureLevel"`
}

func (doc *v3) decodeV2(data []byte) error {
	var old struct {
		v1
		Claims []struct {
			claimFields
			Previous jsontext.Value `json:"previousLevel"`
			Extra    jsontext.Value `json:",embed"`
		} `json:"visibilityClaims"`
	}
	if err := json.Unmarshal(data, &old); err != nil {
		return err
	}
	if old.Claims == nil {
		return errors.New("visibilityClaims")
	}
	levels := map[personal.ExposureLevel]personal.ExposureLevel{
		"fullyExposed":  personal.Direct,
		"nameOnly":      personal.Indexed,
		"explicitOnly":  personal.ManualOnly,
		"fullyDisabled": personal.Disabled,
	}
	doc.v1 = old.v1
	for _, c := range old.Claims {
		if c.Host != personal.Claude && (c.Host != personal.Codex || c.Level == "nameOnly") {
			return errors.New("visibilityClaims.host")
		}
		c.Level = levels[c.Level]
		doc.Claims = append(doc.Claims, visibilityClaim{claimFields: c.claimFields, Extra: c.Extra})
	}
	return nil
}

var checkoutID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func managedOriginalPaths(other jsontext.Value) map[personal.CanonicalPath]bool {
	out := make(map[personal.CanonicalPath]bool)
	if len(other) == 0 {
		return out
	}
	var fields struct {
		Managed []managedSkill `json:"managedSkills"`
	}
	if err := json.Unmarshal(other, &fields); err != nil {
		return out
	}
	for _, m := range fields.Managed {
		if m.Relative != nil && absolute(string(m.CheckoutRoot)) {
			p := personal.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(*m.Relative)))
			out[p] = true
		}
	}
	return out
}

func (r rootRecord) isOriginal(support string, managedPaths map[personal.CanonicalPath]bool) bool {
	return r.Local != nil || r.ReleasedGit != nil || retainedCheckout(support, r.Path) || isManagedOriginalPath(managedPaths, r.Path)
}

func isManagedOriginalPath(paths map[personal.CanonicalPath]bool, target personal.CanonicalPath) bool {
	if paths[target] {
		return true
	}
	for p := range paths {
		if pathmatch.Directory(string(p), string(target)) {
			return true
		}
	}
	return false
}

func retainedCheckout(support string, path personal.CanonicalPath) bool {
	suffix, retained := strings.CutPrefix(string(path), filepath.Join(support, "Sources")+string(filepath.Separator))
	first, _, _ := strings.Cut(suffix, string(filepath.Separator))
	return retained && checkoutID.MatchString(first)
}

func (doc v3) records(version int, support string) (personal.Records, error) {
	var out personal.Records
	if doc.Roots == nil || doc.Mappings == nil || doc.Observations == nil ||
		version == 3 && (doc.Claims == nil || doc.Managed == nil) ||
		doc.Modes == nil || doc.ProjectClaims == nil {
		return out, errors.New("缺少登记集合")
	}
	out.SchemaVersion = version
	managedPaths := make(map[personal.CanonicalPath]bool, len(doc.Managed))
	for _, m := range doc.Managed {
		if m.Relative != nil && absolute(string(m.CheckoutRoot)) {
			p := personal.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(*m.Relative)))
			managedPaths[p] = true
		}
	}
	seen := make(map[personal.CanonicalPath]bool)
	for _, r := range doc.Roots {
		if !absolute(string(r.Path)) || !absolute(r.AsFound) || seen[r.Path] {
			return out, errors.New("projectScanRoots")
		}
		seen[r.Path] = true
		if r.ReleasedGit != nil {
			id, ok := r.ReleasedGit.id()
			if version != 3 || !ok || absolute(string(id.Source)) || r.Local != nil {
				return out, errors.New("releasedGitOriginal")
			}
		}
		root := personal.RegisteredRoot{Path: r.Path, AsFound: r.AsFound}
		if a := r.Local; a != nil {
			if a.Volume == nil || a.Inode == nil || a.Created == nil {
				return out, errors.New("localSkillDirectory")
			}
			anchor := a.value()
			out.Originals = append(out.Originals, personal.Original{RegisteredRoot: root, Anchor: &anchor})
		} else if r.isOriginal(support, managedPaths) {
			out.Originals = append(out.Originals, personal.Original{RegisteredRoot: root})
		} else {
			out.ProjectRoots = append(out.ProjectRoots, root)
		}
	}

	out.Mappings = make(map[personal.CanonicalPath]personal.SkillID, len(doc.Mappings))
	for path, m := range doc.Mappings {
		id, ok := m.id()
		if !absolute(string(path)) || !ok {
			return out, errors.New("sourceMappings")
		}
		out.Mappings[path] = id
	}

	out.Observations = make(map[personal.CanonicalPath]personal.Observation, len(doc.Observations))
	for path, o := range doc.Observations {
		d := o.Digest
		if !absolute(string(path)) || path != d.Root || d.CommonDirID == "" || d.Remote == "" || d.Branch == "" || d.Upstream == "" ||
			o.CompletedAt == nil {
			return out, errors.New("checkoutObservations")
		}
		obs := personal.Observation{Succeeded: o.Result == "success", CompletedAt: *o.CompletedAt, CheckoutRoot: path,
			CommonDirID: d.CommonDirID, NormalizedRemoteURL: d.Remote, Branch: d.Branch, UpstreamRef: d.Upstream}
		switch {
		case obs.Succeeded && o.RemoteTip != nil && *o.RemoteTip != "":
			obs.RemoteTipSHA = *o.RemoteTip
		case o.Result != "failure" || o.RemoteTip != nil:
			return out, errors.New("checkoutObservations.result")
		}
		out.Observations[path] = obs
	}

	managed := make(map[personal.SkillID]bool)
	for _, m := range doc.Managed {
		record, ok := m.record()
		if !ok || managed[record.ID] {
			return out, errors.New("managedSkills")
		}
		managed[record.ID] = true
		out.Managed = append(out.Managed, record)
	}
	if err := doc.readClaims(&out); err != nil {
		return out, err
	}
	return out, nil
}
