// Copyright 2026 Google Inc.
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package schemaversion

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/product"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

var (
	nprintfPlaceholderRe    = regexp.MustCompile(`%\{([^{}]+)\}`)
	standaloneNprintfLineRe = regexp.MustCompile(`(?m)^([ \t]*)(%\{[^{}]+\})([ \t]*)$`)
	hclDirectivePrefixRe    = regexp.MustCompile(`^~?\s*(?:if|else|endif|for|endfor)(?:\s|$|~)`)
)

func maskNprintfPlaceholders(src string, maskStandaloneLines bool) (string, func(string) string) {
	type replacement struct{ token, orig string }
	var reps []replacement
	work := src
	if maskStandaloneLines {
		work = standaloneNprintfLineRe.ReplaceAllStringFunc(work, func(match string) string {
			sub := standaloneNprintfLineRe.FindStringSubmatch(match)
			if len(sub) != 4 || hclDirectivePrefixRe.MatchString(sub[2][2:len(sub[2])-1]) {
				return match
			}
			tok := fmt.Sprintf("__MMV1_NPRINTF_LINE_%d__ = true", len(reps))
			reps = append(reps, replacement{token: tok, orig: sub[2]})
			return sub[1] + tok + sub[3]
		})
	}
	masked := nprintfPlaceholderRe.ReplaceAllStringFunc(work, func(match string) string {
		if hclDirectivePrefixRe.MatchString(match[2 : len(match)-1]) {
			return match
		}
		tok := fmt.Sprintf("__MMV1_NPRINTF_%d__", len(reps))
		reps = append(reps, replacement{token: tok, orig: match})
		return tok
	})
	return masked, func(s string) string {
		for i := len(reps) - 1; i >= 0; i-- {
			s = strings.ReplaceAll(s, reps[i].token, reps[i].orig)
		}
		return s
	}
}

func parseHCLWithMasking(hclText, filename string) (*hcl.File, string, func(string) string, hcl.Diagnostics) {
	masked, restore := maskNprintfPlaceholders(hclText, false)
	f, diags := hclparse.NewParser().ParseHCL([]byte(masked), filename)
	if !diags.HasErrors() {
		return f, masked, restore, diags
	}
	if masked2, restore2 := maskNprintfPlaceholders(hclText, true); masked2 != masked {
		if f2, diags2 := hclparse.NewParser().ParseHCL([]byte(masked2), filename); !diags2.HasErrors() {
			return f2, masked2, restore2, diags2
		}
	}
	return f, masked, restore, diags
}

// AnalyzeHCL parses hclText with hcl/v2 and returns the highest minimum
// provider version required across all google_* blocks and configured fields.
func AnalyzeHCL(hclText, filename string, catalog *Catalog) (string, error) {
	f, _, _, diags := parseHCLWithMasking(hclText, filename)
	if diags.HasErrors() {
		return "", fmt.Errorf("parsing HCL %s: %s", filename, diags.Error())
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return "ga", nil
	}

	minVer := "ga"
	for _, blk := range body.Blocks {
		kind, ok := blockKindFromHCL(blk.Type)
		if !ok || len(blk.Labels) < 1 || !strings.HasPrefix(blk.Labels[0], "google_") {
			continue
		}
		tfType := blk.Labels[0]
		minVer = MaxVersion(minVer, catalog.TypeMinVersion(kind, tfType))

		paths := make(map[string]bool)
		if kind == KindList {
			for _, sub := range blk.Body.Blocks {
				if sub.Type == "config" {
					extractFieldPaths(sub.Body, "", paths)
				}
			}
		} else {
			extractFieldPaths(blk.Body, "", paths)
		}
		for fp := range paths {
			minVer = MaxVersion(minVer, catalog.FieldMinVersion(kind, tfType, fp))
		}
	}
	return minVer, nil
}

func blockKindFromHCL(hclBlockType string) (BlockKind, bool) {
	switch hclBlockType {
	case "resource":
		return KindResource, true
	case "data":
		return KindData, true
	case "ephemeral":
		return KindEphemeral, true
	case "list":
		return KindList, true
	case "action":
		return KindAction, true
	default:
		return "", false
	}
}

func extractFieldPaths(body *hclsyntax.Body, prefix string, out map[string]bool) {
	for name := range body.Attributes {
		if strings.HasPrefix(name, "__MMV1_NPRINTF_") {
			continue
		}
		if prefix == "" && (name == "provider" || name == "depends_on" || name == "count" || name == "for_each" || name == "lifecycle") {
			continue
		}
		out[joinPath(prefix, name)] = true
	}
	for _, blk := range body.Blocks {
		if prefix == "" && (blk.Type == "lifecycle" || blk.Type == "timeouts" || blk.Type == "provisioner" || blk.Type == "connection") {
			continue
		}
		if blk.Type == "dynamic" && len(blk.Labels) > 0 {
			p := joinPath(prefix, blk.Labels[0])
			out[p] = true
			for _, sub := range blk.Body.Blocks {
				if sub.Type == "content" {
					extractFieldPaths(sub.Body, p, out)
				}
			}
			continue
		}
		p := joinPath(prefix, blk.Type)
		out[p] = true
		extractFieldPaths(blk.Body, p, out)
	}
}

func joinPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

// AnnotateProvider rewrites hclText so every google_* block (and any
// `provider "google"` block) targets the given non-GA provider version
// (e.g. "beta" -> "google-beta"). Edits use hclsyntax byte ranges to preserve
// comments, alignment, indentation, and Nprintf placeholders verbatim.
func AnnotateProvider(hclText, filename, targetVersion string) (string, error) {
	targetVersion = NormalizeVersion(targetVersion)
	if targetVersion == "ga" {
		return hclText, nil
	}
	providerName := "google-" + targetVersion

	f, masked, restore, diags := parseHCLWithMasking(hclText, filename)
	if diags.HasErrors() {
		return "", fmt.Errorf("parsing HCL %s for provider annotation: %s", filename, diags.Error())
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return hclText, nil
	}

	type byteEdit struct {
		start, end int
		text       string
	}
	var edits []byteEdit
	for _, blk := range body.Blocks {
		if blk.Type == "provider" && len(blk.Labels) == 1 && blk.Labels[0] == "google" {
			edits = append(edits, byteEdit{
				start: blk.LabelRanges[0].Start.Byte,
				end:   blk.LabelRanges[0].End.Byte,
				text:  `"` + providerName + `"`,
			})
			continue
		}
		if _, ok := blockKindFromHCL(blk.Type); !ok || len(blk.Labels) < 1 || !strings.HasPrefix(blk.Labels[0], "google_") {
			continue
		}
		if attr, exists := blk.Body.Attributes["provider"]; exists {
			r := attr.Expr.Range()
			if rewritten, changed := rewriteProviderExpr(strings.TrimSpace(masked[r.Start.Byte:r.End.Byte]), providerName); changed {
				edits = append(edits, byteEdit{start: r.Start.Byte, end: r.End.Byte, text: rewritten})
			}
			continue
		}
		insertPos := blk.OpenBraceRange.End.Byte
		if blk.OpenBraceRange.End.Line == blk.CloseBraceRange.Start.Line {
			closeStart := blk.CloseBraceRange.Start.Byte
			inner := strings.TrimSpace(masked[insertPos:closeStart])
			blockIndent := detectLineIndent(masked, blk.TypeRange.Start.Byte)
			if inner == "" {
				edits = append(edits, byteEdit{start: insertPos, end: closeStart, text: fmt.Sprintf("\n%s  provider = %s\n%s", blockIndent, providerName, blockIndent)})
			} else {
				edits = append(edits, byteEdit{start: insertPos, end: closeStart, text: fmt.Sprintf("\n%s  provider = %s\n%s  %s\n%s", blockIndent, providerName, blockIndent, inner, blockIndent)})
			}
			continue
		}
		edits = append(edits, byteEdit{
			start: insertPos,
			end:   insertPos,
			text:  fmt.Sprintf("\n%sprovider = %s", detectBlockBodyIndent(masked, blk), providerName),
		})
	}
	if len(edits) == 0 {
		return hclText, nil
	}

	sort.Slice(edits, func(i, j int) bool {
		if edits[i].start != edits[j].start {
			return edits[i].start > edits[j].start
		}
		return edits[i].end > edits[j].end
	})
	out := masked
	for _, e := range edits {
		out = out[:e.start] + e.text + out[e.end:]
	}
	return restore(out), nil
}

func rewriteProviderExpr(exprText, targetProvider string) (string, bool) {
	if exprText == "google" || exprText == `"google"` {
		return targetProvider, true
	}
	if strings.HasPrefix(exprText, "google.") {
		return targetProvider + strings.TrimPrefix(exprText, "google"), true
	}
	for _, v := range product.ORDER[1:] {
		prefix := "google-" + v
		if exprText == prefix || exprText == `"`+prefix+`"` {
			return targetProvider, exprText != targetProvider
		}
		if strings.HasPrefix(exprText, prefix+".") {
			rewritten := targetProvider + strings.TrimPrefix(exprText, prefix)
			return rewritten, rewritten != exprText
		}
	}
	return exprText, false
}

func detectLineIndent(src string, byteOffset int) string {
	lineStart := strings.LastIndexByte(src[:byteOffset], '\n') + 1
	i := lineStart
	for i < len(src) && (src[i] == ' ' || src[i] == '\t') {
		i++
	}
	return src[lineStart:i]
}

func detectBlockBodyIndent(src string, blk *hclsyntax.Block) string {
	start, end := blk.OpenBraceRange.End.Byte, blk.CloseBraceRange.Start.Byte
	if start >= 0 && end <= len(src) && start < end {
		for _, line := range strings.Split(src[start:end], "\n")[1:] {
			if strings.TrimSpace(line) == "" {
				continue
			}
			i := 0
			for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
				i++
			}
			if i > 0 {
				return line[:i]
			}
			break
		}
	}
	return detectLineIndent(src, blk.TypeRange.Start.Byte) + "  "
}
