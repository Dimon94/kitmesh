package projection_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestInspectProjectConfigsPiManualOnlyWorkspace(t *testing.T) {
	f := newProjectFixture(t)
	impact := f.impact(f.a, p.Pi, map[string]p.ExposureLevel{"beta": p.ManualOnly})
	allVerified(t, f.proj.ApplyProject(impact, p.Records{}), 1)
	target := projection.ProjectTarget{SurfaceScope: impact.Scope, Dir: p.CanonicalPath(impact.Targets[0].Path)}
	targets := map[projection.ProjectTarget]string{target: "beta"}
	if got := f.proj.InspectProjectConfigs(targets)[target]; got != (projection.ProjectConfig{Level: p.ManualOnly}) {
		t.Fatalf("有效工作区应读回仅手动：%+v", got)
	}

	cfgPath := filepath.Join(f.l.Home, ".pi", "agent", "kitmesh-project-skills.json")
	file := filepath.Join(string(target.Dir), "SKILL.md")
	var cfg struct {
		Skills    map[string]string            `json:"skills"`
		SkillMeta map[string]map[string]string `json:"skillMeta"`
	}
	if err := json.Unmarshal([]byte(read(t, cfgPath)), &cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"missing", "other-workspace"} {
		t.Run(name, func(t *testing.T) {
			delete(cfg.SkillMeta[file], "projectRoot")
			if name == "other-workspace" {
				cfg.SkillMeta[file]["projectRoot"] = f.b
			}
			body, err := json.Marshal(cfg)
			if err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, cfgPath, string(body))
			got := f.proj.InspectProjectConfigs(targets)[target]
			if got.Level != "" || got.Gap.Path != cfgPath || !strings.Contains(got.Gap.Reason, "工作区不符") {
				t.Fatalf("仅手动的工作区不符应读回缺口：%+v", got)
			}
		})
	}
}
