package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

const (
	maxPreReleaseResponseItems = maxAppsResponseItems
	maxPreReleaseTextLength    = maxFilterLength
)

// ListPreReleaseVersionsInput is the strict input for
// asc_testflight_prerelease_list.
type ListPreReleaseVersionsInput struct {
	AppID  string `json:"app_id"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// ViewPreReleaseVersionInput is the strict input for
// asc_testflight_prerelease_view.
type ViewPreReleaseVersionInput struct {
	AppID               string `json:"app_id"`
	PreReleaseVersionID string `json:"pre_release_version_id"`
}

// ListPreReleaseVersionBuildsInput is the strict input for
// asc_testflight_prerelease_builds_list.
type ListPreReleaseVersionBuildsInput struct {
	AppID               string `json:"app_id"`
	PreReleaseVersionID string `json:"pre_release_version_id"`
	Limit               int    `json:"limit,omitempty"`
	Cursor              string `json:"cursor,omitempty"`
}

// PreReleaseVersion is the bounded public representation shared by the
// TestFlight pre-release version list and view tools.
type PreReleaseVersion struct {
	ID       string `json:"id"`
	Version  string `json:"version"`
	Platform string `json:"platform"`
}

// ListPreReleaseVersionsOutput is the safe output for
// asc_testflight_prerelease_list.
type ListPreReleaseVersionsOutput struct {
	PreReleaseVersions []PreReleaseVersion `json:"pre_release_versions"`
	Cursor             string              `json:"cursor,omitempty"`
}

// ViewPreReleaseVersionOutput is the safe output for
// asc_testflight_prerelease_view.
type ViewPreReleaseVersionOutput struct {
	PreReleaseVersion PreReleaseVersion `json:"pre_release_version"`
}

// ListPreReleaseVersionBuildsOutput intentionally reuses the bounded build
// projection shared with asc_builds_list.
type ListPreReleaseVersionBuildsOutput = ListBuildsOutput

func (s *server) listTestFlightPreReleaseVersions(ctx context.Context, _ *mcp.CallToolRequest, input ListPreReleaseVersionsInput) (*mcp.CallToolResult, ListPreReleaseVersionsOutput, error) {
	if err := validateListPreReleaseVersionsMCPInput(input); err != nil {
		return nil, ListPreReleaseVersionsOutput{}, newSafeError(codeInvalidInput)
	}
	appID, err := operations.ValidatePreReleaseAppID(input.AppID)
	if err != nil {
		return nil, ListPreReleaseVersionsOutput{}, newSafeError(codeInvalidInput)
	}

	var operationInput operations.ListPreReleaseVersionsInput
	var output ListPreReleaseVersionsOutput
	var principal Principal
	executionErr := s.executePreRelease(ctx, testFlightPreReleaseListDescriptor, appID, func(authenticated Principal) *safeError {
		principal = authenticated
		nextURL := ""
		if input.Cursor != "" {
			var cursorErr error
			nextURL, cursorErr = s.cursors.openBound(principal, testFlightPreReleaseListOperation, appID, input.Cursor)
			if cursorErr != nil || operations.ValidatePreReleaseVersionsNextURL(nextURL, appID) != nil {
				return newSafeError(codeInvalidInput)
			}
		}
		operationInput = operations.ListPreReleaseVersionsInput{AppID: appID, Limit: input.Limit, NextURL: nextURL}
		if _, err := operations.ValidateListPreReleaseVersionsInput(operationInput); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.PreReleaseClient, _ AppScope) *safeError {
		tracked := &trackedPreReleaseClient{PreReleaseClient: client}
		response, err := operations.ListPreReleaseVersions(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil || len(response.Data) > maxPreReleaseResponseItems {
			return newSafeError(codeProviderFailed)
		}
		versions, ok := publicPreReleaseVersions(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ListPreReleaseVersionsOutput{PreReleaseVersions: versions}
		if response.Links.Next != "" {
			if err := operations.ValidatePreReleaseVersionsNextURL(response.Links.Next, operationInput.AppID); err != nil {
				return newSafeError(codeProviderFailed)
			}
			cursor, err := s.cursors.sealBound(principal, testFlightPreReleaseListOperation, operationInput.AppID, response.Links.Next)
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		return nil
	})
	if executionErr != nil {
		return nil, ListPreReleaseVersionsOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func (s *server) viewTestFlightPreReleaseVersion(ctx context.Context, _ *mcp.CallToolRequest, input ViewPreReleaseVersionInput) (*mcp.CallToolResult, ViewPreReleaseVersionOutput, error) {
	appID, appErr := operations.ValidatePreReleaseAppID(input.AppID)
	versionID, versionErr := operations.ValidatePreReleaseVersionID(input.PreReleaseVersionID)
	if appErr != nil || versionErr != nil {
		return nil, ViewPreReleaseVersionOutput{}, newSafeError(codeInvalidInput)
	}

	operationInput := operations.ViewPreReleaseVersionInput{AppID: appID, PreReleaseVersionID: versionID}
	var output ViewPreReleaseVersionOutput
	executionErr := s.executePreRelease(ctx, testFlightPreReleaseViewDescriptor, appID, func(Principal) *safeError {
		if _, err := operations.ValidateViewPreReleaseVersionInput(operationInput); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.PreReleaseClient, _ AppScope) *safeError {
		tracked := &trackedPreReleaseClient{PreReleaseClient: client}
		response, err := operations.ViewPreReleaseVersion(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil {
			return newSafeError(codeProviderFailed)
		}
		version, ok := publicPreReleaseVersion(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ViewPreReleaseVersionOutput{PreReleaseVersion: version}
		return nil
	})
	if executionErr != nil {
		return nil, ViewPreReleaseVersionOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func (s *server) listTestFlightPreReleaseVersionBuilds(ctx context.Context, _ *mcp.CallToolRequest, input ListPreReleaseVersionBuildsInput) (*mcp.CallToolResult, ListPreReleaseVersionBuildsOutput, error) {
	if err := validateListPreReleaseVersionBuildsMCPInput(input); err != nil {
		return nil, ListPreReleaseVersionBuildsOutput{}, newSafeError(codeInvalidInput)
	}
	appID, appErr := operations.ValidatePreReleaseAppID(input.AppID)
	versionID, versionErr := operations.ValidatePreReleaseVersionID(input.PreReleaseVersionID)
	if appErr != nil || versionErr != nil {
		return nil, ListPreReleaseVersionBuildsOutput{}, newSafeError(codeInvalidInput)
	}
	binding := preReleaseVersionBuildsCursorBinding(appID, versionID)

	var operationInput operations.ListPreReleaseVersionBuildsInput
	var output ListPreReleaseVersionBuildsOutput
	var principal Principal
	executionErr := s.executePreRelease(ctx, testFlightPreReleaseBuildsListDescriptor, appID, func(authenticated Principal) *safeError {
		principal = authenticated
		nextURL := ""
		if input.Cursor != "" {
			var cursorErr error
			nextURL, cursorErr = s.cursors.openBound(principal, testFlightPreReleaseBuildsListOperation, binding, input.Cursor)
			if cursorErr != nil || operations.ValidatePreReleaseVersionBuildsNextURL(nextURL, versionID) != nil {
				return newSafeError(codeInvalidInput)
			}
		}
		operationInput = operations.ListPreReleaseVersionBuildsInput{AppID: appID, PreReleaseVersionID: versionID, Limit: input.Limit, NextURL: nextURL}
		if _, err := operations.ValidateListPreReleaseVersionBuildsInput(operationInput); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.PreReleaseClient, _ AppScope) *safeError {
		tracked := &trackedPreReleaseClient{PreReleaseClient: client}
		response, err := operations.ListPreReleaseVersionBuilds(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil || len(response.Data) > maxPreReleaseResponseItems {
			return newSafeError(codeProviderFailed)
		}
		builds, ok := publicBuilds(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ListPreReleaseVersionBuildsOutput{Builds: builds}
		if response.Links.Next != "" {
			if err := operations.ValidatePreReleaseVersionBuildsNextURL(response.Links.Next, operationInput.PreReleaseVersionID); err != nil {
				return newSafeError(codeProviderFailed)
			}
			cursor, err := s.cursors.sealBound(principal, testFlightPreReleaseBuildsListOperation, binding, response.Links.Next)
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		return nil
	})
	if executionErr != nil {
		return nil, ListPreReleaseVersionBuildsOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func validateListPreReleaseVersionsMCPInput(input ListPreReleaseVersionsInput) error {
	if input.Cursor != "" && (input.Cursor != strings.TrimSpace(input.Cursor) || len(input.Cursor) > maxCursorLength || input.Limit != 0) {
		return fmt.Errorf("cursor is invalid")
	}
	_, err := operations.ValidateListPreReleaseVersionsInput(operations.ListPreReleaseVersionsInput{AppID: input.AppID, Limit: input.Limit})
	return err
}

func validateListPreReleaseVersionBuildsMCPInput(input ListPreReleaseVersionBuildsInput) error {
	if input.Cursor != "" && (input.Cursor != strings.TrimSpace(input.Cursor) || len(input.Cursor) > maxCursorLength || input.Limit != 0) {
		return fmt.Errorf("cursor is invalid")
	}
	_, err := operations.ValidateListPreReleaseVersionBuildsInput(operations.ListPreReleaseVersionBuildsInput{
		AppID:               input.AppID,
		PreReleaseVersionID: input.PreReleaseVersionID,
		Limit:               input.Limit,
	})
	return err
}

func publicPreReleaseVersions(resources []asc.PreReleaseVersion) ([]PreReleaseVersion, bool) {
	versions := make([]PreReleaseVersion, len(resources))
	for index, resource := range resources {
		version, ok := publicPreReleaseVersion(resource)
		if !ok {
			return nil, false
		}
		versions[index] = version
	}
	return versions, true
}

func publicPreReleaseVersion(resource asc.PreReleaseVersion) (PreReleaseVersion, bool) {
	if resource.Type != asc.ResourceTypePreReleaseVersions {
		return PreReleaseVersion{}, false
	}
	id, err := asc.ValidateStableIdentifier(resource.ID)
	if err != nil {
		return PreReleaseVersion{}, false
	}
	platform := string(resource.Attributes.Platform)
	if !slices.Contains(operations.VersionPlatformValues(), platform) || !operations.IsSafeVersionText(resource.Attributes.Version) {
		return PreReleaseVersion{}, false
	}
	return PreReleaseVersion{ID: id, Version: resource.Attributes.Version, Platform: platform}, true
}

func preReleaseVersionBuildsCursorBinding(appID, versionID string) string {
	return appID + ":" + versionID
}

func newListPreReleaseVersionsSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListPreReleaseVersionsInput](nil)
	if err != nil {
		return nil, fmt.Errorf("list pre-release versions schema: %w", err)
	}
	if err := setPreReleaseAppIDSchemaBounds(schema, "list pre-release versions schema"); err != nil {
		return nil, err
	}
	if err := setPreReleaseListSchemaBounds(schema, "list pre-release versions schema"); err != nil {
		return nil, err
	}
	return schema, nil
}

func newListPreReleaseVersionsOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListPreReleaseVersionsOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("list pre-release versions output schema: %w", err)
	}
	versions := schema.Properties["pre_release_versions"]
	if versions == nil || versions.Items == nil {
		return nil, fmt.Errorf("list pre-release versions output schema is missing pre_release_versions")
	}
	versions.MaxItems = jsonschema.Ptr(maxPreReleaseResponseItems)
	if err := setPreReleaseVersionSchemaBounds(versions.Items, "list pre-release versions output schema"); err != nil {
		return nil, err
	}
	if err := setPreReleaseCursorSchemaBounds(schema, "list pre-release versions output schema"); err != nil {
		return nil, err
	}
	return schema, nil
}

func newViewPreReleaseVersionSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewPreReleaseVersionInput](nil)
	if err != nil {
		return nil, fmt.Errorf("view pre-release version schema: %w", err)
	}
	if err := setPreReleaseAppIDSchemaBounds(schema, "view pre-release version schema"); err != nil {
		return nil, err
	}
	versionID := schema.Properties["pre_release_version_id"]
	if versionID == nil {
		return nil, fmt.Errorf("view pre-release version schema is missing pre_release_version_id")
	}
	versionID.MinLength = jsonschema.Ptr(1)
	versionID.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	return schema, nil
}

func newViewPreReleaseVersionOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewPreReleaseVersionOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("view pre-release version output schema: %w", err)
	}
	if err := setPreReleaseVersionSchemaBounds(schema.Properties["pre_release_version"], "view pre-release version output schema"); err != nil {
		return nil, err
	}
	return schema, nil
}

func newListPreReleaseVersionBuildsSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListPreReleaseVersionBuildsInput](nil)
	if err != nil {
		return nil, fmt.Errorf("list pre-release version builds schema: %w", err)
	}
	if err := setPreReleaseAppIDSchemaBounds(schema, "list pre-release version builds schema"); err != nil {
		return nil, err
	}
	versionID := schema.Properties["pre_release_version_id"]
	if versionID == nil {
		return nil, fmt.Errorf("list pre-release version builds schema is missing pre_release_version_id")
	}
	versionID.MinLength = jsonschema.Ptr(1)
	versionID.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	if err := setPreReleaseListSchemaBounds(schema, "list pre-release version builds schema"); err != nil {
		return nil, err
	}
	return schema, nil
}

func setPreReleaseAppIDSchemaBounds(schema *jsonschema.Schema, schemaName string) error {
	appID := schema.Properties["app_id"]
	if appID == nil {
		return fmt.Errorf("%s is missing app_id", schemaName)
	}
	appID.MinLength = jsonschema.Ptr(1)
	appID.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	return nil
}

func setPreReleaseListSchemaBounds(schema *jsonschema.Schema, schemaName string) error {
	limit := schema.Properties["limit"]
	if limit == nil {
		return fmt.Errorf("%s is missing limit", schemaName)
	}
	limit.Minimum = jsonschema.Ptr(1.0)
	limit.Maximum = jsonschema.Ptr(float64(maxPreReleaseResponseItems))
	return setPreReleaseCursorSchemaBounds(schema, schemaName)
}

func setPreReleaseCursorSchemaBounds(schema *jsonschema.Schema, schemaName string) error {
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return fmt.Errorf("%s is missing cursor", schemaName)
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	return nil
}

func setPreReleaseVersionSchemaBounds(version *jsonschema.Schema, schemaName string) error {
	if version == nil {
		return fmt.Errorf("%s is missing pre-release version", schemaName)
	}
	id := version.Properties["id"]
	if id == nil {
		return fmt.Errorf("%s is missing id", schemaName)
	}
	id.MinLength = jsonschema.Ptr(1)
	id.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	versionText := version.Properties["version"]
	if versionText == nil {
		return fmt.Errorf("%s is missing version", schemaName)
	}
	versionText.MaxLength = jsonschema.Ptr(maxPreReleaseTextLength)
	platform := version.Properties["platform"]
	if platform == nil {
		return fmt.Errorf("%s is missing platform", schemaName)
	}
	platform.Enum = stringsAsAny(operations.VersionPlatformValues())
	return nil
}

type trackedPreReleaseClient struct {
	operations.PreReleaseClient
	called bool
}

func (c *trackedPreReleaseClient) GetAppPreReleaseVersions(ctx context.Context, appID string, options ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error) {
	c.called = true
	return c.PreReleaseClient.GetAppPreReleaseVersions(ctx, appID, options...)
}

func (c *trackedPreReleaseClient) GetPreReleaseVersion(ctx context.Context, versionID string) (*asc.PreReleaseVersionResponse, error) {
	c.called = true
	return c.PreReleaseClient.GetPreReleaseVersion(ctx, versionID)
}

func (c *trackedPreReleaseClient) GetPreReleaseVersionApp(ctx context.Context, versionID string) (*asc.AppResponse, error) {
	c.called = true
	return c.PreReleaseClient.GetPreReleaseVersionApp(ctx, versionID)
}

func (c *trackedPreReleaseClient) GetPreReleaseVersionBuilds(ctx context.Context, versionID string, options ...asc.PreReleaseVersionBuildsOption) (*asc.BuildsResponse, error) {
	c.called = true
	return c.PreReleaseClient.GetPreReleaseVersionBuilds(ctx, versionID, options...)
}
