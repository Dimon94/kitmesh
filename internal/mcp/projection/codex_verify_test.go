package projection

import (
	"encoding/json"
	"reflect"
	"testing"
)

// 从生产类型逐字段改变读回。新增字段自动参加核对。
func TestReadbackRequiresNewField(t *testing.T) {
	for _, want := range []any{codexStatus{Name: "demo", Enabled: true}, codexTransport{Type: "stdio", Command: "demo", Args: []string{"--stdio"}, EnvVars: []string{"TOKEN"}}} {
		raw, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		for field := range reflect.TypeOf(want).Fields() {
			name := field.Tag.Get("json")
			var row map[string]json.RawMessage
			if err := json.Unmarshal(raw, &row); err != nil {
				t.Fatal(err)
			}
			row[name] = json.RawMessage(`{"different":true}`)
			if matchesFields(row, want) {
				t.Fatalf("未核对 %s", name)
			}
			if field.Tag.Get("optional") == "" {
				if err := json.Unmarshal(raw, &row); err != nil {
					t.Fatal(err)
				}
				delete(row, name)
				if matchesFields(row, want) {
					t.Fatalf("缺少 %s 仍通过", name)
				}
			}
		}
	}
}
