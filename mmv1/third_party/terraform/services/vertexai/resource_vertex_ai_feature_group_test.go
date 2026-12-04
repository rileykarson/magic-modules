package vertexai_test

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/hashicorp/terraform-provider-google/google/acctest"
	_ "github.com/hashicorp/terraform-provider-google/google/services/bigquery"
	_ "github.com/hashicorp/terraform-provider-google/google/services/vertexai"
)

func TestAccVertexAIFeatureGroup_updated(t *testing.T) {
	t.Parallel()

	context := map[string]interface{}{
		"random_suffix": acctest.RandString(t, 10),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		CheckDestroy:             testAccCheckVertexAIFeatureGroupDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccVertexAIFeatureGroup_basic(context),
			},
			{
				ResourceName:            "google_vertex_ai_feature_group.feature_group",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"etag", "region", "description", "labels", "terraform_labels"},
			},
			{
				Config: testAccVertexAIFeatureGroup_updated(context),
			},
			{
				ResourceName:            "google_vertex_ai_feature_group.feature_group",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"etag", "region", "description", "labels", "terraform_labels"},
			},
		},
	})
}

func testAccVertexAIFeatureGroup_basic(context map[string]interface{}) string {
	return acctest.Nprintf(`
  resource "google_vertex_ai_feature_group" "feature_group" {
  name = "tf_test_feature_group%{random_suffix}"
  description = "A sample feature group"
  region = "us-central1"
  labels = {
      label-one = "value-one"
  }
  big_query {
    big_query_source {
        input_uri = "bq://${google_bigquery_table.sample_table.project}.${google_bigquery_table.sample_table.dataset_id}.${google_bigquery_table.sample_table.table_id}"
    }
    entity_id_columns = ["feature_id"]
  }
}

resource "google_bigquery_dataset" "sample_dataset" {
  dataset_id                  = "tf_test_job_load%{random_suffix}_dataset"
  friendly_name               = "test"
  description                 = "This is a test description"
  location                    = "US"
}

resource "google_bigquery_table" "sample_table" {
  deletion_protection = false
  dataset_id = google_bigquery_dataset.sample_dataset.dataset_id
  table_id   = "tf_test_job_load%{random_suffix}_table"

  schema = <<EOF
[
    {
        "name": "feature_id",
        "type": "STRING",
        "mode": "NULLABLE"
    },
    {
        "name": "test_entity_column",
        "type": "STRING",
        "mode": "NULLABLE",
        "description": "test secondary entity column"
    },
    {
        "name": "feature_timestamp",
        "type": "TIMESTAMP",
        "mode": "NULLABLE"
    }
]
EOF
}
`, context)
}

func TestAccVertexAIFeatureGroup_bigQueryOptions(t *testing.T) {
	t.Parallel()

	context := map[string]interface{}{
		"random_suffix": acctest.RandString(t, 10),
	}

	acctest.VcrTest(t, resource.TestCase{
		PreCheck:                 func() { acctest.AccTestPreCheck(t) },
		ProtoV5ProviderFactories: acctest.ProtoV5ProviderFactories(t),
		CheckDestroy:             testAccCheckVertexAIFeatureGroupDestroyProducer(t),
		Steps: []resource.TestStep{
			{
				Config: testAccVertexAIFeatureGroup_timeSeriesAndDense(context),
			},
			{
				ResourceName:      "google_vertex_ai_feature_group.feature_group",
				ImportState:       true,
				ImportStateVerify: true,
				// region is URL-only, etag is ignore_read, description uses an ignore flattener, and labels/terraform_labels are non-authoritative.
				ImportStateVerifyIgnore: []string{"etag", "region", "description", "labels", "terraform_labels"},
			},
			{
				Config: testAccVertexAIFeatureGroup_staticAndProjectAgent(context),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction("google_vertex_ai_feature_group.feature_group", plancheck.ResourceActionUpdate),
					},
				},
			},
			{
				ResourceName:      "google_vertex_ai_feature_group.feature_group",
				ImportState:       true,
				ImportStateVerify: true,
				// region is URL-only, etag is ignore_read, description uses an ignore flattener, and labels/terraform_labels are non-authoritative.
				ImportStateVerifyIgnore: []string{"etag", "region", "description", "labels", "terraform_labels"},
			},
			{
				ResourceName:      "google_vertex_ai_feature_group.feature_group_static",
				ImportState:       true,
				ImportStateVerify: true,
				// region is URL-only, etag is ignore_read, description uses an ignore flattener, and labels/terraform_labels are non-authoritative.
				ImportStateVerifyIgnore: []string{"etag", "region", "description", "labels", "terraform_labels"},
			},
		},
	})
}

