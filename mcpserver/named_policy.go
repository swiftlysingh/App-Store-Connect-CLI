package mcpserver

import (
	"fmt"
	"slices"
)

type namedToolPolicyExpectation struct {
	operationID string
	riskLabels  []string
	outputLimit string
}

var namedToolPolicyExpectations = []namedToolPolicyExpectation{
	{operationID: appsListOperation, riskLabels: []string{"R0", "credential_app_scope_filter", "read_only"}, outputLimit: "200_items_and_8MiB_provider_response"},
	{operationID: appsViewOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "1_item_and_8MiB_provider_response"},
	{operationID: buildsBuildBetaDetailViewOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "1_item_and_8MiB_provider_response"},
	{operationID: buildsInfoOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "1_item_and_8MiB_provider_response"},
	{operationID: buildsListOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "200_items_and_8MiB_provider_response"},
	{operationID: buildsUploadsListOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "200_items_and_8MiB_provider_response"},
	{operationID: buildsUploadsViewOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "1_item_and_8MiB_provider_response"},
	{operationID: testFlightGroupsListOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "200_items_and_8MiB_provider_response"},
	{operationID: testFlightGroupsViewOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "1_item_and_8MiB_provider_response"},
	{operationID: versionsListOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "200_items_and_8MiB_provider_response"},
	{operationID: versionsViewOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "1_item_and_8MiB_provider_response"},
	{operationID: versionLocalizationsListOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "200_items_and_8MiB_provider_response"},
	{operationID: testFlightPreReleaseBuildsListOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "200_items_and_8MiB_provider_response"},
	{operationID: testFlightPreReleaseListOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "200_items_and_8MiB_provider_response"},
	{operationID: testFlightPreReleaseViewOperation, riskLabels: []string{"R0", "app_scoped", "read_only"}, outputLimit: "1_item_and_8MiB_provider_response"},
}

// validateNamedToolPolicies is the final fail-closed bridge between the
// reviewed command catalog and the small typed tool registry. It deliberately
// does not review or authorize any raw CLI flag.
func (catalog *catalogIndex) validateNamedToolPolicies() error {
	if catalog == nil {
		return fmt.Errorf("named tool policy catalog is required")
	}
	for _, expected := range namedToolPolicyExpectations {
		index, ok := catalog.byID[expected.operationID]
		if !ok || index < 0 || index >= len(catalog.envelope.Commands) {
			return fmt.Errorf("named tool operation %q is absent from the locked catalog", expected.operationID)
		}
		command := catalog.envelope.Commands[index]
		policy := command.Policy
		if command.OperationID != expected.operationID || !command.Executable || command.ExecutableParent || command.Lifecycle != "stable" || command.AliasKind != nil ||
			policy.Status != "reviewed" || !catalogStringEquals(policy.Category, "render_api") || !catalogStringEquals(policy.CredentialType, "asc_api") ||
			!catalogStringEquals(policy.RequiredPermission, "asc:mcp:read") || !slices.Equal(policy.RiskLabels, expected.riskLabels) ||
			!catalogStringEquals(policy.Executor, "render_api") || !catalogStringEquals(policy.FileArtifactBehavior, "none") ||
			!catalogBoolEquals(policy.DryRunSupported, false) || !catalogBoolEquals(policy.ConfirmationRequired, false) ||
			!catalogStringEquals(policy.IdempotencyBehavior, "safe_repeat") || !catalogStringEquals(policy.TimeoutLimit, "2m") ||
			!catalogStringEquals(policy.OutputLimit, expected.outputLimit) || !catalogStringEquals(policy.RedactionPolicy, "safe_structured_projection_without_provider_links") ||
			policy.UnavailableReason != nil {
			return fmt.Errorf("named tool operation %q lacks its exact reviewed R0 policy", expected.operationID)
		}
	}
	return nil
}

func catalogStringEquals(value *string, expected string) bool {
	return value != nil && *value == expected
}

func catalogBoolEquals(value *bool, expected bool) bool {
	return value != nil && *value == expected
}
