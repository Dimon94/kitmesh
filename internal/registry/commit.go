package registry

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	"github.com/Dimon94/kitmesh/internal/personal"
)

// Change 只携带一次操作。调用方不能用早先读到的 Records 覆盖其他提交。
type Change struct {
	replacement *copyChange
	add         *personal.RegisteredRoot
	remove      personal.CanonicalPath
	observation *personal.Observation
	mapping     *mappingChange
	originals   *[]personal.Registration
	magpie      *magpieSelection
	exposure    *exposureChange
}

// AddProject 接受 discovery.ProjectRoot 核准的目录。
func AddProject(root personal.RegisteredRoot) Change { return Change{add: &root} }

func RemoveProject(path personal.CanonicalPath) Change { return Change{remove: path} }

// PutObservation 由检查方复核检出身份。失败观察替换整个旧结果。
func PutObservation(value personal.Observation) Change { return Change{observation: &value} }

type mappingChange struct {
	path   personal.CanonicalPath
	target personal.SkillID
	remove bool
}

// AddMapping 只为未登记的位置新增来源映射。改绑须先移除旧目标。
func AddMapping(path personal.CanonicalPath, target personal.SkillID) Change {
	return Change{mapping: &mappingChange{path: path, target: target}}
}

// RemoveMapping 核对展示时的路径和完整目标，安装目录可以已不存在。
func RemoveMapping(path personal.CanonicalPath, target personal.SkillID) Change {
	return Change{mapping: &mappingChange{path: path, target: target, remove: true}}
}

// ErrNoChange 表示重复新增同一目标或移除缺项。登记未写入，无需追加历史。
var ErrNoChange = errors.New("来源映射没有变化。")

type mappingRecord struct {
	skill
	Extra jsontext.Value `json:",embed"`
}

// 只展开可改集合。其余字段沿用来源版本的表示，包括 v2 的旧档位。
type document struct {
	Roots        []jsontext.Value                          `json:"projectScanRoots"`
	Mappings     map[personal.CanonicalPath]mappingRecord  `json:"sourceMappings"`
	Observations map[personal.CanonicalPath]jsontext.Value `json:"checkoutObservations"`
	Other        jsontext.Value                            `json:",embed"`
}

func emptyDocument() document {
	return document{
		Mappings:     make(map[personal.CanonicalPath]mappingRecord),
		Observations: make(map[personal.CanonicalPath]jsontext.Value),
		Other:        jsontext.Value(`{"schemaVersion":3,"managedSkills":[],"visibilityClaims":[]}`),
	}
}

func (d *document) apply(c Change, support string) error {
	if m := c.mapping; m != nil {
		old, exists := d.Mappings[m.path]
		switch {
		case exists && (old.Source != m.target.Source || *old.Relative != m.target.RelativeDir):
			return fmt.Errorf("%s 已映射到其他目标。请重新读取后再选择。", m.path)
		case m.remove && exists:
			delete(d.Mappings, m.path)
		case !m.remove && !exists:
			d.Mappings[m.path] = mappingRecord{skill: skill{Source: m.target.Source, Relative: &m.target.RelativeDir}}
		default:
			return ErrNoChange
		}
		return nil
	}
	if c.observation != nil {
		return d.put(*c.observation)
	}
	path := c.remove
	if c.add != nil {
		path = c.add.Path
	}
	managedPaths := managedOriginalPaths(d.Other)
	if (rootRecord{Path: path}).isOriginal(support, managedPaths) {
		return fmt.Errorf("%s 属于个人原件。请选择手动项目文件夹。", path)
	}
	for i, raw := range d.Roots {
		var root rootRecord
		if err := json.Unmarshal(raw, &root); err != nil {
			return err
		}
		if !pathmatch.Directory(string(root.Path), string(path)) {
			continue
		}
		if root.isOriginal(support, managedPaths) {
			return fmt.Errorf("%s 已登记为个人原件。请选择手动项目文件夹。", path)
		}
		if c.add != nil {
			return fmt.Errorf("已添加项目文件夹 %s。请选择其他目录。", path)
		}
		d.Roots = slices.Delete(d.Roots, i, i+1)
		return nil
	}
	if c.add == nil {
		return fmt.Errorf("%s 未登记为手动项目。请重新读取后选择。", path)
	}
	raw, err := json.Marshal(rootRecord{Path: path, AsFound: c.add.AsFound})
	if err != nil {
		return err
	}
	d.Roots = append(d.Roots, raw)
	return nil
}

