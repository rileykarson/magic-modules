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
	"slices"
	"sort"
	"strings"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/product"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

var (
	// Matches acctest.Nprintf placeholders like %{random_suffix} or %{org_id}.
	nprintfPlaceholderRe = regexp.MustCompile(`%\{([^{}]+)\}`)
	// Matches a standalone Nprintf placeholder occupying an entire line (e.g.
	// `  %{prober_test_run}` or `    %{columns}`), which is invalid HCL as a
	// bare identifier unless masked as a dummy attribute assignment.
	standaloneNprintfLineRe = regexp.MustCompile(`(?m)^([ \t]*)(%\{[^{}]+\})([ \t]*)$`)
	// HCL template control directives start with optional ~ and one of these keywords.
	hclDirectivePrefixRe = regexp.MustCompile(`^~?\s*(?:if|else|endif|for|endfor)(?:\s|$|~)`)
)

// maskNprintfPlaceholders replaces Nprintf %{key} placeholders (excluding real
// HCL template directives like %{if ...} / %{for ...}) with valid HCL identifier
// sentinel tokens so hclparse can parse both DocumentationHCLText and TestHCLText
// cleanly. The returned restore function losslessly restores every placeholder.
func maskNprintfPlaceholders(src string) (string, func(string) string) {
	return maskNprintfPlaceholdersMode(src, false)
}

func maskNprintfPlaceholdersMode(src string, maskStandaloneLines bool) (string, func(string) string) {
	type replacement struct {
		token string
		orig  string
	}
	var reps []replacement
	work := src
	if maskStandaloneLines {
		work = standaloneNprintfLineRe.ReplaceAllStringFunc(work, func(match string) string {
			sub := standaloneNprintfLineRe.FindStringSubmatch(match)
			if len(sub) != 4 {
				return match
			}
			ph := sub[2]
			inner := ph[2 : len(ph)-1]
			if hclDirectivePrefixRe.MatchString(inner) {
				return match
			}
			tok := fmt.Sprintf("__MMV1_NPRINTF_LINE_%d__ = true", len(reps))
			reps = append(reps, replacement{token: tok, orig: ph})
			return sub[1] + tok + sub[3]
		})
	}
	masked := nprintfPlaceholderRe.ReplaceAllStringFunc(work, func(match string) string {
		inner := match[2 : len(match)-1]
		if hclDirectivePrefixRe.MatchString(inner) {
			return match
		}
		tok := fmt.Sprintf("__MMV1_NPRINTF_%d__", len(reps))
		reps = append(reps, replacement{token: tok, orig: match})
		return tok
	})
	restore := func(s string) string {
		// Restore in reverse order so longer numeric suffixes are replaced first.
		for i := len(reps) - 1; i >= 0; i-- {
			s = strings.ReplaceAll(s, reps[i].token, reps[i].orig)
		}
		return s
	}
	return masked, restore
}

// parseHCLWithMasking parses hclText after masking Nprintf placeholders. If
// standard identifier masking fails (for example when a template injects a
// whole attribute or block via a standalone `%{var}` line), it retries with
// standalone-line attribute masking.
func parseHCLWithMasking(hclText, filename string) (*hcl.File, string, func(string) string, hcl.Diagnostics) {
	masked, restore := maskNprintfPlaceholdersMode(hclText, false)
	parser := hclparse.NewParser()
	f, diags := parser.ParseHCL([]byte(masked), filename)
	if !diags.HasErrors() {
		return f, masked, restore, diags
	}

	masked2, restore2 := maskNprintfPlaceholdersMode(hclText, true)
	if masked2 != masked {
		parser2 := hclparse.NewParser()
		f2, diags2 := parser2.ParseHCL([]byte(masked2), filename)
		if !diags2.HasErrors() {
			return f2, masked2, restore2, diags2
		}
	}
	return f, masked, restore, diags
}

// BlockAnalysis describes the inferred version requirement of a single top-level
// Google HCL block.
type BlockAnalysis struct {
	Kind       BlockKind
	Type       string
	Label      string
	MinVersion string
	Reasons    []string
}

