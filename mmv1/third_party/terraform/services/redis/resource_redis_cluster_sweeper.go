package redis

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/hashicorp/terraform-provider-google/google/envvar"
	"github.com/hashicorp/terraform-provider-google/google/sweeper"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func init() {
	s := &sweeper.Sweeper{
		Name:           "google_redis_cluster",
		ListAndAction:  listAndActionRedisCluster,
		DeleteFunction: testSweepRedisCluster,
	}

	sweeper.AddTestSweepers(s)
}

func testSweepRedisCluster(_ string) error {
	return listAndActionRedisCluster(deleteResourceRedisCluster)
}

func listAndActionRedisCluster(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "RedisCluster"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	var configs []*tpgresource.ResourceDataMock
	intermediateValues := []map[string]string{
		{"region": "us-central1"},
		{"region": "us-west1"},
		{"region": "us-east1"},
		{"region": "northamerica-south1"},
		{"region": "europe-west1"},
	}

	for _, values := range intermediateValues {
		mockConfig := &tpgresource.ResourceDataMock{
			FieldsInSchema: map[string]interface{}{
				"project": envvar.GetTestProjectFromEnv(),
			},
		}

		for key, value := range values {
			mockConfig.FieldsInSchema[key] = value
		}

		region, hasRegion := mockConfig.FieldsInSchema["region"].(string)
		if !hasRegion {
			region = "us-central1"
			mockConfig.FieldsInSchema["region"] = region
		}

		if _, hasLocation := mockConfig.FieldsInSchema["location"]; !hasLocation {
			mockConfig.FieldsInSchema["location"] = region
		}

		if _, hasZone := mockConfig.FieldsInSchema["zone"]; !hasZone {
			mockConfig.FieldsInSchema["zone"] = region + "-a"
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

		err = config.LoadAndValidate(context.Background())
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error loading: %s", err)
			lastError = err
			continue
		}

		listTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{region}}/clusters"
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

			resourceList, ok := res["clusters"]
			if ok {
				log.Printf("[INFO][SWEEPER_LOG] Found resources under expected key 'clusters'")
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

func deleteResourceRedisCluster(config *transport_tpg.Config, d *tpgresource.ResourceDataMock, obj map[string]interface{}) error {
	resourceName := "RedisCluster"
	if obj["name"] == nil {
		log.Printf("[INFO][SWEEPER_LOG] %s resource name was nil", resourceName)
		return fmt.Errorf("%s resource name was nil", resourceName)
	}

	name := tpgresource.GetResourceNameFromSelfLink(obj["name"].(string))

	// Skip resources that shouldn't be swept
	if !sweeper.IsSweepableTestResource(name) {
		return nil
	}

	// Skip clusters already in DELETING state, since attempting to PATCH
	// deletionProtectionEnabled on a DELETING cluster fails with HTTP 400.
	if state, ok := obj["state"].(string); ok && state == "DELETING" {
		log.Printf("[INFO][SWEEPER_LOG] Skipping %s resource already in DELETING state: %s", resourceName, name)
		return nil
	}

	deleteTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{region}}/clusters/{{name}}"

	url, err := tpgresource.ReplaceVars(d, config, deleteTemplate)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error preparing delete url: %s", err)
		return err
	}
	url = url + name

	// Disable deletion protection before deleting the cluster.
	if enabled, ok := obj["deletionProtectionEnabled"].(bool); ok && enabled {
		log.Printf("[INFO][SWEEPER_LOG] Ensuring deletionProtectionEnabled is set to false for %s resource: %s", resourceName, name)

		updateURL, err := transport_tpg.AddQueryParams(url, map[string]string{"updateMask": "deletionProtectionEnabled"})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error adding query parameters: %s", err)
			return err
		}

		res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "PATCH",
			Project:   config.Project,
			RawURL:    updateURL,
			UserAgent: config.UserAgent,
			Body: map[string]interface{}{
				"deletionProtectionEnabled": false,
			},
		})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] Error ensuring field value: %s", err)
			return err
		}

		err = RedisOperationWaitTime(
			config, res, config.Project, "Ensuring deletionProtectionEnabled value",
			config.UserAgent, time.Minute*5)
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] Error waiting for operation to complete: %s", err)
			return err
		}

		log.Printf("[INFO][SWEEPER_LOG] Successfully updated deletionProtectionEnabled for %s resource: %s", resourceName, name)
	}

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
