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
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestAccGeminiCodeToolsSetting_geminiCodeToolsSettingBasicExample_update(t *testing.T) {
	t.Parallel()
	context := map[string]interface{}{
		"setting_id": fmt.Sprintf("tf-test-ls-%s", acctest.RandString(t, 10)),
	}
	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		CheckDestroy:             testAccCheckGeminiCodeToolsSettingDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccGeminiCodeToolsSetting_geminiCodeToolsSettingBasicExample_basic(context),
			},
			{
				ResourceName:            "google_gemini_code_tools_setting.example",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"labels", "location", "code_tools_setting_id", "terraform_labels"},
			},
			{
				Config: testAccGeminiCodeToolsSetting_geminiCodeToolsSettingBasicExample_update(context),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("google_gemini_code_tools_setting.example", plancheck.ResourceActionUpdate),
					},
				},
			},
			{
				ResourceName:            "google_gemini_code_tools_setting.example",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"labels", "location", "code_tools_setting_id", "terraform_labels"},
			},
		},
	})
}
func testAccGeminiCodeToolsSetting_geminiCodeToolsSettingBasicExample_basic(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_gemini_code_tools_setting" "example" {
    code_tools_setting_id = "%{setting_id}"
    location = "global"
    enabled_tool {
        handle = "my_handle"
        tool = "my_tool"
        account_connector = "my_con"
        config {
            key = "my_key"
            value = "my_value"
        }
        uri_override = "my_uri_override"
    }
}
`, context)
}
func testAccGeminiCodeToolsSetting_geminiCodeToolsSettingBasicExample_update(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_gemini_code_tools_setting" "example" {
    code_tools_setting_id = "%{setting_id}"
    location = "global"
    labels = {"my_key" = "my_value"}
    enabled_tool {
        handle = "my_handle"
        tool = "my_tool"
        account_connector = "my_con"
        config {
            key = "my_key"
            value = "my_value"
        }
        uri_override = "my_uri_override"
    }
}
`, context)
}

func testAccCheckGeminiCodeToolsSettingDestroyProducer(t *testing.T) func(s *terraform.State) error {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "google_gemini_code_tools_setting" {
				continue
			}
			if strings.HasPrefix(name, "data.") {
				continue
			}

			config := acctest.GoogleProviderConfig(t)
			url, err := tpgresource.ReplaceVarsForTest(config, rs, transport_tpg.BaseUrl(gemini.Product, config)+"projects/{{project}}/locations/{{location}}/codeToolsSettings/{{code_tools_setting_id}}")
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
				return fmt.Errorf("GeminiCodeToolsSetting still exists at %s", url)
			}
		}

		return nil
	}
}