func (d *document) put(value personal.Observation) error {
	var slot observationRecord
	if raw := d.Observations[value.CheckoutRoot]; raw != nil {
		if err := json.Unmarshal(raw, &slot); err != nil {
			return err
		}
	}
	// 旧版 ISO 8601 解码器只接受整秒。
	at := value.CompletedAt.UTC().Truncate(time.Second)
	slot.CompletedAt = &at
	slot.Result, slot.RemoteTip = "failure", nil
	if value.Succeeded {
		slot.Result, slot.RemoteTip = "success", &value.RemoteTipSHA
	}
	digest := &slot.Digest
	digest.Root, digest.CommonDirID = value.CheckoutRoot, value.CommonDirID
	digest.Remote, digest.Branch, digest.Upstream = value.NormalizedRemoteURL, value.Branch, value.UpstreamRef
	raw, err := json.Marshal(slot)
	if err != nil {
		return err
	}
	d.Observations[value.CheckoutRoot] = raw
	return nil
}

// Commit 在持久化成功后发布记录。补齐原安装目标时核对当前登记并返回已有记录。
// 失败返回空记录。映射无变化返回 ErrNoChange。迁移失败后须重新 Load。
func (r *Registry) Commit(change Change) (personal.Records, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var empty personal.Records
	if !r.loaded {
		return empty, r.notReady()
	}
	dir := filepath.Dir(r.path)
	if r.known == nil {
		if change.replacement != nil {
			return empty, change.replacement.changed()
		}
		if change.mapping != nil && change.mapping.remove {
			return empty, r.noChange()
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return empty, r.writeError(err)
		}
	}
	support, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return empty, r.writeError(err)
	}
	var doc document
	if r.known == nil {
		doc = emptyDocument()
	} else if err := json.Unmarshal(r.known, &doc); err != nil {
		return empty, err
	}
	var migrateFrom int
	if change.replacement != nil {
		return r.commitCopy(doc, support, *change.replacement)
	}
	if change.originals != nil {
		changed, version, err := doc.register(*change.originals, support, change.magpie)
		if err != nil {
			return empty, err
		}
		if !changed {
			if err := r.checkCurrent(); err != nil {
				return empty, err
			}
			return r.decode(r.known, support)
		}
		migrateFrom = version
	} else if change.exposure != nil {
		version, err := doc.expose(*change.exposure, r.home, support)
		if err == ErrNoChange {
			return empty, r.noChange()
		} else if err != nil {
			return empty, err
		}
		migrateFrom = version
	} else if err := doc.apply(change, support); err != nil {
		if err == ErrNoChange {
			return empty, r.noChange()
		}
		return empty, err
	}
	data, err := json.Marshal(doc, json.Deterministic(true))
	if err != nil {
		return empty, r.writeError(err)
	}
	records, err := r.decode(data, support)
	if err != nil {
		return empty, fmt.Errorf("无法保存变更。请检查提交内容后重试。%w", err)
	}
	var preserved string
	if migrateFrom != 0 {
		preserved, err = r.preserveMigration(migrateFrom)
		if err != nil {
			return empty, r.invalidateWrite(r.writeError(fmt.Errorf("无法留存迁移前原件 %s。请核对路径后重新读取。%w", preserved, err)))
		}
	}
	if err := r.save(data); err != nil {
		if preserved != "" {
			err = r.invalidateWrite(fmt.Errorf("迁移前原件保留在 %s。请重新读取登记后再选择。%w", preserved, err))
		}
		return empty, err
	}
	r.known, r.observations = data, records.Observations
	return records, nil
}

