package compute

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/go-cty/cty"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/hashicorp/terraform-provider-google/google/tpgresource"
	transport_tpg "github.com/hashicorp/terraform-provider-google/google/transport"
)

func TestComputeInstanceTemplate_reorderDisks(t *testing.T) {
	t.Parallel()

	cBoot := map[string]interface{}{
		"source": "boot-source",
	}
	cFallThrough := map[string]interface{}{
		"auto_delete": true,
	}
	cDeviceName := map[string]interface{}{
		"device_name": "disk-1",
	}
	cScratchScsi := map[string]interface{}{
		"type":      "SCRATCH",
		"interface": "SCSI",
	}
	cSource := map[string]interface{}{
		"source": "disk-source",
	}
	cScratchNvme := map[string]interface{}{
		"type":      "SCRATCH",
		"interface": "NVME",
	}

	aBoot := map[string]interface{}{
		"source": "boot-source",
		"boot":   true,
	}
	aScratchNvme := map[string]interface{}{
		"device_name": "scratch-1",
		"type":        "SCRATCH",
		"interface":   "NVME",
	}
	aSource := map[string]interface{}{
		"device_name": "disk-2",
		"source":      "disk-source",
	}
	aScratchScsi := map[string]interface{}{
		"device_name": "scratch-2",
		"type":        "SCRATCH",
		"interface":   "SCSI",
	}
	aFallThrough := map[string]interface{}{
		"device_name": "disk-3",
		"auto_delete": true,
		"source":      "fake-source",
	}
	aFallThrough2 := map[string]interface{}{
		"device_name": "disk-4",
		"auto_delete": true,
		"source":      "fake-source",
	}
	aDeviceName := map[string]interface{}{
		"device_name": "disk-1",
		"auto_delete": true,
		"source":      "fake-source-2",
	}
	aNoMatch := map[string]interface{}{
		"device_name": "disk-2",
		"source":      "disk-source-doesn't-match",
	}

	cases := map[string]struct {
		ConfigDisks    []interface{}
		ApiDisks       []map[string]interface{}
		ExpectedResult []map[string]interface{}
	}{
		"all disks represented": {
			ApiDisks: []map[string]interface{}{
				aBoot, aScratchNvme, aSource, aScratchScsi, aFallThrough, aDeviceName,
			},
			ConfigDisks: []interface{}{
				cBoot, cFallThrough, cDeviceName, cScratchScsi, cSource, cScratchNvme,
			},
			ExpectedResult: []map[string]interface{}{
				aBoot, aFallThrough, aDeviceName, aScratchScsi, aSource, aScratchNvme,
			},
		},
		"one non-match": {
			ApiDisks: []map[string]interface{}{
				aBoot, aNoMatch, aScratchNvme, aScratchScsi, aFallThrough, aDeviceName,
			},
			ConfigDisks: []interface{}{
				cBoot, cFallThrough, cDeviceName, cScratchScsi, cSource, cScratchNvme,
			},
			ExpectedResult: []map[string]interface{}{
				aBoot, aFallThrough, aDeviceName, aScratchScsi, aScratchNvme, aNoMatch,
			},
		},
		"two fallthroughs": {
			ApiDisks: []map[string]interface{}{
				aBoot, aScratchNvme, aFallThrough, aSource, aScratchScsi, aFallThrough2, aDeviceName,
			},
			ConfigDisks: []interface{}{
				cBoot, cFallThrough, cDeviceName, cScratchScsi, cFallThrough, cSource, cScratchNvme,
			},
			ExpectedResult: []map[string]interface{}{
				aBoot, aFallThrough, aDeviceName, aScratchScsi, aFallThrough2, aSource, aScratchNvme,
			},
		},
	}

	for tn, tc := range cases {
		t.Run(tn, func(t *testing.T) {
			// Disks read using d.Get will always have values for all keys, so set those values
			for _, disk := range tc.ConfigDisks {
				d := disk.(map[string]interface{})
				for _, k := range []string{"auto_delete", "boot"} {
					if _, ok := d[k]; !ok {
						d[k] = false
					}
				}
				for _, k := range []string{"device_name", "disk_name", "interface", "mode", "source", "type"} {
					if _, ok := d[k]; !ok {
						d[k] = ""
					}
				}
			}

			// flattened disks always set auto_delete, boot, device_name, interface, mode, source, and type
			for _, d := range tc.ApiDisks {
				for _, k := range []string{"auto_delete", "boot"} {
					if _, ok := d[k]; !ok {
						d[k] = false
					}
				}

				for _, k := range []string{"device_name", "interface", "mode", "source"} {
					if _, ok := d[k]; !ok {
						d[k] = ""
					}
				}
				if _, ok := d["type"]; !ok {
					d["type"] = "PERSISTENT"
				}
			}

			result := reorderDisks(tc.ConfigDisks, tc.ApiDisks)
			if !reflect.DeepEqual(tc.ExpectedResult, result) {
				t.Errorf("reordering did not match\nExpected: %+v\nActual: %+v", tc.ExpectedResult, result)
			}
		})
	}
}

