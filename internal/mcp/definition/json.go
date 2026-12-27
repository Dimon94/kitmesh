package definition

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"slices"
	"strings"
)

func commonField(key string) bool {
	switch key {
	case "name", "type", "notes", "timeout":
		return true
	}
	return false
}

func localField(key string) bool { return key == "command" || key == "args" || key == "env" }

func remoteField(key string) bool { return key == "url" || key == "headers" }

func reservedField(key string) bool {
	switch strings.ToLower(key) {
	case "mcpservers", "projects", "id", "serverid", "assignment", "assignments", "assigned",
		"enabled", "ownership", "owner", "version", "registration", "unverified", "hoststate":
		return true
	}
	return false
}

func readJSON(input JSONInput) (draftFields, error) {
	raw := []byte(input)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('{') {
		return draftFields{}, syntax(raw, decoder.InputOffset())
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return draftFields{}, syntax(raw, decoder.InputOffset())
		}
		name := key.(string)
		if _, found := fields[name]; found {
			return draftFields{}, invalid(name, "JSON 字段重复。", "请只保留一个同名字段。")
		}
		if reservedField(name) {
			return draftFields{}, invalid(name, "此字段属于宿主配置或登记。", "请只粘贴单台服务器的定义。")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return draftFields{}, syntax(raw, decoder.InputOffset())
		}
		if err := checkRaw(value, name); err != nil {
			return draftFields{}, err
		}
		fields[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return draftFields{}, syntax(raw, decoder.InputOffset())
	}
	if _, err := decoder.Token(); err != io.EOF {
		return draftFields{}, syntax(raw, decoder.InputOffset())
	}

	name, err := jsonField[string](fields, "name")
	if err != nil {
		return draftFields{}, err
	}
	notes, err := jsonField[string](fields, "notes")
	if err != nil {
		return draftFields{}, err
	}
	rawKind, err := jsonField[string](fields, "type")
	if err != nil {
		return draftFields{}, err
	}
	if rawKind == "" && fields["type"] != nil {
		return draftFields{}, invalid("type", "连接类型为空。", "请选择 stdio、http 或 sse。")
	}
	kind, err := connectionKind(rawKind)
	if err != nil {
		return draftFields{}, err
	}
	d := Definition{Name: name, Notes: notes}
	if fields["timeout"] != nil {
		ms, err := jsonField[int64](fields, "timeout")
		if err != nil {
			return draftFields{}, err
		}
		d.TimeoutMS = &ms
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		switch {
		case kind == "stdio" && remoteField(key), kind != "stdio" && localField(key):
			return draftFields{}, invalid(key, "此字段与所选连接类型冲突。", "请删除另一种连接的字段。")
		case !commonField(key) && !localField(key) && !remoteField(key):
			if d.Extra == nil {
				d.Extra = map[string]json.RawMessage{}
			}
			d.Extra[key] = fields[key]
		}
	}
	result := draftFields{definition: d, kind: kind}
	if kind != "stdio" {
		result.url, err = jsonField[string](fields, "url")
		if err == nil {
			result.headers, err = jsonPairs(fields, "headers")
		}
		return result, err
	}
	result.command, err = jsonField[string](fields, "command")
	if err != nil {
		return draftFields{}, err
	}
	rawArgs, err := jsonField[[]json.RawMessage](fields, "args")
	if err != nil {
		return draftFields{}, err
	}
	for _, arg := range rawArgs {
		value, err := jsonValue[string](arg, "args")
		if err != nil {
			return draftFields{}, err
		}
		result.args = append(result.args, value)
	}
	result.env, err = jsonPairs(fields, "env")
	return result, err
}

func jsonField[T any](fields map[string]json.RawMessage, key string) (T, error) {
	return jsonValue[T](fields[key], key)
}

func jsonValue[T any](raw json.RawMessage, key string) (T, error) {
	var value T
	if raw != nil && (bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, &value) != nil) {
		return value, invalid(key, "JSON 字段类型无效。", "请按服务器配置格式填写该字段。")
	}
	return value, nil
}

func jsonPairs(fields map[string]json.RawMessage, field string) (map[string]string, error) {
	pairs, err := jsonField[map[string]json.RawMessage](fields, field)
	if err != nil || len(pairs) == 0 {
		return nil, err
	}
	result := make(map[string]string, len(pairs))
	for key, pair := range pairs {
		value, err := jsonValue[string](pair, field)
		if err != nil {
			return nil, err
		}
		result[key] = value
	}
	return result, nil
}

func syntax(raw []byte, offset int64) *InputError {
	err := invalid("", "请输入一个完整的 JSON 对象。", "请在标记处修正 JSON。")
	before := raw[:offset]
	err.Line = bytes.Count(before, []byte("\n")) + 1
	err.Column = len(before) - bytes.LastIndexByte(before, '\n')
	return err
}

func checkRaw(raw json.RawMessage, field string) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := readUniqueValue(decoder, field); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return invalid(field, "JSON 值不完整。", "请只填写一个完整的值。")
	}
	return nil
}

func readUniqueValue(decoder *json.Decoder, field string) error {
	token, err := decoder.Token()
	if err != nil {
		return invalid(field, "JSON 值无效。", "请修正该字段的 JSON 格式。")
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]bool{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return invalid(field, "JSON 对象键无效。", "请修正该对象的字段名称。")
			}
			name := key.(string)
			if seen[name] {
				return invalid(field, "JSON 对象内字段重复。", "请只保留一个同名字段。")
			}
			seen[name] = true
			if err := readUniqueValue(decoder, field); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := readUniqueValue(decoder, field); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	if _, err := decoder.Token(); err != nil {
		return invalid(field, "JSON 对象或数组未闭合。", "请补齐结束符。")
	}
	return nil
}
