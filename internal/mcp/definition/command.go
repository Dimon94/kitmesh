package definition

import (
	"runtime"
	"strings"
	"unicode"
)

func splitCommand(line string) ([]string, bool) {
	var words []string
	var word strings.Builder
	var quote rune
	started, escaped := false, false
	for i, r := range line {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case runtime.GOOS != "windows" && r == '\\' && quote != '\'':
			escaped = true
		case runtime.GOOS == "windows" && quote == '"' && r == '"' && strings.HasPrefix(line[i+1:], `"`):
			escaped = true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote = r
		case unicode.IsSpace(r):
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
			continue
		default:
			word.WriteRune(r)
		}
		started = true
	}
	if started {
		words = append(words, word.String())
	}
	return words, quote == 0 && !escaped
}

func joinCommand(command string, args []string) string {
	words := append([]string{command}, args...)
	special := "\\\"'"
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	if runtime.GOOS == "windows" {
		special = "\"'"
		escape = strings.NewReplacer(`"`, `""`)
	}
	for i, word := range words {
		if word == "" || strings.ContainsAny(word, special) || strings.IndexFunc(word, unicode.IsSpace) >= 0 {
			words[i] = `"` + escape.Replace(word) + `"`
		}
	}
	return strings.Join(words, " ")
}
