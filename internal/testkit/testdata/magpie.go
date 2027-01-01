// 仅实现隔离样本用到的 Magpie 命令。所有读写都限定在替身程序所在的临时 Home。
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const manifest = ".config/magpie/library.json"
const library = ".config/magpie/library/skills"

var roots = map[string]string{"codex": ".codex/skills", "claude": ".claude/skills", "cursor": ".cursor/skills"}

type skill struct {
	Name    string          `json:"name"`
	Agents  []string        `json:"agents"`
	OffHere bool            `json:"offHere,omitempty"`
	Source  json.RawMessage `json:"source,omitempty"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home := filepath.Dir(filepath.Dir(exe))
	if os.Getenv("HOME") != home || os.Getenv("XDG_CONFIG_HOME") != filepath.Join(home, ".config") {
		return errors.New("需要样本 Home 和配置目录")
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := root.ReadFile(manifest)
	if err != nil {
		return err
	}
	var list struct {
		Skills []skill `json:"skills"`
	}
	if err = json.Unmarshal(data, &list); err != nil {
		return err
	}
	if slices.Equal(args, []string{"library"}) {
		fmt.Println("Skills")
		for _, s := range list.Skills {
			agents := strings.Join(s.Agents, ", ")
			if agents == "" {
				agents = "no agent"
			}
			fmt.Printf("  %s → %s\n", s.Name, agents)
			if s.OffHere {
				fmt.Println("    off on this computer · magpie library skill on-here " + s.Name)
			}
		}
		return nil
	}
	bad := errors.New("无效的 Magpie 样本命令或分发名")
	if len(args) < 4 || args[0] != "library" || args[1] != "skill" {
		return bad
	}
	op, name := args[2], args[3]
	if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.HasPrefix(name, ".") {
		return bad
	}
	i := slices.IndexFunc(list.Skills, func(s skill) bool { return s.Name == name })
	dir := filepath.Join(library, name)
	var old, next []string
	switch {
	case op == "agents" && len(args) == 5 && i >= 0:
		old = list.Skills[i].Agents
		next = []string{}
		if args[4] != "none" {
			next = strings.Split(args[4], ",")
		}
		for _, id := range next {
			if roots[id] == "" {
				return bad
			}
		}
		list.Skills[i].Agents = next
	case op == "rm" && len(args) == 4 && i >= 0:
		old = list.Skills[i].Agents
		list.Skills = slices.Delete(list.Skills, i, i+1)
	case op == "take-over" && len(args) == 4 && i < 0:
		for _, id := range []string{"claude", "codex", "cursor"} {
			entry := filepath.Join(roots[id], name)
			if info, e := root.Lstat(entry); e == nil && info.IsDir() {
				if _, err = root.Stat(filepath.Join(entry, "SKILL.md")); err != nil {
					return err
				}
				if err = root.Rename(entry, dir); err != nil {
					return err
				}
				next = []string{id}
				break
			}
		}
		if len(next) == 0 {
			return bad
		}
		list.Skills = append(list.Skills, skill{Name: name, Agents: next})
	default:
		return bad
	}
	log, err := root.OpenFile("magpie.calls", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	if _, err = fmt.Fprintln(log, strings.Join(args, " ")); err != nil {
		return err
	}
	for _, id := range old {
		if slices.Contains(next, id) {
			continue
		}
		entry := filepath.Join(roots[id], name)
		if dest, e := root.Readlink(entry); e == nil && filepath.Join(roots[id], dest) == dir {
			if err = root.Remove(entry); err != nil {
				return err
			}
		}
	}
	if op == "rm" {
		if err = root.RemoveAll(dir); err != nil {
			return err
		}
	}
	for _, id := range next {
		if slices.Contains(old, id) {
			continue
		}
		target, err := filepath.Rel(roots[id], dir)
		if err != nil {
			return err
		}
		if err = root.Symlink(target, filepath.Join(roots[id], name)); err != nil {
			return err
		}
	}
	data, err = json.Marshal(list)
	if err != nil {
		return err
	}
	return root.WriteFile(manifest, data, 0600)
}