func TestComputeInstanceTemplate_scratchDiskSizeCustomizeDiff(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		Typee       string // misspelled on purpose, type is a special symbol
		DiskType    string
		DiskSize    int
		Interfacee  string
		ExpectError bool
	}{
		"scratch disk correct size 1": {
			Typee:       "SCRATCH",
			DiskType:    "local-ssd",
			DiskSize:    375,
			Interfacee:  "NVME",
			ExpectError: false,
		},
		"scratch disk correct size 2": {
			Typee:       "SCRATCH",
			DiskType:    "local-ssd",
			DiskSize:    3000,
			Interfacee:  "NVME",
			ExpectError: false,
		},
		"scratch disk incorrect size": {
			Typee:       "SCRATCH",
			DiskType:    "local-ssd",
			DiskSize:    300,
			Interfacee:  "NVME",
			ExpectError: true,
		},
		"scratch disk incorrect interface": {
			Typee:       "SCRATCH",
			DiskType:    "local-ssd",
			DiskSize:    3000,
			Interfacee:  "SCSI",
			ExpectError: true,
		},
		"non-scratch disk": {
			Typee:       "PERSISTENT",
			DiskType:    "",
			DiskSize:    300,
			Interfacee:  "NVME",
			ExpectError: false,
		},
	}

	for tn, tc := range cases {
		d := &tpgresource.ResourceDiffMock{
			After: map[string]interface{}{
				"disk.#":              1,
				"disk.0.type":         tc.Typee,
				"disk.0.disk_type":    tc.DiskType,
				"disk.0.disk_size_gb": tc.DiskSize,
				"disk.0.interface":    tc.Interfacee,
			},
		}
		err := resourceComputeInstanceTemplateScratchDiskCustomizeDiffFunc(d)
		if tc.ExpectError && err == nil {
			t.Errorf("%s failed, expected error but was none", tn)
		}
		if !tc.ExpectError && err != nil {
			t.Errorf("%s failed, found unexpected error: %s", tn, err)
		}
	}
}

