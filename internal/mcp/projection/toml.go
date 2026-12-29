package projection

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

type tomlFields map[string]string

func (f tomlFields) canonical() []byte {
	raw, _ := json.Marshal(f)
	return raw
}

type span struct{ start, end int }

type tomlServer struct {
	fields tomlFields
	spans  []span
	table  bool
}

type tomlDocument struct {
	raw     []byte
	servers map[string]*tomlServer
}

func (d tomlDocument) entry(name, except string) ([]byte, bool) {
	server := d.servers[name]
	if server == nil || name == except {
		return nil, false
	}
	if !server.table {
		return nil, true
	}
	return server.fields.canonical(), true
}

func (d tomlDocument) replace(target string, desired *stdioEntry) []byte {
	if desired == nil {
		return d.replaceFields(target, "", nil)
	}
	return d.replaceFields(target, desired.name, tomlStdio(desired.Stdio))
}

func (d tomlDocument) replaceFields(target, replacement string, fields tomlFields) []byte {
	var out bytes.Buffer
	last := 0
	if old := d.servers[target]; old != nil {
		for _, edit := range old.spans {
			out.Write(d.raw[last:edit.start])
			last = edit.end
		}
	}
	out.Write(d.raw[last:])
	// 原文件末尾无换行时保持无换行：撤掉位于末尾的表要同时撤掉追加时补的分隔换行。
	open := len(d.raw) != 0 && d.raw[len(d.raw)-1] != '\n'
	if open && last == len(d.raw) {
		out.Truncate(len(bytes.TrimSuffix(bytes.TrimSuffix(out.Bytes(), []byte("\n")), []byte("\r"))))
	}
	if fields != nil {
		if out.Len() != 0 && out.Bytes()[out.Len()-1] != '\n' {
			out.WriteByte('\n')
		}
		name, _ := json.Marshal(replacement)
		lines := []string{"[mcp_servers." + string(name) + "]"}

		for _, key := range []string{"command", "args", "env_vars", "url"} {
			if value := fields[key]; value != "" {
				lines = append(lines, key+" = "+value)
			}
		}
		out.WriteString(strings.Join(lines, "\n"))
		if !open {
			out.WriteByte('\n')
		}
	}
	// nil 表示恢复到原文件缺失。撤掉最后一个表时仍保留空配置文件。
	return append([]byte{}, out.Bytes()...)
}

type tomlKind uint8

const (
	tomlImplicit tomlKind = iota
	tomlTable
	tomlArray
	tomlDotted
	tomlValue
)

type tomlNode struct {
	kind tomlKind
	keys map[string]*tomlNode
}

func (n *tomlNode) add(path []string, kind tomlKind) (*tomlNode, bool) {
	for i, key := range path {
		if n.kind == tomlValue {
			return nil, false
		}
		if n.keys == nil {
			n.keys = map[string]*tomlNode{}
		}
		child, exists := n.keys[key]
		if !exists {
			child = &tomlNode{}
			n.keys[key] = child
		}
		if i == len(path)-1 {
			switch {
			case !exists, child.kind == tomlImplicit && kind == tomlTable:
				child.kind = kind
			case child.kind == tomlArray && kind == tomlArray:
				child.keys = nil
			default:
				return nil, false
			}
			return child, true
		}
		if !exists && kind == tomlValue {
			child.kind = tomlDotted
		}
		n = child
	}
	return nil, false
}

func parseTOML(raw []byte) (tomlDocument, bool) {
	p := tomlParser{raw: string(raw)}
	doc := tomlDocument{raw: raw, servers: map[string]*tomlServer{}}
	var root tomlNode
	table := &root
	var scope []string
	for {
		p.space(true)
		if p.at == len(p.raw) {
			return doc, true
		}
		start := p.at
		var path []string
		var value string
		if p.take('[') {
			kind := tomlTable
			if p.take('[') {
				kind = tomlArray
			}
			var ok bool
			path, ok = p.path()
			if !ok || !p.take(']') || kind == tomlArray && !p.take(']') {
				return doc, false
			}
			table, ok = root.add(path, kind)
			if !ok || kind == tomlArray && path[0] == "mcp_servers" {
				return doc, false
			}
			scope = path
		} else {
			key, ok := p.path()
			if !ok || !p.take('=') {
				return doc, false
			}
			p.space(false)
			from := p.at
			if !p.value() {
				return doc, false
			}
			value = p.raw[from:p.at]
			if _, ok := table.add(key, tomlValue); !ok {
				return doc, false
			}
			path = append(slices.Clone(scope), key...)
			if len(path) == 1 && path[0] == "mcp_servers" {
				return doc, false
			}
		}
		end := p.at
		p.space(false)
		if p.at < len(p.raw) && !strings.ContainsRune("#\r\n", rune(p.raw[p.at])) {
			return doc, false
		}
		if p.at == len(p.raw) || p.raw[p.at] != '#' {
			start = strings.LastIndexByte(p.raw[:start], '\n') + 1
			end = p.at
			if end < len(p.raw) && p.raw[end] == '\r' {
				end++
			}
			if end < len(p.raw) && p.raw[end] == '\n' {
				end++
			}
		}
		if len(path) < 2 || path[0] != "mcp_servers" {
			continue
		}
		name := path[1]
		server := doc.servers[name]
		if server == nil {
			server = &tomlServer{fields: tomlFields{}}
			doc.servers[name] = server
		}
		if value == "" && len(path) == 2 {
			server.table = true
		} else {
			server.fields[strings.Join(path[2:], "\x00")] = value
		}
		server.spans = append(server.spans, span{start, end})
	}
}

