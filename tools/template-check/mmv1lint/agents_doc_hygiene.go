package mmv1lint

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	agentsDocHygieneRuleName = "agents-doc-hygiene"
	wrongMagicModulesOrg     = "googleapis/magic-modules"
	skillTemplatePath        = ".agents/skills/SKILL_TEMPLATE.md"
)

var (
	skillTemplatePlaceholders = []string{
		"Provide the exact bash commands the agent should run",
		"Instructions on how the agent should verify the command succeeded",
	}
	mdLinkRe = regexp.MustCompile(`\[(?:[^\[\]\n]|\\.)*\]\(([^)\n]+)\)`)
)

var agentsDocHygieneRule = Rule{
	Name: agentsDocHygieneRuleName,
	Pathspecs: []string{
		"AGENTS.md",
		".agents/*.md",
	},
	Check: func(files []ChangedFile) ([]Finding, error) {
		return checkAgentsDocHygiene(files, findAgentsDocRepoRoot())
	},
}

type agentsDocEntry struct {
	kind    string // "placeholder", "wrong-org", or "broken-link"
	value   string
	line    int
	message string
}

type agentsDocKey struct {
	kind  string
	value string
}

func checkAgentsDocHygiene(files []ChangedFile, repoRoot string) ([]Finding, error) {
	presentFiles := make(map[string]bool, len(files))
	for _, f := range files {
		if len(f.After) > 0 {
			presentFiles[path.Clean(filepath.ToSlash(f.Path))] = true
		}
	}

	var findings []Finding
	for _, f := range files {
		if !isAgentsDocPath(f.Path) {
			continue
		}
		if len(bytes.TrimSpace(f.After)) == 0 {
			continue
		}

		afterEntries := scanAgentsDocEntries(f.Path, f.After, repoRoot, presentFiles)
		if len(afterEntries) == 0 {
			continue
		}

		var beforeEntries []agentsDocEntry
		if len(bytes.TrimSpace(f.Before)) > 0 {
			beforeEntries = scanAgentsDocEntries(f.Path, f.Before, repoRoot, presentFiles)
		}

		for _, e := range filterAddedItems(beforeEntries, afterEntries, f.Before, f.After,
			func(e agentsDocEntry) agentsDocKey {
				return agentsDocKey{kind: e.kind, value: e.value}
			},
			func(e agentsDocEntry) int { return e.line },
		) {
			findings = append(findings, Finding{
				Rule:    agentsDocHygieneRuleName,
				File:    f.Path,
				LineNum: e.line,
				Line:    lineAt(f.After, e.line),
				Message: e.message,
			})
		}
	}
	return findings, nil
}

func isAgentsDocPath(p string) bool {
	if strings.HasPrefix(p, ".agents/archive/") {
		return false
	}
	return p == "AGENTS.md" || (strings.HasPrefix(p, ".agents/") && strings.HasSuffix(p, ".md"))
}

func findAgentsDocRepoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		mmv1Info, mmv1Err := os.Stat(filepath.Join(dir, "mmv1"))
		agentsInfo, agentsErr := os.Stat(filepath.Join(dir, "AGENTS.md"))
		if mmv1Err == nil && mmv1Info.IsDir() && agentsErr == nil && !agentsInfo.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func scanAgentsDocEntries(filePath string, src []byte, repoRoot string, presentFiles map[string]bool) []agentsDocEntry {
	isSkillTemplate := filePath == skillTemplatePath
	fileDir := path.Dir(filepath.ToSlash(filePath))
	lines := strings.Split(string(src), "\n")

	var entries []agentsDocEntry
	var fenceChar byte
	fenceLen := 0

	for i, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		if fenceChar != 0 {
			if ch, n, info, ok := parseMarkdownFence(line); ok && ch == fenceChar && n >= fenceLen && info == "" {
				fenceChar = 0
				fenceLen = 0
			}
			continue
		}
		if ch, n, info, ok := parseMarkdownFence(line); ok && (ch == '~' || !strings.ContainsRune(info, '`')) {
			fenceChar = ch
			fenceLen = n
			continue
		}

		lineNum := i + 1
		masked := maskInlineCodeSpans(line)

		if !isSkillTemplate {
			for _, ph := range skillTemplatePlaceholders {
				for range strings.Count(masked, ph) {
					entries = append(entries, agentsDocEntry{
						kind:    "placeholder",
						value:   ph,
						line:    lineNum,
						message: fmt.Sprintf("remove verbatim `SKILL_TEMPLATE.md` placeholder text %q", ph),
					})
				}
			}
		}

		for range strings.Count(masked, wrongMagicModulesOrg) {
			entries = append(entries, agentsDocEntry{
				kind:    "wrong-org",
				value:   wrongMagicModulesOrg,
				line:    lineNum,
				message: "use `GoogleCloudPlatform/magic-modules` instead of `googleapis/magic-modules`",
			})
		}

		if repoRoot != "" {
			for _, m := range mdLinkRe.FindAllStringSubmatch(masked, -1) {
				if len(m) < 2 {
					continue
				}
				rawTarget := strings.TrimSpace(m[1])
				target, ok := normalizeRelativeMarkdownTarget(rawTarget)
				if !ok {
					continue
				}
				resolved := path.Clean(path.Join(fileDir, target))
				if resolved == ".." || strings.HasPrefix(resolved, "../") {
					entries = append(entries, agentsDocEntry{
						kind:    "broken-link",
						value:   resolved,
						line:    lineNum,
						message: fmt.Sprintf("broken relative markdown link %q (resolved to %q)", rawTarget, resolved),
					})
					continue
				}
				if presentFiles[resolved] {
					continue
				}
				if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(resolved))); err != nil {
					entries = append(entries, agentsDocEntry{
						kind:    "broken-link",
						value:   resolved,
						line:    lineNum,
						message: fmt.Sprintf("broken relative markdown link %q (resolved to %q)", rawTarget, resolved),
					})
				}
			}
		}
	}

	return entries
}

func parseMarkdownFence(line string) (char byte, length int, info string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
		return 0, 0, "", false
	}
	ch := trimmed[0]
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n < 3 {
		return 0, 0, "", false
	}
	return ch, n, strings.TrimSpace(trimmed[n:]), true
}

// maskInlineCodeSpans replaces matched CommonMark inline backtick code spans
// with spaces so link brackets outside the span (such as [`doc`](doc.md)) stay
// intact while literals inside code spans are ignored.
func maskInlineCodeSpans(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	buf := []byte(line)
	for i := 0; i < len(buf); {
		if buf[i] != '`' {
			i++
			continue
		}
		openStart := i
		for i < len(buf) && buf[i] == '`' {
			i++
		}
		tickLen := i - openStart
		closeIdx := findClosingBackticks(buf, i, tickLen)
		if closeIdx < 0 {
			continue
		}
		for j := openStart; j < closeIdx+tickLen; j++ {
			buf[j] = ' '
		}
		i = closeIdx + tickLen
	}
	return string(buf)
}

func findClosingBackticks(buf []byte, start, tickLen int) int {
	for i := start; i < len(buf); {
		if buf[i] != '`' {
			i++
			continue
		}
		runStart := i
		for i < len(buf) && buf[i] == '`' {
			i++
		}
		if i-runStart == tickLen {
			return runStart
		}
	}
	return -1
}

func normalizeRelativeMarkdownTarget(raw string) (string, bool) {
	target := strings.TrimSpace(raw)
	if target == "" {
		return "", false
	}
	if strings.HasPrefix(target, "<") {
		end := strings.IndexByte(target, '>')
		if end <= 0 || (end < len(target)-1 && target[end+1] != ' ' && target[end+1] != '\t') {
			return "", false
		}
		target = strings.TrimSpace(target[1:end])
	} else if idx := strings.IndexAny(target, " \t"); idx >= 0 {
		target = target[:idx]
	}
	if target == "" || strings.HasPrefix(target, "#") {
		return "", false
	}
	if idx := strings.IndexAny(target, "?#"); idx >= 0 {
		target = target[:idx]
	}
	if target == "" {
		return "", false
	}
	lower := strings.ToLower(target)
	for _, scheme := range []string{"http://", "https://", "mailto:", "file://"} {
		if strings.HasPrefix(lower, scheme) {
			return "", false
		}
	}
	if strings.HasPrefix(target, "/") || strings.ContainsAny(target, "<>{}[]*") {
		return "", false
	}
	return target, true
}