func TestComputeInstanceTemplate_expandSourceInstanceParams(t *testing.T) {
	t.Parallel()

	r := ResourceComputeInstanceTemplate()
	impliedType := r.CoreConfigSchema().ImpliedType()
	rawConfig := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
		"id":              cty.StringVal("projects/my-project/global/instanceTemplates/test-template"),
		"source_instance": cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
		"source_instance_params": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"disk_configs": cty.ListVal([]cty.Value{
					cty.ObjectVal(map[string]cty.Value{
						"device_name":      cty.StringVal("boot-disk"),
						"auto_delete":      cty.False,
						"instantiate_from": cty.StringVal("CUSTOM_IMAGE"),
						"custom_image":     cty.StringVal("projects/debian-cloud/global/images/debian-12"),
					}),
					cty.ObjectVal(map[string]cty.Value{
						"device_name":      cty.StringVal("data-disk-1"),
						"auto_delete":      cty.True,
						"instantiate_from": cty.NullVal(cty.String),
						"custom_image":     cty.NullVal(cty.String),
					}),
					cty.ObjectVal(map[string]cty.Value{
						"device_name":      cty.StringVal("data-disk-2"),
						"auto_delete":      cty.NullVal(cty.Bool),
						"instantiate_from": cty.StringVal("DO_NOT_INCLUDE"),
						"custom_image":     cty.NullVal(cty.String),
					}),
				}),
			}),
		}),
	})

	state, err := r.ShimInstanceStateFromValue(rawConfig)
	if err != nil {
		t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
	}
	state.RawConfig = rawConfig
	d := r.Data(state)

	expanded := expandSourceInstanceParams(d)
	if expanded == nil {
		t.Fatalf("expected non-nil SourceInstanceParams")
	}
	b, err := json.Marshal(expanded)
	if err != nil {
		t.Fatalf("failed to marshal SourceInstanceParams: %v", err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("failed to unmarshal SourceInstanceParams: %v", err)
	}
	diskConfigs, ok := got["diskConfigs"].([]interface{})
	if !ok || len(diskConfigs) != 3 {
		t.Fatalf("expected 3 diskConfigs, got: %#v", got)
	}
	dc0 := diskConfigs[0].(map[string]interface{})
	if val, present := dc0["autoDelete"]; !present || val != false {
		t.Errorf("expected diskConfigs[0].autoDelete=false (present via ForceSendFields), got: %#v", dc0)
	}
	if dc0["deviceName"] != "boot-disk" || dc0["instantiateFrom"] != "CUSTOM_IMAGE" || dc0["customImage"] != "projects/debian-cloud/global/images/debian-12" {
		t.Errorf("unexpected diskConfigs[0]: %#v", dc0)
	}
	dc1 := diskConfigs[1].(map[string]interface{})
	if dc1["autoDelete"] != true {
		t.Errorf("expected diskConfigs[1].autoDelete=true, got: %#v", dc1)
	}
	dc2 := diskConfigs[2].(map[string]interface{})
	if _, present := dc2["autoDelete"]; present {
		t.Errorf("expected diskConfigs[2].autoDelete to be omitted when unset, got: %#v", dc2)
	}
	if dc2["instantiateFrom"] != "DO_NOT_INCLUDE" {
		t.Errorf("unexpected diskConfigs[2]: %#v", dc2)
	}

	// Empty source_instance_params (no disk_configs) should return nil so it is omitted.
	emptyConfig := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
		"id":              cty.StringVal("projects/my-project/global/instanceTemplates/test-template"),
		"source_instance": cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
		"source_instance_params": cty.ListVal([]cty.Value{
			cty.ObjectVal(map[string]cty.Value{
				"disk_configs": cty.ListValEmpty(impliedType.AttributeType("source_instance_params").ElementType().AttributeType("disk_configs").ElementType()),
			}),
		}),
	})
	emptyState, err := r.ShimInstanceStateFromValue(emptyConfig)
	if err != nil {
		t.Fatalf("ShimInstanceStateFromValue (empty) failed: %v", err)
	}
	emptyState.RawConfig = emptyConfig
	if gotEmpty := expandSourceInstanceParams(r.Data(emptyState)); gotEmpty != nil {
		t.Errorf("expected nil for empty source_instance_params, got: %#v", gotEmpty)
	}
}

func makeInstanceTemplateCtyVal(impliedType cty.Type, overrides map[string]cty.Value) cty.Value {
	attrs := make(map[string]cty.Value, len(impliedType.AttributeTypes()))
	for k, ty := range impliedType.AttributeTypes() {
		attrs[k] = cty.NullVal(ty)
	}
	for k, v := range overrides {
		attrs[k] = v
	}
	return cty.ObjectVal(attrs)
}

