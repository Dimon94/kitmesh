package library

import (
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/library/policy"
)

func validatePolicy(c mcp.Change) *mcp.Failure {
	for name, rule := range c.ToolPolicy.Tools {
		if strings.TrimSpace(name) == "" {
			return fieldError("tool", "工具名为空。", "请选择工具。")
		}
		schema := policy.Parse(c.InputSchemas[name])
		for key, value := range rule.Defaults {
			if policy.Credential(key, value) {
				return fieldError("defaults", "缺省值不能保存凭据。", "请移除凭据。")
			}
			if !schema.Accepts(key, value) {
				return fieldError("defaults", "缺省值与工具参数定义不符或无法离线校验。", "请重新列举工具并核对字段和类型。")
			}
		}
	}
	return nil
}
