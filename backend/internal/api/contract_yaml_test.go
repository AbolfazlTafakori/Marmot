package api

import (
	"strconv"
	"strings"
)

// The subset of YAML that openapi.yaml is written in: block mappings and
// sequences, flow collections (also over several lines), quoted and plain
// scalars (also folded) and block scalars. It spares the module a dependency;
// TestContractParser holds it to the file.

type yamlLine struct {
	indent int
	text   string
}

type yamlReader struct {
	lines []yamlLine
	at    int
}

func parseYAML(src string) any {
	r := &yamlReader{}
	for line := range strings.SplitSeq(strings.ReplaceAll(src, "\r", ""), "\n") {
		text := strings.TrimLeft(line, " ")
		if text != "" && text[0] != '#' {
			r.lines = append(r.lines, yamlLine{len(line) - len(text), strings.TrimRight(text, " ")})
		}
	}
	return r.block(0)
}

func (r *yamlReader) more(indent int) bool {
	return r.at < len(r.lines) && r.lines[r.at].indent >= indent
}

// block reads the mapping or sequence whose entries start at the current line.
func (r *yamlReader) block(min int) any {
	if !r.more(min) {
		return nil
	}
	indent := r.lines[r.at].indent
	if text := r.lines[r.at].text; text == "-" || strings.HasPrefix(text, "- ") {
		var list []any
		for r.at < len(r.lines) && r.lines[r.at].indent == indent && strings.HasPrefix(r.lines[r.at].text, "-") {
			rest := strings.TrimLeft(strings.TrimPrefix(r.lines[r.at].text, "-"), " ")
			if _, _, isKey := splitKey(rest); isKey {
				// "- name: x" starts a mapping two columns further in.
				r.lines[r.at] = yamlLine{indent + 2, rest}
				list = append(list, r.block(indent+2))
				continue
			}
			r.at++
			list = append(list, r.value(rest, indent))
		}
		return list
	}
	if _, _, isKey := splitKey(r.lines[r.at].text); !isKey {
		// A value that begins on the line after its key.
		text := r.lines[r.at].text
		r.at++
		return r.value(text, indent-1)
	}
	m := map[string]any{}
	for r.at < len(r.lines) && r.lines[r.at].indent == indent {
		key, rest, isKey := splitKey(r.lines[r.at].text)
		if !isKey {
			break
		}
		r.at++
		m[key] = r.value(rest, indent)
	}
	return m
}

// value reads what follows a key or dash at column indent.
func (r *yamlReader) value(rest string, indent int) any {
	switch {
	case rest == "":
		// A sequence may sit at the column of its key.
		if r.more(indent) && r.lines[r.at].indent == indent && strings.HasPrefix(r.lines[r.at].text, "- ") {
			return r.block(indent)
		}
		if r.more(indent + 1) {
			return r.block(indent + 1)
		}
		return nil
	case rest[0] == '|' || rest[0] == '>':
		var parts []string
		for r.more(indent + 1) {
			parts = append(parts, r.lines[r.at].text)
			r.at++
		}
		return strings.Join(parts, " ")
	}
	for r.more(indent+1) && (rest[0] != '{' && rest[0] != '[' || !balanced(rest)) {
		rest += " " + r.lines[r.at].text
		r.at++
	}
	if rest[0] == '{' || rest[0] == '[' {
		v, _ := flow(rest)
		return v
	}
	return scalar(rest)
}

// splitKey splits "key: value"; the colon must be outside quotes and brackets.
func splitKey(s string) (key, rest string, ok bool) {
	if s == "" || s[0] == '{' || s[0] == '[' {
		return "", "", false
	}
	start := 0
	if s[0] == '\'' || s[0] == '"' {
		start = strings.IndexByte(s[1:], s[0]) + 2
	}
	for i := start; i < len(s); i++ {
		if s[i] == ':' && (i+1 == len(s) || s[i+1] == ' ') {
			return strings.Trim(s[:i], `'"`), strings.TrimLeft(s[i+1:], " "), true
		}
	}
	return "", "", false
}

func balanced(s string) bool {
	depth, quote := 0, byte(0)
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
		}
	}
	return depth == 0
}

// flow reads one value of a flow collection and returns what is left.
func flow(s string) (any, string) {
	s = strings.TrimLeft(s, " ")
	if s == "" {
		return nil, ""
	}
	switch s[0] {
	case '{', '[':
		end := byte('}')
		if s[0] == '[' {
			end = ']'
		}
		m, list := map[string]any{}, []any{}
		for s = strings.TrimLeft(s[1:], " "); s != "" && s[0] != end; s = strings.TrimLeft(s, " ,") {
			if end == ']' {
				var v any
				v, s = flow(s)
				list = append(list, v)
				continue
			}
			k, after := flowScalar(s, ":,}")
			var v any
			left := after
			if value, ok := strings.CutPrefix(after, ":"); ok {
				v, left = flow(value)
			}
			m[strings.Trim(k, `'" `)], s = v, left
		}
		s = strings.TrimPrefix(s, string(end))
		if end == ']' {
			return list, s
		}
		return m, s
	}
	text, rest := flowScalar(s, ",}]")
	return scalar(text), rest
}

// flowScalar reads up to one of stops, or a whole quoted string.
func flowScalar(s, stops string) (string, string) {
	if s[0] == '\'' || s[0] == '"' {
		if i := strings.IndexByte(s[1:], s[0]); i >= 0 {
			return s[:i+2], s[i+2:]
		}
	}
	if i := strings.IndexAny(s, stops); i >= 0 {
		return strings.TrimSpace(s[:i]), s[i:]
	}
	return strings.TrimSpace(s), ""
}

func scalar(s string) any {
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	switch s {
	case "true":
		return true
	case "false":
		return false
	case "null", "~":
		return nil
	}
	if n, err := strconv.Atoi(s); err == nil {
		return float64(n)
	}
	return s
}
