//go:build darwin || linux

package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

func TestRegistryPrivateFiles(t *testing.T) {
	dir := t.TempDir()
	f, err := registryTemp(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	l := library{path: filepath.Join(dir, "registry.json")}
	if failure := l.store(&registry{}); failure != nil {
		t.Fatal(failure)
	}
	for _, path := range []string{f.Name(), l.path} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("登记或临时文件权限不符")
		}
	}
}

func TestImportReadbackKeepsOriginal(t *testing.T) {
	l := library{path: filepath.Join(t.TempDir(), "registry.json")}
	const original = "{}"
	if err := os.WriteFile(l.path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	// 空扩展映射经 omitempty 省略，读回与写入不一致。
	db := &registry{}
	server := mcp.LocalServer{
		ID: "demo", Assignments: map[mcp.AgentHost]struct{}{},
		Definition: definition.Definition{
			Name: "demo", Link: definition.Stdio{Command: "demo"},
			Extra: map[string]json.RawMessage{},
		},
	}
	rec := db.set(&mcp.Entry{Server: server}, server.ID)
	if failure := l.storeChecked(db, rec); failure == nil || failure.Code != mcp.ReadFailed {
		t.Fatal("漏字段仍替换登记")
	}
	raw, err := os.ReadFile(l.path)
	if err != nil || string(raw) != original {
		t.Fatal("读回失败未保留原登记")
	}
}
