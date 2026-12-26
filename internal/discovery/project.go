package discovery

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Dimon94/kitmesh/internal/personal"
)

// ProjectRoot 每次按当前目录判定资格。旧登记失联时由调用方保留原记录。
func ProjectRoot(home, path string) (personal.RegisteredRoot, error) {
	var empty personal.RegisteredRoot
	if !filepath.IsAbs(path) {
		return empty, fmt.Errorf("项目路径 %q 不是绝对路径。请选择项目文件夹。", path)
	}
	dir, err := openDirectory(path)
	if err != nil {
		return empty, fmt.Errorf("无法打开项目文件夹 %s。请选择存在且可读取的目录。%w", path, err)
	}
	defer dir.Close()
	actual, err := directoryPath(dir)
	if err != nil {
		return empty, fmt.Errorf("无法定位项目文件夹 %s。请检查链接后再选。%w", path, err)
	}
	info, err := dir.Stat()
	if err != nil {
		return empty, fmt.Errorf("无法读取目录信息 %s。请检查访问权限。%w", path, err)
	}
	// 登记要求规范化的绝对路径。折叠链接后的 .. 可能选中另一个目录。
	found := filepath.Clean(path)
	if found != path {
		if clean, err := os.Stat(found); err != nil || !os.SameFile(info, clean) {
			found = actual
		}
	}
	if filepath.Dir(found) == found || filepath.Dir(actual) == actual {
		return empty, fmt.Errorf("%s 是卷根目录。请选择具体项目文件夹。", path)
	}
	matches := func(p string) bool {
		if found == p || actual == p {
			return true
		}
		other, err := os.Stat(p)
		return err == nil && os.SameFile(info, other)
	}
	if matches(home) {
		return empty, fmt.Errorf("%s 是用户主目录。请选择具体项目文件夹。", path)
	}
	for _, root := range Roots(home) {
		// 链接两侧的父目录都受限。逐级核对也能识别 skills 尚未创建的宿主目录。
		resolved, _ := filepath.EvalSymlinks(root.Path)
		for _, start := range []string{root.Path, resolved} {
			for p := start; p != "" && p != filepath.Dir(p); p = filepath.Dir(p) {
				if matches(p) {
					return empty, fmt.Errorf("%s 是个人技能目录或其上级目录。请选择其他项目文件夹。", path)
				}
			}
		}
	}
	return personal.RegisteredRoot{Path: personal.CanonicalPath(actual), AsFound: found}, nil
}
