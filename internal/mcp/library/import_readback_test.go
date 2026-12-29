//go:build darwin || linux

package library_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/personal"
)

type readbackSource struct{ mcp.Projection }

func (readbackSource) Enumerate(host mcp.AgentHost) (mcp.PersonalEntries, error) {
	out := mcp.PersonalEntries{Host: host, Path: "synthetic", State: mcp.HostNotConfigured}
	if host == personal.Codex {
		// 空扩展映射写入时省略，读回内容与确认内容不同。
		def := definition.Definition{Name: "demo", Link: definition.Stdio{Command: "demo"}, Extra: map[string]json.RawMessage{}}
		out.State = mcp.HostListed
		out.Entries = []mcp.PersonalEntry{{Key: def.Name, Enabled: true, Origin: mcp.DirectPersonal, Digest: "synthetic", Definition: &def}}
	}
	return out, nil
}

func TestImportReadbackKeepsOriginal(t *testing.T) {
	loc := personal.Locations{Home: t.TempDir(), ConfigDir: t.TempDir()}
	path := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json")
	const original = "{}"
	must(t, os.MkdirAll(filepath.Dir(path), 0700))
	must(t, os.WriteFile(path, []byte(original), 0600))
	src := readbackSource{}
	lib := library.New(loc, src)
	d := library.NewDiscovery(loc, src, lib)
	row := rows(d.Sources(allHosts))["demo"]
	g, err := d.Confirm(row.Selection)
	must(t, err)
	res, err := lib.(mcp.SourceLibrary).Import(g)
	if res.Status != mcp.Rejected || res.ServerID != "" || failure(t, err, mcp.ReadFailed) == nil {
		t.Fatal("读回不一致未被拒绝")
	}
	raw, err := os.ReadFile(path)
	must(t, err)
	if string(raw) != original {
		t.Fatal("Import 返回 Rejected 却已替换原登记")
	}
}
