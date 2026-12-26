package testkit

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// NewSource 在宿主发现根之外提交两条带资源的技能。origin 只作标识。
func NewSource(t testing.TB) (p.Locations, p.Checkout) {
	t.Helper()
	locations := New(t)
	root := filepath.Join(locations.Home, "source")
	for _, name := range []string{"alpha", "beta"} {
		dir := filepath.Join(root, name)
		Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: 阅读 "+name+" 资源\n---\n"+name+"\n")
		Write(t, filepath.Join(dir, "resource.txt"), name+" 资源\n")
	}
	Repository(t, root, "https://example.invalid/Demo/Repo.git")
	return locations, p.Checkout{Source: "example.invalid/Demo/Repo", Root: p.CanonicalPath(root)}
}

// SourceHosts 将本测试的 PATH 限于隔离目录，按需追加命令。须在 Git 操作后调用。
func SourceHosts(t testing.TB, locations p.Locations, commands ...string) {
	t.Helper()
	bin := filepath.Join(locations.Home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	for _, name := range commands {
		path := filepath.Join(bin, name)
		body := "#!/bin/sh\necho " + name + "\n"
		if runtime.GOOS == "windows" {
			path += ".cmd"
			body = "@echo " + name + "\r\n"
		}
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}
