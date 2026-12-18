package resourcemanager_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/querycheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/hashicorp/terraform-provider-google/google/acctest"
	"github.com/hashicorp/terraform-provider-google/google/envvar"
	_ "github.com/hashicorp/terraform-provider-google/google/services/resourcemanager"
)

func TestAccFolderIamMemberList_queryIdentity(t *testing.T) {
	t.Parallel()

	org := envvar.GetTestOrgFromEnv(t)
	folderDisplayName := "tf-test-" + acctest.RandString(t, 10)
	role := "roles/compute.instanceAdmin"
	member := "user:admin@hashicorptest.com"

	var listScope acctest.ListScopeCapture

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_14_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccFolderIamMemberCreate(org, folderDisplayName, role, member),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("google_folder_iam_member.test", "folder", "google_folder.test", "name"),
					resource.TestCheckResourceAttr("google_folder_iam_member.test", "role", role),
					resource.TestCheckResourceAttr("google_folder_iam_member.test", "member", member),
					listScope.CaptureFrom(map[string]acctest.ListScopeSource{
						"folder": {Addr: "google_folder.test", Attr: "name"},
					}),
				),
			},

			{
				Query:           true,
				Config:          testAccFolderIamMemberListQuery(),
				ConfigVariables: listScope.AsConfigVariables(),
				QueryResultChecks: []querycheck.QueryResultCheck{
					querycheck.ExpectLengthAtLeast("google_folder_iam_member.test", 1),
				},
			},
		},
	})
}

// test with optional filters
func TestAccFolderIamMemberList_queryIdentityWithFilter(t *testing.T) {
	t.Parallel()

	org := envvar.GetTestOrgFromEnv(t)
	folderDisplayName := "tf-test-" + acctest.RandString(t, 10)
	role := "roles/compute.instanceAdmin"
	member := "user:admin@hashicorptest.com"

	var listScope acctest.ListScopeCapture
	var folderName string

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		TerraformVersionChecks: []tfversion.TerraformVersionCheck{
			tfversion.SkipBelow(tfversion.Version1_14_0),
		},
		Steps: []resource.TestStep{
			{
				Config: testAccFolderIamMemberCreate(org, folderDisplayName, role, member),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrPair("google_folder_iam_member.test", "folder", "google_folder.test", "name"),
					resource.TestCheckResourceAttr("google_folder_iam_member.test", "role", role),
					resource.TestCheckResourceAttr("google_folder_iam_member.test", "member", member),
					listScope.CaptureFrom(map[string]acctest.ListScopeSource{
						"folder": {Addr: "google_folder.test", Attr: "name"},
					}),
					func(s *terraform.State) error {
						rs, ok := s.RootModule().Resources["google_folder.test"]
						if !ok {
							return fmt.Errorf("resource not found in state: google_folder.test")
						}
						folderName = rs.Primary.Attributes["name"]
						return nil
					},
				),
			},

			{
				Query:           true,
				Config:          testAccFolderIamMemberListQueryWithFilters(role, member),
				ConfigVariables: listScope.AsConfigVariables(),
				QueryResultChecks: []querycheck.QueryResultCheck{
					querycheck.ExpectLength("google_folder_iam_member.test", 1),
					querycheck.ExpectIdentity("google_folder_iam_member.test", map[string]knownvalue.Check{
						"folder": knownvalue.StringFunc(func(v string) error {
							if folderName == "" {
								return fmt.Errorf("folder name was not captured from create step")
							}
							if v != folderName {
								return fmt.Errorf("expected folder %q, got %q", folderName, v)
							}
							return nil
						}),
						"role":            knownvalue.StringExact(role),
						"member":          knownvalue.StringExact(member),
						"condition_title": knownvalue.Null(),
					}),
				},
			},
		},
	})
}

func testAccFolderIamMemberCreate(org, folderDisplayName, role, member string) string {
	return fmt.Sprintf(`
resource "google_folder" "test" {
	parent              = "organizations/%s"
	display_name        = "%s"
	deletion_protection = false
}

resource "google_folder_iam_member" "test" {
	folder = google_folder.test.name
	role   = "%s"
	member = "%s"
}
`, org, folderDisplayName, role, member)
}

func testAccFolderIamMemberListQuery() string {
	return `
variable "folder" { type = string }

list "google_folder_iam_member" "test" {
	provider         = google
	include_resource = true
	limit            = 1000
	config {
		folder = var.folder
	}
}
`
}

func testAccFolderIamMemberListQueryWithFilters(role, member string) string {
	return fmt.Sprintf(`
variable "folder" { type = string }

list "google_folder_iam_member" "test" {
	provider         = google
	include_resource = true
	limit            = 1000
	config {
		folder = var.folder
		role   = "%s"
		member = "%s"
	}
}
`, role, member)
}
