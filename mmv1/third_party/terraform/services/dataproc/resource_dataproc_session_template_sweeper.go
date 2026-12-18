package dataproc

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
	sweeper.AddTestSweepers(&sweeper.Sweeper{
		Name:           "google_dataproc_session_template",
		ListAndAction:  listAndActionDataprocSessionTemplate,
		DeleteFunction: testSweepDataprocSessionTemplate,
	})
}

func testSweepDataprocSessionTemplate(_ string) error {
	return listAndActionDataprocSessionTemplate(deleteResourceDataprocSessionTemplate)
}

func listAndActionDataprocSessionTemplate(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "DataprocSessionTemplate"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	regions := []string{"us-central1", "us-west1", "us-east1"}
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

		listTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/sessionTemplates"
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

			resourceList, ok := res["sessionTemplates"]
			if !ok {
				resourceList, ok = res["items"]
			}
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

func deleteResourceDataprocSessionTemplate(config *transport_tpg.Config, _ *tpgresource.ResourceDataMock, obj map[string]interface{}) error {
	resourceName := "DataprocSessionTemplate"
	if obj["name"] == nil {
		log.Printf("[INFO][SWEEPER_LOG] %s resource name was nil", resourceName)
		return fmt.Errorf("%s resource name was nil", resourceName)
	}

	fullName, ok := obj["name"].(string)
	if !ok || fullName == "" {
		log.Printf("[INFO][SWEEPER_LOG] %s resource name was empty", resourceName)
		return fmt.Errorf("%s resource name was empty", resourceName)
	}

	shortName := tpgresource.GetResourceNameFromSelfLink(fullName)
	if !sweeper.IsSweepableTestResource(shortName) {
		return nil
	}

	deleteUrl := transport_tpg.BaseUrl(Product, config) + strings.TrimPrefix(fullName, "/")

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

	log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s", resourceName, shortName)
	return nil
}
