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

package google

import (
	"errors"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

type sampleYAMLDoc struct {
	Name   string   `yaml:"name"`
	Items  []string `yaml:"items,omitempty"`
	Labels []string `yaml:"labels,omitempty"`
}

func TestYamlValidatorParseErr_AliasAllowlist(t *testing.T) {
	t.Parallel()

	const aliasInput = "name: example\nitems: &shared\n  - a\nlabels: *shared\n"
	cases := []struct {
		name     string
		path     string
		wantPass bool
	}{
		{
			name:     "allows grandfathered chronicle Feed.yaml (repo relative)",
			path:     "mmv1/products/chronicle/Feed.yaml",
			wantPass: true,
		},
		{
			name:     "allows grandfathered chronicle Feed.yaml (mmv1 relative)",
			path:     "products/chronicle/Feed.yaml",
			wantPass: true,
		},
		{
			name:     "allows grandfathered chronicle Feed.yaml (absolute)",
			path:     "/workspace/magic-modules/mmv1/products/chronicle/Feed.yaml",
			wantPass: true,
		},
		{
			name: "rejects normal product path",
			path: "mmv1/products/compute/Instance.yaml",
		},
		{
			name: "rejects lookalike non-grandfathered suffix",
			path: "mmv1/other_products/chronicle/Feed.yaml",
		},
	}

	v := &YamlValidator{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got sampleYAMLDoc
			err := v.ParseErr([]byte(aliasInput), &got, tc.path)
			if tc.wantPass {
				if err != nil {
					t.Fatalf("ParseErr() unexpected error: %v", err)
				}
				if len(got.Labels) != 1 || got.Labels[0] != "a" {
					t.Errorf("ParseErr() labels = %v, want [a]", got.Labels)
				}
				return
			}
			if err == nil {
				t.Fatal("ParseErr() expected alias rejection, got nil")
			}
		})
	}
}

func TestFormatYAMLParseError(t *testing.T) {
	t.Parallel()

	const path = "mmv1/products/example/Resource.yaml"
	cause := &yaml.LoadErrors{
		Errors: []*yaml.LoadError{
			{
				Stage:      yaml.ConstructorStage,
				Mark:       yaml.Mark{Line: 2, Column: 3},
				ContextMsg: "while decoding mapping",
				Message:    "field foo not found",
			},
			{
				Stage:   yaml.ConstructorStage,
				Mark:    yaml.Mark{Line: 5},
				Message: "field bar not found",
			},
		},
	}

	err := formatYAMLParseError(path, cause)
	if !errors.Is(err, cause) {
		t.Errorf("expected formatted error to unwrap to original cause")
	}

	want := strings.Join([]string{
		"Cannot unmarshal data from file " + path + ":",
		"  " + path + ":2:3 (constructor) [while decoding mapping]: field foo not found",
		"  " + path + ":5 (constructor): field bar not found",
	}, "\n")
	if err.Error() != want {
		t.Errorf("formatYAMLParseError() =\n%s\nwant:\n%s", err.Error(), want)
	}
}
