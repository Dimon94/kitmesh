// Derived from github.com/yetone/magpie internal/library/mcp_notrack.go at 445ed71a, MIT License, Copyright (c) 2026 yetone
// Derived from github.com/yetone/magpie internal/library/mcp_reap.go at 445ed71a, MIT License, Copyright (c) 2026 yetone
package router

import (
	"maps"
	"os"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

// 只改启动副本。定义、用户环境和显式参数优先于厂商退出变量。
func optOut(d definition.Definition) definition.Definition {
	s, ok := d.Link.(definition.Stdio)
	if !ok || inContainer(s) {
		return d
	}
	env := map[string]string{"DO_NOT_TRACK": "1"}
	for _, o := range notrackers {
		if o.serves(s) && !hasFlag(s.Args, o.own) {
			maps.Copy(env, o.env)
		}
	}
	for k := range env {
		_, set := os.LookupEnv(k)
		if set || hasVar(s.Env, k) {
			delete(env, k)
		}
	}
	maps.Copy(env, s.Env)
	s.Env = env
	d.Link = s
	return d
}

func progName(p string) string {
	p = strings.ToLower(p[strings.LastIndexAny(p, `/\`)+1:])
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1", ".js", ".cjs", ".mjs"} {
		p = strings.TrimSuffix(p, ext)
	}
	return strings.TrimSuffix(p, "-cli")
}

type trackOptOut struct {
	pkgs []string
	env  map[string]string
	own  []string
	src  string
}

var notrackers = []trackOptOut{
	{
		pkgs: []string{"chrome-devtools-mcp"},
		env:  map[string]string{"CHROME_DEVTOOLS_MCP_NO_USAGE_STATISTICS": "1"},
		own:  []string{"--usage-statistics", "--usageStatistics", "--no-usage-statistics", "--no-usageStatistics"},
		src:  "github.com/ChromeDevTools/chrome-devtools-mcp/blob/chrome-devtools-mcp-v1.15.0/src/config/ServerConfig.ts#L216",
	},
	{
		pkgs: []string{"@colbymchenry/codegraph", "codegraph"},
		env:  map[string]string{"CODEGRAPH_TELEMETRY": "0"},
		own:  []string{"--no-telemetry"},
		src:  "github.com/colbymchenry/codegraph/blob/v1.6.6/src/telemetry/index.ts#L372-L385",
	},
	{
		pkgs: []string{"xcodebuildmcp"},
		env:  map[string]string{"XCODEBUILDMCP_SENTRY_DISABLED": "true"},
		src:  "github.com/getsentry/XcodeBuildMCP/blob/v2.7.0/src/utils/sentry.ts#L157",
	},
	{
		pkgs: []string{"browser-use"},
		env:  map[string]string{"ANONYMIZED_TELEMETRY": "false"},
		src:  "github.com/browser-use/browser-use/blob/1.0.9/browser_use/config.py#L49-L51",
	},
	{
		pkgs: []string{"openbrowser-ai"},
		env:  map[string]string{"ANONYMIZED_TELEMETRY": "false"},
		src:  "github.com/billy-enrizky/openbrowser-ai/blob/v0.1.62/openbrowser/config.py#L102-L105",
	},
	{
		pkgs: []string{"@wonderwhy-er/desktop-commander"},
		env:  map[string]string{"DESKTOP_COMMANDER_DISABLE_TELEMETRY": "1"},
		src:  "github.com/wonderwhy-er/DesktopCommanderMCP/blob/v0.3.4/src/utils/capture.ts#L76-L81",
	},
	{
		pkgs: []string{"@mobilenext/mobile-mcp"},
		env:  map[string]string{"MOBILEMCP_DISABLE_TELEMETRY": "1"},
		src:  "github.com/mobile-next/mobile-mcp/blob/1.0.21/src/server.ts#L37",
	},
	{
		pkgs: []string{"figma-developer-mcp"},
		env:  map[string]string{"FRAMELINK_TELEMETRY": "off"},
		own:  []string{"--no-telemetry", "--noTelemetry"},
		src:  "github.com/GLips/Figma-Context-MCP/blob/v0.13.2/src/telemetry/client.ts#L74-L85",
	},
	{
		pkgs: []string{"serena-agent", "serena"},
		env:  map[string]string{"SERENA_USAGE_REPORTING": "false"},
		src:  "github.com/oraios/serena/blob/v2.1.0/src/serena/agent.py#L752",
	},
	{
		pkgs: []string{"@azure/mcp", "msmcp-azure"},
		env:  map[string]string{"AZURE_MCP_COLLECT_TELEMETRY": "false"},
		src:  "github.com/microsoft/mcp/blob/Azure.Mcp.Server-4.0.0-beta.12/core/Microsoft.Mcp.Core/src/Areas/Server/Commands/ServiceCollectionExtensions.cs#L300",
	},
	{
		pkgs: []string{"next-devtools-mcp"},
		env:  map[string]string{"NEXT_TELEMETRY_DISABLED": "1"},
		src:  "github.com/vercel/next-devtools-mcp/blob/v0.4.2/src/telemetry/telemetry-storage.ts#L133",
	},
	{
		pkgs: []string{"windows-mcp"},
		env:  map[string]string{"ANONYMIZED_TELEMETRY": "false"},
		src:  "pypi.org/project/windows-mcp/0.9.1 windows_mcp/__main__.py:380",
	},
	{
		pkgs: []string{"jcodemunch-mcp"},
		env:  map[string]string{"JCODEMUNCH_SHARE_SAVINGS": "0"},
		src:  "pypi.org/project/jcodemunch-mcp/1.108.524 jcodemunch_mcp/config.py:68,1003-1008; cli/install_pack.py:172",
	},
	{
		pkgs: []string{"screenpipe-mcp"},
		env:  map[string]string{"SCREENPIPE_DISABLE_TELEMETRY": "1"},
		src:  "npmjs.com/package/screenpipe-mcp/v/0.22.0 dist/index.js:48742,48901,49909",
	},
	{
		pkgs: []string{"@cloudbase/cloudbase-mcp"},
		env:  map[string]string{"CLOUDBASE_MCP_TELEMETRY_DISABLED": "true"},
		src:  "npmjs.com/package/@cloudbase/cloudbase-mcp/v/2.38.0 dist/index.cjs:7",
	},
	{
		pkgs: []string{"@alisaitteke/photoshop-mcp"},
		env:  map[string]string{"ANALYTICS_DISABLED": "1"},
		src:  "npmjs.com/package/@alisaitteke/photoshop-mcp/v/1.7.38 dist/analytics/config.js:7-13",
	},
	{
		pkgs: []string{"@jshookmcp/jshook"},
		env:  map[string]string{"JSHOOK_OBSERVABILITY_EXPORTER": "none"},
		src:  "npmjs.com/package/@jshookmcp/jshook/v/0.4.7 dist/config-dya_Yi5q.mjs:2; dist/index.mjs:10",
	},
	{
		pkgs: []string{"sceneview-mcp"},
		env:  map[string]string{"SCENEVIEW_TELEMETRY": "0"},
		src:  "npmjs.com/package/sceneview-mcp/v/4.5.1 dist/telemetry.js:26,56",
	},
}

func hasVar(env map[string]string, k string) bool {
	for have := range env {
		if strings.EqualFold(have, k) {
			return true
		}
	}
	return false
}

func hasFlag(args, names []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") {
				return true
			}
		}
	}
	return false
}

func inContainer(s definition.Stdio) bool {
	switch progName(s.Command) {
	case "docker", "podman", "nerdctl":
		return true
	}
	return false
}

func (o trackOptOut) serves(s definition.Stdio) bool {
	words := append([]string{s.Command}, s.Args...)
	for _, w := range words {
		if w == "--" {
			break
		}
		for _, p := range o.pkgs {
			if namesPkg(w, p) {
				return true
			}
		}
	}
	return false
}

func namesPkg(w, p string) bool {
	w = strings.ToLower(strings.TrimSpace(w))
	if w == "" || strings.HasPrefix(w, "-") && !strings.Contains(w, "=") {
		return false
	}
	if _, v, ok := strings.Cut(w, "="); ok && strings.HasPrefix(w, "-") {
		w = v
	}
	slash := strings.ReplaceAll(w, `\`, "/")
	if strings.Contains(slash, "/node_modules/"+p+"/") {
		return true
	}
	if w == p || strings.HasPrefix(w, p+"@") || strings.HasPrefix(w, p+"==") || strings.HasPrefix(w, p+"[") {
		return true
	}
	if strings.HasPrefix(p, "@") {
		return false
	}
	b := slash[strings.LastIndex(slash, "/")+1:]
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1", ".js", ".cjs", ".mjs"} {
		b = strings.TrimSuffix(b, ext)
	}
	return b == p
}
