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

package resource_test

import (
	"strings"
	"testing"

	"github.com/GoogleCloudPlatform/magic-modules/mmv1/api/resource"
)

func TestSweeperValidate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		sweeper resource.Sweeper
		wantErr string
	}{
		{
			name:    "empty",
			sweeper: resource.Sweeper{},
		},
		{
			name: "valid with query string, empty ensure_value.value, and parent",
			sweeper: resource.Sweeper{
				QueryString: "?force=true",
				EnsureValue: &resource.EnsureValue{Field: "state", Value: ""},
				Parent: &resource.ParentResource{
					ResourceType:     "google_example_parent",
					ParentField:      "name",
					ParentFieldRegex: "parents/([^/]+)$",
					ChildField:       "parent",
				},
			},
		},
		{
			name: "valid with ampersand query string and template parent",
			sweeper: resource.Sweeper{
				QueryString: "&force=true",
				Parent: &resource.ParentResource{
					ResourceType: "google_example_parent",
					Template:     "projects/{{project}}/parents/{{value}}",
					ChildField:   "parent",
				},
			},
		},
		{
			name:    "wait_for_delete_operation disallowed",
			sweeper: resource.Sweeper{WaitForDeleteOperation: true},
			wantErr: "sweeper.wait_for_delete_operation",
		},
		{
			name:    "query_string missing prefix",
			sweeper: resource.Sweeper{QueryString: "force=true"},
			wantErr: "sweeper.query_string must start with '?' or '&'",
		},
		{
			name:    "ensure_value missing field",
			sweeper: resource.Sweeper{EnsureValue: &resource.EnsureValue{Field: "   ", Value: "false"}},
			wantErr: "sweeper.ensure_value.field is required",
		},
		{
			name: "parent missing resource_type",
			sweeper: resource.Sweeper{
				Parent: &resource.ParentResource{ParentField: "name", ChildField: "parent"},
			},
			wantErr: "sweeper.parent.resource_type is required",
		},
		{
			name: "parent missing child_field",
			sweeper: resource.Sweeper{
				Parent: &resource.ParentResource{ResourceType: "google_example_parent", ParentField: "name"},
			},
			wantErr: "sweeper.parent.child_field is required",
		},
		{
			name: "parent missing both parent_field and template",
			sweeper: resource.Sweeper{
				Parent: &resource.ParentResource{ResourceType: "google_example_parent", ChildField: "parent"},
			},
			wantErr: "at least one of parent_field or template",
		},
		{
			name: "parent invalid regex",
			sweeper: resource.Sweeper{
				Parent: &resource.ParentResource{
					ResourceType:     "google_example_parent",
					ParentField:      "name",
					ChildField:       "parent",
					ParentFieldRegex: "([unclosed",
				},
			},
			wantErr: "parent_field_regex",
		},
		{
			name: "parent regex without capture group",
			sweeper: resource.Sweeper{
				Parent: &resource.ParentResource{
					ResourceType:     "google_example_parent",
					ParentField:      "name",
					ChildField:       "parent",
					ParentFieldRegex: "parents/[^/]+$",
				},
			},
			wantErr: "at least one capture group",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			errs := tc.sweeper.Validate("MyResource")
			if tc.wantErr == "" {
				if len(errs) != 0 {
					t.Fatalf("Validate() = %v, want no errors", errs)
				}
				return
			}
			if len(errs) == 0 || !strings.Contains(errs[0].Error(), tc.wantErr) {
				t.Fatalf("Validate() = %v, want error containing %q", errs, tc.wantErr)
			}
		})
	}
}
