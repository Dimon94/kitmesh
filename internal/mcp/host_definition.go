package mcp

import (
	"maps"
	"slices"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
)

// HostDefinitionFailure 只判断签版的宿主表达能力。配置归属和写入时点仍由 Projection 核对。
func HostDefinitionFailure(host AgentHost, d definition.Definition) *Failure {
	var name string
	switch host {
	case personal.Codex:
		name = "Codex"
	case personal.Pi:
		name = "Pi"
	case personal.Antigravity:
		name = "Antigravity"
	default:
		return nil
	}
	link, local := d.Link.(definition.Stdio)
	if !local {
		return &Failure{Code: InvalidField, Field: "type", Reason: name + " 暂不支持此连接类型。",
			Remedy: "请使用 stdio，或先撤回该宿主的分配。"}
	}
	if d.TimeoutMS != nil {
		return &Failure{Code: InvalidField, Field: "timeout", Reason: name + " 暂不能保留此显式超时。",
			Remedy: "请省略超时，或先撤回该宿主的分配。"}
	}
	if host == personal.Antigravity && len(link.Env) != 0 {
		return &Failure{Code: InvalidField, Field: "env", Reason: "Antigravity 的环境变量展开尚未核实。",
			Remedy: "请移除环境变量，或先撤回该宿主的分配。"}
	}
	if host == personal.Codex {
		for _, key := range slices.Sorted(maps.Keys(link.Env)) {
			if link.Env[key] != "${"+key+"}" {
				return &Failure{Code: InvalidField, Field: "env." + key, Reason: "Codex 只转发同名变量。",
					Remedy: "请改用同名引用，或先撤回 Codex 的分配。"}
			}
		}
	}
	return nil
}
