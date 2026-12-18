package biglakehive

import (
	"context"
	"fmt"
	"log"

	"github.com/hashicorp/terraform-provider-google/google/envvar"
	"github.com/hashicorp/terraform-provider-google/google/sweeper"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func init() {
	s := &sweeper.Sweeper{
		Name:           "google_biglake_hive_catalog",
		ListAndAction:  listAndActionBiglakeHiveHiveCatalog,
		DeleteFunction: testSweepBiglakeHiveHiveCatalog,
	}

	sweeper.AddTestSweepers(s)
}

func testSweepBiglakeHiveHiveCatalog(_ string) error {
	return listAndActionBiglakeHiveHiveCatalog(deleteResourceBiglakeHiveHiveCatalog)
}

func listAndActionBiglakeHiveHiveCatalog(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "BiglakeHiveHiveCatalog"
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

	listTemplate := transport_tpg.BaseUrl(Product, config) + "hive/v1/projects/{{project}}/catalogs"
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

		resourceList, ok := res["catalogs"]
		if ok {
			log.Printf("[INFO][SWEEPER_LOG] Found resources under expected key 'catalogs'")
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

func deleteResourceBiglakeHiveHiveCatalog(config *transport_tpg.Config, d *tpgresource.ResourceDataMock, obj map[string]interface{}) error {
	resourceName := "BiglakeHiveHiveCatalog"
	if obj["name"] == nil {
		log.Printf("[INFO][SWEEPER_LOG] %s resource name was nil", resourceName)
		return fmt.Errorf("%s resource name was nil", resourceName)
	}

	name := tpgresource.GetResourceNameFromSelfLink(obj["name"].(string))
	if !sweeper.IsSweepableTestResource(name) {
		return nil
	}

	deleteTemplate := transport_tpg.BaseUrl(Product, config) + "hive/v1/projects/{{project}}/catalogs/{{name}}"
	catalogUrl, err := tpgresource.ReplaceVars(d, config, deleteTemplate)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error preparing delete url: %s", err)
		return err
	}
	catalogUrl = catalogUrl + name

	// A Hive catalog cannot be deleted while it still contains databases, and a
	// database cannot be deleted while it still contains tables. Delete nested
	// tables and databases before deleting the catalog.
	if err := sweepBiglakeHiveDatabases(config, catalogUrl); err != nil {
		return err
	}

	_, err = transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
		Config:    config,
		Method:    "DELETE",
		Project:   config.Project,
		RawURL:    catalogUrl,
		UserAgent: config.UserAgent,
	})
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] Error deleting for url %s : %s", catalogUrl, err)
		return err
	}

	log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s", resourceName, name)
	return nil
}

func sweepBiglakeHiveDatabases(config *transport_tpg.Config, catalogUrl string) error {
	var lastError error
	listUrl := catalogUrl + "/databases"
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
			log.Printf("[INFO][SWEEPER_LOG] Error listing Hive databases at %s: %s", pageUrl, err)
			return err
		}

		if resourceList, ok := res["databases"]; ok {
			rl := resourceList.([]interface{})
			for _, ri := range rl {
				dbObj, ok := ri.(map[string]interface{})
				if !ok || dbObj["name"] == nil {
					continue
				}
				dbName := tpgresource.GetResourceNameFromSelfLink(dbObj["name"].(string))
				dbUrl := listUrl + "/" + dbName

				if err := sweepBiglakeHiveTables(config, dbUrl); err != nil {
					lastError = err
					continue
				}

				if _, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
					Config:    config,
					Method:    "DELETE",
					Project:   config.Project,
					RawURL:    dbUrl,
					UserAgent: config.UserAgent,
				}); err != nil {
					log.Printf("[INFO][SWEEPER_LOG] Error deleting Hive database at %s: %s", dbUrl, err)
					lastError = err
				} else {
					log.Printf("[INFO][SWEEPER_LOG] Deleted Hive database: %s", dbName)
				}
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		pageUrl, err = transport_tpg.AddQueryParams(listUrl, map[string]string{"pageToken": pageToken})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing paginated database list url: %s", err)
			return err
		}
	}

	return lastError
}

func sweepBiglakeHiveTables(config *transport_tpg.Config, dbUrl string) error {
	var lastError error
	listUrl := dbUrl + "/tables"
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
			log.Printf("[INFO][SWEEPER_LOG] Error listing Hive tables at %s: %s", pageUrl, err)
			return err
		}

		if resourceList, ok := res["tables"]; ok {
			rl := resourceList.([]interface{})
			for _, ri := range rl {
				tblObj, ok := ri.(map[string]interface{})
				if !ok || tblObj["name"] == nil {
					continue
				}
				tblName := tpgresource.GetResourceNameFromSelfLink(tblObj["name"].(string))
				tblUrl := listUrl + "/" + tblName

				if _, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
					Config:    config,
					Method:    "DELETE",
					Project:   config.Project,
					RawURL:    tblUrl,
					UserAgent: config.UserAgent,
				}); err != nil {
					log.Printf("[INFO][SWEEPER_LOG] Error deleting Hive table at %s: %s", tblUrl, err)
					lastError = err
				} else {
					log.Printf("[INFO][SWEEPER_LOG] Deleted Hive table: %s", tblName)
				}
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		pageUrl, err = transport_tpg.AddQueryParams(listUrl, map[string]string{"pageToken": pageToken})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing paginated table list url: %s", err)
			return err
		}
	}

	return lastError
}
