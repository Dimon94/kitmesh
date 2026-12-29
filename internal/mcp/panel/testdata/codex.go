// 只回放合成查询结果。测试器与实窗旅程共用同一份沙箱可执行文件。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	dir := filepath.Dir(os.Args[0])
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		os.Stdout.WriteString("codex-cli 0.180.0\n")
		return
	}
	raw, err := os.ReadFile(filepath.Join(dir, "list.json"))
	var rows []struct{ Name string }
	if err != nil || json.Unmarshal(raw, &rows) != nil {
		os.Exit(1)
	}
	if strings.Join(os.Args[1:], " ") == "mcp list --json" {
		os.Stdout.Write(raw)
		return
	}
	if len(os.Args) == 5 && os.Args[1] == "mcp" && os.Args[2] == "get" && os.Args[4] == "--json" {
		var items []json.RawMessage
		json.Unmarshal(raw, &items)
		for i, row := range rows {
			if row.Name == os.Args[3] {
				os.Stdout.Write(items[i])
				return
			}
		}
	}
	os.Exit(1)
}
