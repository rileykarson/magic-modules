package discoveryengine

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/hashicorp/terraform-provider-google/google/envvar"
	"github.com/hashicorp/terraform-provider-google/google/sweeper"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func init() {
	sweeper.AddTestSweepers(&sweeper.Sweeper{
		Name:           "google_discovery_engine_data_store",
		ListAndAction:  listAndActionDiscoveryEngineDataStore,
		DeleteFunction: testSweepDiscoveryEngineDataStore,
		Dependencies: []string{
			"google_discovery_engine_chat_engine",
			"google_discovery_engine_recommendation_engine",
			"google_ces_app",
		},
	})
}

func testSweepDiscoveryEngineDataStore(_ string) error {
	var lastError error
	resourceName := "DiscoveryEngineDataStore"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	locations := []string{"global", "us", "eu"}
	for _, location := range locations {
		config, err := sweeper.SharedConfigForRegion(location)
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error getting shared config for region %s: %s", location, err)
			lastError = err
			continue
		}

		if err := config.LoadAndValidate(context.Background()); err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error loading config for location %s: %s", location, err)
			lastError = err
			continue
		}

		if err := sweepDiscoveryEngineDataStoresInLocation(config, location); err != nil {
			lastError = err
		}
	}

	return lastError
}

func listAndActionDiscoveryEngineDataStore(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "DiscoveryEngineDataStore"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	locations := []string{"global", "us", "eu"}
	for _, location := range locations {
		mockConfig := &tpgresource.ResourceDataMock{
			FieldsInSchema: map[string]interface{}{
				"project":  envvar.GetTestProjectFromEnv(),
				"region":   location,
				"location": location,
			},
		}

		config, err := sweeper.SharedConfigForRegion(location)
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error getting shared config for region %s: %s", location, err)
			lastError = err
			continue
		}

		if err := config.LoadAndValidate(context.Background()); err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error loading config for location %s: %s", location, err)
			lastError = err
			continue
		}

		baseURL := strings.ReplaceAll(transport_tpg.BaseUrl(Product, config), "{{location}}", location)
		listURL := fmt.Sprintf("%sprojects/%s/locations/%s/collections/default_collection/dataStores", baseURL, config.Project, location)
		log.Printf("[INFO][SWEEPER_LOG] Listing %s resources at %s", resourceName, listURL)

		stores, err := listDiscoveryEngineCollectionItems(config, listURL, "dataStores")
		if err != nil {
			lastError = err
			continue
		}

		log.Printf("[INFO][SWEEPER_LOG] Found %d items in %s list response.", len(stores), resourceName)
		for _, obj := range stores {
			if err := action(config, mockConfig, obj); err != nil {
				log.Printf("[INFO][SWEEPER_LOG] Error in action: %s", err)
				lastError = err
			}
		}
	}

	return lastError
}

