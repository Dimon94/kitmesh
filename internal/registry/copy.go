package registry

import (
	"bytes"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.ReplaceCopy[Change] = ReplaceCopy

type copyChange struct {
	p.CopyPlan
	staged p.StagedTree
}

// ReplaceCopy 只接受已登记的本地原件及本次确认的完整目标树。成功后材料目录已移入原路径。
// 结果不明时按 CommitError 中的路径人工核对，调用方不得自动清理原件。
func ReplaceCopy(plan p.CopyPlan, staged p.StagedTree) Change {
	return Change{replacement: &copyChange{plan, staged}}
}

func (c copyChange) changed() error {
	return &CommitError{ExternallyModified, fmt.Errorf("%s 的目录、上游关联或更新材料已变化。请重新核对后选择。", c.Copy.Dir)}
}

// 两端都用 Identity 的 Git 树规则，目录移动后仍须命中同一物理锚点。
func (c copyChange) inspect(dir p.CanonicalPath, state p.CopyState) (*p.DirectoryAnchor, error) {
	o, err := discovery.OriginalAt(dir)
	if err != nil || o.Path != dir || o.Anchor == nil {
		return nil, c.changed()
	}
	folder := c.Copy.Source.RelativeDir
	history := p.History{
		Repository: c.Upstream.Repository,
		Current:    map[string]p.TreeVersion{folder: c.Copy.Tip},
		Previous:   map[string][]p.TreeVersion{folder: {c.Copy.Base}},
	}
	m := p.ManagedSkill{ID: p.SkillID{Source: p.SourceKey(dir)}, CheckoutRoot: dir, Upstream: &c.Upstream}
	result := identity.CompareCopies([]p.ManagedSkill{m}, p.LocalEvidence{}, history)
	if len(result) != 1 || result[0].State != state || result[0].Source != c.Copy.Source {
		return nil, c.changed()
	}
	return o.Anchor, nil
}

func (c copyChange) matches(dir p.CanonicalPath, state p.CopyState, anchor p.DirectoryAnchor) bool {
	a, err := c.inspect(dir, state)
	return err == nil && *a == anchor
}

// 只替换指定对象中的已知字段，保留嵌套扩展。
func patchFields(raw jsontext.Value, key string, values map[string]any) (jsontext.Value, error) {
	var fields, child map[string]jsontext.Value
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(fields[key], &child); err != nil {
		return nil, err
	}
	var err error
	for k, v := range values {
		if child[k], err = json.Marshal(v); err != nil {
			return nil, err
		}
	}
	if fields[key], err = json.Marshal(child, json.Deterministic(true)); err != nil {
		return nil, err
	}
	return json.Marshal(fields, json.Deterministic(true))
}

func (c copyChange) update(doc *document, a p.DirectoryAnchor) error {
	var found bool
	for i, raw := range doc.Roots {
		var root rootRecord
		if err := json.Unmarshal(raw, &root); err != nil {
			return err
		}
		if root.Path == c.staged.Dir || root.Local != nil && root.Local.value() == a {
			return c.changed()
		}
		if root.Path != c.Copy.Dir {
			continue
		}
		if root.Local == nil || root.Local.value() != c.Anchor {
			return c.changed()
		}
		next, err := patchFields(raw, "localSkillDirectory", map[string]any{"volume": a.Volume, "inode": a.Inode, "created": a.Created})
		if err != nil {
			return err
		}
		doc.Roots[i] = next
		found = true
	}
	if !found {
		return c.changed()
	}
	var other struct {
		Managed []jsontext.Value `json:"managedSkills"`
		Extra   jsontext.Value   `json:",embed"`
	}
	if err := json.Unmarshal(doc.Other, &other); err != nil {
		return err
	}
	for i, raw := range other.Managed {
		var m managedSkill
		if err := json.Unmarshal(raw, &m); err != nil {
			return err
		}
		skill, ok := m.record()
		if !ok || skill.ID != (p.SkillID{Source: p.SourceKey(c.Copy.Dir)}) {
			continue
		}
		if skill.CheckoutRoot != c.Copy.Dir || skill.Upstream == nil || *skill.Upstream != c.Upstream {
			return c.changed()
		}
		next, err := patchFields(raw, "githubUpstream", map[string]any{"revision": c.Copy.Tip.Commit, "historical": false, "matchesContent": true})
		if err != nil {
			return err
		}
		other.Managed[i] = next
		doc.Other, err = json.Marshal(other)
		return err
	}
	return c.changed()
}

func (r *Registry) commitCopy(doc document, support string, c copyChange) (p.Records, error) {
	var empty p.Records
	dir, stage := c.Copy.Dir, c.staged.Dir
	if c.Copy.State != p.CopyUpdateAvailable || c.staged.Version != c.Copy.Tip {
		return empty, c.changed()
	}
	anchor, err := c.inspect(stage, p.CopyCurrent)
	if err != nil {
		return empty, err
	}
	if err = c.update(&doc, *anchor); err != nil {
		return empty, err
	}
	data, err := json.Marshal(doc, json.Deterministic(true))
	if err != nil {
		return empty, r.writeError(err)
	}
	records, err := r.decode(data, support)
	if err != nil {
		return empty, r.writeError(err)
	}
	if !c.matches(dir, p.CopyUpdateAvailable, c.Anchor) {
		return empty, c.changed()
	}
	if err = r.checkCurrent(); err != nil {
		return empty, err
	}

	old := p.CanonicalPath(filepath.Join(filepath.Dir(string(dir)), ".kitmesh-original-"+rand.Text()))
	unknown := func(cause error) error {
		r.loaded = false
		return &CommitError{DurabilityUnconfirmed, fmt.Errorf("无法确认 %s 的更新结果。请人工核对原件留存位置 %s、更新目录 %s 和登记 %s 后重新读取。%w", dir, old, stage, r.path, cause)}
	}
	move := func(from, to p.CanonicalPath) error {
		if err := r.move(string(from), string(to)); err != nil {
			return &CommitError{WriteFailed, fmt.Errorf("无法将 %s 移到 %s。请检查目录权限及位置后重新核对。%w", from, to, err)}
		}
		return nil
	}
	if err = move(dir, old); err != nil {
		return empty, err
	}
	if err = move(stage, dir); err != nil {
		if !c.matches(old, p.CopyUpdateAvailable, c.Anchor) || !c.matches(stage, p.CopyCurrent, *anchor) {
			return empty, unknown(err)
		}
		if restore := move(old, dir); restore != nil {
			return empty, unknown(errors.Join(err, restore))
		}
		return empty, err
	}
	intact := func() bool {
		return c.matches(old, p.CopyUpdateAvailable, c.Anchor) && c.matches(dir, p.CopyCurrent, *anchor)
	}
	if !intact() {
		return empty, unknown(c.changed())
	}
	// save 只有替换已发生且持久性不明时返回 DurabilityUnconfirmed。
	// 其余失败也要先确认两端未变，才能按相反顺序移回。
	if err = r.save(data); err != nil {
		var ce *CommitError
		if (errors.As(err, &ce) && ce.Reason == DurabilityUnconfirmed) || !intact() {
			return empty, unknown(err)
		}
		if restore := move(dir, stage); restore != nil {
			return empty, unknown(errors.Join(err, restore))
		}
		if restore := move(old, dir); restore != nil {
			return empty, unknown(errors.Join(err, restore))
		}
		return empty, fmt.Errorf("已将原件恢复到 %s。%w", dir, err)
	}
	current, _, err := r.read()
	if err != nil {
		return empty, unknown(err)
	}
	if !bytes.Equal(current, data) || !intact() {
		return empty, unknown(c.changed())
	}
	if err = os.RemoveAll(string(old)); err != nil {
		return empty, unknown(err)
	}
	r.known, r.observations = data, records.Observations
	return records, nil
}
