package integrations

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hashicorp/terraform-provider-google/google/sweeper"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

var integrationsCertificateSweeperRegions = []string{
	"us-east4",
	"southamerica-west1",
	"asia-east2",
}

func init() {
	sweeper.AddTestSweepers(&sweeper.Sweeper{
		Name:           "google_integrations_certificate",
		DeleteFunction: testSweepIntegrationsCertificate,
	})
}

func testSweepIntegrationsCertificate(_ string) error {
	resourceName := "IntegrationsCertificate"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	var lastError error
	for _, location := range integrationsCertificateSweeperRegions {
		config, err := sweeper.SharedConfigForRegion(location)
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error getting shared config for region %s: %s", location, err)
			lastError = err
			continue
		}

		if err := config.LoadAndValidate(context.Background()); err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error loading config for region %s: %s", location, err)
			lastError = err
			continue
		}

		if err := sweepIntegrationsCertificatesInLocation(config, location); err != nil {
			lastError = err
		}
	}

	return lastError
}

func sweepIntegrationsCertificatesInLocation(config *transport_tpg.Config, location string) error {
	resourceName := "IntegrationsCertificate"
	baseURL := transport_tpg.BaseUrl(Product, config)
	listURL := fmt.Sprintf("%sprojects/%s/locations/%s/certificates", baseURL, config.Project, location)
	log.Printf("[INFO][SWEEPER_LOG] Listing %s resources at %s", resourceName, listURL)

	// ListCertificates rewrites each certificate's name to use displayName
	// instead of its UUID, and displayName is not unique. Count occurrences
	// per displayName so duplicates can be resolved by UUID where possible.
	displayNameCounts := make(map[string]int)
	displayNameDeleteIDs := make(map[string]string)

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
			return err
		}

		rawList, ok := res["certificates"]
		if !ok {
			log.Printf("[INFO][SWEEPER_LOG] no resources found")
		} else {
			rl := rawList.([]interface{})
			log.Printf("[INFO][SWEEPER_LOG] Found %d items in %s list response.", len(rl), resourceName)
			for _, ri := range rl {
				obj, ok := ri.(map[string]interface{})
				if !ok {
					log.Printf("[INFO][SWEEPER_LOG] Item was not a map: %T", ri)
					continue
				}

				displayName, _ := obj["displayName"].(string)
				if displayName == "" {
					log.Printf("[INFO][SWEEPER_LOG] %s resource displayName was empty", resourceName)
					continue
				}

				if !sweeper.IsSweepableTestResource(displayName) {
					continue
				}

				displayNameCounts[displayName]++
				if _, exists := displayNameDeleteIDs[displayName]; !exists {
					if rawName, _ := obj["name"].(string); rawName != "" {
						displayNameDeleteIDs[displayName] = tpgresource.GetResourceNameFromSelfLink(rawName)
					} else {
						displayNameDeleteIDs[displayName] = displayName
					}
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

	if len(displayNameCounts) == 0 {
		return nil
	}

	hasDuplicates := false
	for _, count := range displayNameCounts {
		if count > 1 {
			hasDuplicates = true
			break
		}
	}

	// For duplicate displayNames, check AuthConfigs in the same region for
	// certificateId UUIDs so those certificates can be deleted unambiguously.
	var authConfigCertIDs map[string][]string
	if hasDuplicates {
		authConfigCertIDs = listIntegrationsAuthConfigCertificateIDs(config, baseURL, location)
	}

	var lastError error
	for displayName, count := range displayNameCounts {
		remaining := count
		if count > 1 {
			for _, certUUID := range authConfigCertIDs[displayName] {
				deleteURL := fmt.Sprintf("%sprojects/%s/locations/%s/certificates/%s", baseURL, config.Project, location, certUUID)
				_, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
					Config:    config,
					Method:    "DELETE",
					Project:   config.Project,
					RawURL:    deleteURL,
					UserAgent: config.UserAgent,
				})
				if err != nil {
					if transport_tpg.IsGoogleApiErrorWithCode(err, 404) {
						remaining--
						continue
					}
					log.Printf("[INFO][SWEEPER_LOG] Error deleting for url %s : %s", deleteURL, err)
					lastError = err
				} else {
					log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s (UUID %s)", resourceName, displayName, certUUID)
					remaining--
				}
			}
		}

		if remaining <= 0 {
			continue
		}

		if remaining > 1 {
			log.Printf("[WARN][SWEEPER_LOG] Skipping %d %s resources sharing displayName %q in %s: ListCertificates masks certificate UUIDs behind displayName, so duplicate displayNames cannot be deleted without a UUID.", remaining, resourceName, displayName, location)
			continue
		}

		deleteID := displayNameDeleteIDs[displayName]
		deleteURL := fmt.Sprintf("%sprojects/%s/locations/%s/certificates/%s", baseURL, config.Project, location, deleteID)
		_, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "DELETE",
			Project:   config.Project,
			RawURL:    deleteURL,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			// If a duplicate was just deleted by UUID, bounded-staleness reads may
			// still see multiple rows for up to 60s; skip and clean up next run.
			if strings.Contains(err.Error(), "Multiple certificates found with display name") {
				log.Printf("[WARN][SWEEPER_LOG] Skipping %s resource %q in %s due to ambiguous displayName: %s", resourceName, displayName, location, err)
				continue
			}
			log.Printf("[INFO][SWEEPER_LOG] Error deleting for url %s : %s", deleteURL, err)
			lastError = err
		} else {
			log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s", resourceName, displayName)
		}
	}

	return lastError
}

func listIntegrationsAuthConfigCertificateIDs(config *transport_tpg.Config, baseURL, location string) map[string][]string {
	result := make(map[string][]string)
	seen := make(map[string]bool)
	listURL := fmt.Sprintf("%sprojects/%s/locations/%s/authConfigs", baseURL, config.Project, location)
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
			log.Printf("[INFO][SWEEPER_LOG] Error listing authConfigs at %s to resolve duplicate certificate UUIDs: %s", pageURL, err)
			return result
		}

		if rawList, ok := res["authConfigs"].([]interface{}); ok {
			for _, ri := range rawList {
				obj, ok := ri.(map[string]interface{})
				if !ok {
					continue
				}
				displayName, _ := obj["displayName"].(string)
				certID, _ := obj["certificateId"].(string)
				if displayName == "" || certID == "" || !sweeper.IsSweepableTestResource(displayName) {
					continue
				}
				if !seen[certID] {
					seen[certID] = true
					result[displayName] = append(result[displayName], certID)
				}
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		pageURL, err = transport_tpg.AddQueryParams(listURL, map[string]string{"pageToken": pageToken})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing paginated authConfigs list url: %s", err)
			return result
		}
	}

	return result
}
