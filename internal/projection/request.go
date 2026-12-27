package projection

import (
	"encoding/binary"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

const AntigravityNative = "native"

type RequestScope struct {
	p.SurfaceScope
	RuntimeForm string
	Mode        p.IndexMode
}

type RequestIndexStatus string

const (
	RequestIndexUnknown   RequestIndexStatus = ""
	RequestIndexIncluded  RequestIndexStatus = "included"
	RequestIndexTrimmed   RequestIndexStatus = "trimmed"
	RequestIndexNotListed RequestIndexStatus = "not-listed"
)

type RequestEvidence struct {
	Scope        RequestScope
	Source       string
	RequestIndex int64
	RequestedAt  *time.Time
	RulePresent  p.SessionResult
	IndexStatus  RequestIndexStatus
	Issue        *p.Issue
}

// For 限定发起观察的宿主、工作区、运行形态和模式。
func (e RequestEvidence) For(scope RequestScope) RequestEvidence {
	if e.Scope != scope {
		return RequestEvidence{Scope: scope}
	}
	return e
}

// InspectAntigravityRequest 只打开用户选中的原生记录。连接离开调用时释放，返回值不含正文。
func (s *Projection) InspectAntigravityRequest(scope RequestScope, selected string) RequestEvidence {
	result := RequestEvidence{Scope: scope, Source: selected}
	unknown := func(path, reason string) RequestEvidence {
		result.Issue = &p.Issue{Path: path, Reason: reason}
		return result
	}
	if scope.Host != p.Antigravity || scope.Workspace != "" || scope.RuntimeForm != AntigravityNative ||
		(scope.Mode != catalogMode && scope.Mode != cliMode) || !filepath.IsAbs(selected) {
		return unknown(selected, "请选择个人 Antigravity 原生请求及当前实际索引模式。")
	}
	profile, indexPath, err := s.indexLocation(scope.Host)
	if err != nil {
		result.Issue = new(issue(selected, err))
		return result
	}
	target := choice(p.Claim{Host: scope.Host, Level: p.Indexed}, p.Original{}, "", "", profile, scope.Mode)
	observation, err := observeClosedRequest(selected, func(uri string) (RequestEvidence, error) {
		return readRequest(uri, target.Guidance, filepath.Join(indexPath, "SKILL.md"))
	})
	if err != nil {
		result.Issue = new(issue(selected, err))
		return result
	}
	observation.Scope, observation.Source = scope, selected
	return observation
}

func observeClosedRequest(selected string, read func(uri string) (RequestEvidence, error)) (RequestEvidence, error) {
	path, err := filepath.EvalSymlinks(selected)
	if err != nil {
		return RequestEvidence{}, blocked(selected, "无法读取所选记录。请核对文件与权限。")
	}
	initial, err := closedRequestFile(path)
	if err != nil {
		return RequestEvidence{}, err
	}
	uriPath := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" && !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	uri := url.URL{Scheme: "file", Path: uriPath, RawQuery: "mode=ro&immutable=1"}
	observation, err := read(uri.String())
	current, statErr := closedRequestFile(path)
	selectedNow, resolveErr := filepath.EvalSymlinks(selected)
	if statErr != nil || resolveErr != nil || path != selectedNow ||
		!sameIndexFile(initial, current) {
		return RequestEvidence{}, blocked(selected, "记录在读取期间发生变化。请等文件稳定后重查。")
	}
	if err != nil {
		return RequestEvidence{}, blocked(selected, err.Error())
	}
	return observation, nil
}

func closedRequestFile(path string) (os.FileInfo, error) {
	file, err := os.Lstat(path)
	if err != nil || !file.Mode().IsRegular() {
		return nil, blocked(path, "无法读取所选记录。请核对文件类型与权限。")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		sidecar := path + suffix
		if _, err := os.Lstat(sidecar); !errors.Is(err, os.ErrNotExist) {
			return nil, blocked(sidecar, "无法确认记录已关闭。请关闭对应会话后重查。")
		}
	}
	return file, nil
}

func requestSection(name, text string) (section string, present, valid bool) {
	open, close := "<"+name+">", "</"+name+">"
	start, end := strings.Index(text, open), strings.Index(text, close)
	if start < 0 && end < 0 {
		return "", false, true
	}
	content := start + len(open)
	if start < 0 || end < content || strings.Count(text, open) != 1 || strings.Count(text, close) != 1 {
		return "", false, false
	}
	return text[content:end], true, true
}

func requestSignals(prompt, guidance, indexPath string) (p.SessionResult, RequestIndexStatus, bool) {
	skills, present, valid := requestSection("skills", prompt)
	if !present || !valid {
		return p.SessionUnknown, RequestIndexUnknown, false
	}
	rules, _, valid := requestSection("user_rules", prompt)
	global, _, globalValid := requestSection("RULE[user_global]", rules)
	rule := p.SessionUnknown
	if valid && globalValid {
		rule = p.SessionNo
		for line := range strings.SplitSeq(global, "\n") {
			if strings.TrimSpace(line) == guidance {
				rule = p.SessionYes
			}
		}
	}
	var trimmed, included, otherIndex bool
	for line := range strings.SplitSeq(skills, "\n") {
		line = strings.TrimSpace(line)
		if names, ok := strings.CutPrefix(line, "The following items were excluded due to context budget limits: "); ok {
			for name := range strings.SplitSeq(names, ",") {
				trimmed = trimmed || strings.TrimSpace(name) == indexName
			}
		}
		if rest, ok := strings.CutPrefix(line, "- "+indexName+" ("); ok {
			same := strings.HasSuffix(filepath.ToSlash(rest), "("+filepath.ToSlash(indexPath)+")") ||
				filepath.ToSlash(rest) == filepath.ToSlash(indexPath)+")"
			included = included || same
			otherIndex = otherIndex || !same
		}
	}
	switch {
	case otherIndex || trimmed && included:
		return p.SessionUnknown, RequestIndexUnknown, true
	case trimmed:
		return rule, RequestIndexTrimmed, true
	case included:
		return rule, RequestIndexIncluded, true
	default:
		return rule, RequestIndexNotListed, true
	}
}

func requestPrompt(record []byte) (string, bool) {
	request, _, _ := wireField(record, 1, 2)
	prompt, _, ok := wireField(request, 1, 2)
	return string(prompt), ok && utf8.Valid(prompt)
}

func requestTime(metadata []byte) *time.Time {
	stamp, _, _ := wireField(metadata, 1, 2)
	_, seconds, ok := wireField(stamp, 1, 0)
	if !ok || seconds > 1<<63-1 {
		return nil
	}
	return new(time.Unix(int64(seconds), 0).UTC())
}

func wireField(data []byte, number, kind uint64) ([]byte, uint64, bool) {
	for len(data) != 0 {
		key, n := binary.Uvarint(data)
		if n <= 0 || key>>3 == 0 {
			break
		}
		data = data[n:]
		var size uint64
		var value uint64
		switch key & 7 {
		case 0, 2:
			value, n = binary.Uvarint(data)
			if n <= 0 {
				return nil, 0, false
			}
			data = data[n:]
			if key&7 == 2 {
				size = value
			}
		case 1:
			size = 8
		case 5:
			size = 4
		default:
			return nil, 0, false
		}
		if size > uint64(len(data)) {
			break
		}
		if key>>3 == number {
			return data[:size], value, key&7 == kind
		}
		data = data[size:]
	}
	return nil, 0, false
}
