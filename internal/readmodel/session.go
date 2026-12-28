package readmodel

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type SessionRuntime struct {
	Platform, Version, Form string
}

type SessionReport struct {
	SessionRuntime
	Cells []SessionCell
}

type SessionCell struct {
	Dimension p.SessionDimension
	Result    p.SessionResult
	Expected  p.SessionResult
	Reason    string
	Evidence  []SessionFinding
}

type SessionFinding struct {
	p.SessionObservation
	Result p.SessionResult
	Issue  string
}

func (inventory Inventory) ReviewSession(location SurfaceLocation, runtime SessionRuntime, observations []p.SessionObservation, now time.Time) SessionReport {
	uses := make(map[string]int)
	findings := make(map[p.SessionDimension][]SessionFinding)
	for _, sample := range observations {
		finding := SessionFinding{SessionObservation: sample}
		finding.Result, finding.Issue = inventory.classifySession(location, runtime, sample, now)
		if finding.Result != p.SessionUnknown {
			uses[sample.Alias]++
		}
		findings[sample.Dimension] = append(findings[sample.Dimension], finding)
	}
	report := SessionReport{SessionRuntime: runtime}
	for _, dimension := range []p.SessionDimension{p.FirstRoundVisible, p.OnDemandFound, p.NativeInvoked} {
		cell := SessionCell{Dimension: dimension, Expected: expectedObservation(location.Expected, dimension),
			Reason: "缺少此实际目标的独立新会话证据。"}
		var yes, no bool
		for _, finding := range findings[dimension] {
			if finding.Result != p.SessionUnknown && uses[finding.Alias] > 1 {
				finding.Result, finding.Issue = p.SessionUnknown, "同一新会话被重复用于核对。请按维度分别取证。"
			}
			cell.Evidence = append(cell.Evidence, finding)
			yes = yes || finding.Result == p.SessionYes
			no = no || finding.Result == p.SessionNo
			if finding.Issue != "" {
				cell.Reason = finding.Issue
			}
		}
		switch {
		case yes && no:
			cell.Reason = "同一范围存在互相矛盾的证据。请用独立新会话复核。"
		case yes:
			cell.Result, cell.Reason = p.SessionYes, ""
		case no:
			cell.Result, cell.Reason = p.SessionNo, ""
		}
		report.Cells = append(report.Cells, cell)
	}
	return report
}

func expectedObservation(level p.ExposureLevel, dimension p.SessionDimension) p.SessionResult {
	if level == p.Unselected {
		return p.SessionUnknown
	}
	if dimension == p.FirstRoundVisible && level == p.Direct ||
		dimension == p.OnDemandFound && level == p.Indexed ||
		dimension == p.NativeInvoked && level != p.Disabled {
		return p.SessionYes
	}
	return p.SessionNo
}

