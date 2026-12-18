package servicenetworking_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-provider-google/google/acctest"
	"github.com/hashicorp/terraform-provider-google/google/envvar"
	_ "github.com/hashicorp/terraform-provider-google/google/services/compute"
	_ "github.com/hashicorp/terraform-provider-google/google/services/resourcemanager"
	"github.com/hashicorp/terraform-provider-google/google/services/servicenetworking"
	servicenetworkingapi "google.golang.org/api/servicenetworking/v1"
)

func TestAccServiceNetworkingPeeredDNSDomain_basic(t *testing.T) {
	t.Parallel()
	org := envvar.GetTestOrgFromEnv(t)
	billingId := envvar.GetTestBillingAccountFromEnv(t)

	project := fmt.Sprintf("tf-test-%d", acctest.RandInt(t))
	name := fmt.Sprintf("tf-test-%d", acctest.RandInt(t))
	service := "servicenetworking.googleapis.com"

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		ExternalProviders: map[string]resource.ExternalProvider{
			"time": {},
		},
		CheckDestroy: testAccCheckServiceNetworkingPeeredDNSDomainDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccServiceNetworkingPeeredDNSDomain_basic(project, org, billingId, name, service),
			},
		},
	})
}

func testAccServiceNetworkingPeeredDNSDomain_basic(project, org, billing, name, service string) string {
	return fmt.Sprintf(`
resource "google_project" "host" {
  project_id      = "%s"
  name            = "%s"
  org_id          = "%s"
  billing_account = "%s"
  deletion_policy = "DELETE"
}

resource "google_project_service" "host-compute" {
  project = google_project.host.project_id
  service = "compute.googleapis.com"
}

resource "google_project_service" "host" {
  project = google_project.host.project_id
  service = "%s"
  depends_on = [google_project_service.host-compute]
}

resource "time_sleep" "wait_120_seconds" {
  create_duration = "120s"
  depends_on = [google_project_service.host]
}

resource "google_compute_network" "test" {
	name                    = "test-network"
	project                 = google_project.host.project_id
	routing_mode            = "GLOBAL"
  depends_on              = [time_sleep.wait_120_seconds]
}

resource "google_compute_global_address" "host-private-access" {
  name          = "%s-ip"
  purpose       = "VPC_PEERING"
  address_type  = "INTERNAL"
  prefix_length = 24
  address       = "192.168.255.0"
  network       = "test-network"
  project       = google_project.host.project_id

	depends_on = [
		google_compute_network.test,
	]
}

resource "google_service_networking_connection" "host-private-access" {
  network                 = google_compute_network.test.id
  service                 = "%s"
  reserved_peering_ranges = [google_compute_global_address.host-private-access.name]

	depends_on = [
		google_compute_global_address.host-private-access,
	]
}

resource "google_service_networking_peered_dns_domain" "test" {
  name       = "%s"
	project    = google_project.host.number
	network    = "test-network"
	dns_suffix = "example.com."
  service    = "%s"
	depends_on = [
		google_service_networking_connection.host-private-access,
  ]
}
`, project, project, org, billing, service, project, service, name, service)
}

func testAccCheckServiceNetworkingPeeredDNSDomainDestroyProducer(t *testing.T) func(s *terraform.State) error {
	return func(s *terraform.State) error {
		for name, rs := range s.RootModule().Resources {
			if rs.Type != "google_service_networking_peered_dns_domain" {
				continue
			}
			if strings.HasPrefix(name, "data.") {
				continue
			}

			config := acctest.GoogleProviderConfig(t)
			parent := rs.Primary.Attributes["parent"]
			domainName := rs.Primary.Attributes["name"]

			apiService := servicenetworking.NewClient(config, config.UserAgent)
			peeredDnsDomainsService := servicenetworkingapi.NewServicesProjectsGlobalNetworksPeeredDnsDomainsService(apiService)
			readCall := peeredDnsDomainsService.List(parent)
			if config.UserProjectOverride {
				if project := rs.Primary.Attributes["project"]; project != "" {
					readCall.Header().Add("X-Goog-User-Project", project)
				}
			}
			response, err := readCall.Do()
			if err != nil {
				// If the parent project, network, or service is already deleted, the domain is gone.
				continue
			}
			for _, d := range response.PeeredDnsDomains {
				if d.Name == domainName {
					return fmt.Errorf("ServiceNetworkingPeeredDNSDomain still exists at %s", rs.Primary.ID)
				}
			}
		}

		return nil
	}
}