type tomlParser struct {
	raw string
	at  int
}

func (p *tomlParser) take(ch byte) bool {
	if p.at == len(p.raw) || p.raw[p.at] != ch {
		return false
	}
	p.at++
	return true
}

func (p *tomlParser) space(lines bool) {
	for p.at < len(p.raw) {
		switch p.raw[p.at] {
		case ' ', '\t':
			p.at++
		case '\r', '\n':
			if !lines {
				return
			}
			p.at++
		case '#':
			if !lines {
				return
			}
			for p.at < len(p.raw) && p.raw[p.at] != '\n' {
				p.at++
			}
		default:
			return
		}
	}
}

func (p *tomlParser) path() ([]string, bool) {
	var keys []string
	for {
		p.space(false)
		begin := p.at
		var key string
		switch {
		case p.take('"'):
			if !p.quoted('"', false) || json.Unmarshal([]byte(p.raw[begin:p.at]), &key) != nil {
				return nil, false
			}
		case p.take('\''):
			if !p.quoted('\'', false) {
				return nil, false
			}
			key = p.raw[begin+1 : p.at-1]
		default:
			for p.at < len(p.raw) && bareKey(p.raw[p.at]) {
				p.at++
			}
			if begin == p.at {
				return nil, false
			}
			key = p.raw[begin:p.at]
		}
		keys = append(keys, key)
		p.space(false)
		if !p.take('.') {
			return keys, true
		}
	}
}

func bareKey(b byte) bool {
	return b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '-' || b == '_'
}

func (p *tomlParser) quoted(quote byte, long bool) bool {
	close := string(quote)
	if long {
		close += close + close
	}
	for p.at < len(p.raw) {
		if strings.HasPrefix(p.raw[p.at:], close) {
			p.at += len(close)
			if long && p.take(quote) {
				p.take(quote)
			}
			return true
		}
		ch := p.raw[p.at]
		p.at++
		if ch < 0x20 && ch != '\t' && !(long && (ch == '\n' || ch == '\r')) || ch == 0x7f {
			return false
		}
		if ch == '\\' && quote == '"' {
			if p.at == len(p.raw) {
				return false
			}
			escape := p.raw[p.at]
			if long && strings.ContainsRune(" \t\r\n", rune(escape)) {
				p.space(false)
				if !p.take('\n') && !(p.take('\r') && p.take('\n')) {
					return false
				}
				for p.at < len(p.raw) && strings.ContainsRune(" \t\r\n", rune(p.raw[p.at])) {
					p.at++
				}
				continue
			}
			p.at++
			if escape == 'u' || escape == 'U' {
				digits := 4
				if escape == 'U' {
					digits = 8
				}
				for range digits {
					if p.at == len(p.raw) || !strings.ContainsRune("0123456789abcdefABCDEF", rune(p.raw[p.at])) {
						return false
					}
					p.at++
				}
			} else if !strings.ContainsRune(`btnfr"\`, rune(escape)) {
				return false
			}
		}
	}
	return false
}

var tomlScalar = regexp.MustCompile(`^(?:true|false|[+-]?(?:inf|nan)|[+-]?(?:0|[1-9](?:_?[0-9])*)(?:\.[0-9](?:_?[0-9])*)?(?:[eE][+-]?[0-9](?:_?[0-9])*)?|0x[0-9A-Fa-f](?:_?[0-9A-Fa-f])*|0o[0-7](?:_?[0-7])*|0b[01](?:_?[01])*|(?:[0-9]{4}-[0-9]{2}-[0-9]{2})(?:[Tt ][0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?(?:[Zz]|[+-][0-9]{2}:[0-9]{2})?)?|[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?)$`)

func (p *tomlParser) value() bool {
	switch {
	case p.take('['):
		p.space(true)
		for !p.take(']') {
			if !p.value() {
				return false
			}
			p.space(true)
			if !p.take(',') {
				return p.take(']')
			}
			p.space(true)
		}
		return true
	case p.take('{'):
		var fields tomlNode
		p.space(false)
		if p.take('}') {
			return true
		}
		for {
			key, ok := p.path()
			if !ok || !p.take('=') {
				return false
			}
			p.space(false)
			if !p.value() {
				return false
			}
			if _, ok := fields.add(key, tomlValue); !ok {
				return false
			}
			p.space(false)
			if !p.take(',') {
				return p.take('}')
			}
		}
	case p.take('"'):
		long := p.takePair('"')
		return p.quoted('"', long)
	case p.take('\''):
		long := p.takePair('\'')
		return p.quoted('\'', long)
	default:
		start := p.at
		for p.at < len(p.raw) && !strings.ContainsRune("#,}\r\n\t]", rune(p.raw[p.at])) {
			p.at++
		}
		p.at = start + len(strings.TrimRight(p.raw[start:p.at], " "))
		return tomlScalar.MatchString(p.raw[start:p.at])
	}
}

func (p *tomlParser) takePair(ch byte) bool {
	if len(p.raw)-p.at < 2 || p.raw[p.at] != ch || p.raw[p.at+1] != ch {
		return false
	}
	p.at += 2
	return true
}
