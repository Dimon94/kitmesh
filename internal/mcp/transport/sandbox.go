package transport

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// isolatedKeys 是 Transport 为每次 stdio 会话独占设置的目录变量，定义不得显式提供。
var isolatedKeys = []string{
	"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA",
	"XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME",
	"TMPDIR", "TMP", "TEMP",
}

// isolationConflict 在展开引用和启动前按本平台的变量名大小写规则检查隔离键。
// 冲突只报键名和移除建议，不读取变量值。
func isolationConflict(env map[string]string) *Failure {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		for _, reserved := range isolatedKeys {
			if key == reserved || (runtime.GOOS == "windows" && strings.EqualFold(key, reserved)) {
				return &Failure{Stage: StageLookup, Category: IsolationConflict, Variable: key, Remedy: "请从定义中移除此环境变量，KitMesh 为每次测试提供独立目录。"}
			}
		}
	}
	return nil
}

// sandbox 是一次会话独占的根目录，用户、应用数据、临时与工作目录都在其下。
type sandbox struct {
	root string
	work string
	env  []string
}

func newSandbox() (*sandbox, error) {
	root, err := os.MkdirTemp("", "kitmesh-mcp-")
	if err != nil {
		return nil, err
	}
	box := &sandbox{root: root, work: filepath.Join(root, "work")}
	dirs := map[string][]string{
		"home":    {"HOME", "USERPROFILE"},
		"appdata": {"APPDATA"},
		"local":   {"LOCALAPPDATA"},
		"config":  {"XDG_CONFIG_HOME"},
		"data":    {"XDG_DATA_HOME"},
		"cache":   {"XDG_CACHE_HOME"},
		"tmp":     {"TMPDIR", "TMP", "TEMP"},
		"work":    nil,
	}
	for name, keys := range dirs {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			return box, err
		}
		for _, key := range keys {
			box.env = append(box.env, key+"="+dir)
		}
	}
	return box, nil
}
