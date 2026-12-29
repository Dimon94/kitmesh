package projection

// antigravity_request.go 只读 Antigravity 会话库里最近一条完整请求。
// 它分列请求时间、个人指引是否进入、索引是否被裁剪，不返回请求正文。
// 库仍有 -wal/-shm、读取中变化或格式无法识别时，结论为 Unknown 并附原因。

import (
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// IndexListing 描述索引入口在请求技能段中的位置。空值表示 Unknown。
type IndexListing string

const (
	IndexIncluded  IndexListing = "included"
	IndexTrimmed   IndexListing = "trimmed"
	IndexNotListed IndexListing = "not-listed"
)

// AntigravityRequest 是一次只读核对的结果。At 为零值表示时间未知。
type AntigravityRequest struct {
	Source  string
	Request int
	At      time.Time
	Rule    p.Verdict
	Index   IndexListing
	Issue   *p.Issue
}

const requestQuery = "SELECT request.idx, hex(request.data), hex(step.metadata) FROM gen_metadata AS request " +
	"LEFT JOIN steps AS step USING (idx) ORDER BY request.idx DESC;"

var (
	errUnreadable    = errors.New("无法读取所选记录。请核对文件和读取权限。")
	errActive        = errors.New("所选记录仍有数据库伴随文件。请关闭对应会话后重查。")
	errUnsupported   = errors.New("无法解析所选记录。请选择 Antigravity 原生会话数据库。")
	errNoSkills      = errors.New("所选记录没有完整技能段。请核对记录或选择包含完整请求的文件。")
	errChangedRecord = errors.New("记录在读取期间发生变化。请等文件稳定后重查。")
)

// ObserveAntigravityRequest 只读 path 指向的会话库，不写任何文件。
func (s *Projection) ObserveAntigravityRequest(path string) AntigravityRequest {
	out := AntigravityRequest{Source: path}
	t, err := s.indexTarget(p.Antigravity, p.StaticIndex)
	if err == nil {
		err = readRequest(path, t.Guidance, &out)
	}
	if err != nil {
		e := p.Issue{Path: path, Reason: err.Error()}
		out = AntigravityRequest{Source: path, Issue: &e}
	}
	return out
}

func readRequest(path, guidance string, out *AntigravityRequest) error {
	before, err := closedDatabase(path)
	if err != nil {
		return err
	}
	uri := (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&immutable=1"}).String()
	raw, err := exec.Command("sqlite3", "-readonly", "-batch", "-noheader", "-separator", "|", uri, requestQuery).Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return errUnsupported
		}
		return errUnreadable
	}
	found := false
	for line := range strings.Lines(string(raw)) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "|")
		if len(fields) != 3 {
			return errUnsupported
		}
		data, err1 := hex.DecodeString(fields[1])
		meta, err2 := hex.DecodeString(fields[2])
		idx, err3 := strconv.Atoi(fields[0])
		if err1 != nil || err2 != nil || err3 != nil {
			return errUnsupported
		}
		request, ok := wireBytes(data, 1)
		prompt, ok2 := wireBytes(request, 1)
		skills, ok3 := section(string(prompt), "skills")
		if !ok || !ok2 || !ok3 {
			continue
		}
		found = true
		*out = AntigravityRequest{Source: path, Request: idx, Rule: p.No, Index: listing(skills)}
		if rules, ok := section(string(prompt), "user_rules"); ok {
			if global, ok := section(rules, "RULE[user_global]"); ok && strings.Contains(global, guidance) {
				out.Rule = p.Yes
			}
		}
		if step, ok := wireBytes(meta, 1); ok {
			if seconds, ok := wireInt(step, 1); ok {
				out.At = time.Unix(int64(seconds), 0).UTC()
			}
		}
		break
	}
	after, err := closedDatabase(path)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || before.Size() != after.Size() {
		return errChangedRecord
	}
	if !found {
		return errNoSkills
	}
	return nil
}

func closedDatabase(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errUnreadable
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Lstat(path + suffix); err == nil {
			return nil, errActive
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, errUnreadable
		}
	}
	return info, nil
}

func listing(skills string) IndexListing {
	const trimmed = "The following items were excluded due to context budget limits: "
	for line := range strings.SplitSeq(skills, "\n") {
		if rest, ok := strings.CutPrefix(line, trimmed); ok {
			for item := range strings.SplitSeq(rest, ",") {
				if strings.TrimSpace(item) == indexName {
					return IndexTrimmed
				}
			}
		}
	}
	entry := "/config/skills/" + indexName + "/SKILL.md)"
	for line := range strings.SplitSeq(skills, "\n") {
		if strings.HasPrefix(line, "- "+indexName+" (") && strings.Contains(filepath.ToSlash(line), entry) {
			return IndexIncluded
		}
	}
	return IndexNotListed
}

func section(text, name string) (string, bool) {
	_, rest, ok := strings.Cut(text, "<"+name+">")
	if !ok {
		return "", false
	}
	body, _, ok := strings.Cut(rest, "</"+name+">")
	return body, ok
}

// wireField 按 protobuf 线格式返回首个编号为 number 的字段。
func wireField(data []byte, number uint64) (kind uint64, value uint64, payload []byte, ok bool) {
	for len(data) > 0 {
		key, n := varint(data)
		if n == 0 || key>>3 == 0 {
			return 0, 0, nil, false
		}
		data = data[n:]
		kind = key & 7
		switch kind {
		case 0:
			v, n := varint(data)
			if n == 0 {
				return 0, 0, nil, false
			}
			value, payload, data = v, nil, data[n:]
		case 2:
			size, n := varint(data)
			if n == 0 || size > uint64(len(data)-n) {
				return 0, 0, nil, false
			}
			payload, data = data[n:n+int(size)], data[n+int(size):]
		case 1, 5:
			size := 4
			if kind == 1 {
				size = 8
			}
			if size > len(data) {
				return 0, 0, nil, false
			}
			data = data[size:]
		default:
			return 0, 0, nil, false
		}
		if key>>3 == number {
			return kind, value, payload, true
		}
	}
	return 0, 0, nil, false
}

func wireBytes(data []byte, number uint64) ([]byte, bool) {
	kind, _, payload, ok := wireField(data, number)
	return payload, ok && kind == 2
}

func wireInt(data []byte, number uint64) (uint64, bool) {
	kind, value, _, ok := wireField(data, number)
	return value, ok && kind == 0
}

func varint(data []byte) (uint64, int) {
	var out uint64
	for i, b := range data[:min(len(data), 10)] {
		if i == 9 && b > 1 {
			return 0, 0
		}
		out |= uint64(b&127) << (7 * i)
		if b < 128 {
			return out, i + 1
		}
	}
	return 0, 0
}
