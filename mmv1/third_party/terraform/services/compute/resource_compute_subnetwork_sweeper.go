package compute

import (
	"context"
	"fmt"
	"log"
	"testing"

	"github.com/hashicorp/terraform-provider-google/google/envvar"
	"github.com/hashicorp/terraform-provider-google/google/sweeper"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func init() {
	s := &sweeper.Sweeper{
		Name:           "google_compute_subnetwork",
		ListAndAction:  listAndActionComputeSubnetwork,
		DeleteFunction: testSweepComputeSubnetwork,
		Dependencies: []string{
			"google_compute_forwarding_rule",
			"google_compute_address",
			"google_compute_network_attachment",
			"google_network_services_gateway",
			"google_compute_router",
			"ComputeInstance",
			"ComputeInstanceGroupManager",
			"ComputeRegionInstanceGroupManager",
			"google_memorystore_instance",
		},
	}

	sweeper.AddTestSweepers(s)
}

func testSweepComputeSubnetwork(_ string) error {
	autoModeNetworks, err := listAutoModeComputeNetworks()
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] Error listing Compute networks to detect auto-mode subnetworks: %s", err)
		return err
	}

	return listAndActionComputeSubnetwork(func(config *transport_tpg.Config, d *tpgresource.ResourceDataMock, obj map[string]interface{}) error {
		return deleteResourceComputeSubnetwork(config, d, obj, autoModeNetworks)
	})
}

// listAutoModeComputeNetworks returns a set of VPC network names with autoCreateSubnetworks=true.
// GCE forbids deleting individual auto-mode subnetworks directly; they are deleted when their parent network is deleted.
func listAutoModeComputeNetworks() (map[string]bool, error) {
	autoModeNetworks := make(map[string]bool)

	config, err := sweeper.SharedConfigForRegion("us-central1")
	if err != nil {
		return nil, err
	}
	if err := config.LoadAndValidate(context.Background()); err != nil {
		return nil, err
	}

	listUrl := fmt.Sprintf("%sprojects/%s/global/networks", transport_tpg.BaseUrl(Product, config), config.Project)
	pageUrl := listUrl
	for {
		res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "GET",
			Project:   config.Project,
			RawURL:    pageUrl,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			return nil, err
		}

		if items, ok := res["items"].([]interface{}); ok {
			for _, item := range items {
				net, ok := item.(map[string]interface{})
				if !ok {
					continue
				}
				if autoCreate, ok := net["autoCreateSubnetworks"].(bool); ok && autoCreate {
					if name, ok := net["name"].(string); ok && name != "" {
						autoModeNetworks[tpgresource.GetResourceNameFromSelfLink(name)] = true
					}
				}
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		pageUrl, err = transport_tpg.AddQueryParams(listUrl, map[string]string{"pageToken": pageToken})
		if err != nil {
			return nil, err
		}
	}

	return autoModeNetworks, nil
}

func listAndActionComputeSubnetwork(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "ComputeSubnetwork"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	t := &testing.T{}
	billingId := envvar.GetTestBillingAccountFromEnv(t)
	regions := []string{
		"us-west2",
		"us-central1",
		"us-east1",
		"us-east4",
		"europe-west4",
		"europe-west1",
		"southamerica-west1",
		"us-west1",
		"us-south1",
	}

	var configs []*tpgresource.ResourceDataMock
	for _, region := range regions {
		mockConfig := &tpgresource.ResourceDataMock{
			FieldsInSchema: map[string]interface{}{
				"project":         envvar.GetTestProjectFromEnv(),
				"billing_account": billingId,
				"region":          region,
				"location":        region,
				"zone":            region + "-a",
			},
		}
		configs = append(configs, mockConfig)
	}

	for _, mockConfig := range configs {
		region := sweeper.GetFieldOrDefault(mockConfig, "region", "us-central1")

		config, err := sweeper.SharedConfigForRegion(region)
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error getting shared config for region: %s", err)
			lastError = err
			continue
		}

		if err := config.LoadAndValidate(context.Background()); err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error loading: %s", err)
			lastError = err
			continue
		}

		listUrl := fmt.Sprintf("%sprojects/%s/regions/%s/subnetworks", transport_tpg.BaseUrl(Product, config), config.Project, region)
		log.Printf("[INFO][SWEEPER_LOG] Listing %s resources at %s", resourceName, listUrl)

		pageUrl := listUrl
		for {
			res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
				Config:    config,
				Method:    "GET",
				Project:   config.Project,
				RawURL:    pageUrl,
				UserAgent: config.UserAgent,
			})
			if err != nil {
				log.Printf("[INFO][SWEEPER_LOG] Error in response from request %s: %s", pageUrl, err)
				lastError = err
				break
			}

			resourceList, ok := res["items"]
			if !ok {
				log.Printf("[INFO][SWEEPER_LOG] no resources found")
			} else {
				rl := resourceList.([]interface{})
				log.Printf("[INFO][SWEEPER_LOG] Found %d items in %s list response.", len(rl), resourceName)
				for _, ri := range rl {
					obj, ok := ri.(map[string]interface{})
					if !ok {
						log.Printf("[INFO][SWEEPER_LOG] Item was not a map: %T", ri)
						continue
					}
					if err := action(config, mockConfig, obj); err != nil {
						log.Printf("[INFO][SWEEPER_LOG] Error in action: %s", err)
						lastError = err
					}
				}
			}

			pageToken, ok := res["nextPageToken"].(string)
			if !ok || pageToken == "" {
				break
			}
			pageUrl, err = transport_tpg.AddQueryParams(listUrl, map[string]string{"pageToken": pageToken})
			if err != nil {
				log.Printf("[INFO][SWEEPER_LOG] error preparing paginated list url: %s", err)
				lastError = err
				break
			}
		}
	}

	return lastError
}

func deleteResourceComputeSubnetwork(config *transport_tpg.Config, d *tpgresource.ResourceDataMock, obj map[string]interface{}, autoModeNetworks map[string]bool) error {
	resourceName := "ComputeSubnetwork"
	if obj["name"] == nil {
		log.Printf("[INFO][SWEEPER_LOG] %s resource name was nil", resourceName)
		return fmt.Errorf("%s resource name was nil", resourceName)
	}

	name := tpgresource.GetResourceNameFromSelfLink(obj["name"].(string))
	if !sweeper.IsSweepableTestResource(name) {
		return nil
	}

	// Auto-created subnetworks in an auto-mode VPC always share the parent network's name
	// and cannot be deleted directly; custom subnetworks in the same VPC have distinct names
	// and must still be deleted before the parent network can be removed.
	if netRaw, ok := obj["network"].(string); ok && netRaw != "" {
		netName := tpgresource.GetResourceNameFromSelfLink(netRaw)
		if autoModeNetworks[netName] && name == netName {
			log.Printf("[INFO][SWEEPER_LOG] Skipping auto-mode %s %s (deleted with parent network %s)", resourceName, name, netName)
			return nil
		}
	}

	region := sweeper.GetFieldOrDefault(d, "region", "us-central1")
	deleteUrl := fmt.Sprintf("%sprojects/%s/regions/%s/subnetworks/%s", transport_tpg.BaseUrl(Product, config), config.Project, region, name)

	// Don't wait on operations as we may have a lot to delete
	_, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
		Config:    config,
		Method:    "DELETE",
		Project:   config.Project,
		RawURL:    deleteUrl,
		UserAgent: config.UserAgent,
	})
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] Error deleting for url %s : %s", deleteUrl, err)
		return err
	}

	log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s", resourceName, name)
	return nil
}
