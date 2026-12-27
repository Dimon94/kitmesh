package loadreport

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// Startups 只访问给定目录中的三种本地启动样本。结果只带宿主与时间。
func Startups(home string, since time.Time) []p.StartupRecord {
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil
	}
	defer root.Close()
	files := root.FS()
	var records []p.StartupRecord
	read := func(name string, host p.Host) {
		info, err := fs.Stat(files, name)
		if err != nil || !info.Mode().IsRegular() || info.ModTime().Before(since) {
			return
		}
		file, err := files.Open(name)
		if err != nil {
			return
		}
		defer file.Close()
		if at, ok := firstStartup(file, host, since); ok {
			records = append(records, p.StartupRecord{Host: host, At: at})
		}
	}

	claude, _ := fs.Glob(files, ".claude/projects/*/*.jsonl")
	for _, name := range claude {
		read(name, p.Claude)
	}
	_ = fs.WalkDir(files, ".codex/sessions", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && path.Ext(name) == ".jsonl" {
			read(name, p.Codex)
		}
		return nil
	})
	pi, _ := fs.Glob(files, ".pi/agent/sessions/*/*.jsonl")
	for _, name := range pi {
		read(name, p.Pi)
	}
	return records
}

type sessionEvent struct {
	Type       string          `json:"type"`
	Timestamp  json.RawMessage `json:"timestamp"`
	Attachment json.RawMessage `json:"attachment"`
	Payload    json.RawMessage `json:"payload"`
}

func firstStartup(file io.Reader, host p.Host, since time.Time) (time.Time, bool) {
	reader := bufio.NewReader(file)
	var at time.Time
	marked := host != p.Pi
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return time.Time{}, false
		}
		var event sessionEvent
		if json.Unmarshal(line, &event) == nil {
			if !marked && bytes.Contains(line, []byte("<available_skills>")) {
				marked = true
			}
			if at.IsZero() {
				stamp := event.startupTimestamp(host)
				if date, parseErr := time.Parse(time.RFC3339Nano, stamp); parseErr == nil && !date.Before(since) {
					at = date
				}
			}
			if marked && !at.IsZero() {
				return at, true
			}
		}
		if err != nil {
			return time.Time{}, false
		}
	}
}

func (e sessionEvent) startupTimestamp(host p.Host) string {
	var stamp string
	_ = json.Unmarshal(e.Timestamp, &stamp)
	switch host {
	case p.Claude:
		if e.Type == "attachment" {
			var attachment struct {
				Type      string `json:"type"`
				IsInitial bool   `json:"isInitial"`
			}
			if json.Unmarshal(e.Attachment, &attachment) == nil && attachment.Type == "skill_listing" && attachment.IsInitial {
				return stamp
			}
		}
	case p.Codex:
		if e.Type == "session_meta" {
			var payload struct {
				Timestamp *string `json:"timestamp"`
			}
			if json.Unmarshal(e.Payload, &payload) == nil && payload.Timestamp != nil {
				return *payload.Timestamp
			}
			return stamp
		}
	case p.Pi:
		if e.Type == "session" {
			return stamp
		}
	}
	return ""
}
