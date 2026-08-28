package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

const (
	maxVersionsResponseItems = maxAppsResponseItems
	maxVersionTextLength     = maxFilterLength
)

// ListVersionsInput is the strict input for asc_versions_list.
type ListVersionsInput struct {
	AppID          string   `json:"app_id"`
	Platforms      []string `json:"platforms,omitempty"`
	VersionStrings []string `json:"version_strings,omitempty"`
	States         []string `json:"states,omitempty"`
	Limit          int      `json:"limit,omitempty"`
	Cursor         string   `json:"cursor,omitempty"`
}

// ViewVersionInput is the strict input for asc_versions_view.
type ViewVersionInput struct {
	AppID     string `json:"app_id"`
	VersionID string `json:"version_id"`
}

// Version is the bounded public representation shared by the App Store
// version list and view tools.
type Version struct {
	ID                  string `json:"id"`
	VersionString       string `json:"version_string"`
	Platform            string `json:"platform"`
	AppStoreState       string `json:"app_store_state,omitempty"`
	AppVersionState     string `json:"app_version_state,omitempty"`
	State               string `json:"state"`
	Copyright           string `json:"copyright,omitempty"`
	CreatedDate         string `json:"created_date,omitempty"`
	ReleaseType         string `json:"release_type,omitempty"`
	EarliestReleaseDate string `json:"earliest_release_date,omitempty"`
}

// ListVersionsOutput is the safe output for asc_versions_list.
type ListVersionsOutput struct {
	Versions []Version `json:"versions"`
	Cursor   string    `json:"cursor,omitempty"`
}

// ViewVersionOutput is the safe output for asc_versions_view.
type ViewVersionOutput struct {
	Version Version `json:"version"`
}

