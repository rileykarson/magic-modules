package gemini_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/hashicorp/terraform-provider-google/google/acctest"
	"github.com/hashicorp/terraform-provider-google/google/services/gemini"
	_ "github.com/hashicorp/terraform-provider-google/google/services/resourcemanager"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestAccGeminiLoggingSettingBinding_update(t *testing.T) {
	t.Parallel()

	context := map[string]interface{}{
		"logging_setting_id": fmt.Sprintf("tf-test-ls-%s", acctest.RandString(t, 10)),
		"setting_binding_id": fmt.Sprintf("tf-test-lsb-%s", acctest.RandString(t, 10)),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		CheckDestroy:             testAccCheckGeminiLoggingSettingBindingDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccGeminiLoggingSettingBinding_basic(context),
			},
			{
				ResourceName:            "google_gemini_logging_setting_binding.basic_binding",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"labels", "location", "logging_setting_id", "terraform_labels"},
			},
			{
				Config: testAccGeminiLoggingSettingBinding_update(context),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("google_gemini_logging_setting_binding.basic_binding", plancheck.ResourceActionUpdate),
					},
				},
			},
			{
				ResourceName:            "google_gemini_logging_setting_binding.basic_binding",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"labels", "location", "logging_setting_id", "terraform_labels"},
			},
		},
	})
}

func testAccGeminiLoggingSettingBinding_basic(context map[string]interface{}) string {
	return acctest.Nprintf(`
data "google_project" "project" {
}

resource "google_gemini_logging_setting" "basic" {
    logging_setting_id = "%{logging_setting_id}"
	location = "global"
	labels = {"my_key" = "my_value"}
    log_prompts_and_responses = true
}

resource "google_gemini_logging_setting_binding" "basic_binding" {
    logging_setting_id = google_gemini_logging_setting.basic.logging_setting_id
    setting_binding_id = "%{setting_binding_id}"
	location = "global"
	target = "projects/${data.google_project.project.number}"
}
`, context)
}

func testAccGeminiLoggingSettingBinding_update(context map[string]interface{}) string {
	return acctest.Nprintf(`
data "google_project" "project" {
}

resource "google_gemini_logging_setting" "basic" {
    logging_setting_id = "%{logging_setting_id}"
	location = "global"
	labels = {"my_key" = "my_value"}
    log_prompts_and_responses = true
}

resource "google_gemini_logging_setting_binding" "basic_binding" {
    logging_setting_id = google_gemini_logging_setting.basic.logging_setting_id
    setting_binding_id = "%{setting_binding_id}"
	location = "global"
	target = "projects/${data.google_project.project.number}"
	labels = {"my_key" = "my_value"}
	product = "GEMINI_CODE_ASSIST"
}
`, context)
}

func testAccCheckGeminiLoggingSettingBindingDestroyProducer(t *testing.T) func(s *terraform.State) error {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "google_gemini_logging_setting_binding" {
				continue
			}
			if strings.HasPrefix(name, "data.") {
				continue
			}

			config := acctest.GoogleProviderConfig(t)
			url, err := tpgresource.ReplaceVarsForTest(config, rs, transport_tpg.BaseUrl(gemini.Product, config)+"projects/{{project}}/locations/{{location}}/loggingSettings/{{logging_setting_id}}/settingBindings/{{setting_binding_id}}")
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
				return fmt.Errorf("GeminiLoggingSettingBinding still exists at %s", url)
			}
		}

		return nil
	}
}
