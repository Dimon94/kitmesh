package registry

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func exitOriginalPath(root p.CanonicalPath, id p.SkillID) p.CanonicalPath {
	return p.CanonicalPath(filepath.Join(string(root), filepath.FromSlash(id.RelativeDir)))
}

func (d *document) finishExitOriginal(scope p.ExitScope, m managedSkill, remaining map[p.SkillID]managedSkill, support string, recordOnly bool) error {
	path := exitOriginalPath(m.CheckoutRoot, scope.ID)
	for i, raw := range d.Roots {
		var root rootRecord
		if err := json.Unmarshal(raw, &root); err != nil {
			return err
		}
		if !pathmatch.Directory(string(root.Path), string(path)) {
			continue
		}
		if recordOnly {
			if absolute(string(scope.ID.Source)) && root.Local == nil {
				return fmt.Errorf("%s 缺少可核实的本机原件锚点。请核对登记后重查。", path)
			}
			d.Roots = slices.Delete(d.Roots, i, i+1)
			return nil
		}
		if root.Local != nil || retainedCheckout(support, root.Path) {
			return nil
		}
		for id, other := range remaining {
			if pathmatch.Directory(string(root.Path), string(exitOriginalPath(other.CheckoutRoot, id))) {
				return nil
			}
		}
		if root.ReleasedGit != nil {
			previous, _ := root.ReleasedGit.id()
			if previous != scope.ID {
				return fmt.Errorf("%s 已有不同的 Git 原件登记。请核对登记后再解除。", root.Path)
			}
			return nil
		}
		if absolute(string(scope.ID.Source)) {
			return fmt.Errorf("%s 缺少本机原件锚点。请核对登记后再解除。", root.Path)
		}
		return d.setReleasedGitOriginal(i, &m.skill)
	}
	if recordOnly {
		return fmt.Errorf("%s 缺少可核实的个人原件登记。请核对登记后重查。", path)
	}
	return nil
}

// setReleasedGitOriginal 只修改受影响根的身份字段，保留同一记录的其他键。
func (d *document) setReleasedGitOriginal(i int, identity *skill) error {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(d.Roots[i], &fields); err != nil {
		return err
	}
	if identity == nil {
		delete(fields, "releasedGitOriginal")
	} else {
		raw, err := json.Marshal(identity)
		if err != nil {
			return err
		}
		fields["releasedGitOriginal"] = raw
	}
	raw, err := json.Marshal(fields, json.Deterministic(true))
	if err != nil {
		return err
	}
	d.Roots[i] = raw
	return nil
}

func (d *document) applyExit(e exposureChange, s *installRecords, home, support string) (bool, error) {
	m := s.byID[e.exit.ID]
	if e.recordOnly {
		if err := s.ownsLostAnchor(e.exit.ID, m.CheckoutRoot); err != nil {
			return false, err
		}
	}
	if e.magpie != nil && !e.magpie.restored {
		return false, errors.New("尚未核实 Magpie 原分发。请恢复原名单和入口后重查。")
	}
	changed, err := s.finishExit(*e.exit, e.withdrawal, d.Roots, home, e.recordOnly, e.magpie != nil)
	if err == nil && e.exit.Release {
		err = d.finishExitOriginal(*e.exit, m, s.byID, support, e.recordOnly)
	}
	if err == nil && e.exit.Release && e.magpie != nil {
		err = d.removeMagpieRoots(e.magpie.originals, m, s)
	}
	return changed, err
}