// AnalysisResult summarizes the inferred minimum provider version of an HCL snippet.
type AnalysisResult struct {
	MinVersion string
	Reasons    []string
	Blocks     []BlockAnalysis
}

// AnalyzeHCL parses hclText with hcl/v2 and computes the minimum provider version
// required across all google_* resource, data, ephemeral, list, and action blocks.
func AnalyzeHCL(hclText, filename string, catalog *Catalog) (*AnalysisResult, error) {
	f, _, _, diags := parseHCLWithMasking(hclText, filename)
	if diags.HasErrors() {
		return nil, fmt.Errorf("parsing HCL %s: %s", filename, diags.Error())
	}

	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return &AnalysisResult{MinVersion: "ga"}, nil
	}

	res := &AnalysisResult{MinVersion: "ga"}
	reasonSet := make(map[string]bool)

	for _, blk := range body.Blocks {
		kind, ok := blockKindFromHCL(blk.Type)
		if !ok || len(blk.Labels) < 1 {
			continue
		}
		tfType := blk.Labels[0]
		if !strings.HasPrefix(tfType, "google_") {
			continue
		}

		label := ""
		if len(blk.Labels) >= 2 {
			label = blk.Labels[1]
		}

		ba := BlockAnalysis{
			Kind:       kind,
			Type:       tfType,
			Label:      label,
			MinVersion: "ga",
		}

		if tv := catalog.TypeMinVersion(kind, tfType); VersionIndex(tv) > VersionIndex("ga") {
			ba.MinVersion = MaxVersion(ba.MinVersion, tv)
			r := fmt.Sprintf("%s:%s (%s)", kind, tfType, tv)
			ba.Reasons = append(ba.Reasons, r)
			reasonSet[r] = true
		}

		// Extract configured field paths inside the block. For Terraform `list`
		// blocks, resource-specific arguments live inside the nested `config` block.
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

		sortedPaths := make([]string, 0, len(paths))
		for p := range paths {
			sortedPaths = append(sortedPaths, p)
		}
		slices.Sort(sortedPaths)

		for _, fp := range sortedPaths {
			if fv := catalog.FieldMinVersion(kind, tfType, fp); VersionIndex(fv) > VersionIndex("ga") {
				ba.MinVersion = MaxVersion(ba.MinVersion, fv)
				r := fmt.Sprintf("field:%s:%s.%s (%s)", kind, tfType, fp, fv)
				ba.Reasons = append(ba.Reasons, r)
				reasonSet[r] = true
			}
		}

		slices.Sort(ba.Reasons)
		ba.Reasons = slices.Compact(ba.Reasons)
		res.MinVersion = MaxVersion(res.MinVersion, ba.MinVersion)
		res.Blocks = append(res.Blocks, ba)
	}

	for r := range reasonSet {
		res.Reasons = append(res.Reasons, r)
	}
	slices.Sort(res.Reasons)
	return res, nil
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
		if prefix == "" && isMetaArgument(name) {
			continue
		}
		p := name
		if prefix != "" {
			p = prefix + "." + name
		}
		out[p] = true
	}
	for _, blk := range body.Blocks {
		if prefix == "" && isMetaBlock(blk.Type) {
			continue
		}
		if blk.Type == "dynamic" && len(blk.Labels) > 0 {
			p := blk.Labels[0]
			if prefix != "" {
				p = prefix + "." + blk.Labels[0]
			}
			out[p] = true
			for _, sub := range blk.Body.Blocks {
				if sub.Type == "content" {
					extractFieldPaths(sub.Body, p, out)
				}
			}
			continue
		}
		p := blk.Type
		if prefix != "" {
			p = prefix + "." + blk.Type
		}
		out[p] = true
		extractFieldPaths(blk.Body, p, out)
	}
}

func isMetaArgument(name string) bool {
	switch name {
	case "provider", "depends_on", "count", "for_each", "lifecycle":
		return true
	default:
		return false
	}
}

func isMetaBlock(name string) bool {
	switch name {
	case "lifecycle", "timeouts", "provisioner", "connection":
		return true
	default:
		return false
	}
}