func testAccVertexAIFeatureGroup_timeSeriesAndDense(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_vertex_ai_feature_group" "feature_group" {
  name               = "tf_test_feature_group_opts%{random_suffix}"
  description        = "A sample feature group with time series and dense"
  region             = "us-central1"
  service_agent_type = "SERVICE_AGENT_TYPE_FEATURE_GROUP"
  labels = {
    label-one = "value-one"
  }
  big_query {
    big_query_source {
      input_uri = "bq://${google_bigquery_table.sample_table.project}.${google_bigquery_table.sample_table.dataset_id}.${google_bigquery_table.sample_table.table_id}"
    }
    entity_id_columns  = ["feature_id"]
    dense              = true
    static_data_source = false
    time_series {
      timestamp_column = "custom_timestamp"
    }
  }
}

resource "google_bigquery_dataset" "sample_dataset" {
  dataset_id    = "tf_test_fg_opts%{random_suffix}_dataset"
  friendly_name = "test"
  description   = "This is a test description"
  location      = "US"
}

resource "google_bigquery_table" "sample_table" {
  deletion_protection = false
  dataset_id          = google_bigquery_dataset.sample_dataset.dataset_id
  table_id            = "tf_test_fg_opts%{random_suffix}_table"

  schema = <<EOF
[
    {
        "name": "feature_id",
        "type": "STRING",
        "mode": "NULLABLE"
    },
    {
        "name": "custom_timestamp",
        "type": "TIMESTAMP",
        "mode": "NULLABLE"
    }
]
EOF
}
`, context)
}

func testAccVertexAIFeatureGroup_staticAndProjectAgent(context map[string]interface{}) string {
	return acctest.Nprintf(`
resource "google_vertex_ai_feature_group" "feature_group" {
  name               = "tf_test_feature_group_opts%{random_suffix}"
  description        = "A sample feature group with time series and dense"
  region             = "us-central1"
  service_agent_type = "SERVICE_AGENT_TYPE_PROJECT"
  labels = {
    label-one = "value-one"
  }
  big_query {
    big_query_source {
      input_uri = "bq://${google_bigquery_table.sample_table.project}.${google_bigquery_table.sample_table.dataset_id}.${google_bigquery_table.sample_table.table_id}"
    }
    entity_id_columns  = ["feature_id"]
    dense              = true
    static_data_source = false
    time_series {
      timestamp_column = "custom_timestamp"
    }
  }
}

resource "google_vertex_ai_feature_group" "feature_group_static" {
  name               = "tf_test_feature_group_static%{random_suffix}"
  description        = "A sample feature group with static data source"
  region             = "us-central1"
  service_agent_type = "SERVICE_AGENT_TYPE_PROJECT"
  labels = {
    label-one = "value-one"
  }
  big_query {
    big_query_source {
      input_uri = "bq://${google_bigquery_table.sample_table.project}.${google_bigquery_table.sample_table.dataset_id}.${google_bigquery_table.sample_table.table_id}"
    }
    entity_id_columns  = ["feature_id"]
    dense              = false
    static_data_source = true
  }
}

resource "google_bigquery_dataset" "sample_dataset" {
  dataset_id    = "tf_test_fg_opts%{random_suffix}_dataset"
  friendly_name = "test"
  description   = "This is a test description"
  location      = "US"
}

resource "google_bigquery_table" "sample_table" {
  deletion_protection = false
  dataset_id          = google_bigquery_dataset.sample_dataset.dataset_id
  table_id            = "tf_test_fg_opts%{random_suffix}_table"

  schema = <<EOF
[
    {
        "name": "feature_id",
        "type": "STRING",
        "mode": "NULLABLE"
    },
    {
        "name": "custom_timestamp",
        "type": "TIMESTAMP",
        "mode": "NULLABLE"
    }
]
EOF
}
`, context)
}

func testAccVertexAIFeatureGroup_updated(context map[string]interface{}) string {
	return acctest.Nprintf(`
  resource "google_vertex_ai_feature_group" "feature_group" {
  name = "tf_test_feature_group%{random_suffix}"
  description = "A sample feature group (updated)"
  region = "us-central1"
  labels = {
      label-one = "value-one"
	  label-two = "value-two"
  }
  big_query {
    big_query_source {
        input_uri = "bq://${google_bigquery_table.sample_table.project}.${google_bigquery_table.sample_table.dataset_id}.${google_bigquery_table.sample_table.table_id}"
    }
    entity_id_columns = ["feature_id","test_entity_column"]
  }
}

resource "google_bigquery_dataset" "sample_dataset" {
  dataset_id                  = "tf_test_job_load%{random_suffix}_dataset"
  friendly_name               = "test"
  description                 = "This is a test description"
  location                    = "US"
}

resource "google_bigquery_table" "sample_table" {
  deletion_protection = false
  dataset_id = google_bigquery_dataset.sample_dataset.dataset_id
  table_id   = "tf_test_job_load%{random_suffix}_table"

  schema = <<EOF
[
    {
        "name": "feature_id",
        "type": "STRING",
        "mode": "NULLABLE"
    },
    {
        "name": "test_entity_column",
        "type": "STRING",
        "mode": "NULLABLE",
        "description": "test secondary entity column"
    },
    {
        "name": "feature_timestamp",
        "type": "TIMESTAMP",
        "mode": "NULLABLE"
    }
]
EOF
}
`, context)
}
