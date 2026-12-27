package projection

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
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
	segment, err := ruleSegment(path, guidance, data)
	return data, segment != nil, err
}

type managedRule struct {
	start, end int
	created    bool
}

func ruleSegment(path, guidance string, data []byte) (*managedRule, error) {
	start := bytes.Index(data, []byte(rulePrefix))
	if start < 0 && !bytes.Contains(data, []byte(guidance)) && !bytes.Contains(data, []byte("<!-- kitmesh:skill-discovery")) {
		return nil, nil
	}
	if start >= 0 {
		line, _, _ := strings.Cut(string(data[start:]), "\n")
		origin := strings.TrimSuffix(strings.TrimPrefix(line, rulePrefix), " -->")
		value, appended := strings.CutPrefix(origin, "appended:")
		feeds, err := strconv.Atoi(value)
		numbered := appended && err == nil && feeds >= 0 && value == strconv.Itoa(feeds)
		block := ruleBlock(guidance, origin)
		if (origin == "created" || origin == "appended" || numbered) && bytes.HasPrefix(data[start:], block) &&
			bytes.Count(data, []byte("<!-- kitmesh:skill-discovery")) == 2 && bytes.Count(data, []byte(guidance)) == 1 {
			end := start + len(block)
			if numbered {
				prefix := data[:start]
				present := len(prefix) - len(bytes.TrimRight(prefix, "\n"))
				start -= min(2, max(0, present-feeds))
			}
			return &managedRule{start: start, end: end, created: origin == "created"}, nil
		}
	}
	return nil, blocked(path, "个人规则中的 KitMesh 标记或指引冲突。请保留原文并恢复受管段后重新确认。")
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

type rulePlan struct {
	path, guidance, undo string
	before               []byte
	info                 os.FileInfo
	segment              *managedRule
	err                  error
}

func (s *Projection) previewRule(target p.InstallTarget) rulePlan {
	plan := rulePlan{path: target.RulePath, guidance: target.Guidance, undo: target.Undo}
	if plan.err = s.checkPersonalParents(plan.path); plan.err != nil {
		return plan
	}
	file, info, err := openRule(plan.path, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return plan
	}
	if err != nil {
		plan.err = err
		return plan
	}
	defer file.Close()
	plan.info = info
	plan.before, err = io.ReadAll(file)
	if err != nil {
		plan.err = err
		return plan
	}
	plan.segment, plan.err = ruleSegment(plan.path, plan.guidance, plan.before)
	return plan
}

func openRule(path string, flags int) (*os.File, os.FileInfo, error) {
	prior, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !prior.Mode().IsRegular() {
		return nil, nil, blocked(path, "个人规则不是独占的普通文件。请保留并核对原入口。")
	}
	file, err := os.OpenFile(path, flags|noFollow, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || !sameIndexFile(prior, info) || !singleLink(file, info) {
		file.Close()
		return nil, nil, blocked(path, "个人规则已变化或链接到其他位置。请保留并重新确认。")
	}
	return file, info, nil
}

func (s *Projection) applyRule(plan rulePlan, wants bool) error {
	if plan.err != nil {
		return plan.err
	}
	if err := s.checkPersonalParents(plan.path); err != nil {
		return err
	}
	flags := os.O_RDONLY
	if plan.info != nil && wants != (plan.segment != nil) {
		flags = os.O_RDWR
	}
	file, info, err := openRule(plan.path, flags)
	if plan.info == nil && errors.Is(err, os.ErrNotExist) {
		if wants {
			body := ruleBlock(plan.guidance, "created")
			if err := writeArtifact(artifact{path: plan.path, data: body}); err != nil {
				return err
			}
			return readBackRuleFile(plan.path, body)
		}
		return nil
	}
	changed := blocked(plan.path, "个人规则在确认后已变化。请保留当前原文并重新确认。")
	if err != nil {
		return err
	}
	defer file.Close()
	if !sameIndexFile(plan.info, info) {
		return changed
	}
	body, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	current, err := os.Lstat(plan.path)
	if err != nil || !sameIndexFile(info, current) || !bytes.Equal(plan.before, body) {
		return changed
	}
	if wants == (plan.segment != nil) {
		return nil
	}
	if current.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return blocked(plan.path, "无法保留个人规则元数据。请检查文件属性后重新确认。")
	}

	if wants {
		feeds := len(body) - len(bytes.TrimRight(body, "\n"))
		section := append([]byte("\n\n"), ruleBlock(plan.guidance, fmt.Sprintf("appended:%d", feeds))...)
		if _, err := file.WriteAt(section, int64(len(body))); err != nil {
			return err
		}
		return readBackRuleFile(plan.path, append(body, section...))
	}
	part := plan.segment
	if part.created && part.start == 0 && part.end == len(body) {
		if err := file.Close(); err != nil {
			return err
		}
		if err := os.Remove(plan.path); err != nil {
			return err
		}
		if _, err := os.Lstat(plan.path); !errors.Is(err, os.ErrNotExist) {
			return blocked(plan.path, "规则文件仍在。请重新核对撤回结果。")
		}
		return nil
	}
	if part.end != len(body) {
		if _, err := file.WriteAt(body[part.end:], int64(part.start)); err != nil {
			return err
		}
	}
	remaining := append(body[:part.start], body[part.end:]...)
	if err := file.Truncate(int64(len(remaining))); err != nil {
		return err
	}
	return readBackRuleFile(plan.path, remaining)
}

func readBackRuleFile(path string, want []byte) error {
	got, err := readRegular(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) {
		return blocked(path, "规则文件与确认结果不一致。请重新核对当前原件。")
	}
	return nil
}

// InspectDiscoveryRule 核对专属个人规则的有权段。缺登记者也可独立读回。
func (s *Projection) InspectDiscoveryRule(host p.Host) p.Readback {
	profile, _, err := s.indexLocation(host)
	target := choice(p.Claim{Host: host, Level: p.Indexed}, p.Original{}, "", "", profile, catalogMode)
	result := readback(target)
	if err != nil {
		fail(&result, &result.Rule, target.RulePath, err)
	} else if target.RulePath != "" {
		rule := s.previewRule(target)
		switch {
		case rule.err != nil:
			fail(&result, &result.Rule, target.RulePath, rule.err)
		case rule.segment != nil:
			result.Rule = p.Verified
		default:
			result.Rule = p.NotApplicable
		}
	}
	return result
}
