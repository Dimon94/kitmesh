package loadreport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ personal.Startups      = Startups
	_ personal.StartupTokens = StartupTokens
)

// StartupTokens 按名称、一个换行和描述的字符数除四向上取整。
func StartupTokens(name, description string) int {
	return (utf8.RuneCountInString(name) + 1 + utf8.RuneCountInString(description) + 3) / 4
}

// Startups 只读三种本机会话格式，每个文件取首个不早于 since 的合格启动时间。Antigravity 不扫描。
func Startups(home string, since time.Time) []personal.StartupRecord {
	return StartupsContext(context.Background(), home, since)
}

func StartupsContext(ctx context.Context, home string, since time.Time) []personal.StartupRecord {
	var records []personal.StartupRecord
	for _, file := range sessionFiles(ctx, filepath.Join(home, ".claude", "projects"), since, false) {
		if at, ok := firstLine(ctx, file, since, claudeStart); ok {
			records = append(records, personal.StartupRecord{Host: personal.Claude, At: at})
		}
	}
	for _, file := range sessionFiles(ctx, filepath.Join(home, ".codex", "sessions"), since, true) {
		if at, ok := firstLine(ctx, file, since, codexStart); ok {
			records = append(records, personal.StartupRecord{Host: personal.Codex, At: at})
		}
	}
	for _, file := range sessionFiles(ctx, filepath.Join(home, ".pi", "agent", "sessions"), since, false) {
		if at, ok := piStart(ctx, file, since); ok {
			records = append(records, personal.StartupRecord{Host: personal.Pi, At: at})
		}
	}
	return records
}

// sessionFiles 列出修改时间不早于 since 的 jsonl。deep 为假时只看 root 下一层目录中的文件。
func sessionFiles(ctx context.Context, root string, since time.Time, deep bool) []string {
	var files []string
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return fs.SkipAll
		}
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		parts := strings.Count(filepath.ToSlash(rel), "/") + 1
		if d.IsDir() {
			if !deep && path != root && parts > 1 {
				return fs.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".jsonl" || (!deep && parts != 2) {
			return nil
		}
		if info, err := d.Info(); err == nil && info.Mode().IsRegular() && !info.ModTime().Before(since) {
			files = append(files, path)
		}
		return nil
	})
	return files
}

type event struct {
	Type       string `json:"type"`
	Timestamp  string `json:"timestamp"`
	Attachment *struct {
		Type      string `json:"type"`
		IsInitial bool   `json:"isInitial"`
	} `json:"attachment"`
	Payload *struct {
		Timestamp string `json:"timestamp"`
	} `json:"payload"`
}

func claudeStart(e event) string {
	if e.Type == "attachment" && e.Attachment != nil && e.Attachment.Type == "skill_listing" && e.Attachment.IsInitial {
		return e.Timestamp
	}
	return ""
}

func codexStart(e event) string {
	if e.Type != "session_meta" {
		return ""
	}
	if e.Payload != nil && e.Payload.Timestamp != "" {
		return e.Payload.Timestamp
	}
	return e.Timestamp
}

func sessionStart(e event) string {
	if e.Type == "session" {
		return e.Timestamp
	}
	return ""
}

// firstLine 逐行读取，跳过损坏行和窗口外事件，找到首个合格事件即停止。
type sessionReader struct {
	ctx  context.Context
	file *os.File
}

func (r sessionReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.file.Read(p)
}

func openSession(ctx context.Context, path string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|sessionOpenFlags, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, fs.ErrInvalid
	}
	return f, nil
}

func firstLine(ctx context.Context, path string, since time.Time, start func(event) string) (time.Time, bool) {
	f, err := openSession(ctx, path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	return scan(ctx, bufio.NewReader(sessionReader{ctx, f}), since, start)
}

func scan(ctx context.Context, r *bufio.Reader, since time.Time, start func(event) string) (time.Time, bool) {
	for ctx.Err() == nil {
		line, err := r.ReadBytes('\n')
		if at, ok := parse(line, since, start); ok {
			return at, true
		}
		if err != nil {
			return time.Time{}, false
		}
	}
	return time.Time{}, false
}

func parse(line []byte, since time.Time, start func(event) string) (time.Time, bool) {
	var e event
	if json.Unmarshal(bytes.TrimSpace(line), &e) != nil {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, start(e))
	if err != nil || at.Before(since) {
		return time.Time{}, false
	}
	return at, true
}

// piStart 要求文件含 available_skills 标记，再取首个 session 时间。
func piStart(ctx context.Context, path string, since time.Time) (time.Time, bool) {
	f, err := openSession(ctx, path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	data, err := io.ReadAll(sessionReader{ctx, f})
	if err != nil || !bytes.Contains(data, []byte("<available_skills>")) {
		return time.Time{}, false
	}
	return scan(ctx, bufio.NewReader(bytes.NewReader(data)), since, sessionStart)
}
