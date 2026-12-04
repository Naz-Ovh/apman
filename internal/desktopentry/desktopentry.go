package desktopentry

import "strings"

const MainGroup = "Desktop Entry"

type lineKind uint8

const (
	otherLine lineKind = iota
	headerLine
	keyValueLine
)

type entryLine struct {
	group string
	kind  lineKind
	key   string
	value string
	raw   string
	dirty bool
}

type Entry struct {
	lines []entryLine
}

func New() *Entry { return &Entry{} }

func Parse(data []byte) (*Entry, error) {
	e := New()
	group := ""
	text := string(data)
	if text == "" {
		return e, nil
	}
	parts := strings.Split(text, "\n")
	if parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	for _, raw := range parts {
		raw = strings.TrimSuffix(raw, "\r")
		line := entryLine{group: group, kind: otherLine, raw: raw}
		if strings.HasPrefix(raw, "[") {
			end := strings.IndexByte(raw, ']')
			if end < 0 {
				return nil, errMalformedHeader
			}
			group = raw[1:end]
			line.group, line.kind = group, headerLine
		} else if i := strings.IndexByte(raw, '='); i >= 0 {
			line.kind = keyValueLine
			line.key = strings.TrimSpace(raw[:i])
			line.value = strings.TrimSpace(raw[i+1:])
		}
		e.lines = append(e.lines, line)
	}
	return e, nil
}

var errMalformedHeader = malformedHeaderError{}

type malformedHeaderError struct{}

func (malformedHeaderError) Error() string { return "malformed group header: missing closing ]" }

func (e *Entry) Groups() []string {
	seen := make(map[string]bool)
	var groups []string
	for _, line := range e.lines {
		if line.kind == headerLine && !seen[line.group] {
			seen[line.group] = true
			groups = append(groups, line.group)
		}
	}
	return groups
}

func (e *Entry) Get(group, key string) (string, bool) {
	for _, line := range e.lines {
		if line.kind == keyValueLine && line.group == group && line.key == key {
			return line.value, true
		}
	}
	return "", false
}

func (e *Entry) Set(group, key, value string) {
	for i := range e.lines {
		line := &e.lines[i]
		if line.kind == keyValueLine && line.group == group && line.key == key {
			line.value, line.dirty = value, true
			return
		}
	}
	newLine := entryLine{group: group, kind: keyValueLine, key: key, value: value, dirty: true}
	groupExists := false
	lastKV, header := -1, -1
	for i, line := range e.lines {
		if line.kind == headerLine && line.group == group {
			groupExists = true
			header = i
		}
		if line.group == group && line.kind == keyValueLine {
			lastKV = i
		}
	}
	if !groupExists {
		if len(e.lines) > 0 {
			e.lines = append(e.lines, entryLine{kind: otherLine, raw: ""})
		}
		e.lines = append(e.lines, entryLine{group: group, kind: headerLine, raw: "[" + group + "]"}, newLine)
		return
	}
	insertAt := header + 1
	if lastKV >= 0 {
		insertAt = lastKV + 1
	}
	e.lines = append(e.lines, entryLine{})
	copy(e.lines[insertAt+1:], e.lines[insertAt:])
	e.lines[insertAt] = newLine
}

func (e *Entry) Delete(group, key string) {
	kept := e.lines[:0]
	for _, line := range e.lines {
		if line.kind == keyValueLine && line.group == group && line.key == key {
			continue
		}
		kept = append(kept, line)
	}
	e.lines = kept
}

func (e *Entry) Bytes() []byte {
	if len(e.lines) == 0 {
		return nil
	}
	var b strings.Builder
	for i, line := range e.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		if line.dirty {
			b.WriteString(line.key)
			b.WriteByte('=')
			b.WriteString(line.value)
		} else {
			b.WriteString(line.raw)
		}
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

func SplitExec(exec string) []string {
	var args []string
	for i := 0; i < len(exec); {
		for i < len(exec) && exec[i] == ' ' {
			i++
		}
		if i == len(exec) {
			break
		}
		var arg strings.Builder
		quoted := false
		for i < len(exec) {
			c := exec[i]
			if c == '\\' && quoted && i+1 < len(exec) && strings.ContainsRune("\"`$\\", rune(exec[i+1])) {
				arg.WriteByte(exec[i+1])
				i += 2
				continue
			}
			if c == '"' {
				quoted = !quoted
				i++
				continue
			}
			if c == ' ' && !quoted {
				break
			}
			arg.WriteByte(c)
			i++
		}
		args = append(args, arg.String())
	}
	return args
}

func RewriteExec(exec, newProgram string) string {
	program := newProgram
	if strings.ContainsAny(program, " \t\"`$\\'<>~|&;*?#()") {
		program = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`).Replace(program) + `"`
	}
	if exec == "" {
		return program
	}
	i := 0
	quoted := false
	for i < len(exec) {
		c := exec[i]
		if c == '\\' && quoted && i+1 < len(exec) && strings.ContainsRune("\"`$\\", rune(exec[i+1])) {
			i += 2
			continue
		}
		if c == '"' {
			quoted = !quoted
			i++
			continue
		}
		if c == ' ' && !quoted {
			break
		}
		i++
	}
	return program + exec[i:]
}
