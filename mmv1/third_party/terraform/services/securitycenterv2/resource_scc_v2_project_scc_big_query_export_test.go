package securitycenterv2_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-google/google/acctest"
	"github.com/hashicorp/terraform-provider-google/google/envvar"
	_ "github.com/hashicorp/terraform-provider-google/google/services/bigquery"
	"github.com/hashicorp/terraform-provider-google/google/services/securitycenterv2"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestAccSecurityCenterV2ProjectBigQueryExportConfig_basic(t *testing.T) {
	t.Parallel()

	randomSuffix := acctest.RandString(t, 10)
	datasetID := "tf_test_" + randomSuffix
	orgID := envvar.GetTestOrgFromEnv(t)

	context := map[string]interface{}{
		"org_id":              orgID,
		"random_suffix":       randomSuffix,
		"dataset_id":          datasetID,
		"big_query_export_id": "tf-test-export-" + randomSuffix,
		"name": fmt.Sprintf("projects/%s/locations/global/bigQueryExports/%s",
			envvar.GetTestProjectFromEnv(), "tf-test-export-"+randomSuffix),
		"project": envvar.GetTestProjectFromEnv(),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		ExternalProviders: map[string]resource.ExternalProvider{
			"random": {},
			"time":   {},
		},
		CheckDestroy: testAccCheckSecurityCenterV2ProjectSccBigQueryExportDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccSecurityCenterV2ProjectBigQueryExportConfig_basic(context),
			},
			{
				ResourceName:            "google_scc_v2_project_scc_big_query_export.default",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"update_time", "project"},
			},
			{
				Config: testAccSecurityCenterV2ProjectBigQueryExportConfig_update(context),
			},
			{
				ResourceName:            "google_scc_v2_project_scc_big_query_export.default",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"update_time", "project"},
			},
		},
	})
}

func testAccSecurityCenterV2ProjectBigQueryExportConfig_basic(context map[string]interface{}) string {
	return acctest.Nprintf(`

resource "google_bigquery_dataset" "default" {
  dataset_id                  = "%{dataset_id}"
  friendly_name               = "test"
  description                 = "This is a test description"
  location                    = "US"
  default_table_expiration_ms = 3600000
  default_partition_expiration_ms = null
  delete_contents_on_destroy  = true

  labels = {
    env = "default"
  }

  lifecycle {
	ignore_changes = [default_partition_expiration_ms]
  }
}

resource "time_sleep" "wait_1_minute" {
	depends_on = [google_bigquery_dataset.default]
	create_duration = "6m"
	# need to wait for destruction due to 
	# 'still in use' error from api 
	destroy_duration = "1m"
}

resource "google_scc_v2_project_scc_big_query_export" "default" {
  big_query_export_id            = "%{big_query_export_id}"
  project                        = "%{project}"
  dataset                        = google_bigquery_dataset.default.id
  location                       = "global"
  description                    = "Cloud Security Command Center Findings Big Query Export Config"
  filter                         = "state=\"ACTIVE\" AND NOT mute=\"MUTED\""
  deletion_notifications_enabled = true

  depends_on = [time_sleep.wait_1_minute]
}

resource "time_sleep" "wait_for_cleanup" {
	create_duration = "6m"
	depends_on = [google_scc_v2_project_scc_big_query_export.default]
}

`, context)
}

func testAccSecurityCenterV2ProjectBigQueryExportConfig_update(context map[string]interface{}) string {
	return acctest.Nprintf(`

resource "google_bigquery_dataset" "default" {
  dataset_id                  = "%{dataset_id}"
  friendly_name               = "test"
  description                 = "This is a test description"
  location                    = "US"
  default_table_expiration_ms = 3600000
  default_partition_expiration_ms = null
  delete_contents_on_destroy  = true  

  labels = {
    env = "default"
  }

  lifecycle {
	ignore_changes = [default_partition_expiration_ms]
  }
}

resource "time_sleep" "wait_1_minute" {
	depends_on = [google_bigquery_dataset.default]
	create_duration = "6m"
	# need to wait for destruction due to 
	# 'still in use' error from api 
	destroy_duration = "1m"
}

resource "google_scc_v2_project_scc_big_query_export" "default" {
  big_query_export_id            = "%{big_query_export_id}"
  project                        = "%{project}"
  dataset                        = google_bigquery_dataset.default.id
  location                       = "global"
  description                    = "SCC Findings Big Query Export Update"
  filter                         = "state=\"ACTIVE\" AND NOT mute=\"MUTED\""
  deletion_notifications_enabled = false

  depends_on = [time_sleep.wait_1_minute] 

}

resource "time_sleep" "wait_for_cleanup" {
	create_duration = "6m"
	depends_on = [google_scc_v2_project_scc_big_query_export.default]
}

`, context)
}

func testAccCheckSecurityCenterV2ProjectSccBigQueryExportDestroyProducer(t *testing.T) func(s *terraform.State) error {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "google_scc_v2_project_scc_big_query_export" {
				continue
			}
			if strings.HasPrefix(name, "data.") {
				continue
			}

			config := acctest.GoogleProviderConfig(t)
			url, err := tpgresource.ReplaceVarsForTest(config, rs, transport_tpg.BaseUrl(securitycenterv2.Product, config)+"projects/{{project}}/locations/{{location}}/bigQueryExports/{{big_query_export_id}}")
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
				return fmt.Errorf("SecurityCenterV2ProjectSccBigQueryExport still exists at %s", url)
			}
		}

		return nil
	}
}
