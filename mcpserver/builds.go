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
	maxBuildsResponseItems = maxAppsResponseItems
	maxBuildTextLength     = maxFilterLength
)

// ListBuildsInput is the strict input for asc_builds_list.
type ListBuildsInput struct {
	AppID            string   `json:"app_id"`
	BuildNumber      string   `json:"build_number,omitempty"`
	ProcessingStates []string `json:"processing_states,omitempty"`
	Sort             string   `json:"sort,omitempty"`
	ExcludeExpired   bool     `json:"exclude_expired,omitempty"`
	Limit            int      `json:"limit,omitempty"`
	Cursor           string   `json:"cursor,omitempty"`
}

// Build is the bounded public representation of an ASC build. BuildNumber is
// the provider's version attribute, which is CFBundleVersion for a build.
type Build struct {
	ID                      string `json:"id"`
	BuildNumber             string `json:"build_number"`
	UploadedDate            string `json:"uploaded_date,omitempty"`
	ExpirationDate          string `json:"expiration_date,omitempty"`
	ProcessingState         string `json:"processing_state,omitempty"`
	Expired                 *bool  `json:"expired,omitempty"`
	BuildAudienceType       string `json:"build_audience_type,omitempty"`
	UsesNonExemptEncryption *bool  `json:"uses_non_exempt_encryption,omitempty"`
}

// ListBuildsOutput is the safe output for asc_builds_list.
type ListBuildsOutput struct {
	Builds []Build `json:"builds"`
	Cursor string  `json:"cursor,omitempty"`
}

