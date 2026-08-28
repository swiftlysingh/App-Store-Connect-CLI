package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/hostpolicy"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/manifest"
)

func TestBuildCatalogLocksAllCommandsAndFlags(t *testing.T) {
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return data
	}
	data, err := buildCatalog(
		read(defaultManifestPath),
		read(defaultPolicyPath),
		read(defaultOverlayPath),
	)
	if err != nil {
		t.Fatalf("buildCatalog() error = %v", err)
	}
	var catalog catalogFile
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatalf("decode generated catalog: %v", err)
	}
	if len(catalog.Commands) != 1844 || catalog.Counts.Commands != 1844 || catalog.Counts.Flags != 8963 || catalog.Counts.ReviewedCommands != 56 || catalog.Counts.PendingCommands != 1788 || catalog.Counts.ReviewedFlags != 2751 || catalog.Counts.PendingFlags != 6212 {
		t.Fatalf("catalog counts = %+v commands=%d", catalog.Counts, len(catalog.Commands))
	}
	flags := 0
	for _, command := range catalog.Commands {
		flags += len(command.Flags)
	}
	if flags != 8963 {
		t.Fatalf("generated flag count = %d, want 8963", flags)
	}
}

func TestBuildCatalogProjectsHostInputBehavior(t *testing.T) {
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return data
	}
	data, err := buildCatalog(read(defaultManifestPath), read(defaultPolicyPath), read(defaultOverlayPath))
	if err != nil {
		t.Fatalf("buildCatalog() error = %v", err)
	}
	var catalog catalogFile
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatalf("decode generated catalog: %v", err)
	}
	assertCatalogFlagBehavior(t, catalog, "apps.list", "output", "output")
	assertCatalogFlagBehavior(t, catalog, "migrate.metadata.pull", "output", "compatibility_only")
}

func TestCompressCatalogIsDeterministic(t *testing.T) {
	first, err := compressCatalog([]byte(`{"schema_version":1}`))
	if err != nil {
		t.Fatalf("first compression: %v", err)
	}
	second, err := compressCatalog([]byte(`{"schema_version":1}`))
	if err != nil {
		t.Fatalf("second compression: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("compression output is not deterministic")
	}
	reader, err := gzip.NewReader(bytes.NewReader(first))
	if err != nil {
		t.Fatalf("open compressed catalog: %v", err)
	}
	decompressed, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read compressed catalog: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("close compressed catalog: %v", err)
	}
	if string(decompressed) != `{"schema_version":1}` {
		t.Fatalf("decompressed = %q", decompressed)
	}
}

