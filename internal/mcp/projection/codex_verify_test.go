package projection

import (
	"encoding/json"
	"testing"
)

// 模拟读回合同新增字段。即使零值也必须有显式证据。
func TestReadbackRequiresNewField(t *testing.T) {
	want := struct {
		Future *string `json:"future"`
	}{}
	row := map[string]json.RawMessage{}
	if matchesFields(row, want) {
		t.Fatal("新增字段缺失仍通过核对")
	}
	row["future"] = json.RawMessage("null")
	if !matchesFields(row, want) {
		t.Fatal("新增字段显式为空却未通过核对")
	}
	row["future"] = json.RawMessage(`"different"`)
	if matchesFields(row, want) {
		t.Fatal("新增字段值变化仍通过核对")
	}
}
