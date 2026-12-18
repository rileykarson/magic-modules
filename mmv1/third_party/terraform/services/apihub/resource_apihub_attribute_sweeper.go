package apihub

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hashicorp/terraform-provider-google/google/sweeper"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

const (
	apihubAttributeSweeperProjectPrefix = "tf-boot-apihub-"
	apihubAttributeSweeperLocation      = "us-central1"
)

func init() {
	sweeper.AddTestSweepers(&sweeper.Sweeper{
		Name:           "google_apihub_attribute",
		DeleteFunction: testSweepApihubAttribute,
	})
}

func testSweepApihubAttribute(region string) error {
	resourceName := "ApihubAttribute"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	config, err := sweeper.SharedConfigForRegion(region)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error getting shared config for region: %s", err)
		return err
	}

	if err := config.LoadAndValidate(context.Background()); err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error loading: %s", err)
		return err
	}

	// Acceptance tests create API Hub attributes in the persistent bootstrapped
	// project (tf-boot-apihub-<suffix>) where an API Hub instance exists, rather
	// than in the default test project where apihub.googleapis.com is disabled.
	project := apihubAttributeSweeperProjectPrefix + strings.Replace(config.Project, "ci-test-project-", "", 1)
	location := apihubAttributeSweeperLocation
	baseURL := transport_tpg.BaseUrl(Product, config)
	listURL := fmt.Sprintf("%sprojects/%s/locations/%s/attributes", baseURL, project, location)

	log.Printf("[INFO][SWEEPER_LOG] Listing %s resources at %s", resourceName, listURL)

	var lastError error
	pageURL := listURL
	for {
		res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "GET",
			Project:   project,
			RawURL:    pageURL,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			// Skip cleanly if the bootstrapped API Hub project does not exist or
			// apihub.googleapis.com is not enabled in this test environment.
			if transport_tpg.IsGoogleApiErrorWithCode(err, 403) || transport_tpg.IsGoogleApiErrorWithCode(err, 404) {
				log.Printf("[INFO][SWEEPER_LOG] Skipping %s sweeper for project %s: %s", resourceName, project, err)
				return nil
			}
			log.Printf("[INFO][SWEEPER_LOG] Error in response from request %s: %s", pageURL, err)
			return err
		}

		resourceList, ok := res["attributes"]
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

				if defType, _ := obj["definitionType"].(string); defType == "SYSTEM_DEFINED" {
					continue
				}

				rawName, _ := obj["name"].(string)
				if rawName == "" {
					log.Printf("[INFO][SWEEPER_LOG] %s resource name was empty", resourceName)
					continue
				}

				shortName := tpgresource.GetResourceNameFromSelfLink(rawName)
				if !sweeper.IsSweepableTestResource(shortName) {
					continue
				}

				deleteURL := fmt.Sprintf("%sprojects/%s/locations/%s/attributes/%s", baseURL, project, location, shortName)
				_, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
					Config:    config,
					Method:    "DELETE",
					Project:   project,
					RawURL:    deleteURL,
					UserAgent: config.UserAgent,
				})
				if err != nil {
					log.Printf("[INFO][SWEEPER_LOG] Error deleting for url %s : %s", deleteURL, err)
					lastError = err
				} else {
					log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s", resourceName, shortName)
				}
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		pageURL, err = transport_tpg.AddQueryParams(listURL, map[string]string{"pageToken": pageToken})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing paginated list url: %s", err)
			return err
		}
	}

	return lastError
}
