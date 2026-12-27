package projection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

func TestRequestS20DiscardsChangedDatabase(t *testing.T) {
	for _, change := range []string{"main", "-wal", "-shm"} {
		t.Run(change, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "selected.db")
			if err := os.WriteFile(path, []byte("合成记录"), 0o600); err != nil {
				t.Fatal(err)
			}
			result, err := observeClosedRequest(path, func(_ string) (RequestEvidence, error) {
				changed := path
				if change != "main" {
					changed += change
				}
				if err := os.WriteFile(changed, []byte("读取过程中修改的合成记录"), 0o600); err != nil {
					t.Fatal(err)
				}
				return RequestEvidence{RequestIndex: 4, RulePresent: p.SessionYes, IndexStatus: RequestIndexTrimmed}, nil
			})
			if err == nil || !strings.Contains(err.Error(), "读取期间发生变化") || result.RequestIndex != 0 ||
				result.RulePresent != p.SessionUnknown || result.IndexStatus != RequestIndexUnknown {
				t.Fatalf("读取期间变化后应清除观测 %+v %v", result, err)
			}
		})
	}
}
