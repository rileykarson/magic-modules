package backupdr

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
		Name:           "google_backup_dr_backup_vault",
		ListAndAction:  listAndActionBackupDRBackupVault,
		DeleteFunction: testSweepBackupDRBackupVault,
		Dependencies: []string{
			"google_backup_dr_backup_plan_association",
			"google_backup_dr_backup_plan",
		},
	}

	sweeper.AddTestSweepers(s)
}

func testSweepBackupDRBackupVault(_ string) error {
	return listAndActionBackupDRBackupVault(deleteResourceBackupDRBackupVault)
}

func listAndActionBackupDRBackupVault(action sweeper.ResourceAction) error {
	var lastError error
	resourceName := "BackupDRBackupVault"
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

	listTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/backupVaults"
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

	return lastError
}

func deleteResourceBackupDRBackupVault(config *transport_tpg.Config, d *tpgresource.ResourceDataMock, obj map[string]interface{}) error {
	resourceName := "BackupDRBackupVault"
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

	if state, ok := obj["state"].(string); ok && state == "DELETING" {
		log.Printf("[INFO][SWEEPER_LOG] Skipping %s resource already in DELETING state: %s", resourceName, name)
		return nil
	}

	deleteTemplate := transport_tpg.BaseUrl(Product, config) + "projects/{{project}}/locations/{{location}}/backupVaults/{{backup_vault_id}}"
	vaultUrl, err := tpgresource.ReplaceVars(d, config, deleteTemplate)
	if err != nil {
		log.Printf("[INFO][SWEEPER_LOG] error preparing delete url: %s", err)
		return err
	}
	vaultUrl = vaultUrl + name

	// A BackupDR BackupVault cannot be deleted while it contains backups, and backups
	// under active minimum enforced retention are immutable until enforcedRetentionEndTime
	// passes. Delete any unlocked backups first; if any remain under enforced retention,
	// skip the vault until a subsequent sweeper run after retention expires.
	if deletable, ok := obj["deletable"].(bool); ok && !deletable {
		hasLockedBackups, err := sweepBackupDRVaultBackups(config, vaultUrl)
		if err != nil {
			return err
		}
		if hasLockedBackups {
			log.Printf("[INFO][SWEEPER_LOG] Skipping %s resource %s: contains backups under active enforced retention that cannot be deleted yet", resourceName, name)
			return nil
		}
	}

	deleteUrl := vaultUrl + "?force=true&ignoreBackupPlanReferences=true"
	// Don't wait on operations as we may have a lot to delete
	_, err = transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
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

func sweepBackupDRVaultBackups(config *transport_tpg.Config, vaultUrl string) (bool, error) {
	dsListUrl := vaultUrl + "/dataSources"
	dsPageUrl := dsListUrl
	now := time.Now()
	hasLockedBackups := false
	var lastError error

	for {
		res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "GET",
			Project:   config.Project,
			RawURL:    dsPageUrl,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] Error listing BackupDR dataSources at %s: %s", dsPageUrl, err)
			return hasLockedBackups, err
		}

		if dsList, ok := res["dataSources"]; ok {
			for _, dsRaw := range dsList.([]interface{}) {
				dsObj, ok := dsRaw.(map[string]interface{})
				if !ok || dsObj["name"] == nil {
					continue
				}
				if bc, ok := dsObj["backupCount"].(string); ok && bc == "0" {
					continue
				}
				dsId := tpgresource.GetResourceNameFromSelfLink(dsObj["name"].(string))
				dsUrl := dsListUrl + "/" + dsId

				locked, err := sweepBackupDRDataSourceBackups(config, dsUrl, now)
				if locked {
					hasLockedBackups = true
				}
				if err != nil {
					lastError = err
				}
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		dsPageUrl, err = transport_tpg.AddQueryParams(dsListUrl, map[string]string{"pageToken": pageToken})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing paginated BackupDR dataSource list url: %s", err)
			return hasLockedBackups, err
		}
	}

	return hasLockedBackups, lastError
}

func sweepBackupDRDataSourceBackups(config *transport_tpg.Config, dsUrl string, now time.Time) (bool, error) {
	backupListUrl := dsUrl + "/backups"
	pageUrl := backupListUrl
	hasLockedBackups := false
	var lastError error

	for {
		res, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "GET",
			Project:   config.Project,
			RawURL:    pageUrl,
			UserAgent: config.UserAgent,
		})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] Error listing BackupDR backups at %s: %s", pageUrl, err)
			return hasLockedBackups, err
		}

		if bList, ok := res["backups"]; ok {
			for _, bRaw := range bList.([]interface{}) {
				bObj, ok := bRaw.(map[string]interface{})
				if !ok || bObj["name"] == nil {
					continue
				}
				backupId := tpgresource.GetResourceNameFromSelfLink(bObj["name"].(string))

				if retStr, ok := bObj["enforcedRetentionEndTime"].(string); ok && retStr != "" {
					if endTime, err := time.Parse(time.RFC3339, retStr); err == nil && endTime.After(now) {
						log.Printf("[INFO][SWEEPER_LOG] Skipping locked BackupDR backup %s (enforcedRetentionEndTime: %s)", backupId, retStr)
						hasLockedBackups = true
						continue
					}
				}

				backupUrl := backupListUrl + "/" + backupId
				log.Printf("[INFO][SWEEPER_LOG] Deleting BackupDR backup %s", backupUrl)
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
					log.Printf("[INFO][SWEEPER_LOG] Error deleting BackupDR backup at %s: %s", backupUrl, err)
					lastError = err
					continue
				}

				if err := BackupDROperationWaitTime(config, opRes, config.Project, "Deleting BackupDR Backup", config.UserAgent, 10*time.Minute); err != nil {
					log.Printf("[INFO][SWEEPER_LOG] Error waiting for BackupDR backup deletion at %s: %s", backupUrl, err)
					lastError = err
				} else {
					log.Printf("[INFO][SWEEPER_LOG] Deleted BackupDR backup: %s", backupId)
				}
			}
		}

		pageToken, ok := res["nextPageToken"].(string)
		if !ok || pageToken == "" {
			break
		}
		pageUrl, err = transport_tpg.AddQueryParams(backupListUrl, map[string]string{"pageToken": pageToken})
		if err != nil {
			log.Printf("[INFO][SWEEPER_LOG] error preparing paginated BackupDR backup list url: %s", err)
			return hasLockedBackups, err
		}
	}

	return hasLockedBackups, lastError
}
