package cmd

import (
	"bytes"
	"testing"

	"github.com/GoogleCloudPlatform/magic-modules/tools/template-check/mmv1lint"
)

func TestFormatMmv1LintFindings(t *testing.T) {
	findings := []mmv1lint.Finding{
		{
			Rule:    "unjustified-skip",
			File:    "mmv1/products/foo/Bar.yaml",
			LineNum: 42,
			Line:    "    skip_vcr: true",
			Message: "needs comment",
		},
		{
			Rule:    "unspecified-enum",
			File:    "mmv1/products/foo/Bar.yaml",
			LineNum: 0,
			Line:    "      - 'FOO_UNSPECIFIED'",
			Message: "omit unspecified",
		},
	}

	var localBuf bytes.Buffer
	formatMmv1LintFindings(&localBuf, findings, false)
	wantLocal := "[unjustified-skip] mmv1/products/foo/Bar.yaml:42: needs comment\n" +
		"  skip_vcr: true\n" +
		"[unspecified-enum] mmv1/products/foo/Bar.yaml: omit unspecified\n" +
		"  - 'FOO_UNSPECIFIED'\n"
	if localBuf.String() != wantLocal {
		t.Errorf("local output mismatch:\ngot:\n%s\nwant:\n%s", localBuf.String(), wantLocal)
	}

	var ghaBuf bytes.Buffer
	formatMmv1LintFindings(&ghaBuf, findings, true)
	wantGHA := "::error file=mmv1/products/foo/Bar.yaml,line=42::[unjustified-skip] needs comment\n" +
		"  skip_vcr: true\n" +
		"::error file=mmv1/products/foo/Bar.yaml::[unspecified-enum] omit unspecified\n" +
		"  - 'FOO_UNSPECIFIED'\n"
	if ghaBuf.String() != wantGHA {
		t.Errorf("GHA output mismatch:\ngot:\n%s\nwant:\n%s", ghaBuf.String(), wantGHA)
	}
}
