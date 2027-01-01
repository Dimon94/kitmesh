package projection_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestUpdateFaultsS14(t *testing.T) {
	for _, fault := range []string{"手改正文", "缺摘要同值", "缺摘要异值", "不明行", "只读目录"} {
		t.Run(fault, func(t *testing.T) {
			x := testkit.NewExposure(t)
			t.Setenv("HOME", x.Locations.Home)
			f := newFixture(t, x.Locations, x.Helper, "codex", "claude")
			id := f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}, "alpha", "beta")[0]
			set := p.SelectionSet{Operation: projection.UpdateExisting}
			for _, h := range []p.Host{p.Codex, p.Claude} {
				set.Items = append(set.Items, p.Selection{Host: h, ID: id, Location: p.Location{Root: p.CanonicalPath(id.Source)}})
			}
			root := filepath.Join(x.Locations.Home, ".codex", "skills")
			body := filepath.Join(root, "alpha", "SKILL.md")
			marker := filepath.Join(root, "alpha", ".kitmesh-managed.json")
			table := filepath.Join(root, "kitmesh-skill-index", "catalog.tsv")
			if strings.HasPrefix(fault, "缺摘要") {
				var fields map[string]json.RawMessage
				if err := json.Unmarshal([]byte(read(t, marker)), &fields); err != nil || fields["generatedBodySHA256"] == nil {
					t.Fatal(fields, err)
				}
				delete(fields, "generatedBodySHA256")
				data, err := json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, marker, string(data))
			}
			impact, err := f.projector.PreviewExposure(set, f.catalog(), f.records)
			if err != nil || len(impact.Targets) != 2 {
				t.Fatal(impact, err)
			}
			switch fault {
			case "手改正文":
				testkit.Write(t, body, "保留用户修改")
			case "不明行":
				testkit.Write(t, table, read(t, table)+"unknown\t外来\t/other/SKILL.md\n")
			case "只读目录":
				if err := os.Chmod(filepath.Dir(table), 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(filepath.Dir(table), 0700)
			}
			keepTable := frozen(t, table)
			keepEntry := fault != "不明行" && fault != "只读目录"
			if keepEntry {
				defer frozen(t, body)()
				defer frozen(t, marker)()
			}
			source := filepath.Join(string(id.Source), "SKILL.md")
			keyword := "查找"
			if fault != "缺摘要同值" {
				keyword = "更新"
				testkit.Write(t, source, strings.Replace(read(t, source), "查找", keyword, 1))
			}
			got := f.projector.Reconcile(impact, f.records)
			if len(got) != 2 || got[0].Target.Claim.Host != p.Codex || got[1].Target.Claim.Host != p.Claude {
				t.Fatal(got)
			}
			keepTable()
			codex, claude := got[0], got[1]
			verified(t, claude)
			if out, code := search(t, claude.Target.IndexPath, keyword+" alpha"); code != 0 || out != filepath.Join(claude.Target.Path, "SKILL.md")+"\n" {
				t.Fatal(out, code)
			}
			switch fault {
			case "缺摘要同值":
				verified(t, codex)
			case "手改正文", "缺摘要异值":
				if codex.Entry != p.VerificationFailed || codex.Index != p.VerificationFailed || len(codex.Issues) == 0 {
					t.Fatal(codex)
				}
			default:
				if codex.Entry != p.Verified || codex.Index != p.VerificationFailed || len(codex.Issues) == 0 || !strings.Contains(read(t, body), "更新 alpha") {
					t.Fatal(codex)
				}
			}
		})
	}
}
