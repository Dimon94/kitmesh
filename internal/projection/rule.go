package projection

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const rulePrefix = "<!-- kitmesh:skill-discovery:"
const ruleEnd = "<!-- kitmesh:skill-discovery:end -->"

func ruleBlock(guidance, origin string) []byte {
	return []byte(rulePrefix + origin + " -->\n" + guidance + "\n" + ruleEnd + "\n")
}

func ruleRead(path, guidance string) ([]byte, bool, error) {
	data, err := readRegular(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	start := bytes.Index(data, []byte(rulePrefix))
	if start < 0 && !bytes.Contains(data, []byte(guidance)) {
		return data, false, nil
	}
	if start >= 0 {
		line, _, _ := strings.Cut(string(data[start:]), "\n")
		origin := strings.TrimSuffix(strings.TrimPrefix(line, rulePrefix), " -->")
		var feeds int
		_, scanErr := fmt.Sscanf(origin, "appended:%d", &feeds)
		validOrigin := origin == "created" || origin == "appended" || scanErr == nil && feeds >= 0 && origin == fmt.Sprintf("appended:%d", feeds)
		block := ruleBlock(guidance, origin)
		if validOrigin && bytes.HasPrefix(data[start:], block) && bytes.Count(data, []byte(rulePrefix)) == 2 &&
			bytes.Count(data, []byte(guidance)) == 1 {
			return data, true, nil
		}
	}
	return nil, false, blocked(path, "个人规则中的 KitMesh 标记或指引冲突。请保留原文并恢复受管段后重新确认。")
}

// appendRule 保留同一规则文件的所有权、权限和扩展属性。
func appendRule(path, guidance string, before []byte) error {
	if before == nil {
		return writeArtifact(artifact{path: path, data: ruleBlock(guidance, "created")})
	}
	prior, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !prior.Mode().IsRegular() {
		return blocked(path, "个人规则已被占用。请恢复普通文件后重新确认。")
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND|noFollow, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(prior, info) || !singleLink(file, info) {
		return blocked(path, "个人规则已被链接或占用。请恢复独占的普通文件后重新确认。")
	}
	current, err := io.ReadAll(file)
	if err != nil || !bytes.Equal(before, current) {
		return blocked(path, "个人规则已变化。请保留当前原文并重新确认。")
	}
	feeds := len(before) - len(bytes.TrimRight(before, "\n"))
	body := append([]byte("\n\n"), ruleBlock(guidance, fmt.Sprintf("appended:%d", feeds))...)
	_, err = file.Write(body)
	return err
}
