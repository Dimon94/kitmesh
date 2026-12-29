package projection

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// #278 M03-S6/S8：分配给 Codex 后正常撤回或整份恢复，个人配置回到原字节。
func TestM03CodexAssignThenWithdrawKeepsBytes(t *testing.T) {
	samples := map[string]string{
		"trailing-newline": "model = \"o3\"\n\n[mcp_servers.other]\ncommand = \"other\"\n",
		"no-newline":       "model = \"o3\"\n\n[mcp_servers.other]\ncommand = \"other\"",
		"blank-lines":      "model = \"o3\"\n\n[mcp_servers.other]\ncommand = \"other\"\n\n\n",
		"crlf-no-newline":  "model = \"o3\"\r\n[mcp_servers.other]\r\ncommand = \"other\"",
		"only-this":        "",
	}
	for name, before := range samples {
		for _, undo := range []string{"withdraw", "restore"} {
			t.Run(name+"/"+undo, func(t *testing.T) {
				loc := testkit.New(t)
				t.Chdir(t.TempDir())
				t.Setenv("HOME", loc.Home)
				t.Setenv("CODEX_HOME", filepath.Join(loc.Home, ".codex"))
				path := filepath.Join(loc.Home, ".codex", "config.toml")
				testkit.Write(t, path, before)
				hosts := New(loc)
				target := mcp.PersonalTarget{Host: personal.Codex, ServerID: "A", Name: "demo", Operation: mcp.OperationID{ID: "assign"}}
				server := mcp.LocalServer{ID: "A", Definition: definition.Definition{Name: "demo", Link: definition.Stdio{Command: "never-start", Args: []string{"blue sky", ""}}}}
				created := apply(t, hosts, mcp.PersonalChange{Target: target, Desired: &server})
				if read(t, path) == before {
					t.Fatal("分配未写入 Codex 配置")
				}
				if undo == "withdraw" {
					created.Operation.ID = "edit"
					server.Definition.Link = definition.Stdio{Command: "never-start", Args: []string{"green"}}
					created = apply(t, hosts, mcp.PersonalChange{Target: created, Desired: &server})
					created.Operation.ID = "withdraw"
					apply(t, hosts, mcp.PersonalChange{Target: created})
				} else {
					fact, err := New(loc).RestoreLastWrite(personal.Codex, mcp.OperationID{ID: "undo", RestoreOf: "assign"})
					if err != nil || fact.Evidence != mcp.Written || fact.State != mcp.Missing {
						t.Fatalf("整份恢复未完成 %v", err)
					}
				}
				if after := read(t, path); after != before {
					t.Fatalf("撤回后字节不同\nwant %q\ngot  %q", before, after)
				}
				if _, err := os.Stat(filepath.Join(loc.Home, "never-start")); !os.IsNotExist(err) {
					t.Fatal("意外创建命令文件")
				}
			})
		}
	}
}