func TestCatalogGeneratorCoversEverySourceField(t *testing.T) {
	assertJSONFieldCoverage(t, reflect.TypeOf(manifest.Inventory{}), map[string]string{
		"schema_version": "validated before projection",
		"source":         "source lock is validated and projected into the envelope",
		"commands":       "projected into the catalog command records",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(manifest.SourceLock{}), map[string]string{
		"release":            "projected or checked against the release lock",
		"upstream_commit":    "projected or checked against the release lock",
		"upstream_go":        "checked by the source lock validation",
		"linux_amd64_sha256": "checked by the source lock validation",
		"linux_arm64_sha256": "checked by the source lock validation",
		"tag_signed":         "checked by the source lock validation",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(manifest.Command{}), map[string]string{
		"id":                "renamed to operation_id",
		"path":              "projected into the source record",
		"cli_path":          "projected into the source record",
		"aliases":           "projected into the source record",
		"alias_kind":        "projected into the source record",
		"executable":        "projected into the source record",
		"executable_parent": "projected into the source record",
		"lifecycle":         "projected into the source record",
		"visible":           "projected into the source record",
		"short_help":        "renamed to short_summary",
		"long_help":         "intentionally omitted from the compact catalog",
		"usage":             "projected into the source record",
		"replacement":       "projected into the source record",
		"flags":             "expanded into catalog flag records",
		"policy":            "intentionally omitted; hosted policy is authoritative",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(manifest.Flag{}), map[string]string{
		"name":          "projected into the source record",
		"aliases":       "projected into the source record",
		"usage":         "projected into the source record",
		"default":       "projected into the source record and hosted policy",
		"semantic_type": "projected into the source record and hosted policy",
		"takes_value":   "projected into the source record",
		"visible":       "projected into the source record",
		"deprecated":    "projected into the source record",
		"required":      "projected into hosted policy",
		"enum":          "projected into hosted policy",
		"repeatable":    "projected into hosted policy",
		"sensitive":     "projected into hosted policy",
		"behavior":      "projected into the source record and hosted policy",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(manifest.Policy{}), map[string]string{
		"status":                 "intentionally omitted; hosted policy is authoritative",
		"credential_type":        "intentionally omitted; hosted policy is authoritative",
		"required_permission":    "intentionally omitted; hosted policy is authoritative",
		"risk_labels":            "intentionally omitted; hosted policy is authoritative",
		"executor":               "intentionally omitted; hosted policy is authoritative",
		"file_artifact_behavior": "intentionally omitted; hosted policy is authoritative",
		"dry_run_supported":      "intentionally omitted; hosted policy is authoritative",
		"confirmation_required":  "intentionally omitted; hosted policy is authoritative",
		"idempotency_behavior":   "intentionally omitted; hosted policy is authoritative",
		"timeout_limit":          "intentionally omitted; hosted policy is authoritative",
		"output_limit":           "intentionally omitted; hosted policy is authoritative",
		"redaction_policy":       "intentionally omitted; hosted policy is authoritative",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(hostpolicy.Document{}), map[string]string{
		"schema_version":  "validated before projection",
		"source":          "validated against the inventory source lock",
		"manifest_sha256": "checked against the locked manifest digest",
		"commands":        "projected into hosted command policy",
		"flags":           "projected into hosted flag policy",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(hostpolicy.SourceLock{}), map[string]string{
		"release":            "checked by policy validation",
		"upstream_commit":    "checked by policy validation",
		"upstream_go":        "checked by policy validation",
		"linux_amd64_sha256": "checked by policy validation",
		"linux_arm64_sha256": "checked by policy validation",
		"tag_signed":         "checked by policy validation",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(hostpolicy.CommandPolicy{}), map[string]string{
		"id":                     "used for exact command lookup",
		"family":                 "projected into hosted policy",
		"cli_path":               "validated and represented by the source record",
		"executable":             "validated and represented by the source record",
		"executable_parent":      "validated and represented by the source record",
		"lifecycle":              "validated and represented by the source record",
		"replacement":            "validated and represented by the source record",
		"classification_status":  "projected into hosted policy status",
		"category":               "projected into hosted policy",
		"aliases":                "projected into hosted policy",
		"alias_of":               "projected into hosted policy",
		"credential_type":        "projected into hosted policy",
		"required_permission":    "projected into hosted policy",
		"risk_labels":            "projected into hosted policy",
		"executor":               "projected into hosted policy",
		"file_artifact_behavior": "projected into hosted policy",
		"dry_run_supported":      "projected into hosted policy",
		"confirmation_required":  "projected into hosted policy",
		"idempotency_behavior":   "projected into hosted policy",
		"timeout_limit":          "projected into hosted policy",
		"output_limit":           "projected into hosted policy",
		"redaction_policy":       "projected into hosted policy",
		"unavailable_reason":     "projected into hosted policy",
		"evidence":               "projected into hosted policy",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(hostpolicy.FlagPolicy{}), map[string]string{
		"command_id":            "used for exact flag lookup",
		"name":                  "used for exact flag lookup",
		"classification_status": "projected into hosted policy status",
		"type":                  "projected into hosted policy",
		"type_source":           "projected into hosted policy",
		"default":               "projected into hosted policy",
		"required":              "projected into hosted policy",
		"enum":                  "projected into hosted policy",
		"repeatable":            "projected into hosted policy",
		"sensitive":             "projected into hosted policy",
		"behavior":              "projected into hosted policy",
		"aliases":               "projected into hosted policy",
		"alias_of":              "projected into hosted policy",
		"evidence":              "projected into hosted policy",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(hostpolicy.Alias{}), map[string]string{
		"id":        "projected into hosted alias records",
		"target_id": "projected into hosted alias records",
		"kind":      "projected into hosted alias records",
		"evidence":  "projected into hosted alias records",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(hostpolicy.ReviewOverlay{}), map[string]string{
		"schema_version":  "validated before projection",
		"source":          "validated against the inventory source lock",
		"manifest_sha256": "checked against the locked manifest digest",
		"commands":        "validated as reviewed policy input",
		"flags":           "validated as reviewed policy input",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(hostpolicy.CommandReview{}), map[string]string{
		"id":                     "validated as an exact command review",
		"classification_status":  "validated as reviewed policy input",
		"category":               "validated as reviewed policy input",
		"credential_type":        "validated as reviewed policy input",
		"required_permission":    "validated as reviewed policy input",
		"risk_labels":            "validated as reviewed policy input",
		"executor":               "validated as reviewed policy input",
		"file_artifact_behavior": "validated as reviewed policy input",
		"dry_run_supported":      "validated as reviewed policy input",
		"confirmation_required":  "validated as reviewed policy input",
		"idempotency_behavior":   "validated as reviewed policy input",
		"timeout_limit":          "validated as reviewed policy input",
		"output_limit":           "validated as reviewed policy input",
		"redaction_policy":       "validated as reviewed policy input",
		"unavailable_reason":     "validated as reviewed policy input",
		"evidence":               "validated as reviewed policy input",
	})
	assertJSONFieldCoverage(t, reflect.TypeOf(hostpolicy.FlagReview{}), map[string]string{
		"command_id":            "validated as an exact flag review",
		"name":                  "validated as an exact flag review",
		"classification_status": "validated as reviewed policy input",
		"type":                  "validated as reviewed policy input",
		"type_source":           "validated as reviewed policy input",
		"required":              "validated as reviewed policy input",
		"enum":                  "validated as reviewed policy input",
		"repeatable":            "validated as reviewed policy input",
		"sensitive":             "validated as reviewed policy input",
		"evidence":              "validated as reviewed policy input",
	})
}

func assertJSONFieldCoverage(t *testing.T, source reflect.Type, decisions map[string]string) {
	t.Helper()
	actual := jsonFieldSet(source)
	for field := range actual {
		decision, ok := decisions[field]
		if !ok || strings.TrimSpace(decision) == "" {
			t.Errorf("%s.%s is not mapped or explicitly omitted", source.Name(), field)
		}
	}
	for field := range decisions {
		if _, ok := actual[field]; !ok {
			t.Errorf("coverage decision names unknown field %s.%s", source.Name(), field)
		}
	}
}

func jsonFieldSet(source reflect.Type) map[string]struct{} {
	if source.Kind() == reflect.Pointer {
		source = source.Elem()
	}
	fields := make(map[string]struct{}, source.NumField())
	for index := 0; index < source.NumField(); index++ {
		field := source.Field(index)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" {
			name = field.Name
		}
		if name != "-" {
			fields[name] = struct{}{}
		}
	}
	return fields
}

func assertCatalogFlagBehavior(t *testing.T, catalog catalogFile, operationID, name, want string) {
	t.Helper()
	for _, command := range catalog.Commands {
		if command.OperationID != operationID {
			continue
		}
		for _, commandFlag := range command.Flags {
			if commandFlag.Name != name {
				continue
			}
			if commandFlag.Behavior == nil || *commandFlag.Behavior != want || commandFlag.Policy.Behavior == nil || *commandFlag.Policy.Behavior != want {
				t.Fatalf("%s --%s behavior source=%v policy=%v, want %q", operationID, name, commandFlag.Behavior, commandFlag.Policy.Behavior, want)
			}
			return
		}
	}
	t.Fatalf("catalog does not contain %s --%s", operationID, name)
}