func (inventory Inventory) classifySession(l SurfaceLocation, runtime SessionRuntime, o p.SessionObservation, now time.Time) (p.SessionResult, string) {
	unmanaged := l.Scope.Workspace == "" && l.Expected == p.Unselected && l.Entry.Projection == nil && l.HasReader(l.Scope.Host)
	switch {
	case runtime.Platform == "" || strings.TrimSpace(runtime.Version) == "" || strings.TrimSpace(runtime.Form) == "":
		return p.SessionUnknown, "请填写当前平台、宿主版本与运行形态。"
	case l.Actual == p.Unselected && !unmanaged || !l.ModeKnown || l.Limit != "" || o.Level != l.Actual || o.ActualMode != l.Mode ||
		o.Scope != l.Scope || o.Platform != runtime.Platform || o.Version != runtime.Version || o.RuntimeForm != runtime.Form:
		return p.SessionUnknown, "证据的宿主、版本、形态、工作区、实际档位或模式与当前范围不一致。"
	case l.Entry.DirectoryID == "" || l.Entry.MarkdownID == "" || o.DirectoryID != l.Entry.DirectoryID ||
		o.MarkdownID != l.Entry.MarkdownID || o.TargetPath != l.Path() || o.Dir != l.SessionDirectory():
		return p.SessionUnknown, "证据未绑定当前目录和正文身份。"
	case o.At.IsZero() || o.At.After(now) || !o.ValidUntil.After(now):
		return p.SessionUnknown, "证据缺少有效时间、时间在未来或已过期。"
	case strings.TrimSpace(o.Alias) == "" || !filepath.IsAbs(o.EvidencePath) || strings.TrimSpace(o.Reason) == "":
		return p.SessionUnknown, "缺少会话别名、证据位置或轨迹依据。"
	}
	matched := l.matchesObservation(o.ObservedPath)
	control := filepath.IsAbs(o.ControlPath) && !l.matchesObservation(p.CanonicalPath(o.ControlPath))
	index := slices.Contains(l.IndexEvidencePaths, o.IndexPath)
	switch o.Dimension {
	case p.FirstRoundVisible:
		if o.Result == p.SessionYes && o.Proof == p.FirstRequestIncluded && matched && control {
			return p.SessionYes, ""
		}
		if o.Result == p.SessionNo && o.Proof == p.FirstRequestExcluded && control && o.ObservedPath == "" {
			return p.SessionNo, ""
		}
	case p.OnDemandFound:
		if o.Result == p.SessionYes && o.Proof == p.IndexResourceRead && matched && index && l.matchesResource(o) {
			return p.SessionYes, ""
		}
		if o.Result == p.SessionNo && o.ObservedPath == "" &&
			(o.Proof == p.IndexCompleteMiss && (index || l.Mode == "") || o.Proof == p.IndexExcluded && control) {
			return p.SessionNo, ""
		}
	case p.NativeInvoked:
		if o.Proof == p.NativeResourceRead {
			if matched && o.Result == p.SessionYes && l.matchesResource(o) {
				return p.SessionYes, ""
			}
			if !matched {
				for _, observed := range inventory.Locations {
					if observed.Scope.Host != l.Scope.Host ||
						observed.Scope.Workspace != "" && observed.Scope.Workspace != l.Scope.Workspace ||
						!observed.matchesObservation(o.ObservedPath) || !observed.matchesResource(o) {
						continue
					}
					if l.Installed() && observed.Entry.DirectoryID == l.Entry.DirectoryID {
						if o.Result == p.SessionYes {
							return p.SessionYes, ""
						}
						break
					}
					return p.SessionNo, "原生点名解析到另一份技能。"
				}
			}
		}
		if o.Result == p.SessionNo && o.Proof == p.NativeRejected && o.ObservedPath == "" {
			return p.SessionNo, ""
		}
	}
	return p.SessionUnknown, "缺少完整轨迹、确切目标、独有资源或正对照。"
}

func (l SurfaceLocation) matchesResource(o p.SessionObservation) bool {
	dir := string(l.Entry.Dir)
	observed := observationDirectory(o.ObservedPath)
	if dir == "" || !filepath.IsAbs(observed) || !filepath.IsAbs(o.ResourcePath) {
		return false
	}
	actual, err := filepath.EvalSymlinks(observed)
	if err != nil || actual != dir {
		return false
	}
	relative, err := filepath.Rel(observed, o.ResourcePath)
	if err != nil || !filepath.IsLocal(relative) {
		relative, err = filepath.Rel(dir, o.ResourcePath)
	}
	if err != nil || !filepath.IsLocal(relative) || relative == filepath.Join("agents", "openai.yaml") {
		return false
	}
	child, _, _ := strings.Cut(relative, string(filepath.Separator))
	if !slices.Contains(l.Resources, filepath.Join(dir, child)) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(o.ResourcePath)
	if err != nil {
		return false
	}
	owner := dir
	if l.Entry.Projection != nil {
		if l.Readback.Entry != p.Verified {
			return false
		}
		owner = string(l.Anchor)
	}
	within, err := filepath.Rel(owner, resolved)
	if err != nil || !filepath.IsLocal(within) {
		return false
	}
	top, _, _ := strings.Cut(within, string(filepath.Separator))
	if top == ".git" || within == "SKILL.md" || within == ".kitmesh-managed.json" || within == filepath.Join("agents", "openai.yaml") {
		return false
	}
	info, err := os.Stat(resolved)
	return err == nil && info.Mode().IsRegular()
}

func (l SurfaceLocation) SessionDirectory() p.CanonicalPath {
	if l.Entry.Dir != "" {
		return l.Entry.Dir
	}
	return l.Anchor
}

func observationDirectory(path p.CanonicalPath) string {
	if filepath.Base(string(path)) == "SKILL.md" {
		return filepath.Dir(string(path))
	}
	return string(path)
}

func (l SurfaceLocation) matchesObservation(path p.CanonicalPath) bool {
	dir := observationDirectory(path)
	if dir == l.Path() || l.Entry.Dir != "" && dir == string(l.Entry.Dir) {
		return true
	}
	for _, alias := range l.Entry.Aliases {
		if dir == alias {
			return true
		}
	}
	return false
}
