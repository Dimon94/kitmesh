package library

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

func sameServer(a, b mcp.LocalServer) bool {
	return a.OAuth == b.OAuth && samePolicy(a.ToolPolicy, b.ToolPolicy) && a.Direct == b.Direct && a.KeepAlive == b.KeepAlive && a.ID == b.ID && a.Enabled == b.Enabled && maps.Equal(a.Assignments, b.Assignments) &&
		sameHostDefinition(a.Definition, b.Definition) && a.Notes == b.Notes && maps.EqualFunc(a.Extra, b.Extra, sameJSON)
}

func sameHostDefinition(a, b definition.Definition) bool {
	if a.Name != b.Name || !sameTimeout(a.TimeoutMS, b.TimeoutMS) {
		return false
	}
	switch x := a.Link.(type) {
	case definition.Stdio:
		y, ok := b.Link.(definition.Stdio)
		return ok && x.Command == y.Command && slices.Equal(x.Args, y.Args) && maps.Equal(x.Env, y.Env)
	case definition.HTTP:
		y, ok := b.Link.(definition.HTTP)
		return ok && x.URL == y.URL && maps.Equal(x.Headers, y.Headers)
	case definition.SSE:
		y, ok := b.Link.(definition.SSE)
		return ok && x.URL == y.URL && maps.Equal(x.Headers, y.Headers)
	default:
		return false
	}
}

func sameTimeout(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameJSON(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var x, y any
	left, right := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	left.UseNumber()
	right.UseNumber()
	return left.Decode(&x) == nil && right.Decode(&y) == nil && reflect.DeepEqual(x, y)
}

func samePolicy(a, b mcp.ToolPolicy) bool {
	return a.ClientNameParam == b.ClientNameParam && maps.EqualFunc(a.Tools, b.Tools, func(x, y mcp.ToolRule) bool {
		return x.Disabled == y.Disabled && x.ClientNameParam == y.ClientNameParam && maps.EqualFunc(x.Defaults, y.Defaults, sameJSON)
	})
}