func (s *server) listVersions(ctx context.Context, _ *mcp.CallToolRequest, input ListVersionsInput) (*mcp.CallToolResult, ListVersionsOutput, error) {
	if err := validateListVersionsMCPInput(input); err != nil {
		return nil, ListVersionsOutput{}, newSafeError(codeInvalidInput)
	}
	appID, err := operations.ValidateVersionAppID(input.AppID)
	if err != nil {
		return nil, ListVersionsOutput{}, newSafeError(codeInvalidInput)
	}

	var operationInput operations.ListVersionsInput
	var output ListVersionsOutput
	var principal Principal
	executionErr := s.executeVersions(ctx, versionsListDescriptor, appID, func(authenticated Principal) *safeError {
		principal = authenticated
		nextURL := ""
		if input.Cursor != "" {
			var cursorErr error
			nextURL, cursorErr = s.cursors.openBound(principal, versionsListOperation, appID, input.Cursor)
			if cursorErr != nil || operations.ValidateVersionsNextURL(nextURL, appID) != nil {
				return newSafeError(codeInvalidInput)
			}
		}
		operationInput = operations.ListVersionsInput{
			AppID:          appID,
			Platforms:      trimmedValues(input.Platforms),
			VersionStrings: trimmedValues(input.VersionStrings),
			States:         trimmedValues(input.States),
			Limit:          input.Limit,
			NextURL:        nextURL,
		}
		if _, err := operations.ValidateListVersionsInput(operationInput); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.VersionsClient, _ AppScope) *safeError {
		tracked := &trackedVersionsClient{VersionsClient: client}
		response, err := operations.ListVersions(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil || len(response.Data) > maxVersionsResponseItems {
			return newSafeError(codeProviderFailed)
		}
		versions, ok := publicVersions(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ListVersionsOutput{Versions: versions}
		if response.Links.Next != "" {
			if err := operations.ValidateVersionsNextURL(response.Links.Next, operationInput.AppID); err != nil {
				return newSafeError(codeProviderFailed)
			}
			cursor, err := s.cursors.sealBound(principal, versionsListOperation, operationInput.AppID, response.Links.Next)
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		return nil
	})
	if executionErr != nil {
		return nil, ListVersionsOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func (s *server) viewVersion(ctx context.Context, _ *mcp.CallToolRequest, input ViewVersionInput) (*mcp.CallToolResult, ViewVersionOutput, error) {
	appID, appErr := operations.ValidateVersionAppID(input.AppID)
	versionID, versionErr := operations.ValidateVersionID(input.VersionID)
	if appErr != nil || versionErr != nil {
		return nil, ViewVersionOutput{}, newSafeError(codeInvalidInput)
	}

	operationInput := operations.ViewVersionInput{AppID: appID, VersionID: versionID}
	var output ViewVersionOutput
	executionErr := s.executeVersions(ctx, versionsViewDescriptor, appID, func(Principal) *safeError {
		if _, err := operations.ValidateViewVersionInput(operationInput); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.VersionsClient, _ AppScope) *safeError {
		tracked := &trackedVersionsClient{VersionsClient: client}
		response, err := operations.ViewVersion(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil {
			return newSafeError(codeProviderFailed)
		}
		version, ok := publicVersion(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ViewVersionOutput{Version: version}
		return nil
	})
	if executionErr != nil {
		return nil, ViewVersionOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func validateListVersionsMCPInput(input ListVersionsInput) error {
	if input.Cursor != "" {
		if input.Cursor != strings.TrimSpace(input.Cursor) || len(input.Cursor) > maxCursorLength {
			return fmt.Errorf("cursor is invalid")
		}
		if len(input.Platforms) > 0 || len(input.VersionStrings) > 0 || len(input.States) > 0 || input.Limit != 0 {
			return fmt.Errorf("cursor cannot be combined with filters")
		}
	}
	_, err := operations.ValidateListVersionsInput(operations.ListVersionsInput{
		AppID:          input.AppID,
		Platforms:      input.Platforms,
		VersionStrings: input.VersionStrings,
		States:         input.States,
		Limit:          input.Limit,
	})
	return err
}

func publicVersions(resources []asc.Resource[asc.AppStoreVersionAttributes]) ([]Version, bool) {
	versions := make([]Version, len(resources))
	for index, resource := range resources {
		version, ok := publicVersion(resource)
		if !ok {
			return nil, false
		}
		versions[index] = version
	}
	return versions, true
}

func publicVersion(resource asc.Resource[asc.AppStoreVersionAttributes]) (Version, bool) {
	if resource.Type != asc.ResourceTypeAppStoreVersions {
		return Version{}, false
	}
	id, err := asc.ValidateStableIdentifier(resource.ID)
	if err != nil {
		return Version{}, false
	}
	attributes := resource.Attributes
	platform := string(attributes.Platform)
	if !slices.Contains(operations.VersionPlatformValues(), platform) {
		return Version{}, false
	}
	state := asc.ResolveAppStoreVersionState(attributes)
	for _, value := range []string{
		attributes.VersionString,
		attributes.AppStoreState,
		attributes.AppVersionState,
		state,
		attributes.Copyright,
		attributes.ReleaseType,
	} {
		if !operations.IsSafeVersionText(value) {
			return Version{}, false
		}
	}
	if !safeVersionDate(attributes.CreatedDate) || !safeVersionDate(attributes.EarliestReleaseDate) {
		return Version{}, false
	}
	return Version{
		ID:                  id,
		VersionString:       attributes.VersionString,
		Platform:            platform,
		AppStoreState:       attributes.AppStoreState,
		AppVersionState:     attributes.AppVersionState,
		State:               state,
		Copyright:           attributes.Copyright,
		CreatedDate:         attributes.CreatedDate,
		ReleaseType:         attributes.ReleaseType,
		EarliestReleaseDate: attributes.EarliestReleaseDate,
	}, true
}

func safeVersionDate(value string) bool {
	if value == "" {
		return true
	}
	if !operations.IsSafeVersionText(value) {
		return false
	}
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

func newListVersionsSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListVersionsInput](nil)
	if err != nil {
		return nil, fmt.Errorf("list versions schema: %w", err)
	}
	appID := schema.Properties["app_id"]
	if appID == nil {
		return nil, fmt.Errorf("list versions schema is missing app_id")
	}
	appID.MinLength = jsonschema.Ptr(1)
	appID.MaxLength = jsonschema.Ptr(maxAppIDLength)
	for _, field := range []struct {
		name string
		enum []string
	}{
		{"platforms", operations.VersionPlatformValues()},
		{"states", operations.VersionStateValues()},
	} {
		property := schema.Properties[field.name]
		if property == nil || property.Items == nil {
			return nil, fmt.Errorf("list versions schema is missing %s", field.name)
		}
		property.MaxItems = jsonschema.Ptr(maxFilterValues)
		property.Items.MinLength = jsonschema.Ptr(1)
		property.Items.MaxLength = jsonschema.Ptr(maxVersionTextLength)
		property.Items.Enum = stringsAsAny(field.enum)
	}
	versionStrings := schema.Properties["version_strings"]
	if versionStrings == nil || versionStrings.Items == nil {
		return nil, fmt.Errorf("list versions schema is missing version_strings")
	}
	versionStrings.MaxItems = jsonschema.Ptr(maxFilterValues)
	versionStrings.Items.MinLength = jsonschema.Ptr(1)
	versionStrings.Items.MaxLength = jsonschema.Ptr(maxVersionTextLength)
	limit := schema.Properties["limit"]
	if limit == nil {
		return nil, fmt.Errorf("list versions schema is missing limit")
	}
	limit.Minimum = jsonschema.Ptr(1.0)
	limit.Maximum = jsonschema.Ptr(float64(maxVersionsResponseItems))
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list versions schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	return schema, nil
}

func newListVersionsOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListVersionsOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("list versions output schema: %w", err)
	}
	versions := schema.Properties["versions"]
	if versions == nil || versions.Items == nil {
		return nil, fmt.Errorf("list versions output schema is missing versions")
	}
	versions.MaxItems = jsonschema.Ptr(maxVersionsResponseItems)
	if err := setVersionSchemaBounds(versions.Items, "list versions output schema"); err != nil {
		return nil, err
	}
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list versions output schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	return schema, nil
}

func newViewVersionSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewVersionInput](nil)
	if err != nil {
		return nil, fmt.Errorf("view version schema: %w", err)
	}
	for _, field := range []string{"app_id", "version_id"} {
		property := schema.Properties[field]
		if property == nil {
			return nil, fmt.Errorf("view version schema is missing %s", field)
		}
		property.MinLength = jsonschema.Ptr(1)
		property.MaxLength = jsonschema.Ptr(maxAppIDLength)
	}
	return schema, nil
}

func newViewVersionOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewVersionOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("view version output schema: %w", err)
	}
	version := schema.Properties["version"]
	if err := setVersionSchemaBounds(version, "view version output schema"); err != nil {
		return nil, err
	}
	return schema, nil
}

func setVersionSchemaBounds(version *jsonschema.Schema, schemaName string) error {
	if version == nil {
		return fmt.Errorf("%s is missing version", schemaName)
	}
	id := version.Properties["id"]
	if id == nil {
		return fmt.Errorf("%s is missing id", schemaName)
	}
	id.MinLength = jsonschema.Ptr(1)
	id.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	platform := version.Properties["platform"]
	if platform == nil {
		return fmt.Errorf("%s is missing platform", schemaName)
	}
	platform.Enum = stringsAsAny(operations.VersionPlatformValues())
	for _, field := range []string{"version_string", "app_store_state", "app_version_state", "state", "copyright", "created_date", "release_type", "earliest_release_date"} {
		property := version.Properties[field]
		if property == nil {
			return fmt.Errorf("%s is missing %s", schemaName, field)
		}
		property.MaxLength = jsonschema.Ptr(maxVersionTextLength)
	}
	return nil
}

type trackedVersionsClient struct {
	operations.VersionsClient
	called bool
}

func (c *trackedVersionsClient) GetAppStoreVersions(ctx context.Context, appID string, options ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
	c.called = true
	return c.VersionsClient.GetAppStoreVersions(ctx, appID, options...)
}

func (c *trackedVersionsClient) GetAppStoreVersion(ctx context.Context, versionID string, options ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
	c.called = true
	return c.VersionsClient.GetAppStoreVersion(ctx, versionID, options...)
}