func TestComputeInstanceTemplate_sourceInstanceLabelsCustomizeDiff(t *testing.T) {
	t.Parallel()

	res := ResourceComputeInstanceTemplate()
	schemaBlock := res.CoreConfigSchema()
	impliedType := schemaBlock.ImpliedType()

	providerConfig := &transport_tpg.Config{
		Project:                      "my-project",
		AddTerraformAttributionLabel: true,
		TerraformAttributionLabelAdditionStrategy: transport_tpg.ProactiveAttributionStrategy,
		DefaultLabels: map[string]string{
			"default_key": "default_val",
		},
	}

	assertNoTerraformLabels := func(t *testing.T, diff *terraform.InstanceDiff) {
		t.Helper()
		for k, attrDiff := range diff.Attributes {
			if strings.HasPrefix(k, "terraform_labels.") && k != "terraform_labels.%" {
				t.Errorf("expected no terraform_labels entries when source_instance is set, got %s = %#v", k, attrDiff)
			}
		}
		if attrDiff := diff.Attributes["terraform_labels.%"]; attrDiff != nil && attrDiff.New != "0" && attrDiff.New != "" {
			t.Errorf("expected terraform_labels.%% to be 0 or empty, got %#v", attrDiff)
		}
	}

	t.Run("create with known source_instance skips default and attribution labels and computes effective_labels", func(t *testing.T) {
		t.Parallel()

		priorStateVal := cty.NullVal(impliedType)
		proposedVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"id":              cty.UnknownVal(cty.String),
			"name":            cty.StringVal("test-template"),
			"source_instance": cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = proposedVal
		priorState.RawConfig = proposedVal

		cfg := terraform.NewResourceConfigShimmed(proposedVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		assertNoTerraformLabels(t, diff)
		if got := diff.Attributes["effective_labels.%"]; got == nil || !got.NewComputed {
			t.Errorf("expected effective_labels.%% to be NewComputed=true, got %#v", got)
		}
	})

	t.Run("create with unknown source_instance skips default and attribution labels and computes effective_labels", func(t *testing.T) {
		t.Parallel()

		priorStateVal := cty.NullVal(impliedType)
		proposedVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"id":              cty.UnknownVal(cty.String),
			"name":            cty.StringVal("test-template"),
			"source_instance": cty.UnknownVal(cty.String),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = proposedVal
		priorState.RawConfig = proposedVal

		cfg := terraform.NewResourceConfigShimmed(proposedVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		assertNoTerraformLabels(t, diff)
		if got := diff.Attributes["effective_labels.%"]; got == nil || !got.NewComputed {
			t.Errorf("expected effective_labels.%% to be NewComputed=true, got %#v", got)
		}
	})

	t.Run("refresh with unchanged source_instance has no label diff", func(t *testing.T) {
		t.Parallel()

		existingAttrs := map[string]cty.Value{
			"id":               cty.StringVal("projects/my-project/global/instanceTemplates/test-template"),
			"name":             cty.StringVal("test-template"),
			"project":          cty.StringVal("my-project"),
			"description":      cty.StringVal("initial"),
			"source_instance":  cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
			"terraform_labels": cty.MapValEmpty(cty.String),
			"effective_labels": cty.MapVal(map[string]cty.Value{
				"env": cty.StringVal("prod"),
			}),
		}
		priorStateVal := makeInstanceTemplateCtyVal(impliedType, existingAttrs)
		configVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"name":            cty.StringVal("test-template"),
			"project":         cty.StringVal("my-project"),
			"description":     cty.StringVal("initial"),
			"source_instance": cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = priorStateVal
		priorState.RawConfig = configVal

		cfg := terraform.NewResourceConfigShimmed(configVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		assertNoTerraformLabels(t, diff)
		for k, attrDiff := range diff.Attributes {
			if strings.HasPrefix(k, "effective_labels.") {
				t.Errorf("expected no effective_labels diff on unchanged refresh, got %s = %#v", k, attrDiff)
			}
		}
	})

	t.Run("ForceNew replacement via description marks effective_labels computed and keeps terraform_labels empty", func(t *testing.T) {
		t.Parallel()

		priorStateVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"id":               cty.StringVal("projects/my-project/global/instanceTemplates/test-template"),
			"name":             cty.StringVal("test-template"),
			"project":          cty.StringVal("my-project"),
			"description":      cty.StringVal("initial"),
			"source_instance":  cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
			"terraform_labels": cty.MapValEmpty(cty.String),
			"effective_labels": cty.MapVal(map[string]cty.Value{
				"env": cty.StringVal("prod"),
			}),
		})
		configVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"name":            cty.StringVal("test-template"),
			"project":         cty.StringVal("my-project"),
			"description":     cty.StringVal("updated"),
			"source_instance": cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = configVal
		priorState.RawConfig = configVal

		cfg := terraform.NewResourceConfigShimmed(configVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		assertNoTerraformLabels(t, diff)
		if got := diff.Attributes["effective_labels.%"]; got == nil || !got.NewComputed {
			t.Errorf("expected effective_labels.%% to be NewComputed=true on ForceNew description change, got %#v", got)
		}
	})

	t.Run("create without source_instance applies default and attribution labels normally", func(t *testing.T) {
		t.Parallel()

		priorStateVal := cty.NullVal(impliedType)
		proposedVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"id":           cty.UnknownVal(cty.String),
			"name":         cty.StringVal("test-template"),
			"machine_type": cty.StringVal("e2-medium"),
			"labels": cty.MapVal(map[string]cty.Value{
				"user_key": cty.StringVal("user_val"),
			}),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = proposedVal
		priorState.RawConfig = proposedVal

		cfg := terraform.NewResourceConfigShimmed(proposedVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		for _, key := range []string{"user_key", "default_key", transport_tpg.AttributionKey} {
			if got := diff.Attributes["terraform_labels."+key]; got == nil || got.New == "" {
				t.Errorf("expected terraform_labels.%s to be populated, got %#v", key, got)
			}
			if got := diff.Attributes["effective_labels."+key]; got == nil || got.New == "" {
				t.Errorf("expected effective_labels.%s to be populated, got %#v", key, got)
			}
		}
	})

	cleanPriorAttrs := func(overrides map[string]cty.Value) cty.Value {
		attrs := map[string]cty.Value{
			"id":               cty.StringVal("projects/my-project/global/instanceTemplates/test-template"),
			"name":             cty.StringVal("test-template"),
			"project":          cty.StringVal("my-project"),
			"region":           cty.StringVal("us-central1"),
			"description":      cty.StringVal("initial"),
			"can_ip_forward":   cty.False,
			"machine_type":     cty.StringVal("e2-medium"),
			"source_instance":  cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
			"terraform_labels": cty.MapValEmpty(cty.String),
			"effective_labels": cty.MapValEmpty(cty.String),
		}
		for _, listField := range []string{"confidential_instance_config", "disk", "network_interface", "scheduling", "shielded_instance_config"} {
			attrs[listField] = cty.ListValEmpty(impliedType.AttributeType(listField).ElementType())
		}
		for k, v := range overrides {
			attrs[k] = v
		}
		return makeInstanceTemplateCtyVal(impliedType, attrs)
	}

	t.Run("equivalent relative and full source_instance URLs do not diff effective_labels or require replacement", func(t *testing.T) {
		t.Parallel()

		priorStateVal := cleanPriorAttrs(nil)
		configVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"name":            cty.StringVal("test-template"),
			"project":         cty.StringVal("my-project"),
			"description":     cty.StringVal("initial"),
			"source_instance": cty.StringVal("https://www.googleapis.com/compute/v1/projects/my-project/zones/us-central1-a/instances/my-vm"),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = configVal
		priorState.RawConfig = configVal

		cfg := terraform.NewResourceConfigShimmed(configVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		assertNoTerraformLabels(t, diff)
		for k, attrDiff := range diff.Attributes {
			if strings.HasPrefix(k, "effective_labels.") {
				t.Errorf("expected no effective_labels diff for equivalent source_instance URL, got %s = %#v", k, attrDiff)
			}
		}
		if diff.RequiresNew() {
			t.Errorf("expected RequiresNew()=false for equivalent source_instance URL, got diff: %#v", diff.Attributes)
		}
	})

	t.Run("equivalent relative and full custom_image URLs do not diff effective_labels or require replacement", func(t *testing.T) {
		t.Parallel()

		makeParams := func(img string) cty.Value {
			return cty.ListVal([]cty.Value{
				cty.ObjectVal(map[string]cty.Value{
					"disk_configs": cty.ListVal([]cty.Value{
						cty.ObjectVal(map[string]cty.Value{
							"device_name":      cty.StringVal("boot-disk"),
							"auto_delete":      cty.False,
							"instantiate_from": cty.StringVal("CUSTOM_IMAGE"),
							"custom_image":     cty.StringVal(img),
						}),
					}),
				}),
			})
		}

		priorStateVal := cleanPriorAttrs(map[string]cty.Value{
			"source_instance_params": makeParams("projects/debian-cloud/global/images/debian-12"),
		})
		configVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"name":                   cty.StringVal("test-template"),
			"project":                cty.StringVal("my-project"),
			"description":            cty.StringVal("initial"),
			"source_instance":        cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
			"source_instance_params": makeParams("https://www.googleapis.com/compute/v1/projects/debian-cloud/global/images/debian-12"),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = configVal
		priorState.RawConfig = configVal

		cfg := terraform.NewResourceConfigShimmed(configVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		assertNoTerraformLabels(t, diff)
		for k, attrDiff := range diff.Attributes {
			if strings.HasPrefix(k, "effective_labels.") {
				t.Errorf("expected no effective_labels diff for equivalent custom_image URL, got %s = %#v", k, attrDiff)
			}
		}
		if diff.RequiresNew() {
			t.Errorf("expected RequiresNew()=false for equivalent custom_image URL, got diff: %#v", diff.Attributes)
		}
	})

	t.Run("existing resource transitioning source_instance from empty to unknown marks effective_labels computed", func(t *testing.T) {
		t.Parallel()

		priorStateVal := cleanPriorAttrs(map[string]cty.Value{
			"source_instance": cty.StringVal(""),
			"effective_labels": cty.MapVal(map[string]cty.Value{
				"env": cty.StringVal("prod"),
			}),
		})
		configVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"name":            cty.StringVal("test-template"),
			"project":         cty.StringVal("my-project"),
			"description":     cty.StringVal("initial"),
			"source_instance": cty.UnknownVal(cty.String),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = configVal
		priorState.RawConfig = configVal

		cfg := terraform.NewResourceConfigShimmed(configVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		assertNoTerraformLabels(t, diff)
		if got := diff.Attributes["effective_labels.%"]; got == nil || !got.NewComputed {
			t.Errorf("expected effective_labels.%% to be NewComputed=true when source_instance transitions from empty to unknown, got %#v", got)
		}
	})

	t.Run("existing resource transitioning description from empty to unknown marks effective_labels computed", func(t *testing.T) {
		t.Parallel()

		priorStateVal := cleanPriorAttrs(map[string]cty.Value{
			"description": cty.StringVal(""),
			"effective_labels": cty.MapVal(map[string]cty.Value{
				"env": cty.StringVal("prod"),
			}),
		})
		configVal := makeInstanceTemplateCtyVal(impliedType, map[string]cty.Value{
			"name":            cty.StringVal("test-template"),
			"project":         cty.StringVal("my-project"),
			"description":     cty.UnknownVal(cty.String),
			"source_instance": cty.StringVal("projects/my-project/zones/us-central1-a/instances/my-vm"),
		})

		priorState, err := res.ShimInstanceStateFromValue(priorStateVal)
		if err != nil {
			t.Fatalf("ShimInstanceStateFromValue failed: %v", err)
		}
		priorState.RawState = priorStateVal
		priorState.RawPlan = configVal
		priorState.RawConfig = configVal

		cfg := terraform.NewResourceConfigShimmed(configVal, schemaBlock)
		diff, err := res.SimpleDiff(context.Background(), priorState, cfg, providerConfig)
		if err != nil {
			t.Fatalf("SimpleDiff failed: %v", err)
		}

		assertNoTerraformLabels(t, diff)
		if got := diff.Attributes["effective_labels.%"]; got == nil || !got.NewComputed {
			t.Errorf("expected effective_labels.%% to be NewComputed=true when description transitions from empty to unknown, got %#v", got)
		}
	})
}
