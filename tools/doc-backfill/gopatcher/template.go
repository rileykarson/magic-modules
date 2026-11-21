package gopatcher

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

type tmplAction struct {
	start int
	end   int
	inner string
}

// condBlockSpan tracks the [start, end) byte span of a {{ if ... }} ... {{ end }}
// block in a .go.tmpl file so field insertions stay in the composite literal's own scope.
type condBlockSpan struct {
	id    int
	start int
	end   int
}

type tmplInfo struct {
	actions    []tmplAction
	condBlocks []condBlockSpan
}

func parseTemplateStructure(src []byte) tmplInfo {
	var actions []tmplAction
	n := len(src)
	for i := 0; i < n; {
		if i+1 >= n || src[i] != '{' || src[i+1] != '{' {
			i++
			continue
		}
		start := i
		i += 2
		if i+1 < n && src[i] == '/' && src[i+1] == '*' {
			if idx := bytes.Index(src[i+2:], []byte("*/}}")); idx >= 0 {
				i += 2 + idx + 4
			} else {
				i = n
			}
		} else {
			var quote byte
			for i < n {
				c := src[i]
				if quote != 0 {
					if quote != '`' && c == '\\' && i+1 < n {
						i += 2
						continue
					}
					if c == quote {
						quote = 0
					}
					i++
					continue
				}
				if c == '"' || c == '`' || c == '\'' {
					quote = c
				} else if c == '}' && i+1 < n && src[i+1] == '}' {
					i += 2
					break
				}
				i++
			}
		}
		end := min(i, n)
		inner := ""
		if end-start >= 4 {
			inner = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(string(src[start+2:end-2]), "-"), "-"))
		}
		actions = append(actions, tmplAction{start: start, end: end, inner: inner})
	}

	var condBlocks []condBlockSpan
	var stack []condBlockSpan
	nextID := 1
	for _, act := range actions {
		if strings.HasPrefix(act.inner, "if ") || strings.HasPrefix(act.inner, "if(") {
			stack = append(stack, condBlockSpan{id: nextID, start: act.start})
			nextID++
		} else if act.inner == "end" && len(stack) > 0 {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			condBlocks = append(condBlocks, condBlockSpan{id: top.id, start: top.start, end: act.end})
		}
	}
	return tmplInfo{actions: actions, condBlocks: condBlocks}
}

// condScopeKey returns a canonical key encoding which template conditional blocks enclose offset.
func (ti tmplInfo) condScopeKey(offset int) string {
	if len(ti.condBlocks) == 0 {
		return ""
	}
	var b strings.Builder
	for _, cb := range ti.condBlocks {
		if offset >= cb.start && offset < cb.end {
			fmt.Fprintf(&b, "%d,", cb.id)
		}
	}
	return b.String()
}

// renderMaskedGoTemplate produces a 1:1 byte-length Go source slice from a .go.tmpl buffer
// by evaluating template conditionals for targetVersion ("beta" or "ga"), masking inactive
// branches and template directives with spaces while preserving every '\n' byte at its exact offset.
func renderMaskedGoTemplate(src []byte, info tmplInfo, targetVersion string) []byte {
	out := make([]byte, len(src))
	copy(out, src)

	blankRange := func(a, b int) {
		for idx := a; idx < b && idx < len(out); idx++ {
			if out[idx] != '\n' {
				out[idx] = ' '
			}
		}
	}

	type condFrame struct {
		parentActive bool
		branchActive bool
		matchedAny   bool
	}
	var stack []condFrame
	isActive := func() bool {
		return len(stack) == 0 || (stack[len(stack)-1].parentActive && stack[len(stack)-1].branchActive)
	}

	cursor := 0
	for _, act := range info.actions {
		activeBefore := isActive()
		if !activeBefore {
			blankRange(cursor, act.start)
		}
		blankRange(act.start, act.end)

		inner := act.inner
		switch {
		case strings.HasPrefix(inner, "if ") || strings.HasPrefix(inner, "if("):
			cond := activeBefore && evalTemplateCond(strings.TrimPrefix(inner, "if"), targetVersion)
			stack = append(stack, condFrame{parentActive: activeBefore, branchActive: cond, matchedAny: cond})
		case strings.HasPrefix(inner, "else if ") || strings.HasPrefix(inner, "else if("):
			if len(stack) > 0 {
				top := &stack[len(stack)-1]
				cond := top.parentActive && !top.matchedAny && evalTemplateCond(strings.TrimPrefix(inner, "else if"), targetVersion)
				top.branchActive = cond
				top.matchedAny = top.matchedAny || cond
			}
		case inner == "else":
			if len(stack) > 0 {
				top := &stack[len(stack)-1]
				top.branchActive = top.parentActive && !top.matchedAny
				top.matchedAny = true
			}
		case inner == "end":
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case activeBefore && (strings.HasPrefix(inner, "\"") || strings.HasPrefix(inner, "`")):
			if unq, err := strconv.Unquote(inner); err == nil && len(unq) <= act.end-act.start {
				copy(out[act.start:], unq)
			}
		}
		cursor = act.end
	}
	if !isActive() {
		blankRange(cursor, len(out))
	}
	return out
}

