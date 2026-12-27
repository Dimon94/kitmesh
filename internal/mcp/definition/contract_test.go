package definition_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

var (
	_ func(definition.DraftInput, definition.Format) (definition.DraftInput, error) = definition.Convert
	_ func(definition.DraftInput) (definition.Definition, error)                    = definition.Parse
)

func TestDefinitionRoundTrip(t *testing.T) {
	for _, sample := range []struct {
		name    string
		raw     definition.JSONInput
		link    definition.Connection
		timeout int64
	}{
		{"S1_S6_stdio", `{"name":"echo","command":"C:\\Tools\\echo.exe","args":["blue sky","","say \"hi\""],"env":{"MODE":"${TEST_MODE}","TEXT":"a=b"},"notes":"首行\n次行","timeout":15000,"vendor":{"n":9007199254740993}}`,
			definition.Stdio{Command: `C:\Tools\echo.exe`, Args: []string{"blue sky", "", `say "hi"`}, Env: map[string]string{"MODE": "${TEST_MODE}", "TEXT": "a=b"}}, 15000},
		{"S2_http_alias", `{"name":"echo","type":"streamable-http","url":"https://example.invalid/mcp","headers":{"Authorization":"Bearer ${TEST_KEY}","X-Region":"east:1"},"notes":"只读"}`,
			definition.HTTP{URL: "https://example.invalid/mcp", Headers: map[string]string{"Authorization": "Bearer ${TEST_KEY}", "X-Region": "east:1"}}, 0},
		{"S3_sse", `{"name":"echo","type":"sse","url":"https://example.invalid/events","headers":{"Authorization":"Bearer ${TEST_KEY}"},"timeout":1000}`,
			definition.SSE{URL: "https://example.invalid/events", Headers: map[string]string{"Authorization": "Bearer ${TEST_KEY}"}}, 1000},
	} {
		t.Run(sample.name, func(t *testing.T) {
			before, err := definition.Parse(sample.raw)
			if err != nil || !reflect.DeepEqual(before.Link, sample.link) {
				t.Fatalf("连接不符，得到 %#v，错误 %v", before.Link, err)
			}
			if sample.timeout == 0 && before.TimeoutMS != nil || sample.timeout != 0 && (before.TimeoutMS == nil || *before.TimeoutMS != sample.timeout) {
				t.Fatal("可选毫秒超时不符")
			}
			draft, err := definition.Convert(sample.raw, definition.Form)
			if err != nil {
				t.Fatal(err)
			}
			form := draft.(definition.FormInput)
			if form.Name != "echo" || form.Notes != before.Notes {
				t.Fatal("表单丢失共用字段")
			}
			form.Name = "renamed"
			back, err := definition.Convert(form, definition.JSON)
			if err != nil {
				t.Fatal(err)
			}
			text := string(back.(definition.JSONInput))
			after, err := definition.Parse(back)
			if err != nil || after.Name != "renamed" || !reflect.DeepEqual(after.Link, sample.link) || after.Notes != before.Notes || !reflect.DeepEqual(before.TimeoutMS, after.TimeoutMS) {
				t.Fatal("表单改名往返丢字段")
			}
			if sample.name == "S1_S6_stdio" && (!strings.Contains(text, "9007199254740993") || after.Notes != "首行\n次行") {
				t.Fatal("嵌套扩展或多行备注丢失")
			}
			if sample.name == "S2_http_alias" && (form.Type != "http" || strings.Contains(text, "timeout")) {
				t.Fatal("HTTP 别名或缺省超时未规范化")
			}
		})
	}
}

func TestS4InvalidInputs(t *testing.T) {
	for _, sample := range []struct {
		input definition.DraftInput
		field string
	}{
		{definition.FormInput{Name: "demo", Type: "stdio", CommandLine: `echo "`}, "command"},
		{definition.FormInput{Name: "demo", Type: "stdio", CommandLine: "echo", Environment: "MODE=${BROKEN"}, "env"},
		{definition.FormInput{Name: "demo", Type: "sse", URL: "https://example.invalid", Headers: "X-Key: a\nx-key: b"}, "headers"},
		{definition.FormInput{Name: "demo", Type: "sse", URL: "https://example.invalid", Headers: "X-Key: a\r"}, "headers"},
		{definition.FormInput{Name: "demo", Type: "http", URL: "https://example.invalid", Timeout: "999"}, "timeout"},
		{definition.JSONInput(`{"name":"x","name":"y","command":"echo"}`), "name"},
		{definition.JSONInput(`{"name":"x","command":"echo","vendor":{"a":1,"a":2}}`), "vendor"},
		{definition.JSONInput(`{"name":"x","command":"echo","assignments":{}}`), "assignments"},
		{definition.JSONInput(`{"name":"x","command":"echo","id":"spoof"}`), "id"},
		{definition.JSONInput(`{"name":"x","type":"http","url":"https:///mcp"}`), "url"},
		{definition.JSONInput(`{"name":"x","type":"http","url":"https://example.invalid","command":"echo"}`), "command"},
		{definition.JSONInput(`{"name":"x","type":"http","url":"https://example.invalid","headers":{"X-Test":"a\nb"}}`), "headers"},
		{definition.JSONInput(`{"name":"x","type":"http","url":"https://example.invalid","headers":{"Authorization":"Bearer plaintext"}}`), "headers"},
		{definition.JSONInput(`{"name":"x","type":"http","url":"https://example.invalid","headers":{"Mcp-Session-Id":"test"}}`), "headers"},
		{definition.JSONInput(`{"name":"x","command":"echo","timeout":999}`), "timeout"},
		{definition.JSONInput(`{"name":"x","command":"echo","timeout":1000.5}`), "timeout"},
		{definition.JSONInput(`{"name":"x","command":"echo","args":[null]}`), "args"},
		{definition.JSONInput(`{"mcpServers":{}}`), "mcpServers"},
		{definition.JSONInput(`[]`), ""},
	} {
		got, err := definition.Convert(sample.input, definition.JSON)
		var problem *definition.InputError
		if got != nil || !errors.As(err, &problem) || problem.Field != sample.field || problem.Remedy == "" || (problem.Field == "" && (problem.Line < 1 || problem.Column < 1)) {
			t.Fatalf("字段 %q 未给出明确错误和修正方向，得到 %v", sample.field, err)
		}
	}
	multiline := definition.JSONInput(`{"name":"x","command":"echo","env":{"MODE":"a\nb"}}`)
	if _, err := definition.Parse(multiline); err != nil {
		t.Fatal(err)
	}
	var problem *definition.InputError
	if got, err := definition.Convert(multiline, definition.Form); got != nil || !errors.As(err, &problem) || problem.Field != "env.MODE" {
		t.Fatal("不可表示的多行变量应留在 JSON 并指出字段")
	}
}

func TestS8SwitchBranch(t *testing.T) {
	input := definition.FormInput{Name: "demo", Type: "http", URL: "https://example.invalid/mcp", CommandLine: "echo old", Environment: "OLD=value"}
	got, err := definition.Convert(input, definition.JSON)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(got.(definition.JSONInput)), &doc); err != nil {
		t.Fatal(err)
	}
	want := map[string]json.RawMessage{"name": json.RawMessage(`"demo"`), "type": json.RawMessage(`"http"`), "url": json.RawMessage(`"https://example.invalid/mcp"`)}
	if !reflect.DeepEqual(doc, want) {
		t.Fatal("远程定义多出旧字段或登记字段")
	}
}
