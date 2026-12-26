package definition_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

var (
	_ func(definition.DraftInput, definition.Format) (definition.DraftInput, error) = definition.Convert
	_ func(definition.DraftInput) (definition.Definition, error)                    = definition.Parse
)

func TestDraftContract(t *testing.T) {
	extra := map[string]json.RawMessage{"vendor": json.RawMessage(`{"n":9007199254740993}`)}
	timeout := int64(15000)
	local := definition.Stdio{
		Command: `C:\Tools\echo.exe`, Args: []string{"blue sky", "", `say "hi"`},
		Env: map[string]string{"MODE": "${TEST_MODE}", "TEXT": "a=b"},
	}
	headers := map[string]string{"Authorization": "Bearer ${TEST_KEY}"}
	for _, sample := range []struct {
		name string
		link definition.Connection
		form definition.FormInput
		json definition.JSONInput
	}{
		{"stdio", local, definition.FormInput{
			Type: "stdio", CommandLine: `"C:\Tools\echo.exe" "blue sky" ""`, Environment: "MODE=${TEST_MODE}\nTEXT=a=b",
		}, `{"name":"echo","type":"stdio","command":"C:\\Tools\\echo.exe","args":["blue sky","","say \"hi\""],"env":{"MODE":"${TEST_MODE}","TEXT":"a=b"},"vendor":{"n":9007199254740993}}`},
		{"http", definition.HTTP{URL: "http://127.0.0.1:0/mcp", Headers: headers}, definition.FormInput{
			Type: "http", URL: "http://127.0.0.1:0/mcp", Headers: "Authorization: Bearer ${TEST_KEY}",
		}, `{"name":"echo","type":"http","url":"http://127.0.0.1:0/mcp","headers":{"Authorization":"Bearer ${TEST_KEY}"}}`},
		{"sse", definition.SSE{URL: "http://127.0.0.1:0/events", Headers: headers}, definition.FormInput{
			Type: "sse", URL: "http://127.0.0.1:0/events", Headers: "Authorization: Bearer ${TEST_KEY}",
		}, `{"name":"echo","type":"sse","url":"http://127.0.0.1:0/events","headers":{"Authorization":"Bearer ${TEST_KEY}"}}`},
	} {
		t.Run(sample.name, func(t *testing.T) {
			def := definition.Definition{
				Name: "echo", Notes: "首行\n次行", TimeoutMS: &timeout, Link: sample.link, Extra: extra,
			}
			sample.form.Name, sample.form.Notes, sample.form.Timeout, sample.form.Extra = def.Name, def.Notes, "15000", def.Extra
			for _, pair := range []struct {
				input definition.DraftInput
				to    definition.Format
			}{{sample.form, definition.JSON}, {sample.json, definition.Form}} {
				if got, err := definition.Convert(pair.input, pair.to); got != nil || !errors.Is(err, definition.ErrUnimplemented) {
					t.Fatal("Convert 桩应返回明确错误与空结果")
				}
				if got, err := definition.Parse(pair.input); got.Link != nil || !errors.Is(err, definition.ErrUnimplemented) {
					t.Fatal("Parse 桩应返回明确错误且不产出连接")
				}
			}
		})
	}
}
