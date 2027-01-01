package takeover_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestS4OfficialMagpie(t *testing.T) {
	path := os.Getenv("KITMESH_TEST_OFFICIAL_MAGPIE")
	if path == "" {
		t.Skip("设置 KITMESH_TEST_OFFICIAL_MAGPIE 运行隔离官方进程")
	}
	l := testkit.New(t)
	l.ConfigDir = filepath.Join(l.Home, ".config")
	t.Setenv("HOME", l.Home)
	t.Setenv("USERPROFILE", l.Home)
	library := filepath.Join(l.ConfigDir, "magpie")
	modules := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	testkit.SourceHosts(t, l, "claude", "codex", "pi", "agy")
	cli := takeover.MagpieCLI{Locations: l, Executable: path}
	take := takeover.New(l, modules, cli, records{}, nil)
	hosts := []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity}
	roots := []string{".claude/skills", ".codex/skills", ".pi/agent/skills", ".gemini/config/skills"}
	name := "m09-four-hosts"
	dir := filepath.Join(library, "library", "skills", name)
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: 官方隔离样本\n---\n正文\n")
	testkit.Write(t, filepath.Join(dir, "resource.txt"), "资源")
	link(t, "resource.txt", filepath.Join(dir, "resource-link"))
	manifest := filepath.Join(library, "library.json")
	payload, err := json.Marshal(map[string]any{"skills": []map[string]any{{"name": name, "agents": []string{}}}})
	ok(t, err)
	testkit.Write(t, manifest, string(payload))
	ok(t, cli.SetAgents(name, []string{"claude", "codex", "pi", "agy"}))
	before := bytesAt(t, manifest)
	list, err := cli.Library()
	ok(t, err)
	if !strings.Contains(list, name+" → ") || strings.Contains(list, "sample") || !slices.Equal(before, bytesAt(t, manifest)) {
		t.Fatalf("官方只读入口越过样本或修改了清单：%s", list)
	}
	s, err := take.Preview(p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{p.DistributionID(name): hosts}})
	ok(t, err)
	if len(s.Items) != 1 {
		t.Fatalf("隔离预览记录数 %d", len(s.Items))
	}
	item := s.Items[0]
	if !slices.Contains(item.RevokedAgentNames, "agy") || !slices.Equal(item.RevokedAgentNames, item.OriginalAgents) ||
		len(s.Impact.Targets) != 4 || !item.WasRemovedFromMagpie {
		t.Fatalf("四宿主或原别名未保留：%+v", item)
	}
	secured, err := take.Secure(item, filepath.Join(s.BackupDirectory, "official"))
	ok(t, err)
	item.Distribution = secured
	for _, path := range []string{secured.BackupSourcePath, string(secured.RelocatedSourcePath)} {
		target, err := os.Readlink(filepath.Join(path, "resource-link"))
		ok(t, err)
		if target != "resource.txt" || string(bytesAt(t, filepath.Join(path, "resource.txt"))) != "资源" {
			t.Fatalf("副本链接或资源不一致：%s", path)
		}
	}
	d, err := take.Revoke(item, nil)
	ok(t, err)
	absent(t, dir)
	for _, root := range roots {
		absent(t, filepath.Join(l.Home, root, name))
	}
	ok(t, take.Restore(d))
	for _, root := range roots {
		if string(bytesAt(t, filepath.Join(l.Home, root, name, "resource.txt"))) != "资源" {
			t.Fatalf("未恢复宿主 %s", root)
		}
	}
}