func sweepDiscoveryEngineDataStoresInLocation(config *transport_tpg.Config, location string) error {
	var lastError error
	resourceName := "DiscoveryEngineDataStore"
	baseURL := strings.ReplaceAll(transport_tpg.BaseUrl(Product, config), "{{location}}", location)

	dataStoresURL := fmt.Sprintf("%sprojects/%s/locations/%s/collections/default_collection/dataStores", baseURL, config.Project, location)
	log.Printf("[INFO][SWEEPER_LOG] Listing %s resources at %s", resourceName, dataStoresURL)

	stores, err := listDiscoveryEngineCollectionItems(config, dataStoresURL, "dataStores")
	if err != nil {
		return err
	}
	if len(stores) == 0 {
		log.Printf("[INFO][SWEEPER_LOG] no resources found")
		return nil
	}
	log.Printf("[INFO][SWEEPER_LOG] Found %d items in %s list response.", len(stores), resourceName)

	// Index any engines referencing data stores so we can remove orphaned/auto-created
	// engines (for example from CES or Dialogflow CX tests) that only reference
	// sweepable test data stores and would otherwise block dataStores.delete.
	enginesURL := fmt.Sprintf("%sprojects/%s/locations/%s/collections/default_collection/engines", baseURL, config.Project, location)
	engines, engErr := listDiscoveryEngineCollectionItems(config, enginesURL, "engines")
	if engErr != nil {
		log.Printf("[INFO][SWEEPER_LOG] Error listing referencing engines at %s: %s", enginesURL, engErr)
	}

	enginesByDataStore := make(map[string][]map[string]interface{})
	for _, eng := range engines {
		rawIDs, ok := eng["dataStoreIds"].([]interface{})
		if !ok {
			continue
		}
		for _, rawID := range rawIDs {
			dsID, ok := rawID.(string)
			if !ok || dsID == "" {
				continue
			}
			enginesByDataStore[dsID] = append(enginesByDataStore[dsID], eng)
		}
	}

	deletedEngines := make(map[string]bool)

	for _, obj := range stores {
		fullName, _ := obj["name"].(string)
		if fullName == "" {
			log.Printf("[INFO][SWEEPER_LOG] %s resource name was empty", resourceName)
			lastError = fmt.Errorf("%s resource name was empty", resourceName)
			continue
		}

		dsID := tpgresource.GetResourceNameFromSelfLink(fullName)
		if !sweeper.IsSweepableTestResource(dsID) {
			continue
		}

		// Connected data stores (managed by a DataConnector/Collection) cannot be deleted
		// via dataStores.delete ("Connected data store can only be deleted by internal requests").
		if connectorName, _ := obj["connectorName"].(string); connectorName != "" {
			log.Printf("[INFO][SWEEPER_LOG] Skipping connected %s %s (connector %s): connected data stores cannot be deleted directly", resourceName, dsID, connectorName)
			continue
		}

		for _, eng := range enginesByDataStore[dsID] {
			engineName, _ := eng["name"].(string)
			if engineName == "" || deletedEngines[engineName] {
				continue
			}
			if !engineReferencesOnlySweepableDataStores(eng) {
				log.Printf("[INFO][SWEEPER_LOG] Engine %s references non-sweepable data stores; not deleting engine before %s", engineName, dsID)
				continue
			}

			engineDeleteURL := baseURL + strings.TrimPrefix(engineName, "/")
			log.Printf("[INFO][SWEEPER_LOG] Deleting referencing DiscoveryEngine engine %s before deleting DataStore %s", engineName, dsID)
			res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
				Config:    config,
				Method:    "DELETE",
				Project:   config.Project,
				RawURL:    engineDeleteURL,
				UserAgent: config.UserAgent,
			})
			if err != nil {
				if transport_tpg.IsGoogleApiErrorWithCode(err, 404) {
					deletedEngines[engineName] = true
					continue
				}
				log.Printf("[INFO][SWEEPER_LOG] Error deleting referencing engine %s: %s", engineName, err)
				lastError = err
				continue
			}

			if err := DiscoveryEngineOperationWaitTime(config, res, config.Project, location, "Deleting referencing Engine", config.UserAgent, 5*time.Minute); err != nil {
				log.Printf("[INFO][SWEEPER_LOG] Error waiting for deletion of referencing engine %s: %s", engineName, err)
				lastError = err
				continue
			}
			deletedEngines[engineName] = true
		}

		deleteURL := fmt.Sprintf("%sprojects/%s/locations/%s/collections/default_collection/dataStores/%s", baseURL, config.Project, location, dsID)

		// Don't wait on operations as we may have a lot to delete
		_, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "DELETE",
			Project:   config.Project,
			RawURL:    deleteURL,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] Error deleting for url %s : %s", deleteURL, err)
			lastError = err
		} else {
			log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s", resourceName, dsID)
		}
	}

	return lastError
}

func engineReferencesOnlySweepableDataStores(eng map[string]interface{}) bool {
	rawIDs, ok := eng["dataStoreIds"].([]interface{})
	if !ok || len(rawIDs) == 0 {
		return false
	}
	for _, rawID := range rawIDs {
		dsID, ok := rawID.(string)
		if !ok || !sweeper.IsSweepableTestResource(dsID) {
			return false
		}
	}
	return true
}

func listDiscoveryEngineCollectionItems(config *transport_tpg.Config, listURL, key string) ([]map[string]interface{}, error) {
	var items []map[string]interface{}
	pageURL := listURL

	for {
		res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "GET",
			Project:   config.Project,
			RawURL:    pageURL,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] Error in response from request %s: %s", pageURL, err)
			return nil, err
		}

		rawList, ok := res[key].([]interface{})
		if !ok {
			rawList, _ = res["items"].([]interface{})
		}
		for _, ri := range rawList {
			if obj, ok := ri.(map[string]interface{}); ok {
				items = append(items, obj)
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		pageURL, err = transport_tpg.AddQueryParams(listURL, map[string]string{"pageToken": pageToken})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing paginated list url: %s", err)
			return nil, err
		}
	}

	return items, nil
}
