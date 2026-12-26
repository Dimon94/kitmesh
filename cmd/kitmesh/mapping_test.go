package main

import (
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func TestMappingFeedbackS5S6(t *testing.T) {
	const path = "/copy"
	r := &app.MappingReceipt{MappingEvent: audit.MappingEvent{Path: path, Outcome: audit.MappingCreated, Target: p.SkillID{Source: "github.com/Demo/one"}}}
	m := app.SkillReadModel{Scan: app.Scan{Mapping: r, Outcome: p.Complete, Catalog: p.Catalog{Mappings: map[p.CanonicalPath]p.MappingResult{path: {State: p.Unverified}}}}}
	m.Projects.Outcome = p.Failed
	if text := mappingMessage(m); !strings.Contains(text, "已保存，尚未核实") || !strings.Contains(text, "重新扫描") {
		t.Fatal(text)
	}
	m.Projects.Outcome = p.Complete
	m.Catalog.Mappings[path] = p.MappingResult{State: p.Invalid, Reason: "未找到目标来源。请恢复来源目录后重新扫描。"}
	if text := mappingMessage(m); !strings.Contains(text, "恢复来源目录") || strings.Contains(text, "已核实") {
		t.Fatal(text)
	}
	if label := mappingTarget(r.Target); !strings.Contains(label, "来源根目录") || !strings.Contains(label, "github.com/Demo/one") {
		t.Fatal(label)
	}
}
