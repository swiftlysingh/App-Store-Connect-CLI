package mcpserver

import (
	"context"
	"encoding/base64"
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
	maxBuildUploadsResponseItems = maxAppsResponseItems
	maxBuildUploadTextLength     = maxFilterLength
)

// ListBuildUploadsInput is the strict input for asc_builds_uploads_list.
type ListBuildUploadsInput struct {
	AppID                 string   `json:"app_id"`
	CFBundleShortVersions []string `json:"cf_bundle_short_versions,omitempty"`
	CFBundleVersions      []string `json:"cf_bundle_versions,omitempty"`
	Platforms             []string `json:"platforms,omitempty"`
	States                []string `json:"states,omitempty"`
	Sort                  string   `json:"sort,omitempty"`
	Limit                 int      `json:"limit,omitempty"`
	Cursor                string   `json:"cursor,omitempty"`
}

// ViewBuildUploadInput is the strict input for asc_builds_uploads_view.
type ViewBuildUploadInput struct {
	AppID    string `json:"app_id"`
	UploadID string `json:"upload_id"`
}

// BuildUpload is the bounded public representation of an ASC build upload.
// It deliberately excludes provider links, relationships, files, and upload
// operations because those can carry sensitive transfer metadata.
type BuildUpload struct {
	ID                   string `json:"id"`
	CFBundleShortVersion string `json:"cf_bundle_short_version"`
	CFBundleVersion      string `json:"cf_bundle_version"`
	Platform             string `json:"platform"`
	State                string `json:"state,omitempty"`
	CreatedDate          string `json:"created_date,omitempty"`
	UploadedDate         string `json:"uploaded_date,omitempty"`
}

// ListBuildUploadsOutput is the safe output for asc_builds_uploads_list.
type ListBuildUploadsOutput struct {
	BuildUploads []BuildUpload `json:"build_uploads"`
	Cursor       string        `json:"cursor,omitempty"`
}

// ViewBuildUploadOutput is the safe output for asc_builds_uploads_view.
type ViewBuildUploadOutput struct {
	BuildUpload BuildUpload `json:"build_upload"`
}

