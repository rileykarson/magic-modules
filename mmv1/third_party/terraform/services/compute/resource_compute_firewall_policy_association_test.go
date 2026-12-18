package compute_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-google/google/acctest"
	"github.com/hashicorp/terraform-provider-google/google/envvar"
	"github.com/hashicorp/terraform-provider-google/google/services/compute"
	_ "github.com/hashicorp/terraform-provider-google/google/services/resourcemanager"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestAccComputeFirewallPolicyAssociation_basic(t *testing.T) {
	t.Parallel()

	context := map[string]interface{}{
		"random_suffix": acctest.RandString(t, 10),
		"org_name":      fmt.Sprintf("organizations/%s", envvar.GetTestOrgFromEnv(t)),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		CheckDestroy:             testAccCheckComputeFirewallPolicyAssociationDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccComputeFirewallPolicyAssociation_basic(context),
			},
			{
				ResourceName:      "google_compute_firewall_policy_association.default",
				ImportState:       true,
				ImportStateVerify: true,
				// Referencing using ID causes import to fail
				ImportStateVerifyIgnore: []string{"firewall_policy"},
			},
		},
	})
}

func testAccComputeFirewallPolicyAssociation_basic(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_folder" "folder" {
  display_name = "tf-test-folder-bup-%{random_suffix}"
  parent       = "%{org_name}"
  deletion_protection = false
}

resource "google_folder" "target_folder" {
  display_name = "tf-test-target-%{random_suffix}"
  parent       = "%{org_name}"
  deletion_protection = false
}

resource "google_compute_firewall_policy" "default" {
  parent      = google_folder.folder.id
  short_name  = "tf-test-policy-%{random_suffix}"
  description = "Resource created for Terraform acceptance testing"
}

resource "google_compute_firewall_policy_association" "default" {
  firewall_policy = google_compute_firewall_policy.default.id
  attachment_target = google_folder.target_folder.name
  name = "tf-test-association-%{random_suffix}"
}
`, context)
}

func TestAccComputeFirewallPolicyAssociation_organization(t *testing.T) {
	t.Parallel()

	context := map[string]interface{}{
		"random_suffix": acctest.RandString(t, 10),
		"org_name":      fmt.Sprintf("organizations/%s", envvar.GetTestOrgFromEnv(t)),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		ExternalProviders: map[string]resource.ExternalProvider{
			"time": {},
		},
		CheckDestroy: testAccCheckComputeFirewallPolicyAssociationDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccComputeFirewallPolicyAssociation_organization(context),
			},
			{
				ResourceName:            "google_compute_firewall_policy_association.default",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"firewall_policy"},
			},
		},
	})
}

func testAccComputeFirewallPolicyAssociation_organization(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_folder" "folder" {
  display_name = "tf-test-folder-fpau-%{random_suffix}"
  parent       = "%{org_name}"
  deletion_protection = false
}

resource "google_compute_firewall_policy" "policy" {
  parent      = "%{org_name}"
  short_name  = "tf-test-my-policy-%{random_suffix}"
  description = "Example Resource"
}

resource "google_compute_firewall_policy_association" "default" {
  firewall_policy = google_compute_firewall_policy.policy.id
  attachment_target = google_folder.folder.name
  name = "tf-test-my-association-%{random_suffix}"
}
`, context)
}

func TestAccComputeFirewallPolicyAssociation_swapover(t *testing.T) {
	t.Parallel()

	context := map[string]interface{}{
		"random_suffix": acctest.RandString(t, 10),
		"org_name":      fmt.Sprintf("organizations/%s", envvar.GetTestOrgFromEnv(t)),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		CheckDestroy:             testAccCheckComputeFirewallPolicyAssociationDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccComputeFirewallPolicyAssociation_basic(context),
			},
			{
				ResourceName:      "google_compute_firewall_policy_association.default",
				ImportState:       true,
				ImportStateVerify: true,
				// Referencing using ID causes import to fail
				ImportStateVerifyIgnore: []string{"firewall_policy"},
			},
			{
				Config: testAccComputeFirewallPolicyAssociation_swapover(context),
			},
			{
				ResourceName:      "google_compute_firewall_policy_association.default",
				ImportState:       true,
				ImportStateVerify: true,
				// Referencing using ID causes import to fail
				ImportStateVerifyIgnore: []string{"firewall_policy"},
			},
		},
	})
}

func testAccComputeFirewallPolicyAssociation_swapover(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_folder" "folder" {
  display_name = "tf-test-folder-sou-%{random_suffix}"
  parent       = "%{org_name}"
  deletion_protection = false
}

resource "google_folder" "target_folder" {
  display_name = "tf-test-target-%{random_suffix}"
  parent       = "%{org_name}"
  deletion_protection = false
}

resource "google_compute_firewall_policy" "default" {
  parent      = google_folder.folder.id
  short_name  = "tf-test-policy-%{random_suffix}-swapover"
  description = "Resource created for Terraform acceptance testing"
  lifecycle {
    create_before_destroy = true
  }
}

resource "google_compute_firewall_policy_association" "default" {
  firewall_policy = google_compute_firewall_policy.default.id
  attachment_target = google_folder.target_folder.name
  name = "tf-test-association-%{random_suffix}"
}
`, context)
}

func testAccCheckComputeFirewallPolicyAssociationDestroyProducer(t *testing.T) func(s *terraform.State) error {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "google_compute_firewall_policy_association" {
				continue
			}
			if strings.HasPrefix(name, "data.") {
				continue
			}

			config := acctest.GoogleProviderConfig(t)
			firewallPolicy := tpgresource.GetResourceNameFromSelfLink(rs.Primary.Attributes["firewall_policy"])
			assocName := rs.Primary.Attributes["name"]
			url := fmt.Sprintf("%slocations/global/firewallPolicies/%s/getAssociation?name=%s", transport_tpg.BaseUrl(compute.Product, config), firewallPolicy, assocName)

			billingProject := ""
			if config.BillingProject != "" {
				billingProject = config.BillingProject
			}

			_, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
				Config:    config,
				Method:    "GET",
				Project:   billingProject,
				RawURL:    url,
				UserAgent: config.UserAgent,
			})
			if err == nil {
				return fmt.Errorf("ComputeFirewallPolicyAssociation still exists at %s", url)
			}
		}

		return nil
	}
}
