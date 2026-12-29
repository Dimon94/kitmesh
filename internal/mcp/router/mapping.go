package router

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

type Row struct{ Public, ServerID, Tool string }

var validName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// 登记名称已符合 slug 字符集。原工具名不得截断或替换。
func Name(s mcp.LocalServer, tool string) (string, bool) {
	name := s.Name + "__" + tool
	return name, s.Name != "" && tool != "" && validName.MatchString(name)
}

func Fingerprint(rows []Row) string {
	sorted := slices.Clone(rows)
	slices.SortFunc(sorted, func(a, b Row) int {
		return cmp.Or(cmp.Compare(a.Public, b.Public), cmp.Compare(a.ServerID, b.ServerID), cmp.Compare(a.Tool, b.Tool))
	})
	hash := sha256.New()
	enc := json.NewEncoder(hash)
	for _, row := range sorted {
		_ = enc.Encode(row)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

type catalog struct {
	Tools []transport.Tool `json:"tools"`
	Meta  map[string]any   `json:"_meta,omitempty"`
	rows  map[string]Row
}

func eligible(s mcp.LocalServer, h mcp.AgentHost) bool {
	_, ok := s.Assignments[h]
	return ok && s.Enabled && !s.Direct
}

func (r *router) catalog(h mcp.AgentHost) catalog {
	c := catalog{Tools: []transport.Tool{}, rows: map[string]Row{}}
	conflicts := 0
	for _, s := range r.servers {
		if !eligible(s, h) {
			continue
		}
		for _, tool := range r.pool[s.ID].tools {
			name, valid := Name(s, tool.Name)
			row := Row{name, s.ID, tool.Name}
			if !valid {
				conflicts++
				continue
			}
			if prev, seen := c.rows[name]; seen {
				if prev.ServerID != "" {
					conflicts++
				}
				conflicts++
				c.rows[name] = Row{}
				continue
			}
			c.rows[name] = row
			tool.Name = name
			c.Tools = append(c.Tools, tool)
		}
	}
	if conflicts > 0 {
		c.Tools = slices.DeleteFunc(c.Tools, func(t transport.Tool) bool { return c.rows[t.Name].ServerID == "" })
		for name, row := range c.rows {
			if row.ServerID == "" {
				delete(c.rows, name)
			}
		}
		c.Meta = map[string]any{"kitmesh/conflicts": conflicts, "kitmesh/reason": "名称冲突"}
	}
	return c
}
