package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

var errProjectConfigAlreadyMalformed = errors.New("本次未执行，配置和登记均未改动。")

func (m Scan) ProjectUse(workspace, dir p.CanonicalPath, host p.Host) (readmodel.ProjectUse, bool) {
	if m.projectUses == nil {
		return readmodel.ProjectUse{}, false
	}
	target := projection.ProjectTarget{SurfaceScope: p.SurfaceScope{Workspace: workspace, Host: host}, Dir: dir}
	u, ok := (*m.projectUses)[target]
	return u, ok
}

func (a *App) scanForDisplay(ctx context.Context, load func() (p.Records, error)) Scan {
	next := a.scan(ctx, load)
	if next.Blocked == nil && ctx.Err() == nil {
		next.projectUses = a.readProjectUses(next, p.SurfaceScope{}, nil)
	}
	return next
}

func (a *App) readProjectUses(scan Scan, scope p.SurfaceScope, selected map[projection.ProjectTarget]readmodel.ProjectUse) *readmodel.ProjectUses {
	return projectUses(scan, scope, selected, a.projector().InspectProjectConfigs)
}

func projectUses(scan Scan, scope p.SurfaceScope, selected map[projection.ProjectTarget]readmodel.ProjectUse, inspect func(map[projection.ProjectTarget]string) map[projection.ProjectTarget]projection.ProjectConfig) *readmodel.ProjectUses {
	names := map[projection.ProjectTarget]string{}
	uses := make(readmodel.ProjectUses)
	for _, entry := range scan.Projects.Entries {
		if scope.Workspace != "" && scope.Workspace != entry.Workspace {
			continue
		}
		for _, host := range entry.Hosts {
			if (host != p.Pi && host != p.Codex) || scope.Host != "" && scope.Host != host {
				continue
			}
			t := projection.ProjectTarget{SurfaceScope: p.SurfaceScope{Workspace: entry.Workspace, Host: host}, Dir: entry.Dir}
			if selected != nil {
				if _, ok := selected[t]; !ok {
					continue
				}
			}
			names[t] = entry.Name
			u := readmodel.ProjectUse{DirectoryID: entry.DirectoryID, MarkdownID: entry.MarkdownID}
			if i := slices.IndexFunc(scan.Records.ProjectClaims, func(c p.ProjectClaim) bool { return c.Host == host && c.Path == entry.Dir }); i >= 0 {
				u.Registered = scan.Records.ProjectClaims[i].Level
			}
			uses[t] = u
		}
	}
	for target, read := range inspect(names) {
		u := uses[target]
		u.ProjectConfig = read
		uses[target] = u
	}
	return &uses
}

func (a *App) readProjectCodexConfig(targets []p.InstallTarget) (*projection.CodexConfigSnapshot, uint64, error) {
	if !slices.ContainsFunc(targets, func(t p.InstallTarget) bool { return t.Claim.Host == p.Codex }) {
		return nil, 0, nil
	}
	a.codexReplaceMu.Lock()
	defer a.codexReplaceMu.Unlock()
	seq := a.codexWriteSeq.Load()
	snap, err := a.projector().ReadCodexConfig()
	if err != nil {
		return nil, 0, err
	}
	return &snap, seq, nil
}

func (a *App) readProjectExposurePreview(scan Scan, plan *ExposureConfirm) {
	selected := make(readmodel.ProjectUses, len(plan.Impact.Targets))
	for _, target := range plan.Impact.Targets {
		selected[projectUseTarget(plan.Impact.Scope.Workspace, target)] = readmodel.ProjectUse{}
	}
	plan.ProjectUses = *a.readProjectUses(scan, plan.Impact.Scope, selected)

	plan.codexConfig, plan.codexAfterSeq, plan.Err = a.readProjectCodexConfig(plan.Impact.Targets)
	if plan.Err != nil || !slices.ContainsFunc(plan.Impact.Targets, func(t p.InstallTarget) bool { return t.Claim.Host == p.Pi }) {
		return
	}
	a.piReplaceMu.Lock()
	defer a.piReplaceMu.Unlock()
	plan.piAfterSeq = a.piWriteSeq.Load()
	snap, err := a.projector().ReadPiConfig()
	if err != nil {
		plan.Err = err
		return
	}
	plan.piConfig = &snap
}

func projectConfigBaselines(plan *ExposureConfirm, chain []codexTransition, piChain []piTransition) (*projection.CodexConfigSnapshot, *projection.PiConfigSnapshot) {
	codex, pi := plan.codexConfig, plan.piConfig
	if codex != nil {
		for _, step := range chain {
			if step.seq > plan.codexAfterSeq && codex.Equal(step.from) {
				codex = &step.to
			}
		}
	}
	if pi != nil {
		for _, step := range piChain {
			if step.seq > plan.piAfterSeq && pi.Equal(step.from) {
				pi = &step.to
			}
		}
	}
	return codex, pi
}

func (a *App) projectPlanDrift(fresh Scan, plan *ExposureConfirm, codex *projection.CodexConfigSnapshot, pi *projection.PiConfigSnapshot) (projection.ProjectTarget, p.Issue, error) {
	for _, t := range plan.Impact.Targets {
		if !slices.Contains(fresh.InstalledHosts, t.Claim.Host) {
			return projection.ProjectTarget{}, p.Issue{}, fmt.Errorf("%s 无可用的宿主程序。上次确认已失效，请恢复程序后重新选择。", t.Claim.Host)
		}
	}
	projector := a.projector()
	current := projectUses(fresh, plan.Impact.Scope, plan.ProjectUses, func(targets map[projection.ProjectTarget]string) map[projection.ProjectTarget]projection.ProjectConfig {
		return projector.InspectProjectConfigsChecked(targets, codex, pi)
	})
	for _, t := range plan.Impact.Targets {
		key := projectUseTarget(plan.Impact.Scope.Workspace, t)
		got, ok := (*current)[key]
		blocked := got.BlocksConfirmation()
		if blocked || !ok || got != plan.ProjectUses[key] {
			err := fmt.Errorf("%s · %s 的项目入口、登记或实际配置已变化。上次确认已失效，请重新选择。", key.Dir, key.Host)
			if blocked {
				if got.Malformed() {
					host := "Codex"
					if key.Host == p.Pi {
						host = "Pi"
					}
					got.Gap.Reason = host + " " + got.Gap.Reason + "。请修复或移走该文件后重试。"
					if plan.ProjectUses[key].Malformed() {
						err = errProjectConfigAlreadyMalformed
					}
				}
				return key, got.Gap, err
			}
			if got.Gap.Reason != "" {
				host := "Codex"
				if key.Host == p.Pi {
					host = "Pi"
				}
				err = fmt.Errorf("%s　%s %s。%w", got.Gap.Path, host, got.Gap.Detail(), err)
			}
			return key, p.Issue{}, err
		}
	}
	return projection.ProjectTarget{}, p.Issue{}, nil
}

func projectUseTarget(workspace p.CanonicalPath, target p.InstallTarget) projection.ProjectTarget {
	return projection.ProjectTarget{SurfaceScope: p.SurfaceScope{Workspace: workspace, Host: target.Claim.Host}, Dir: p.CanonicalPath(target.Path)}
}
