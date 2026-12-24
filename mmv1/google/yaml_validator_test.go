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
	Count  int      `yaml:"count,omitempty"`
	Items  []string `yaml:"items,omitempty"`
	Labels []string `yaml:"labels,omitempty"`
}

func TestYamlValidatorParseErr_Valid(t *testing.T) {
	t.Parallel()

	v := &YamlValidator{}
	var got sampleYAMLDoc
	input := []byte("---\nname: example\ncount: 3\nitems:\n  - a\n  - b\n")
	if err := v.ParseErr(input, &got, "mmv1/products/example/Resource.yaml"); err != nil {
		t.Fatalf("ParseErr() unexpected error: %v", err)
	}
	if got.Name != "example" || got.Count != 3 || len(got.Items) != 2 {
		t.Fatalf("ParseErr() = %+v, want Name=example Count=3 len(Items)=2", got)
	}
}

func TestYamlValidatorParseErr_UnknownFieldsStructuredError(t *testing.T) {
	t.Parallel()

	v := &YamlValidator{}
	var got sampleYAMLDoc
	input := []byte("name: example\nfirst_unknown: 1\nsecond_unknown: 2\n")
	path := "mmv1/products/example/Resource.yaml"

	err := v.ParseErr(input, &got, path)
	if err == nil {
		t.Fatal("ParseErr() expected error for unknown fields, got nil")
	}

	var loadErrs *yaml.LoadErrors
	if !errors.As(err, &loadErrs) {
		t.Fatalf("expected *yaml.LoadErrors via errors.As, got %T: %v", err, err)
	}
	if len(loadErrs.Errors) != 2 {
		t.Fatalf("got %d LoadErrors, want 2: %v", len(loadErrs.Errors), err)
	}
	if loadErrs.Errors[0].Stage != yaml.ConstructorStage || loadErrs.Errors[0].Mark.Line != 2 || loadErrs.Errors[0].Mark.Column <= 0 {
		t.Errorf("first LoadError = %+v, want constructor stage at line 2 with column > 0", loadErrs.Errors[0])
	}
	if loadErrs.Errors[1].Stage != yaml.ConstructorStage || loadErrs.Errors[1].Mark.Line != 3 || loadErrs.Errors[1].Mark.Column <= 0 {
		t.Errorf("second LoadError = %+v, want constructor stage at line 3 with column > 0", loadErrs.Errors[1])
	}

	msg := err.Error()
	for _, want := range []string{
		path + ":2:",
		path + ":3:",
		"(constructor)",
		"first_unknown",
		"second_unknown",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error message %q missing expected substring %q", msg, want)
		}
	}
}

func TestYamlValidatorParseErr_SyntaxErrorStructured(t *testing.T) {
	t.Parallel()

	v := &YamlValidator{}
	var got sampleYAMLDoc
	input := []byte("name: example\nbad: [unclosed\n")
	path := "mmv1/products/example/Resource.yaml"

	err := v.ParseErr(input, &got, path)
	if err == nil {
		t.Fatal("ParseErr() expected syntax error, got nil")
	}

	var loadErr *yaml.LoadError
	if !errors.As(err, &loadErr) {
		t.Fatalf("expected *yaml.LoadError via errors.As, got %T: %v", err, err)
	}
	if loadErr.Mark.Line == 0 {
		t.Errorf("expected non-zero line in LoadError, got %+v", loadErr)
	}
	if loadErr.Stage == "" {
		t.Errorf("expected non-empty Stage in LoadError, got %+v", loadErr)
	}
	if !strings.Contains(err.Error(), path+":") {
		t.Errorf("error message %q missing path prefix %q", err.Error(), path+":")
	}
}

func TestYamlValidatorParseErr_StrictPolicies(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		path     string
		input    string
		wantSub  string
		wantPass bool
	}{
		{
			name:    "rejects duplicate keys",
			path:    "mmv1/products/example/Resource.yaml",
			input:   "name: first\nname: second\n",
			wantSub: "already defined",
		},
		{
			name:    "rejects multiple documents",
			path:    "mmv1/products/example/Resource.yaml",
			input:   "name: first\n---\nname: second\n",
			wantSub: "multiple",
		},
		{
			name:    "rejects empty stream",
			path:    "mmv1/products/example/Resource.yaml",
			input:   "# only a comment\n",
			wantSub: "no documents",
		},
		{
			name:    "rejects plain merge key",
			path:    "mmv1/products/example/Resource.yaml",
			input:   "name: example\n<<:\n  count: 2\n",
			wantSub: "<<",
		},
		{
			name:    "rejects explicit merge tag",
			path:    "mmv1/products/example/Resource.yaml",
			input:   "name: example\n!!merge <<:\n  count: 2\n",
			wantSub: "merge",
		},
		{
			name:    "rejects alias on normal product path",
			path:    "mmv1/products/compute/Instance.yaml",
			input:   "name: example\nitems: &shared\n  - a\nlabels: *shared\n",
			wantSub: "alias",
		},
		{
			name:    "rejects alias on lookalike non-grandfathered path",
			path:    "mmv1/other_products/chronicle/Feed.yaml",
			input:   "name: example\nitems: &shared\n  - a\nlabels: *shared\n",
			wantSub: "alias",
		},
		{
			name:     "allows alias on grandfathered chronicle Feed.yaml (repo relative)",
			path:     "mmv1/products/chronicle/Feed.yaml",
			input:    "name: example\nitems: &shared\n  - a\nlabels: *shared\n",
			wantPass: true,
		},
		{
			name:     "allows alias on grandfathered chronicle Feed.yaml (mmv1 relative)",
			path:     "products/chronicle/Feed.yaml",
			input:    "name: example\nitems: &shared\n  - a\nlabels: *shared\n",
			wantPass: true,
		},
		{
			name:     "allows alias on grandfathered chronicle Feed.yaml (absolute)",
			path:     "/workspace/magic-modules/mmv1/products/chronicle/Feed.yaml",
			input:    "name: example\nitems: &shared\n  - a\nlabels: *shared\n",
			wantPass: true,
		},
		{
			name:    "rejects merge key even on grandfathered chronicle Feed.yaml",
			path:    "mmv1/products/chronicle/Feed.yaml",
			input:   "name: example\n<<:\n  count: 2\n",
			wantSub: "<<",
		},
	}

	v := &YamlValidator{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got sampleYAMLDoc
			err := v.ParseErr([]byte(tc.input), &got, tc.path)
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
				t.Fatalf("ParseErr() expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantSub)) {
				t.Errorf("ParseErr() error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}
}
