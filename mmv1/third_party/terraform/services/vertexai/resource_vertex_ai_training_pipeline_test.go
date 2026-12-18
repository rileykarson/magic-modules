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

func bootstrapTestParentModel(t *testing.T, location string) string {
	config := transport_tpg.BootstrapConfig(t)
	if config == nil {
		return ""
	}
	project := envvar.GetTestProjectFromEnv()
	modelId := "tf-bootstrap-parent-model"
	modelName := fmt.Sprintf("projects/%s/locations/%s/models/%s", project, location, modelId)

	baseUrl := strings.ReplaceAll(transport_tpg.BaseUrl(vertexai.Product, config), "{{region}}", location)

	// Check if the shared parent model already exists in the project.
	getUrl := fmt.Sprintf("%s%s", baseUrl, modelName)
	_, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
		Config:    config,
		Method:    "GET",
		Project:   project,
		RawURL:    getUrl,
		UserAgent: config.UserAgent,
	})
	if err == nil {
		return modelName
	}
	if !transport_tpg.IsGoogleApiErrorWithCode(err, 404) {
		t.Fatalf("Error getting parent model %q: %s", modelName, err)
	}

	uploadUrl := fmt.Sprintf("%sprojects/%s/locations/%s/models:upload", baseUrl, project, location)
	uploadBody := map[string]interface{}{
		"modelId": modelId,
		"model": map[string]interface{}{
			"displayName": modelId,
			"containerSpec": map[string]interface{}{
				"imageUri": "gcr.io/cloud-marketplace/google/debian11",
			},
		},
	}
	opRes, err := transport_tpg.SendRequest(transport_tpg.SendRequestOptions{
		Config:    config,
		Method:    "POST",
		Project:   project,
		RawURL:    uploadUrl,
		UserAgent: config.UserAgent,
		Body:      uploadBody,
	})
	if err != nil {
		t.Fatalf("Error uploading parent model %q: %s", modelName, err)
	}

	var opResponse map[string]interface{}
	err = vertexai.VertexAIOperationWaitTimeWithResponse(config, opRes, &opResponse, project, location, "Uploading parent model", config.UserAgent, 5*time.Minute)
	if err != nil {
		t.Fatalf("Error waiting for parent model %q upload: %s", modelName, err)
	}

	return modelName
}
