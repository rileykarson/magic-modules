package mmv1lint

import (
	"bytes"
	"strings"
)

const (
	bundledCIInfraRuleName = "bundled-ci-infra"
	ciInfraMainTFPath      = ".ci/infra/terraform/main.tf"
)

var bundledCIInfraRule = Rule{
	Name: bundledCIInfraRuleName,
	Pathspecs: []string{
		ciInfraMainTFPath,
		"mmv1/*",
	},
	Check: checkBundledCIInfra,
}

func checkBundledCIInfra(files []ChangedFile) ([]Finding, error) {
	var ciFile *ChangedFile
	hasMMv1Change := false

	for i := range files {
		f := &files[i]
		if f.Path == ciInfraMainTFPath {
			if len(f.After) > 0 && !bytes.Equal(f.Before, f.After) {
				ciFile = f
			}
			continue
		}
		if strings.HasPrefix(f.Path, "mmv1/") && !bytes.Equal(f.Before, f.After) {
			hasMMv1Change = true
		}
	}

	if ciFile == nil || !hasMMv1Change {
		return nil, nil
	}

	return []Finding{
		{
			Rule:    bundledCIInfraRuleName,
			File:    ciInfraMainTFPath,
			LineNum: 1,
			Line:    lineAt(ciFile.After, 1),
			Message: "do not bundle .ci/infra/terraform/main.tf edits with mmv1/ changes; open a separate .ci PR after enabling the API on live CI projects (see .ci/infra/terraform/README.md)",
		},
	}, nil
}
