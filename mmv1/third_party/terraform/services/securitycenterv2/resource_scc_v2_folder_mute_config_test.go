package securitycenterv2_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-google/google/acctest"
	"github.com/hashicorp/terraform-provider-google/google/envvar"
	_ "github.com/hashicorp/terraform-provider-google/google/services/resourcemanager"
	"github.com/hashicorp/terraform-provider-google/google/services/securitycenterv2"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestAccSecurityCenterV2FolderMuteConfig_update(t *testing.T) {
	t.Parallel()

	context := map[string]interface{}{
		"org_id":        envvar.GetTestOrgFromEnv(t),
		"random_suffix": acctest.RandString(t, 10),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		ExternalProviders: map[string]resource.ExternalProvider{
			"random": {},
			"time":   {},
		},
		CheckDestroy: testAccCheckSecurityCenterV2FolderMuteConfigDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccSecurityCenterV2FolderMuteConfig_basic(context),
			},
			{
				ResourceName:      "google_scc_v2_folder_mute_config.default",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"folder", "location", "mute_config_id",
				},
			},
			{
				Config: testAccSecurityCenterV2FolderMuteConfig_update(context),
			},
			{
				ResourceName:      "google_scc_v2_folder_mute_config.default",
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{
					"folder", "location", "mute_config_id",
				},
			},
		},
	})
}

func testAccSecurityCenterV2FolderMuteConfig_basic(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_folder" "folder" {
  parent       = "organizations/%{org_id}"
  display_name = "tf-test-folder-name%{random_suffix}"
  deletion_protection = false
}	

resource "time_sleep" "wait_1_minute" {
	depends_on = [google_folder.folder]
	create_duration = "5m"
}

resource "google_scc_v2_folder_mute_config" "default" {
  mute_config_id = "tf-test-config-%{random_suffix}"
  folder         = google_folder.folder.folder_id
  location       = "global"
  description    = "A test folder mute config"
  filter         = "severity = \"HIGH\""
  type           = "STATIC"

  depends_on = [time_sleep.wait_1_minute]
}
  
`, context)
}

func testAccSecurityCenterV2FolderMuteConfig_update(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_folder" "folder" {
  parent       = "organizations/%{org_id}"
  display_name = "tf-test-folder-name%{random_suffix}"
  deletion_protection = false
}

resource "google_scc_v2_folder_mute_config" "default" {
  mute_config_id = "tf-test-config-%{random_suffix}"
  folder         = google_folder.folder.folder_id
  location       = "global"
  description    = "An updated test folder mute config"
  filter         = "severity = \"HIGH\""
  type           = "STATIC"
}
`, context)
}

func testAccCheckSecurityCenterV2FolderMuteConfigDestroyProducer(t *testing.T) func(s *terraform.State) error {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "google_scc_v2_folder_mute_config" {
				continue
			}
			if strings.HasPrefix(name, "data.") {
				continue
			}

			config := acctest.GoogleProviderConfig(t)
			url, err := tpgresource.ReplaceVarsForTest(config, rs, transport_tpg.BaseUrl(securitycenterv2.Product, config)+"folders/{{folder}}/locations/{{location}}/muteConfigs/{{mute_config_id}}")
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
				return fmt.Errorf("SecurityCenterV2FolderMuteConfig still exists at %s", url)
			}
		}

		return nil
	}
}