func (s *server) listBuilds(ctx context.Context, _ *mcp.CallToolRequest, input ListBuildsInput) (*mcp.CallToolResult, ListBuildsOutput, error) {
	var operationInput operations.ListBuildsInput
	var output ListBuildsOutput
	var principal Principal
	appID, appIDErr := operations.ValidateBuildAppID(input.AppID)
	if appIDErr != nil {
		appID = ""
	}
	executionErr := s.executeBuilds(ctx, buildsListDescriptor, appID, func(authenticated Principal) *safeError {
		principal = authenticated
		if err := validateListBuildsMCPInput(input); err != nil {
			return newSafeError(codeInvalidInput)
		}
		validatedAppID, err := operations.ValidateBuildAppID(input.AppID)
		if err != nil {
			return newSafeError(codeInvalidInput)
		}
		nextURL := ""
		if input.Cursor != "" {
			var cursorErr error
			nextURL, cursorErr = s.cursors.openBound(principal, buildsListOperation, validatedAppID, input.Cursor)
			if cursorErr != nil || operations.ValidateBuildsNextURL(nextURL, validatedAppID) != nil {
				return newSafeError(codeInvalidInput)
			}
		}
		operationInput = operations.ListBuildsInput{
			AppID:            validatedAppID,
			BuildNumber:      strings.TrimSpace(input.BuildNumber),
			ProcessingStates: trimmedValues(input.ProcessingStates),
			Sort:             strings.TrimSpace(input.Sort),
			ExcludeExpired:   input.ExcludeExpired,
			Limit:            input.Limit,
			NextURL:          nextURL,
		}
		return nil
	}, func(ctx context.Context, client operations.BuildsClient, _ AppScope) *safeError {
		tracked := &trackedBuildsClient{BuildsClient: client}
		response, err := operations.ListBuilds(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil || len(response.Data) > maxBuildsResponseItems {
			return newSafeError(codeProviderFailed)
		}
		builds, ok := publicBuilds(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ListBuildsOutput{Builds: builds}
		if response.Links.Next != "" {
			if err := operations.ValidateBuildsNextURL(response.Links.Next, operationInput.AppID); err != nil {
				return newSafeError(codeProviderFailed)
			}
			cursor, err := s.cursors.sealBound(principal, buildsListOperation, operationInput.AppID, response.Links.Next)
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		return nil
	})
	if executionErr != nil {
		return nil, ListBuildsOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func validateListBuildsMCPInput(input ListBuildsInput) error {
	if _, err := operations.ValidateBuildAppID(input.AppID); err != nil {
		return fmt.Errorf("app_id is invalid")
	}
	if input.Limit < 0 || input.Limit > maxBuildsResponseItems {
		return fmt.Errorf("limit is invalid")
	}
	if input.Cursor != "" && (input.BuildNumber != "" || len(input.ProcessingStates) > 0 || input.Sort != "" || input.ExcludeExpired || input.Limit != 0) {
		return fmt.Errorf("cursor cannot be combined with filters")
	}
	if input.Cursor != "" && len(input.Cursor) > maxCursorLength {
		return fmt.Errorf("cursor is invalid")
	}
	if value := strings.TrimSpace(input.BuildNumber); value != "" && !operations.IsSafeBuildText(value) {
		return fmt.Errorf("build_number is invalid")
	}
	if len(input.ProcessingStates) > maxFilterValues || !allAllowed(input.ProcessingStates, operations.BuildProcessingStateValues()) {
		return fmt.Errorf("processing_states is invalid")
	}
	for _, state := range input.ProcessingStates {
		state = strings.TrimSpace(state)
		if state == "" || len(state) > maxBuildTextLength {
			return fmt.Errorf("processing_states is invalid")
		}
	}
	if sort := strings.TrimSpace(input.Sort); sort != "" && !slices.Contains(operations.BuildSortValues(), sort) {
		return fmt.Errorf("sort is invalid")
	}
	return nil
}

func publicBuilds(resources []asc.Resource[asc.BuildAttributes]) ([]Build, bool) {
	builds := make([]Build, len(resources))
	for index, resource := range resources {
		build, ok := publicBuild(resource)
		if !ok {
			return nil, false
		}
		builds[index] = build
	}
	return builds, true
}

func publicBuild(resource asc.Resource[asc.BuildAttributes]) (Build, bool) {
	if resource.Type != asc.ResourceTypeBuilds {
		return Build{}, false
	}
	id, err := asc.ValidateStableIdentifier(resource.ID)
	if err != nil {
		return Build{}, false
	}
	attributes := resource.Attributes
	for _, value := range []string{
		attributes.Version,
		attributes.UploadedDate,
		attributes.ExpirationDate,
		attributes.ProcessingState,
		string(attributes.BuildAudienceType),
	} {
		if !operations.IsSafeBuildText(value) {
			return Build{}, false
		}
	}
	build := Build{
		ID:                id,
		BuildNumber:       attributes.Version,
		UploadedDate:      attributes.UploadedDate,
		ExpirationDate:    attributes.ExpirationDate,
		ProcessingState:   attributes.ProcessingState,
		BuildAudienceType: string(attributes.BuildAudienceType),
	}
	if expired, present := attributes.ExpiredValue(); present {
		build.Expired = &expired
	}
	if attributes.UsesNonExemptEncryption != nil {
		value := *attributes.UsesNonExemptEncryption
		build.UsesNonExemptEncryption = &value
	}
	return build, true
}

func newListBuildsSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListBuildsInput](nil)
	if err != nil {
		return nil, fmt.Errorf("list builds schema: %w", err)
	}
	appID := schema.Properties["app_id"]
	if appID == nil {
		return nil, fmt.Errorf("list builds schema is missing app_id")
	}
	appID.MinLength = jsonschema.Ptr(1)
	appID.MaxLength = jsonschema.Ptr(maxAppIDLength)
	buildNumber := schema.Properties["build_number"]
	if buildNumber == nil {
		return nil, fmt.Errorf("list builds schema is missing build_number")
	}
	buildNumber.MinLength = jsonschema.Ptr(1)
	buildNumber.MaxLength = jsonschema.Ptr(maxBuildTextLength)
	states := schema.Properties["processing_states"]
	if states == nil || states.Items == nil {
		return nil, fmt.Errorf("list builds schema is missing processing_states")
	}
	states.MaxItems = jsonschema.Ptr(maxFilterValues)
	states.Items.MinLength = jsonschema.Ptr(1)
	states.Items.MaxLength = jsonschema.Ptr(maxBuildTextLength)
	states.Items.Enum = stringsAsAny(operations.BuildProcessingStateValues())
	sort := schema.Properties["sort"]
	if sort == nil {
		return nil, fmt.Errorf("list builds schema is missing sort")
	}
	sort.Enum = stringsAsAny(operations.BuildSortValues())
	sort.MaxLength = jsonschema.Ptr(18)
	limit := schema.Properties["limit"]
	if limit == nil {
		return nil, fmt.Errorf("list builds schema is missing limit")
	}
	limit.Minimum = jsonschema.Ptr(1.0)
	limit.Maximum = jsonschema.Ptr(float64(maxBuildsResponseItems))
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list builds schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	return schema, nil
}

func newListBuildsOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListBuildsOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("list builds output schema: %w", err)
	}
	builds := schema.Properties["builds"]
	if builds == nil || builds.Items == nil {
		return nil, fmt.Errorf("list builds output schema is missing builds")
	}
	builds.MaxItems = jsonschema.Ptr(maxBuildsResponseItems)
	if err := setBuildSchemaBounds(builds.Items, "list builds output schema"); err != nil {
		return nil, err
	}
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list builds output schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	return schema, nil
}

func setBuildSchemaBounds(build *jsonschema.Schema, schemaName string) error {
	if build == nil {
		return fmt.Errorf("%s is missing build", schemaName)
	}
	item := build
	for _, field := range []string{"build_number", "uploaded_date", "expiration_date", "processing_state", "build_audience_type"} {
		property := item.Properties[field]
		if property == nil {
			return fmt.Errorf("%s is missing %s", schemaName, field)
		}
		property.MaxLength = jsonschema.Ptr(maxBuildTextLength)
	}
	id := item.Properties["id"]
	if id == nil {
		return fmt.Errorf("%s is missing id", schemaName)
	}
	id.MinLength = jsonschema.Ptr(1)
	id.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	return nil
}

type trackedBuildsClient struct {
	operations.BuildsClient
	called bool
}

func (c *trackedBuildsClient) GetBuilds(ctx context.Context, appID string, options ...asc.BuildsOption) (*asc.BuildsResponse, error) {
	c.called = true
	return c.BuildsClient.GetBuilds(ctx, appID, options...)
}
