package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestActivityMappingDirectoryCase(t *testing.T) {
	l := testkit.New(t)
	dir := filepath.Join(support(l), "TakeoverSources/launch")
	actual := filepath.Join(filepath.Dir(dir), "Launch")
	install := filepath.Join(l.Home, ".codex/skills/local")
	body := skill("launch") + "原件"
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), body)
	testkit.Write(t, filepath.Join(install, "SKILL.md"), skill("local")+"安装")
	if _, err := os.Stat(actual); os.IsNotExist(err) {
		t.Skip("此卷区分大小写")
	}
	var stat syscall.Stat_t
	if err := syscall.Stat(dir, &stat); err != nil {
		t.Fatal(err)
	}
	epoch := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	created := time.Unix(stat.Birthtimespec.Sec, stat.Birthtimespec.Nsec).Sub(epoch).Seconds()
	anchor := map[string]any{"volume": stat.Dev, "inode": stat.Ino, "created": created}
	doc := registration(3)
	doc["projectScanRoots"] = []any{map[string]any{"canonicalPath": dir, "asFoundPath": dir, "localSkillDirectory": anchor}}
	doc["managedSkills"] = []any{map[string]string{"skillSourceKey": dir, "repositoryRelativePath": "", "upstreamCheckoutCanonicalPath": dir, "directorySlug": "launch"}}
	writeJSON(t, filepath.Join(support(l), "registry.json"), doc)

	file := filepath.Join(support(l), "audit-history.json")
	update := func(id, path string) map[string]any {
		return map[string]any{
			"id": id, "recordedAt": "2026-08-25T00:00:00Z", "action": "update-run", "updateRunID": id,
			"updateRunPhase": "terminal", "outcome": "failed", "updateFailureReason": "tip-changed",
			"updateRunTarget": map[string]any{
				"skillIdentity":         map[string]string{"skillSourceKey": dir, "repositoryRelativePath": ""},
				"checkoutCanonicalPath": path, "branchName": "Owner/Repo", "upstreamRefName": "launch/SKILL.md",
			},
		}
	}
	writeJSON(t, file, map[string]any{"schemaVersion": 1, "records": []any{update("original", dir), update("other", install)}})
	id := p.SkillID{Source: p.SourceKey(dir)}
	a := app.Open(l)
	if err := a.CreateMapping(p.CanonicalPath(install), id); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, actual); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	m := a.Model()
	if m.Blocked != nil || len(m.Issues) != 0 || len(m.Catalog.Skills) != 1 || m.Catalog.Mappings[p.CanonicalPath(install)].State != p.Valid {
		t.Fatal(m.Blocked, m.Issues, m.Catalog)
	}
	s := m.Catalog.Skills[0]
	a.Read(s.RowID, "")
	if r := a.Model().Reader; r == nil || r.Err != nil || r.ID != id || r.Path != filepath.Join(actual, "SKILL.md") || r.Text != body {
		t.Fatal(r)
	}
	a.CloseReader()
	t.Logf("映射有效，原文可读，登记来源 %s，实际目录 %s", s.ID.Source, s.Dir)
	for _, record := range []string{"", "original", "other"} {
		a.OpenHistory()
		if record != "" {
			a.SelectRecord(record)
		}
		h := a.Model().Activity
		if h.Err != nil || h.Detail() == nil || h.Detail().Target != id || record == "" && h.Detail().Action != "source-mapping" {
			t.Fatal(h)
		}
		a.LocateSkill(h.Selected)
		got := a.Model()
		if record == "other" {
			if got.Located != nil || got.Activity == nil || got.Activity.Message == "" {
				t.Fatal("把安装路径当作原件", got.Located, got.Activity)
			}
			t.Log("不同目录被拒绝", got.Activity.Message)
			continue
		}
		loc := got.Located
		if got.Activity != nil || loc == nil || loc.IsCheckout || loc.Skill.ID != id || string(loc.Root) != actual || string(loc.Skill.Dir) != actual {
			t.Fatal(h.Detail(), loc, got.Activity)
		}
		t.Logf("%s 定位到本地目录 %s", h.Detail().Action, loc.Skill.Dir)
		a.CloseLocation()
	}
	if after, err := os.ReadFile(file); err != nil || !bytes.Equal(before, after) {
		t.Fatal("历史被改写", err)
	}
	t.Log("历史字节未变")
}
