package policy

import (
	"bytes"
	"encoding/json"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Schema 只解释工具参数，不解析外部引用。保留原字段供列举时局部改写。
type Schema struct {
	Properties map[string]json.RawMessage `json:"properties"`
	Required   []string                   `json:"required"`
	Type       string                     `json:"type"`
}

func Parse(raw json.RawMessage) Schema {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return Schema{}
	}
	var s Schema
	if t := fields["type"]; t != nil && (json.Unmarshal(t, &s.Type) != nil || s.Type != "object") {
		return Schema{}
	}
	if required := fields["required"]; required != nil && json.Unmarshal(required, &s.Required) != nil {
		return Schema{}
	}
	if json.Unmarshal(fields["properties"], &s.Properties) != nil {
		s.Properties = nil
	}
	return s
}

func decode(raw json.RawMessage) (any, bool) {
	var v any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	ok := json.Valid(raw) && d.Decode(&v) == nil
	return v, ok
}

func (s Schema) Accepts(key string, raw json.RawMessage) bool {
	value, valid := decode(raw)
	return valid && matches(s.Properties[key], value)
}

func matches(raw json.RawMessage, v any) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return false
	}
	for key, arg := range fields {
		switch key {
		case "type":
			var name string
			var names []string
			if json.Unmarshal(arg, &name) == nil {
				names = []string{name}
			} else if json.Unmarshal(arg, &names) != nil {
				return false
			}
			if !slices.ContainsFunc(names, func(t string) bool { return hasType(v, t) }) {
				return false
			}
		case "enum":
			values, _ := decode(arg)
			options, _ := values.([]any)
			if !slices.ContainsFunc(options, func(x any) bool { return reflect.DeepEqual(x, v) }) {
				return false
			}
		case "const":
			value, _ := decode(arg)
			if !reflect.DeepEqual(value, v) {
				return false
			}
		case "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum":
			if number, ok := v.(json.Number); ok {
				x, _ := new(big.Rat).SetString(string(number))
				y, ok := new(big.Rat).SetString(string(arg))
				if !ok || x == nil {
					return false
				}
				cmp := x.Cmp(y)
				if key == "minimum" && cmp < 0 || key == "maximum" && cmp > 0 || key == "exclusiveMinimum" && cmp <= 0 || key == "exclusiveMaximum" && cmp >= 0 {
					return false
				}
			}
		case "minLength", "maxLength", "minItems", "maxItems":
			var n int
			if json.Unmarshal(arg, &n) != nil || n < 0 {
				return false
			}
			size := 0
			if strings.HasSuffix(key, "Length") {
				text, ok := v.(string)
				if !ok {
					continue
				}
				size = len([]rune(text))
			} else {
				items, ok := v.([]any)
				if !ok {
					continue
				}
				size = len(items)
			}
			if strings.HasPrefix(key, "min") && size < n || strings.HasPrefix(key, "max") && size > n {
				return false
			}
		case "items":
			items, _ := v.([]any)
			for _, item := range items {
				if !matches(arg, item) {
					return false
				}
			}
		case "properties", "required", "additionalProperties":
			obj, ok := v.(map[string]any)
			if !ok {
				continue
			}
			var sub Schema
			if json.Unmarshal(raw, &sub) != nil {
				return false
			}
			for _, k := range sub.Required {
				if _, ok := obj[k]; !ok {
					return false
				}
			}
			for k, item := range obj {
				if spec, declared := sub.Properties[k]; declared {
					if !matches(spec, item) {
						return false
					}
				} else if extra := fields["additionalProperties"]; extra != nil && string(extra) != "true" && !matches(extra, item) {
					return false
				}
			}
		case "title", "description", "default", "examples", "$comment", "deprecated", "readOnly", "writeOnly":
		default:
			return false
		}
	}
	return true
}

func hasType(v any, t string) bool {
	switch x := v.(type) {
	case nil:
		return t == "null"
	case bool:
		return t == "boolean"
	case string:
		return t == "string"
	case []any:
		return t == "array"
	case map[string]any:
		return t == "object"
	case json.Number:
		if t == "number" {
			return true
		}
		n, ok := new(big.Rat).SetString(string(x))
		return t == "integer" && ok && n.IsInt()
	}
	return false
}

var secretField = regexp.MustCompile(`(?i)(^key|password|passwd|passphrase|secret|token|authorization|credentials?|api[-_]?key|private[-_]?key|access[-_]?key|cookie)$`)
var secretText = regexp.MustCompile(`(?i)(bearer\s+|basic\s+|-----begin .*private key|://[^/\s]*:[^/\s]*@|(?:password|secret|token|api[-_]?key)\s*[:=]|sk-[a-z0-9_-]{8,}|gh[pousr]_|github_pat_|xox[baprs]-|glpat-|hf_[a-z0-9]{20,}|AIza[\w-]{35}|(?:sk|rk)_(?:live|test|prod)_|(?:AKIA|ASIA)[A-Z0-9]{16}|eyJ[\w-]+\.eyJ[\w-]+\.)`)

func Credential(key string, raw json.RawMessage) bool {
	v, _ := decode(raw)
	return sensitive(key, v)
}

func sensitive(key string, v any) bool {
	if secretField.MatchString(strings.TrimSpace(key)) {
		return true
	}
	switch x := v.(type) {
	case string:
		return secretText.MatchString(x)
	case map[string]any:
		for k, item := range x {
			if sensitive(k, item) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if sensitive("", item) {
				return true
			}
		}
	}
	return false
}
