package storageinsights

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
		Name:           "google_storage_insights_dataset_config",
		ListAndAction:  listAndActionStorageInsightsDatasetConfig,
		DeleteFunction: testSweepStorageInsightsDatasetConfig,
	}

	sweeper.AddTestSweepers(s)
}

func testSweepStorageInsightsDatasetConfig(_ string) error {
	return listAndActionStorageInsightsDatasetConfig(deleteResourceStorageInsightsDatasetConfig)
}

func listAndActionStorageInsightsDatasetConfig(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "StorageInsightsDatasetConfig"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	mockConfig := &tpgresource.ResourceDataMock{
		FieldsInSchema: map[string]interface{}{
			"project":  envvar.GetTestProjectFromEnv(),
			"region":   "us-central1",
			"location": "us-central1",
			"zone":     "us-central1-a",
		},
	}

	region := sweeper.GetFieldOrDefault(mockConfig, "region", "us-central1")
	config, err := sweeper.SharedConfigForRegion(region)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error getting shared config for region: %s", err)
		return err
	}

	if err := config.LoadAndValidate(context.Background()); err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error loading: %s", err)
		return err
	}

	listTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/datasetConfigs"
	listUrl, err := tpgresource.ReplaceVars(mockConfig, config, listTemplate)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error preparing sweeper list url: %s", err)
		return err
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

		resourceList, ok := res["datasetConfigs"]
		if ok {
			log.Printf("[INFO][SWEEPER_LOG] Found resources under expected key 'datasetConfigs'")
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

	return lastError
}

func deleteResourceStorageInsightsDatasetConfig(config *transport_tpg.Config, d *tpgresource.ResourceDataMock, obj map[string]interface{}) error {
	resourceName := "StorageInsightsDatasetConfig"
	var name string
	if obj["id"] != nil {
		name = tpgresource.GetResourceNameFromSelfLink(obj["id"].(string))
	} else if obj["name"] != nil {
		name = tpgresource.GetResourceNameFromSelfLink(obj["name"].(string))
	} else {
		log.Printf("[INFO][SWEEPER_LOG] %s resource name and id were nil", resourceName)
		return fmt.Errorf("%s resource name was nil", resourceName)
	}

	if !sweeper.IsSweepableTestResource(name) {
		return nil
	}

	deleteTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/datasetConfigs/{{dataset_config_id}}"
	url, err := tpgresource.ReplaceVars(d, config, deleteTemplate)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error preparing delete url: %s", err)
		return err
	}
	url = url + name

	// A DatasetConfig cannot be deleted while it has an active linked dataset.
	// Unlink the dataset and wait for the operation to complete before deleting.
	if linkRaw, ok := obj["link"]; ok && linkRaw != nil {
		if linkMap, ok := linkRaw.(map[string]interface{}); ok {
			if linked, ok := linkMap["linked"].(bool); ok && linked {
				unlinkUrl := url + ":unlinkDataset"
				log.Printf("[INFO][SWEEPER_LOG] Unlinking dataset for %s resource: %s", resourceName, name)
				opRes, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
					Config:    config,
					Method:    "POST",
					Project:   config.Project,
					RawURL:    unlinkUrl,
					UserAgent: config.UserAgent,
				})
				if err != nil {
					log.Printf("[INFO][SWEEPER_LOG] Error unlinking dataset for url %s: %s", unlinkUrl, err)
					return err
				}

				if err := StorageInsightsOperationWaitTime(
					config, opRes, config.Project, "Unlinking DatasetConfig", config.UserAgent,
					10*time.Minute,
				); err != nil {
					log.Printf("[INFO][SWEEPER_LOG] Error waiting for unlink of %s resource %s: %s", resourceName, name, err)
					return err
				}
				log.Printf("[INFO][SWEEPER_LOG] Unlinked dataset for %s resource: %s", resourceName, name)
			}
		}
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