func evalTemplateCond(expr, targetVersion string) bool {
	if !strings.Contains(expr, "TargetVersionName") {
		return true
	}
	norm := strings.ReplaceAll(strings.TrimSpace(expr), "`", `"`)
	if strings.HasPrefix(norm, "not ") || strings.HasPrefix(norm, "not(") || strings.HasPrefix(norm, "ne ") || strings.HasPrefix(norm, "ne(") {
		if strings.Contains(norm, `"ga"`) {
			return targetVersion != "ga"
		}
		if strings.Contains(norm, `"beta"`) {
			return targetVersion != "beta"
		}
	}
	if strings.HasPrefix(norm, "eq ") || strings.HasPrefix(norm, "eq(") {
		if strings.Contains(norm, `"ga"`) {
			return targetVersion == "ga"
		}
		if strings.Contains(norm, `"beta"`) {
			return targetVersion == "beta"
		}
	}
	return true
}

// unquoteGoLiteralInSource extracts the runtime Go string value from raw Go/template bytes
// spanning [start, end) of a *ast.BasicLit (token.STRING).
// For .go.tmpl files, pure string-literal template actions like {{"{{"}} and {{"}}"}} are
// evaluated first; if a non-literal template directive (e.g. {{ if ... }}) appears inside the
// string literal, ok=false is returned so callers treat it as non-literal.
func unquoteGoLiteralInSource(origBytes []byte, start, end int, isTmpl bool) (string, bool) {
	if start < 0 || end > len(origBytes) || start >= end {
		return "", false
	}
	raw := origBytes[start:end]
	if !isTmpl || !bytes.Contains(raw, []byte("{{")) {
		val, err := strconv.Unquote(string(raw))
		if err != nil {
			return "", false
		}
		return val, true
	}

	info := parseTemplateStructure(raw)
	var rendered strings.Builder
	cursor := 0
	for _, act := range info.actions {
		rendered.Write(raw[cursor:act.start])
		inner := act.inner
		if strings.HasPrefix(inner, "\"") || strings.HasPrefix(inner, "`") {
			unq, err := strconv.Unquote(inner)
			if err != nil {
				return "", false
			}
			rendered.WriteString(unq)
		} else {
			// Non-literal template directive inside string literal: do not overwrite.
			return "", false
		}
		cursor = act.end
	}
	rendered.Write(raw[cursor:])
	val, err := strconv.Unquote(rendered.String())
	if err != nil {
		return "", false
	}
	return val, true
}

var goTemplateBraceEscaper = strings.NewReplacer("{{", `{{"{{"}}`, "}}", `{{"}}"}}`)

// escapeLiteralForGoTemplate escapes {{ and }} inside an already-formatted Go string literal
// ("..." or `...`) so Go's text/template engine renders the exact literal braces without error.
func escapeLiteralForGoTemplate(goLiteral string) string {
	if len(goLiteral) < 2 || (!strings.Contains(goLiteral, "{{") && !strings.Contains(goLiteral, "}}")) {
		return goLiteral
	}
	return goLiteral[:1] + goTemplateBraceEscaper.Replace(goLiteral[1:len(goLiteral)-1]) + goLiteral[len(goLiteral)-1:]
}
