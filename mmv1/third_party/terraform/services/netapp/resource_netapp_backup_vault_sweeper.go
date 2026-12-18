package netapp

import (
	"context"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/hashicorp/terraform-provider-google/google/envvar"
	"github.com/hashicorp/terraform-provider-google/google/sweeper"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func init() {
	s := &sweeper.Sweeper{
		Name:           "google_netapp_backup_vault",
		ListAndAction:  listAndActionNetappBackupVault,
		DeleteFunction: testSweepNetappBackupVault,
		Dependencies: []string{
			"google_netapp_volume",
		},
	}

	sweeper.AddTestSweepers(s)
}

func testSweepNetappBackupVault(_ string) error {
	return listAndActionNetappBackupVault(deleteResourceNetappBackupVault)
}

func listAndActionNetappBackupVault(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "NetappBackupVault"
	log.Printf("[INFO][SWEEPER_LOG] Starting sweeper for %s", resourceName)

	locations := []string{
		"us-central1",
		"us-east4",
		"us-west1",
		"us-west2",
		"us-west4",
	}

	for _, location := range locations {
		mockConfig := &tpgresource.ResourceDataMock{
			FieldsInSchema: map[string]interface{}{
				"project":  envvar.GetTestProjectFromEnv(),
				"region":   location,
				"location": location,
				"zone":     location + "-a",
			},
		}

		config, err := sweeper.SharedConfigForRegion(location)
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

		listTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/backupVaults"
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

			resourceList, ok := res["backupVaults"]
			if ok {
				log.Printf("[INFO][SWEEPER_LOG] Found resources under expected key 'backupVaults'")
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

type netappBackupEntry struct {
	name                     string
	createTime               time.Time
	enforcedRetentionEndTime time.Time
	hasEnforcedRetention     bool
	state                    string
}

func deleteResourceNetappBackupVault(config *transport_tpg.Config, d *tpgresource.ResourceDataMock, obj map[string]interface{}) error {
	resourceName := "NetappBackupVault"
	if obj["name"] == nil {
		log.Printf("[INFO][SWEEPER_LOG] %s resource name was nil", resourceName)
		return fmt.Errorf("%s resource name was nil", resourceName)
	}

	name := tpgresource.GetResourceNameFromSelfLink(obj["name"].(string))
	if !sweeper.IsSweepableTestResource(name) {
		return nil
	}

	if state, ok := obj["state"].(string); ok && (state == "DELETING" || state == "CREATING") {
		log.Printf("[INFO][SWEEPER_LOG] Skipping %s resource in %s state: %s", resourceName, state, name)
		return nil
	}

	deleteTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/backupVaults/{{name}}"
	vaultUrl, err := tpgresource.ReplaceVars(d, config, deleteTemplate)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error preparing delete url: %s", err)
		return err
	}
	vaultUrl = vaultUrl + name

	// A NetApp BackupVault cannot be deleted while it still contains backups
	// (including scheduled backups whose names do not carry the tf-test- prefix).
	// Delete nested backups newest-first and wait for their LROs before deleting the vault.
	hasPendingOrLockedBackups, err := sweepNetappVaultBackups(config, vaultUrl)
	if err != nil {
		return err
	}
	if hasPendingOrLockedBackups {
		log.Printf("[INFO][SWEEPER_LOG] Skipping %s resource %s: contains immutable or in-progress backups", resourceName, name)
		return nil
	}

	opRes, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
		Config:    config,
		Method:    "DELETE",
		Project:   config.Project,
		RawURL:    vaultUrl,
		UserAgent: config.UserAgent,
	})
	if err != nil {
		if transport_tpg.IsGoogleApiErrorWithCode(err, 404) {
			log.Printf("[INFO][SWEEPER_LOG] %s resource %s already deleted", resourceName, name)
			return nil
		}
		log.Printf("[INFO][SWEEPER_LOG] Error deleting for url %s : %s", vaultUrl, err)
		return err
	}

	log.Printf("[INFO][SWEEPER_LOG] Sent delete request for %s resource: %s", resourceName, name)

	// For CROSS_REGION source vaults, wait for deletion to complete so the paired
	// destination vault in the backup region is cleaned up before that region is swept.
	location := sweeper.GetFieldOrDefault(d, "location", "")
	vaultType, _ := obj["backupVaultType"].(string)
	sourceRegion, _ := obj["sourceRegion"].(string)
	if vaultType == "CROSS_REGION" && sourceRegion == location {
		if err := NetappOperationWaitTime(config, opRes, config.Project, "Deleting cross-region NetappBackupVault", config.UserAgent, 10*time.Minute); err != nil {
			log.Printf("[INFO][SWEEPER_LOG] Error waiting for deletion of cross-region %s resource %s: %s", resourceName, name, err)
			return err
		}
	}

	return nil
}

func sweepNetappVaultBackups(config *transport_tpg.Config, vaultUrl string) (bool, error) {
	listUrl := vaultUrl + "/backups"
	pageUrl := listUrl
	var backups []netappBackupEntry

	for {
		res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "GET",
			Project:   config.Project,
			RawURL:    pageUrl,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			if transport_tpg.IsGoogleApiErrorWithCode(err, 404) {
				return false, nil
			}
			log.Printf("[INFO][SWEEPER_LOG] Error listing NetApp backups at %s: %s", pageUrl, err)
			return false, err
		}

		if resourceList, ok := res["backups"]; ok {
			rl := resourceList.([]interface{})
			for _, ri := range rl {
				bObj, ok := ri.(map[string]interface{})
				if !ok || bObj["name"] == nil {
					continue
				}
				entry := netappBackupEntry{
					name: tpgresource.GetResourceNameFromSelfLink(bObj["name"].(string)),
				}
				if s, ok := bObj["state"].(string); ok {
					entry.state = s
				}
				if ctStr, ok := bObj["createTime"].(string); ok && ctStr != "" {
					if ct, err := time.Parse(time.RFC3339, ctStr); err == nil {
						entry.createTime = ct
					}
				}
				if retStr, ok := bObj["enforcedRetentionEndTime"].(string); ok && retStr != "" {
					if rt, err := time.Parse(time.RFC3339, retStr); err == nil {
						entry.enforcedRetentionEndTime = rt
						entry.hasEnforcedRetention = true
					}
				}
				backups = append(backups, entry)
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		pageUrl, err = transport_tpg.AddQueryParams(listUrl, map[string]string{"pageToken": pageToken})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing paginated NetApp backup list url: %s", err)
			return false, err
		}
	}

	if len(backups) == 0 {
		return false, nil
	}

	// Delete backups newest-first so incremental backup chains can be removed cleanly.
	sort.Slice(backups, func(i, j int) bool {
		return backups[i].createTime.After(backups[j].createTime)
	})

	now := time.Now()
	hasPendingOrLockedBackups := false
	var lastError error

	for _, b := range backups {
		if b.state == "DELETING" || b.state == "CREATING" {
			log.Printf("[INFO][SWEEPER_LOG] Skipping NetApp backup %s in %s state", b.name, b.state)
			hasPendingOrLockedBackups = true
			continue
		}
		if b.hasEnforcedRetention && b.enforcedRetentionEndTime.After(now) {
			log.Printf("[INFO][SWEEPER_LOG] Skipping immutable NetApp backup %s (enforcedRetentionEndTime: %s)", b.name, b.enforcedRetentionEndTime.Format(time.RFC3339))
			hasPendingOrLockedBackups = true
			continue
		}

		backupUrl := listUrl + "/" + b.name
		log.Printf("[INFO][SWEEPER_LOG] Deleting NetApp backup %s", backupUrl)
		opRes, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "DELETE",
			Project:   config.Project,
			RawURL:    backupUrl,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			if transport_tpg.IsGoogleApiErrorWithCode(err, 404) {
				continue
			}
			log.Printf("[INFO][SWEEPER_LOG] Error deleting NetApp backup at %s: %s", backupUrl, err)
			lastError = err
			continue
		}

		if err := NetappOperationWaitTime(config, opRes, config.Project, "Deleting NetappBackup", config.UserAgent, 10*time.Minute); err != nil {
			log.Printf("[INFO][SWEEPER_LOG] Error waiting for NetApp backup deletion at %s: %s", backupUrl, err)
			lastError = err
		} else {
			log.Printf("[INFO][SWEEPER_LOG] Deleted NetApp backup: %s", b.name)
		}
	}

	return hasPendingOrLockedBackups, lastError
}
