package vmwareengine

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hashicorp/terraform-provider-google/google/envvar"
	"github.com/hashicorp/terraform-provider-google/google/sweeper"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func init() {
	s := &sweeper.Sweeper{
		Name:           "google_vmwareengine_network_policy",
		ListAndAction:  listAndActionVmwareengineNetworkPolicy,
		DeleteFunction: testSweepVmwareengineNetworkPolicy,
		Dependencies: []string{
			"VmwareengineExternalAccessRule",
			"google_vmwareengine_external_address",
		},
	}

	sweeper.AddTestSweepers(s)
}

func testSweepVmwareengineNetworkPolicy(_ string) error {
	return listAndActionVmwareengineNetworkPolicy(deleteResourceVmwareengineNetworkPolicy)
}

func listAndActionVmwareengineNetworkPolicy(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "VmwareengineNetworkPolicy"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	regions := []string{
		"us-central1",
		"southamerica-west1",
		"me-west1",
	}

	for _, region := range regions {
		mockConfig := &tpgresource.ResourceDataMock{
			FieldsInSchema: map[string]interface{}{
				"project":  envvar.GetTestProjectFromEnv(),
				"region":   region,
				"location": region,
				"zone":     region + "-a",
			},
		}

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

		listTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/networkPolicies"
		listUrl, err := tpgresource.ReplaceVars(mockConfig, config, listTemplate)
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing sweeper list url: %s", err)
			lastError = err
			continue
		}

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

			resourceList, ok := res["networkPolicies"]
			if ok {
				log.Printf("[INFO][SWEEPER_LOG] Found resources under expected key 'networkPolicies'")
			} else {
				resourceList, ok = res["items"]
				if ok {
					log.Printf("[INFO][SWEEPER_LOG] Found resources under standard 'items' key")
				} else {
					log.Printf("[INFO][SWEEPER_LOG] no resources found")
				}
			}

			if ok {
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

func isSweepableVmwareengineNetworkPolicy(name string, obj map[string]interface{}) bool {
	if sweeper.IsSweepableTestResource(name) {
		return true
	}

	// GCVE automatically generates network-policy-<uuid> policies for a VMware Engine
	// network when a PrivateCloud is created in a region without an explicit policy.
	// Sweep such auto-generated policies only if they belong to a sweepable test network.
	if strings.HasPrefix(name, "network-policy-") {
		if ven, ok := obj["vmwareEngineNetwork"].(string); ok && ven != "" {
			venName := tpgresource.GetResourceNameFromSelfLink(ven)
			if sweeper.IsSweepableTestResource(venName) {
				return true
			}
		}
	}

	return false
}

func deleteResourceVmwareengineNetworkPolicy(config *transport_tpg.Config, d *tpgresource.ResourceDataMock, obj map[string]interface{}) error {
	resourceName := "VmwareengineNetworkPolicy"
	if obj["name"] == nil {
		log.Printf("[INFO][SWEEPER_LOG] %s resource name was nil", resourceName)
		return fmt.Errorf("%s resource name was nil", resourceName)
	}

	name := tpgresource.GetResourceNameFromSelfLink(obj["name"].(string))
	if !isSweepableVmwareengineNetworkPolicy(name, obj) {
		return nil
	}

	deleteTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/networkPolicies/{{name}}"
	url, err := tpgresource.ReplaceVars(d, config, deleteTemplate)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error preparing delete url: %s", err)
		return err
	}
	url = url + name

	// Don't wait on operations as we may have a lot to delete
	_, err = transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
		Config:    config,
		Method:    "DELETE",
		Project:   config.Project,
		RawURL:    url,
		UserAgent: config.UserAgent,
	})
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] Error deleting for url %s : %s", url, err)
		return err
	}

	log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s", resourceName, name)
	return nil
}
