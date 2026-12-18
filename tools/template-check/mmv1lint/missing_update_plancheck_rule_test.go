package mmv1lint

import (
	"testing"
)

func TestMissingUpdatePlancheckRule(t *testing.T) {
	const testPath = "mmv1/third_party/terraform/services/apikeys/resource_apikeys_key_test.go"
	const tmplPath = "mmv1/third_party/terraform/services/sql/resource_sql_database_instance_test.go.tmpl"

	tests := []struct {
		name      string
		path      string
		before    string
		after     string
		wantCount int
		wantLines []int
	}{
		{
			name: "flags added update and unset steps without ConfigPlanChecks",
			path: testPath,
			after: `package apikeys_test

import "github.com/hashicorp/terraform-plugin-testing/helper/resource"

func TestAccApikeysKey_Annotations(t *testing.T) {
	acctest.VcrTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: testAccCreate(),
			},
			{
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccUpdate(),
			},
			{
				Config: testAccUnset(),
			},
		},
	})
}
`,
			wantCount: 2,
			wantLines: []int{16, 19},
		},
		{
			name: "allows steps with ConfigPlanChecks and exempt steps",
			path: testPath,
			after: `package apikeys_test

func TestAccApikeysKey_Annotations(t *testing.T) {
	acctest.VcrTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config:      testAccBad(),
				ExpectError: regexp.MustCompile("bad"),
			},
			{
				Config:   testAccPlanOnly(),
				PlanOnly: true,
			},
			{
				Config: testAccCreate(),
			},
			{
				Config:      testAccImportWithConfig(),
				ImportState: true,
			},
			{
				Config:       testAccRefresh(),
				RefreshState: true,
			},
			{
				Config:  testAccDestroy(),
				Destroy: true,
			},
			{
				Config:             testAccNonEmpty(),
				ExpectNonEmptyPlan: true,
			},
			{
				Config:   testAccSkipped(),
				SkipFunc: func() (bool, error) { return true, nil },
			},
			{
				Config: testAccUpdate(),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{},
				},
			},
		},
	})
}
`,
			wantCount: 0,
		},
		{
			name: "does not treat Destroy false or ExpectError nil as exempt",
			path: testPath,
			after: `package apikeys_test

func TestAccFoo(t *testing.T) {
	acctest.VcrTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: testCreate(),
			},
			{
				Config:      testUpdate1(),
				Destroy:     false,
				ExpectError: nil,
			},
		},
	})
}
`,
			wantCount: 1,
			wantLines: []int{10},
		},
		{
			name: "skips pre-existing missing plancheck and flags only newly added step",
			path: testPath,
			before: `package apikeys_test

func TestAccFoo(t *testing.T) {
	acctest.VcrTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: testCreate(),
			},
			{
				Config: testUpdate(),
			},
		},
	})
}
`,
			after: `package apikeys_test

func TestAccFoo(t *testing.T) {
	acctest.VcrTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: testCreate(),
			},
			{
				Config: testUpdate(),
			},
			{
				Config: testUnset(),
			},
		},
	})
}
`,
			wantCount: 1,
			wantLines: []int{13},
		},
		{
			name: "does not flag GA promotion of existing beta-guarded test",
			path: tmplPath,
			before: `package sql_test

{{- if ne $.TargetVersionName "ga" }}
func TestAccSql_beta(t *testing.T) {
	acctest.VcrTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: testCreate(),
			},
			{
				Config: testUpdate(),
			},
		},
	})
}
{{- end }}
`,
			after: `package sql_test

func TestAccSql_beta(t *testing.T) {
	acctest.VcrTest(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				Config: testCreate(),
			},
			{
				Config: testUpdate(),
			},
		},
	})
}
`,
			wantCount: 0,
		},
		{
			name: "ignores non-service test files",
			path: "mmv1/third_party/terraform/tpgresource/resource_test.go",
			after: `package tpgresource_test

func TestFoo(t *testing.T) {
	_ = []resource.TestStep{{Config: "a"}, {Config: "b"}}
}
`,
			wantCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			findings, err := missingUpdatePlancheckRule.Check([]ChangedFile{{
				Path:   tc.path,
				Before: []byte(tc.before),
				After:  []byte(tc.after),
			}})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(findings) != tc.wantCount {
				t.Fatalf("got %d findings, want %d: %+v", len(findings), tc.wantCount, findings)
			}
			for i, wantLine := range tc.wantLines {
				if findings[i].LineNum != wantLine {
					t.Errorf("finding[%d].LineNum = %d, want %d (line: %q)", i, findings[i].LineNum, wantLine, findings[i].Line)
				}
			}
		})
	}
}