func (s *server) listBuildUploads(ctx context.Context, _ *mcp.CallToolRequest, input ListBuildUploadsInput) (*mcp.CallToolResult, ListBuildUploadsOutput, error) {
	if err := validateListBuildUploadsMCPInput(input); err != nil {
		return nil, ListBuildUploadsOutput{}, newSafeError(codeInvalidInput)
	}
	initialInput, err := operations.ValidateListBuildUploadsInput(operations.ListBuildUploadsInput{
		AppID:                 input.AppID,
		CFBundleShortVersions: input.CFBundleShortVersions,
		CFBundleVersions:      input.CFBundleVersions,
		Platforms:             input.Platforms,
		States:                input.States,
		Sort:                  input.Sort,
		Limit:                 input.Limit,
	})
	if err != nil {
		return nil, ListBuildUploadsOutput{}, newSafeError(codeInvalidInput)
	}

	operationInput := initialInput
	var output ListBuildUploadsOutput
	var principal Principal
	executionErr := s.executeBuildUploads(ctx, buildsUploadsListDescriptor, operationInput.AppID, func(authenticated Principal) *safeError {
		principal = authenticated
		if input.Cursor == "" {
			return nil
		}
		nextURL, cursorErr := s.cursors.openBound(principal, buildsUploadsListOperation, operationInput.AppID, input.Cursor)
		if cursorErr != nil || operations.ValidateBuildUploadsNextURL(nextURL, operationInput.AppID) != nil {
			return newSafeError(codeInvalidInput)
		}
		operationInput.NextURL = nextURL
		if _, err := operations.ValidateListBuildUploadsInput(operationInput); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.BuildUploadsClient, _ AppScope) *safeError {
		tracked := &trackedBuildUploadsClient{BuildUploadsClient: client}
		response, err := operations.ListBuildUploads(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil || len(response.Data) > maxBuildUploadsResponseItems {
			return newSafeError(codeProviderFailed)
		}
		uploads, ok := publicBuildUploads(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ListBuildUploadsOutput{BuildUploads: uploads}
		if response.Links.Next != "" {
			if err := operations.ValidateBuildUploadsNextURL(response.Links.Next, operationInput.AppID); err != nil {
				return newSafeError(codeProviderFailed)
			}
			cursor, err := s.cursors.sealBound(principal, buildsUploadsListOperation, operationInput.AppID, response.Links.Next)
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		return nil
	})
	if executionErr != nil {
		return nil, ListBuildUploadsOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func (s *server) viewBuildUpload(ctx context.Context, _ *mcp.CallToolRequest, input ViewBuildUploadInput) (*mcp.CallToolResult, ViewBuildUploadOutput, error) {
	operationInput, err := operations.ValidateViewBuildUploadInput(operations.ViewBuildUploadInput{AppID: input.AppID, UploadID: input.UploadID})
	if err != nil {
		return nil, ViewBuildUploadOutput{}, newSafeError(codeInvalidInput)
	}

	var output ViewBuildUploadOutput
	executionErr := s.executeBuildUploads(ctx, buildsUploadsViewDescriptor, operationInput.AppID, func(Principal) *safeError {
		return nil
	}, func(ctx context.Context, client operations.BuildUploadsClient, _ AppScope) *safeError {
		tracked := &trackedBuildUploadsClient{BuildUploadsClient: client}
		response, err := operations.ViewBuildUpload(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil {
			return newSafeError(codeProviderFailed)
		}
		upload, ok := publicBuildUpload(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ViewBuildUploadOutput{BuildUpload: upload}
		return nil
	})
	if executionErr != nil {
		return nil, ViewBuildUploadOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func validateListBuildUploadsMCPInput(input ListBuildUploadsInput) error {
	if input.Cursor != "" {
		if input.Cursor != strings.TrimSpace(input.Cursor) || len(input.Cursor) > maxCursorLength {
			return fmt.Errorf("cursor is invalid")
		}
		if _, err := base64.RawURLEncoding.DecodeString(input.Cursor); err != nil {
			return fmt.Errorf("cursor is invalid")
		}
		if len(input.CFBundleShortVersions) > 0 || len(input.CFBundleVersions) > 0 || len(input.Platforms) > 0 || len(input.States) > 0 || input.Sort != "" || input.Limit != 0 {
			return fmt.Errorf("cursor cannot be combined with filters")
		}
	}
	_, err := operations.ValidateListBuildUploadsInput(operations.ListBuildUploadsInput{
		AppID:                 input.AppID,
		CFBundleShortVersions: input.CFBundleShortVersions,
		CFBundleVersions:      input.CFBundleVersions,
		Platforms:             input.Platforms,
		States:                input.States,
		Sort:                  input.Sort,
		Limit:                 input.Limit,
	})
	return err
}

func publicBuildUploads(resources []asc.Resource[asc.BuildUploadAttributes]) ([]BuildUpload, bool) {
	uploads := make([]BuildUpload, len(resources))
	for index, resource := range resources {
		upload, ok := publicBuildUpload(resource)
		if !ok {
			return nil, false
		}
		uploads[index] = upload
	}
	return uploads, true
}

func publicBuildUpload(resource asc.Resource[asc.BuildUploadAttributes]) (BuildUpload, bool) {
	if resource.Type != asc.ResourceTypeBuildUploads {
		return BuildUpload{}, false
	}
	id, err := asc.ValidateStableIdentifier(resource.ID)
	if err != nil {
		return BuildUpload{}, false
	}
	attributes := resource.Attributes
	platform := string(attributes.Platform)
	if !slices.Contains(operations.BuildUploadPlatformValues(), platform) {
		return BuildUpload{}, false
	}
	for _, value := range []string{attributes.CFBundleShortVersionString, attributes.CFBundleVersion} {
		if !operations.IsSafeBuildText(value) {
			return BuildUpload{}, false
		}
	}
	createdDate, ok := safeBuildUploadDate(attributes.CreatedDate)
	if !ok {
		return BuildUpload{}, false
	}
	uploadedDate, ok := safeBuildUploadDate(attributes.UploadedDate)
	if !ok {
		return BuildUpload{}, false
	}
	upload := BuildUpload{
		ID:                   id,
		CFBundleShortVersion: attributes.CFBundleShortVersionString,
		CFBundleVersion:      attributes.CFBundleVersion,
		Platform:             platform,
		CreatedDate:          createdDate,
		UploadedDate:         uploadedDate,
	}
	if attributes.State != nil && attributes.State.State != nil {
		state := *attributes.State.State
		if !slices.Contains(operations.BuildUploadStateValues(), state) {
			return BuildUpload{}, false
		}
		upload.State = state
	}
	return upload, true
}

func safeBuildUploadDate(value *string) (string, bool) {
	if value == nil {
		return "", true
	}
	if !operations.IsSafeBuildText(*value) {
		return "", false
	}
	if _, err := time.Parse(time.RFC3339Nano, *value); err != nil {
		return "", false
	}
	return *value, true
}

func newListBuildUploadsSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListBuildUploadsInput](nil)
	if err != nil {
		return nil, fmt.Errorf("list build uploads schema: %w", err)
	}
	appID := schema.Properties["app_id"]
	if appID == nil {
		return nil, fmt.Errorf("list build uploads schema is missing app_id")
	}
	appID.MinLength = jsonschema.Ptr(1)
	appID.MaxLength = jsonschema.Ptr(maxAppIDLength)
	for _, field := range []struct {
		name string
		enum []string
	}{
		{"cf_bundle_short_versions", nil},
		{"cf_bundle_versions", nil},
		{"platforms", operations.BuildUploadPlatformValues()},
		{"states", operations.BuildUploadStateValues()},
	} {
		property := schema.Properties[field.name]
		if property == nil || property.Items == nil {
			return nil, fmt.Errorf("list build uploads schema is missing %s", field.name)
		}
		property.MaxItems = jsonschema.Ptr(maxFilterValues)
		property.UniqueItems = true
		property.Items.MinLength = jsonschema.Ptr(1)
		property.Items.MaxLength = jsonschema.Ptr(maxBuildUploadTextLength)
		if len(field.enum) > 0 {
			property.Items.Enum = stringsAsAny(field.enum)
		}
	}
	sort := schema.Properties["sort"]
	if sort == nil {
		return nil, fmt.Errorf("list build uploads schema is missing sort")
	}
	sort.Enum = stringsAsAny(operations.BuildUploadSortValues())
	sort.MaxLength = jsonschema.Ptr(18)
	limit := schema.Properties["limit"]
	if limit == nil {
		return nil, fmt.Errorf("list build uploads schema is missing limit")
	}
	limit.Minimum = jsonschema.Ptr(1.0)
	limit.Maximum = jsonschema.Ptr(float64(maxBuildUploadsResponseItems))
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list build uploads schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	cursor.Pattern = "^[A-Za-z0-9_-]+$"
	return schema, nil
}

func newListBuildUploadsOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListBuildUploadsOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("list build uploads output schema: %w", err)
	}
	uploads := schema.Properties["build_uploads"]
	if uploads == nil || uploads.Items == nil {
		return nil, fmt.Errorf("list build uploads output schema is missing build_uploads")
	}
	uploads.MaxItems = jsonschema.Ptr(maxBuildUploadsResponseItems)
	if err := setBuildUploadSchemaBounds(uploads.Items, "list build uploads output schema"); err != nil {
		return nil, err
	}
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list build uploads output schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	cursor.Pattern = "^[A-Za-z0-9_-]+$"
	return schema, nil
}

func newViewBuildUploadSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewBuildUploadInput](nil)
	if err != nil {
		return nil, fmt.Errorf("view build upload schema: %w", err)
	}
	for _, field := range []string{"app_id", "upload_id"} {
		property := schema.Properties[field]
		if property == nil {
			return nil, fmt.Errorf("view build upload schema is missing %s", field)
		}
		property.MinLength = jsonschema.Ptr(1)
		property.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	}
	return schema, nil
}

func newViewBuildUploadOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewBuildUploadOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("view build upload output schema: %w", err)
	}
	upload := schema.Properties["build_upload"]
	if err := setBuildUploadSchemaBounds(upload, "view build upload output schema"); err != nil {
		return nil, err
	}
	return schema, nil
}

func setBuildUploadSchemaBounds(upload *jsonschema.Schema, schemaName string) error {
	if upload == nil {
		return fmt.Errorf("%s is missing build_upload", schemaName)
	}
	id := upload.Properties["id"]
	if id == nil {
		return fmt.Errorf("%s is missing id", schemaName)
	}
	id.MinLength = jsonschema.Ptr(1)
	id.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	for _, field := range []string{"cf_bundle_short_version", "cf_bundle_version", "created_date", "uploaded_date"} {
		property := upload.Properties[field]
		if property == nil {
			return fmt.Errorf("%s is missing %s", schemaName, field)
		}
		property.MaxLength = jsonschema.Ptr(maxBuildUploadTextLength)
	}
	for _, field := range []string{"created_date", "uploaded_date"} {
		upload.Properties[field].Format = "date-time"
	}
	platform := upload.Properties["platform"]
	if platform == nil {
		return fmt.Errorf("%s is missing platform", schemaName)
	}
	platform.Enum = stringsAsAny(operations.BuildUploadPlatformValues())
	state := upload.Properties["state"]
	if state == nil {
		return fmt.Errorf("%s is missing state", schemaName)
	}
	state.Enum = stringsAsAny(operations.BuildUploadStateValues())
	return nil
}

type trackedBuildUploadsClient struct {
	operations.BuildUploadsClient
	called bool
}

func (c *trackedBuildUploadsClient) GetBuildUploads(ctx context.Context, appID string, options ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
	c.called = true
	return c.BuildUploadsClient.GetBuildUploads(ctx, appID, options...)
}

func (c *trackedBuildUploadsClient) GetAppBuildUploadsRelationships(ctx context.Context, appID string, options ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
	c.called = true
	return c.BuildUploadsClient.GetAppBuildUploadsRelationships(ctx, appID, options...)
}

func (c *trackedBuildUploadsClient) GetBuildUpload(ctx context.Context, uploadID string) (*asc.BuildUploadResponse, error) {
	c.called = true
	return c.BuildUploadsClient.GetBuildUpload(ctx, uploadID)
}
