package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
)

func TestSurfaceS18ExistingDisk(t *testing.T) {
	path := os.Getenv("KITMESH_257_S18_MANIFEST")
	if path == "" {
		t.Skip("需要 #256 已生成的隔离盘面清单")
	}
	type target struct {
		Host                             p.Host
		Level                            p.ExposureLevel
		Path, Original, Resource, Bypass string
	}
	var samples []struct {
		p.Locations
		Mode    p.IndexMode
		Entries []target
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &samples); err != nil {
		t.Fatal(err)
	}
	if len(samples) != 2 {
		t.Fatal("缺少两种索引模式的样本")
	}
	for _, sample := range samples {
		t.Run(sample.Mode, func(t *testing.T) {
			regPath := filepath.Join(sample.ConfigDir, "com.dimon.kitmesh", "registry.json")
			before, err := os.ReadFile(regPath)
			if err != nil {
				t.Fatal(err)
			}
			a := &App{locations: sample.Locations}
			scan := a.scan(t.Context(), registry.New(sample.Locations).Load)
			inventory := a.inventory(t.Context(), scan)
			if scan.Blocked != nil || len(sample.Entries) != 20 {
				t.Fatal(scan.Blocked, len(sample.Entries))
			}
			for _, item := range sample.Entries {
				dir := filepath.Dir(item.Path)
				i := slices.IndexFunc(inventory.Locations, func(l readmodel.SurfaceLocation) bool {
					return l.Path() == dir && l.Scope.Host == item.Host && l.Anchor == p.CanonicalPath(item.Original)
				})
				if i == -1 {
					t.Fatalf("未找到本轮目标：%+v", item)
				}
				loc := inventory.Locations[i]
				if loc.Expected != item.Level || loc.Actual != item.Level || loc.Mode != sample.Mode ||
					(loc.Entry.Dir != "") == (item.Level == p.Disabled) {
					t.Fatalf("期望 %+v，盘面 %+v", item, loc)
				}
				if item.Level == p.Disabled {
					if _, err := os.Lstat(item.Path); !os.IsNotExist(err) {
						t.Fatalf("停用目标仍存在：%s %v", item.Path, err)
					}
				} else if !slices.Contains(loc.Resources, item.Resource) {
					t.Fatal("缺少实物资源路径", item.Resource, loc.Resources)
				}
				if item.Bypass != "" && !slices.ContainsFunc(inventory.Locations, func(l readmodel.SurfaceLocation) bool {
					return l.Path() == item.Bypass && l.Scope.Host == item.Host && l.Entry.Dir == p.CanonicalPath(item.Original)
				}) {
					t.Fatalf("缺少独立旁路：%s", item.Bypass)
				}
				report := inventory.ReviewSession(loc, readmodel.SessionRuntime{}, nil, time.Now())
				for _, cell := range report.Cells {
					if cell.Result != p.SessionUnknown {
						t.Fatal("磁盘事实写入会话格", cell)
					}
				}
				t.Log(item.Host, item.Level, item.Path, item.Resource, item.Bypass, "调用 Unknown")
			}
			if after, err := os.ReadFile(regPath); err != nil || !bytes.Equal(before, after) {
				t.Fatal("样本登记变更", err)
			}
		})
	}
}