type byteEdit struct {
	start int
	end   int
	text  string
}

// AnnotateProvider rewrites hclText so every google_* resource, data, ephemeral,
// list, and action block (and any `provider "google"` block) targets the given
// non-GA provider version (e.g. "beta" -> "google-beta", "nightly" -> "google-nightly").
//
// When targetVersion is "" or "ga", hclText is returned unchanged.
// Edits are performed via hclsyntax byte ranges so original comments, heredocs,
// alignment, blank lines, and Nprintf placeholders are preserved verbatim.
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

		_, ok := blockKindFromHCL(blk.Type)
		if !ok || len(blk.Labels) < 1 || !strings.HasPrefix(blk.Labels[0], "google_") {
			continue
		}

		if attr, exists := blk.Body.Attributes["provider"]; exists {
			exprRange := attr.Expr.Range()
			exprText := strings.TrimSpace(masked[exprRange.Start.Byte:exprRange.End.Byte])
			if rewritten, changed := rewriteProviderExpr(exprText, providerName); changed {
				edits = append(edits, byteEdit{
					start: exprRange.Start.Byte,
					end:   exprRange.End.Byte,
					text:  rewritten,
				})
			}
			continue
		}

		indent := detectBlockBodyIndent(masked, blk)
		insertPos := blk.OpenBraceRange.End.Byte
		// If the block is single-line empty like `data "google_client_config" "current" {}`,
		// expand cleanly to multi-line so the injected attribute is valid HCL.
		if isSingleLineBlock(masked, blk) {
			closeStart := blk.CloseBraceRange.Start.Byte
			inner := strings.TrimSpace(masked[insertPos:closeStart])
			blockIndent := detectLineIndent(masked, blk.TypeRange.Start.Byte)
			if inner == "" {
				edits = append(edits, byteEdit{
					start: insertPos,
					end:   closeStart,
					text:  fmt.Sprintf("\n%s  provider = %s\n%s", blockIndent, providerName, blockIndent),
				})
			} else {
				edits = append(edits, byteEdit{
					start: insertPos,
					end:   closeStart,
					text:  fmt.Sprintf("\n%s  provider = %s\n%s  %s\n%s", blockIndent, providerName, blockIndent, inner, blockIndent),
				})
			}
			continue
		}

		edits = append(edits, byteEdit{
			start: insertPos,
			end:   insertPos,
			text:  fmt.Sprintf("\n%sprovider = %s", indent, providerName),
		})
	}

	if len(edits) == 0 {
		return hclText, nil
	}

	// Apply edits in descending byte-offset order.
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
	// If an expression already specifies another google-* provider (e.g. google-beta
	// upgraded to google-nightly), update the provider root while preserving any alias.
	for _, v := range product.ORDER[1:] {
		prefix := "google-" + v
		if exprText == prefix || exprText == `"`+prefix+`"` {
			if exprText == targetProvider {
				return exprText, false
			}
			return targetProvider, true
		}
		if strings.HasPrefix(exprText, prefix+".") {
			rewritten := targetProvider + strings.TrimPrefix(exprText, prefix)
			return rewritten, rewritten != exprText
		}
	}
	return exprText, false
}

func isSingleLineBlock(src string, blk *hclsyntax.Block) bool {
	return blk.OpenBraceRange.End.Line == blk.CloseBraceRange.Start.Line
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
	// Look for the first non-empty line inside the block body to match existing indentation.
	start := blk.OpenBraceRange.End.Byte
	end := blk.CloseBraceRange.Start.Byte
	if start < 0 || end > len(src) || start >= end {
		return "  "
	}
	lines := strings.Split(src[start:end], "\n")
	// Skip lines[0] (remainder of the opening brace line).
	for _, line := range lines[1:] {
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
	return detectLineIndent(src, blk.TypeRange.Start.Byte) + "  "
}

// ValidateHCLSyntax verifies that hclText (after masking Nprintf placeholders)
// parses cleanly with hcl/v2.
func ValidateHCLSyntax(hclText, filename string) hcl.Diagnostics {
	_, _, _, diags := parseHCLWithMasking(hclText, filename)
	return diags
}
