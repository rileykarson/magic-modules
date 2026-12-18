package vertexai_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-provider-google/google/envvar"
	"github.com/hashicorp/terraform-provider-google/google/services/vertexai"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

type testDatasetSavedQuery struct {
	DatasetId    string
	SavedQueryId string
}

func bootstrapTestDatasetWithSavedQuery(t *testing.T, location string) testDatasetSavedQuery {
	config := transport_tpg.BootstrapConfig(t)
	if config == nil {
		return testDatasetSavedQuery{}
	}
	project := envvar.GetTestProjectFromEnv()
	displayName := "tf-bootstrap-sq-dataset"
	baseUrl := strings.ReplaceAll(transport_tpg.BaseUrl(vertexai.Product, config), "{{region}}", location)

	var datasetFullName string
	listUrl := fmt.Sprintf("%sprojects/%s/locations/%s/datasets?filter=display_name=%%22%s%%22", baseUrl, project, location, displayName)
	listRes, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
		Config:    config,
		Method:    "GET",
		Project:   project,
		RawURL:    listUrl,
		UserAgent: config.UserAgent,
	})
	if err != nil {
		t.Fatalf("Error listing datasets for %q: %s", displayName, err)
	}
	if datasets, ok := listRes["datasets"].([]interface{}); ok {
		for _, raw := range datasets {
			if ds, ok := raw.(map[string]interface{}); ok {
				if name, ok := ds["name"].(string); ok && name != "" {
					datasetFullName = name
					break
				}
			}
		}
	}

	if datasetFullName == "" {
		createUrl := fmt.Sprintf("%sprojects/%s/locations/%s/datasets", baseUrl, project, location)
		createBody := map[string]interface{}{
			"displayName":       displayName,
			"metadataSchemaUri": "gs://google-cloud-aiplatform/schema/dataset/metadata/image_1.0.0.yaml",
			"savedQueries": []interface{}{
				map[string]interface{}{
					"displayName": "tf-bootstrap-sq",
					"problemType": "IMAGE_CLASSIFICATION_SINGLE_LABEL",
				},
			},
		}
		opRes, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
			Config:    config,
			Method:    "POST",
			Project:   project,
			RawURL:    createUrl,
			UserAgent: config.UserAgent,
			Body:      createBody,
		})
		if err != nil {
			t.Fatalf("Error creating bootstrap dataset %q: %s", displayName, err)
		}

		var opResponse map[string]interface{}
		err = vertexai.VertexAIOperationWaitTimeWithResponse(config, opRes, &opResponse, project, location, "Creating bootstrap dataset with saved query", config.UserAgent, 5*time.Minute)
		if err != nil {
			t.Fatalf("Error waiting for bootstrap dataset %q creation: %s", displayName, err)
		}
		if name, ok := opResponse["name"].(string); ok {
			datasetFullName = name
		}
	}

	if datasetFullName == "" {
		t.Fatalf("Bootstrap dataset %q has empty name", displayName)
	}

	sqUrl := fmt.Sprintf("%s%s/savedQueries", baseUrl, datasetFullName)
	sqRes, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
		Config:    config,
		Method:    "GET",
		Project:   project,
		RawURL:    sqUrl,
		UserAgent: config.UserAgent,
	})
	if err != nil {
		t.Fatalf("Error listing saved queries for %q: %s", datasetFullName, err)
	}

	var savedQueryFullName string
	if sqs, ok := sqRes["savedQueries"].([]interface{}); ok && len(sqs) > 0 {
		if sq, ok := sqs[0].(map[string]interface{}); ok {
			if name, ok := sq["name"].(string); ok {
				savedQueryFullName = name
			}
		}
	}
	if savedQueryFullName == "" {
		t.Fatalf("No savedQuery found in bootstrap dataset %q", datasetFullName)
	}

	datasetParts := strings.Split(datasetFullName, "/")
	datasetId := datasetParts[len(datasetParts)-1]
	sqParts := strings.Split(savedQueryFullName, "/")
	savedQueryId := sqParts[len(sqParts)-1]
	return testDatasetSavedQuery{
		DatasetId:    datasetId,
		SavedQueryId: savedQueryId,
	}
}
