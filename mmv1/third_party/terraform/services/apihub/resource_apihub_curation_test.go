package apihub_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/hashicorp/terraform-provider-google/google/acctest"
	"github.com/hashicorp/terraform-provider-google/google/services/apihub"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestAccApihubCuration_apihubCurationBasic_Update(t *testing.T) {
	// This is added for reference, but the test needs to be skipped as it needs API hub instance as a prerequisite
	// But the support for that resources is not yet complete.
	t.Skip()

	context := map[string]interface{}{
		"random_suffix": acctest.RandString(t, 10),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		ExternalProviders: map[string]resource.ExternalProvider{
			"time": {},
		},
		CheckDestroy: testAccCheckApihubCurationDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccApihubCuration_apihubCuration_basic(context),
			},
			{
				ResourceName:            "google_apihub_curation.apihub_curation_basic",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"curation_id", "location"},
			},
			{
				Config: testAccApihubCuration_apihubCuration_update(context),
			},
			{
				ResourceName:            "google_apihub_curation.apihub_curation_basic",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"curation_id", "location"},
			},
		},
	})
}

func testAccApihubCuration_apihubCuration_basic(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_apihub_curation" "apihub_curation_basic" {
  location = "us-central1"
  curation_id = "test%{random_suffix}"
  display_name = "Test Curation"
  description = "This is a sample curation resource managed by Terraform."
  endpoint {
    application_integration_endpoint_details {
      trigger_id = "api_trigger/curation_API_1"
      uri = "https://integrations.googleapis.com/v1/projects/1082615593856/locations/us-central1/integrations/curation:execute"
    }
  }

}


`, context)
}

func testAccApihubCuration_apihubCuration_update(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_apihub_curation" "apihub_curation_basic" {
  location = "us-central1"
  curation_id = "test%{random_suffix}"
  display_name = "Test Curation Updated"
  description = "This is a sample updated curation resource managed by Terraform."
  endpoint {
    application_integration_endpoint_details {
      trigger_id = "api_trigger/curation_API_1"
      uri = "https://integrations.googleapis.com/v1/projects/1082615593856/locations/us-central1/integrations/curation:execute"
    }
  }

}


`, context)
}

func testAccCheckApihubCurationDestroyProducer(t *testing.T) func(s *terraform.State) error {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "google_apihub_curation" {
				continue
			}
			if strings.HasPrefix(name, "data.") {
				continue
			}

			config := acctest.GoogleProviderConfig(t)
			baseUrl := transport_tpg.BaseUrl(apihub.Product, config)
			if strings.Contains(baseUrl, "{{location}}") {
				regionalVal, err := tpgresource.ReplaceVarsForTest(config, rs, "{{location}}")
				if err != nil {
					return err
				}
				if regionalVal == "" {
					return fmt.Errorf("failed to qualify endpoint for a resource with a regionalized endpoint %s", baseUrl)
				}
			}
			url, err := tpgresource.ReplaceVarsForTest(config, rs, baseUrl+"projects/{{project}}/locations/{{location}}/curations/{{curation_id}}")
			if err != nil {
				return err
			}

			billingProject := ""

			if config.BillingProject != "" {
				billingProject = config.BillingProject
			}

			_, err = transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
				Config:    config,
				Method:    "GET",
				Project:   billingProject,
				RawURL:    url,
				UserAgent: config.UserAgent,
			})
			if err == nil {
				return fmt.Errorf("ApihubCuration still exists at %s", url)
			}
		}

		return nil
	}
}
