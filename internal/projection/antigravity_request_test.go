package projection_test

import (
	"encoding/hex"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func field(number byte, payload []byte) []byte {
	out := []byte{number<<3 | 2}
	for n := len(payload); ; n >>= 7 {
		if n < 128 {
			out = append(out, byte(n))
			break
		}
		out = append(out, byte(n)|128)
	}
	return append(out, payload...)
}

func seconds(v int64) []byte {
	out := []byte{1 << 3}
	for ; v >= 128; v >>= 7 {
		out = append(out, byte(v)|128)
	}
	return append(out, byte(v))
}

// sessionDB 用 sqlite3 写一份合成会话库，rows 按 idx 给出提示词和请求时间。
func sessionDB(t *testing.T, path string, rows map[int]string, at int64) {
	t.Helper()
	sql := "CREATE TABLE gen_metadata(idx INTEGER PRIMARY KEY, data BLOB); CREATE TABLE steps(idx INTEGER PRIMARY KEY, metadata BLOB);"
	for idx, prompt := range rows {
		data := hex.EncodeToString(field(1, field(1, []byte(prompt))))
		meta := hex.EncodeToString(field(1, seconds(at)))
		sql += "INSERT INTO gen_metadata VALUES(" + string(rune('0'+idx)) + ", X'" + data + "');" +
			"INSERT INTO steps VALUES(" + string(rune('0'+idx)) + ", X'" + meta + "');"
	}
	if out, err := exec.Command("sqlite3", path, sql).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
}

func TestS20AntigravityRequest(t *testing.T) {
	l := testkit.New(t)
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	newFixture(t, l, "", "antigravity")
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+filepath.Dir(sqlite))
	projector := projection.New(l, "")
	index := filepath.Join(l.Home, ".gemini", "config", "skills", "kitmesh-skill-index", "SKILL.md")
	guidance := "需要为当前任务查找已有技能时，先读取" + index + "，再按索引查找。"
	listed := "<skills>\n- kitmesh-skill-index (" + index + ")\n</skills>"
	rules := "<user_rules><RULE[user_global]>\n" + guidance + "\n</RULE[user_global]></user_rules>"
	dir := filepath.Join(l.Home, "sessions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

	// 最新一条没有完整技能段，读取上一条完整请求；正文不外露。
	db := filepath.Join(dir, "included.db")
	sessionDB(t, db, map[int]string{1: rules + listed + "机密正文", 2: "<skills>未完"}, at.Unix())
	before := snapshot(t, dir)
	got := projector.ObserveAntigravityRequest(db)
	if got.Issue != nil || got.Request != 1 || !got.At.Equal(at) || got.Rule != p.Yes || got.Index != projection.IndexIncluded {
		t.Fatalf("完整请求读取不符：%+v", got)
	}
	if !maps.Equal(before, snapshot(t, dir)) {
		t.Fatalf("核对不应写文件")
	}

	trimmed := filepath.Join(dir, "trimmed.db")
	sessionDB(t, trimmed, map[int]string{1: "<skills>\nThe following items were excluded due to context budget limits: a, kitmesh-skill-index\n</skills>"}, at.Unix())
	if got := projector.ObserveAntigravityRequest(trimmed); got.Issue != nil || got.Rule != p.No || got.Index != projection.IndexTrimmed {
		t.Fatalf("裁剪请求读取不符：%+v", got)
	}

	missing := filepath.Join(dir, "missing.db")
	sessionDB(t, missing, map[int]string{1: "<skills>\n- other (x)\n</skills>"}, at.Unix())
	if got := projector.ObserveAntigravityRequest(missing); got.Index != projection.IndexNotListed {
		t.Fatalf("未列出请求读取不符：%+v", got)
	}

	for name, want := range map[string]string{"active": "伴随文件", "bogus": "无法解析", "none": "没有完整技能段"} {
		path := filepath.Join(dir, name+".db")
		switch name {
		case "active":
			sessionDB(t, path, map[int]string{1: listed}, at.Unix())
			testkit.Write(t, path+"-wal", "")
		case "bogus":
			testkit.Write(t, path, "不是数据库")
		case "none":
			sessionDB(t, path, map[int]string{1: "无技能段"}, at.Unix())
		}
		got := projector.ObserveAntigravityRequest(path)
		if got.Issue == nil || !strings.Contains(got.Issue.Reason, want) || got.Rule != p.Unknown || got.Index != "" || !got.At.IsZero() {
			t.Fatalf("%s 应为 Unknown 并说明 %q：%+v", name, want, got)
		}
	}

	t.Run("changed-during-read", func(t *testing.T) {
		bin := t.TempDir()
		t.Setenv("KITMESH_TEST_SQLITE", sqlite)
		t.Setenv("KITMESH_TEST_DB", db)
		// 查询成功后、sqlite3 返回前写入新表，让两次状态读取之间的文件变化可复现。
		testkit.Script(t, filepath.Join(bin, "sqlite3"), `set -e
"$KITMESH_TEST_SQLITE" "$@"
"$KITMESH_TEST_SQLITE" "$KITMESH_TEST_DB" 'CREATE TABLE changed_during_read (value TEXT);'`)
		t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

		got := projector.ObserveAntigravityRequest(db)
		if got.Source != db || got.Issue == nil || got.Issue.Path != db || !strings.Contains(got.Issue.Reason, "记录在读取期间发生变化") ||
			got.Rule != p.Unknown || got.Index != "" || got.Request != 0 || !got.At.IsZero() {
			t.Fatalf("读取期间修改应返回 Unknown 并丢弃本次观察：%+v", got)
		}
	})
}