// Reset 只接受最近一次受限 Load 后对该原件的明确确认。重读时调用方须取消旧确认。
// 保全后即使写入失败也返回保留路径。只有 err 为 nil 才能恢复扫描。
func (r *Registry) Reset(confirmed bool) (preservedPath string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !confirmed {
		return "", fmt.Errorf("未确认重置，登记 %s 保持原状。", r.path)
	}
	if r.loaded {
		return "", fmt.Errorf("登记 %s 可用，无需重置。", r.path)
	}
	if r.restricted == nil {
		return "", fmt.Errorf("无法核实受限登记 %s。请检查原文件和读取权限后重新读取。", r.path)
	}
	defer func() { r.restricted = nil }()
	if err := r.checkCurrent(); err != nil {
		return "", err
	}
	data, err := json.Marshal(emptyDocument(), json.Deterministic(true))
	if err != nil {
		return "", r.writeError(err)
	}
	// 保留原路径直到原子替换，避免写入失败后重开误判为首次使用。
	preservedPath, err = r.writeSynced("registry.reset-*.json", r.known)
	if err != nil {
		return "", fmt.Errorf("无法保留原登记 %s。请检查目录权限和磁盘空间后重新读取。%w", r.path, err)
	}
	if err := r.save(data); err != nil {
		r.failedResetPath = preservedPath
		return preservedPath, fmt.Errorf("重置未完成，原件保留在 %s。请核对 %s 后重新读取。%w", preservedPath, r.path, err)
	}
	r.known, r.loaded, r.failedResetPath = data, true, ""
	return preservedPath, nil
}

const (
	ExternallyModified    Reason = "externallyModified"
	CurrentUnverified     Reason = "currentUnverified"
	WriteFailed           Reason = "writeFailed"
	DurabilityUnconfirmed Reason = "durabilityUnconfirmed"
)

// CommitError 标识登记写入失败原因。外部变更或持久性未确认后须重新 Load。
type CommitError struct {
	Reason Reason
	Err    error
}

func (e *CommitError) Error() string { return e.Err.Error() }
func (e *CommitError) Unwrap() error { return e.Err }

type errorDetail struct {
	reason string
	cause  error
}

func (e errorDetail) Error() string { return e.reason + e.cause.Error() }
func (e errorDetail) Unwrap() error { return e.cause }

func ErrorDetails(err error) (reason, rawErr string) {
	var detail errorDetail
	if errors.As(err, &detail) {
		return detail.reason, detail.cause.Error()
	}
	var load *LoadError
	if errors.As(err, &load) && load.Err != nil {
		return load.Error(), load.Err.Error()
	}
	return err.Error(), ""
}

func CommitStateUnknown(err error) bool {
	var commit *CommitError
	return errors.As(err, &commit) && (commit.Reason == DurabilityUnconfirmed || commit.Reason == ExternallyModified || commit.Reason == CurrentUnverified)
}

func (r *Registry) writeError(err error) error {
	reason := fmt.Sprintf("无法保存登记 %s。请检查磁盘空间和目录权限后重试。", r.path)
	if errors.Is(err, os.ErrPermission) {
		reason = fmt.Sprintf("无法保存登记 %s。请恢复配置目录写入权限后重试。", r.path)
	}
	return &CommitError{WriteFailed, errorDetail{reason, err}}
}

func (r *Registry) noChange() error {
	if err := r.checkCurrent(); err != nil {
		return err
	}
	return ErrNoChange
}

func (r *Registry) checkCurrent() error {
	if r.restricted != nil {
		info, err := os.Lstat(r.path)
		if err != nil {
			return &CommitError{CurrentUnverified, errorDetail{fmt.Sprintf("无法核实原登记 %s。请检查文件位置和权限后重新读取。", r.path), err}}
		}
		if !os.SameFile(info, r.restricted) {
			return r.externallyModified()
		}
	}
	current, _, err := r.read()
	if err != nil {
		return r.invalidateWrite(&CommitError{CurrentUnverified, errorDetail{fmt.Sprintf("无法核对登记 %s。请检查文件和链接后重新读取。", r.path), err}})
	}
	if (current == nil) != (r.known == nil) || !bytes.Equal(current, r.known) {
		return r.invalidateWrite(r.externallyModified())
	}
	return nil
}

func (r *Registry) externallyModified() error {
	return &CommitError{ExternallyModified, fmt.Errorf("登记 %s 已在外部更改。请重新读取后再选择。", r.path)}
}

func (r *Registry) writeSynced(pattern string, data []byte) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(r.path), pattern)
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

func (r *Registry) save(data []byte) error {
	tmp, err := r.writeSynced(".registry-*", data)
	if err != nil {
		return r.writeError(err)
	}
	defer os.Remove(tmp)

	if err := r.checkCurrent(); err != nil {
		return err
	}
	replaced, err := r.replace(tmp, r.path)
	if err != nil {
		if replaced {
			return r.invalidateWrite(&CommitError{DurabilityUnconfirmed, errorDetail{fmt.Sprintf("已替换登记 %s，但无法确认保存完成。请重新读取后核对。", r.path), err}})
		}
		return r.writeError(err)
	}
	return nil
}
