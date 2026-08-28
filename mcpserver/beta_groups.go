package mcpserver

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

const (
	maxBetaGroupsResponseItems = maxAppsResponseItems
	maxBetaGroupTextLength     = maxFilterLength
)

// ListBetaGroupsInput is the strict input for asc_testflight_groups_list.
type ListBetaGroupsInput struct {
	AppID  string `json:"app_id"`
	Limit  int    `json:"limit,omitempty"`
	Cursor string `json:"cursor,omitempty"`
}

// ViewBetaGroupInput is the strict input for asc_testflight_groups_view.
type ViewBetaGroupInput struct {
	AppID   string `json:"app_id"`
	GroupID string `json:"group_id"`
}

// BetaGroup is the bounded public representation shared by TestFlight beta
// group list and view. It deliberately omits public links, testers, and all
// provider relationships.
type BetaGroup struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	CreatedDate          string `json:"created_date,omitempty"`
	IsInternalGroup      bool   `json:"is_internal_group"`
	HasAccessToAllBuilds bool   `json:"has_access_to_all_builds"`
	FeedbackEnabled      bool   `json:"feedback_enabled"`
}

// ListBetaGroupsOutput is the safe output for asc_testflight_groups_list.
type ListBetaGroupsOutput struct {
	Groups []BetaGroup `json:"groups"`
	Cursor string      `json:"cursor,omitempty"`
}

// ViewBetaGroupOutput is the safe output for asc_testflight_groups_view.
type ViewBetaGroupOutput struct {
	Group BetaGroup `json:"group"`
}

func (s *server) listTestFlightBetaGroups(ctx context.Context, _ *mcp.CallToolRequest, input ListBetaGroupsInput) (*mcp.CallToolResult, ListBetaGroupsOutput, error) {
	if err := validateListBetaGroupsMCPInput(input); err != nil {
		return nil, ListBetaGroupsOutput{}, newSafeError(codeInvalidInput)
	}
	appID, err := operations.ValidateBetaGroupAppID(input.AppID)
	if err != nil {
		return nil, ListBetaGroupsOutput{}, newSafeError(codeInvalidInput)
	}

	var operationInput operations.ListBetaGroupsInput
	var output ListBetaGroupsOutput
	var principal Principal
	executionErr := s.executeBetaGroups(ctx, testFlightGroupsListDescriptor, appID, func(authenticated Principal) *safeError {
		principal = authenticated
		nextURL := ""
		if input.Cursor != "" {
			var cursorErr error
			nextURL, cursorErr = s.cursors.openBound(principal, testFlightGroupsListOperation, appID, input.Cursor)
			if cursorErr != nil || operations.ValidateBetaGroupsNextURL(nextURL, appID) != nil {
				return newSafeError(codeInvalidInput)
			}
		}
		operationInput = operations.ListBetaGroupsInput{AppID: appID, Limit: input.Limit, NextURL: nextURL}
		if _, err := operations.ValidateListBetaGroupsInput(operationInput); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.BetaGroupsClient, _ AppScope) *safeError {
		tracked := &trackedBetaGroupsClient{BetaGroupsClient: client}
		response, err := operations.ListBetaGroups(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil || len(response.Data) > maxBetaGroupsResponseItems {
			return newSafeError(codeProviderFailed)
		}
		groups, ok := publicBetaGroups(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ListBetaGroupsOutput{Groups: groups}
		if response.Links.Next != "" {
			if err := operations.ValidateBetaGroupsNextURL(response.Links.Next, operationInput.AppID); err != nil {
				return newSafeError(codeProviderFailed)
			}
			cursor, err := s.cursors.sealBound(principal, testFlightGroupsListOperation, operationInput.AppID, response.Links.Next)
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		return nil
	})
	if executionErr != nil {
		return nil, ListBetaGroupsOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func (s *server) viewTestFlightBetaGroup(ctx context.Context, _ *mcp.CallToolRequest, input ViewBetaGroupInput) (*mcp.CallToolResult, ViewBetaGroupOutput, error) {
	operationInput, err := operations.ValidateViewBetaGroupInput(operations.ViewBetaGroupInput{AppID: input.AppID, GroupID: input.GroupID})
	if err != nil {
		return nil, ViewBetaGroupOutput{}, newSafeError(codeInvalidInput)
	}

	var output ViewBetaGroupOutput
	executionErr := s.executeBetaGroups(ctx, testFlightGroupsViewDescriptor, operationInput.AppID, func(Principal) *safeError {
		return nil
	}, func(ctx context.Context, client operations.BetaGroupsClient, _ AppScope) *safeError {
		tracked := &trackedBetaGroupsClient{BetaGroupsClient: client}
		response, err := operations.ViewBetaGroup(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil {
			return newSafeError(codeProviderFailed)
		}
		group, ok := publicBetaGroup(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ViewBetaGroupOutput{Group: group}
		return nil
	})
	if executionErr != nil {
		return nil, ViewBetaGroupOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func validateListBetaGroupsMCPInput(input ListBetaGroupsInput) error {
	if input.Cursor != "" {
		if input.Cursor != strings.TrimSpace(input.Cursor) || len(input.Cursor) > maxCursorLength {
			return fmt.Errorf("cursor is invalid")
		}
		if _, err := base64.RawURLEncoding.DecodeString(input.Cursor); err != nil {
			return fmt.Errorf("cursor is invalid")
		}
		if input.Limit != 0 {
			return fmt.Errorf("cursor cannot be combined with limit")
		}
	}
	_, err := operations.ValidateListBetaGroupsInput(operations.ListBetaGroupsInput{AppID: input.AppID, Limit: input.Limit})
	return err
}

func publicBetaGroups(resources []asc.Resource[asc.BetaGroupAttributes]) ([]BetaGroup, bool) {
	groups := make([]BetaGroup, len(resources))
	for index, resource := range resources {
		group, ok := publicBetaGroup(resource)
		if !ok {
			return nil, false
		}
		groups[index] = group
	}
	return groups, true
}

func publicBetaGroup(resource asc.Resource[asc.BetaGroupAttributes]) (BetaGroup, bool) {
	if resource.Type != asc.ResourceTypeBetaGroups {
		return BetaGroup{}, false
	}
	id, err := asc.ValidateStableIdentifier(resource.ID)
	if err != nil {
		return BetaGroup{}, false
	}
	attributes := resource.Attributes
	if strings.TrimSpace(attributes.Name) == "" || !operations.IsSafeVersionText(attributes.Name) || !safeBetaGroupDate(attributes.CreatedDate) {
		return BetaGroup{}, false
	}
	return BetaGroup{
		ID:                   id,
		Name:                 attributes.Name,
		CreatedDate:          attributes.CreatedDate,
		IsInternalGroup:      attributes.IsInternalGroup,
		HasAccessToAllBuilds: attributes.HasAccessToAllBuilds,
		FeedbackEnabled:      attributes.FeedbackEnabled,
	}, true
}

func safeBetaGroupDate(value string) bool {
	if value == "" {
		return true
	}
	if !operations.IsSafeVersionText(value) {
		return false
	}
	_, err := time.Parse(time.RFC3339, value)
	return err == nil
}

func newListBetaGroupsSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListBetaGroupsInput](nil)
	if err != nil {
		return nil, fmt.Errorf("list beta groups schema: %w", err)
	}
	if err := setBetaGroupAppIDSchemaBounds(schema, "list beta groups schema"); err != nil {
		return nil, err
	}
	limit := schema.Properties["limit"]
	if limit == nil {
		return nil, fmt.Errorf("list beta groups schema is missing limit")
	}
	limit.Minimum = jsonschema.Ptr(1.0)
	limit.Maximum = jsonschema.Ptr(float64(maxBetaGroupsResponseItems))
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list beta groups schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	cursor.Pattern = "^[A-Za-z0-9_-]+$"
	return schema, nil
}

func newListBetaGroupsOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListBetaGroupsOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("list beta groups output schema: %w", err)
	}
	groups := schema.Properties["groups"]
	if groups == nil || groups.Items == nil {
		return nil, fmt.Errorf("list beta groups output schema is missing groups")
	}
	groups.MaxItems = jsonschema.Ptr(maxBetaGroupsResponseItems)
	if err := setBetaGroupSchemaBounds(groups.Items, "list beta groups output schema"); err != nil {
		return nil, err
	}
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list beta groups output schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	cursor.Pattern = "^[A-Za-z0-9_-]+$"
	return schema, nil
}

func newViewBetaGroupSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewBetaGroupInput](nil)
	if err != nil {
		return nil, fmt.Errorf("view beta group schema: %w", err)
	}
	if err := setBetaGroupAppIDSchemaBounds(schema, "view beta group schema"); err != nil {
		return nil, err
	}
	groupID := schema.Properties["group_id"]
	if groupID == nil {
		return nil, fmt.Errorf("view beta group schema is missing group_id")
	}
	groupID.MinLength = jsonschema.Ptr(1)
	groupID.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	return schema, nil
}

func newViewBetaGroupOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewBetaGroupOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("view beta group output schema: %w", err)
	}
	if err := setBetaGroupSchemaBounds(schema.Properties["group"], "view beta group output schema"); err != nil {
		return nil, err
	}
	return schema, nil
}

func setBetaGroupAppIDSchemaBounds(schema *jsonschema.Schema, schemaName string) error {
	appID := schema.Properties["app_id"]
	if appID == nil {
		return fmt.Errorf("%s is missing app_id", schemaName)
	}
	appID.MinLength = jsonschema.Ptr(1)
	appID.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	return nil
}

func setBetaGroupSchemaBounds(group *jsonschema.Schema, schemaName string) error {
	if group == nil {
		return fmt.Errorf("%s is missing group", schemaName)
	}
	id := group.Properties["id"]
	if id == nil {
		return fmt.Errorf("%s is missing id", schemaName)
	}
	id.MinLength = jsonschema.Ptr(1)
	id.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	for _, field := range []string{"name", "created_date"} {
		property := group.Properties[field]
		if property == nil {
			return fmt.Errorf("%s is missing %s", schemaName, field)
		}
		property.MaxLength = jsonschema.Ptr(maxBetaGroupTextLength)
	}
	group.Properties["created_date"].Format = "date-time"
	return nil
}

type trackedBetaGroupsClient struct {
	operations.BetaGroupsClient
	called bool
}

func (c *trackedBetaGroupsClient) GetBetaGroups(ctx context.Context, appID string, options ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error) {
	c.called = true
	return c.BetaGroupsClient.GetBetaGroups(ctx, appID, options...)
}

func (c *trackedBetaGroupsClient) GetBetaGroup(ctx context.Context, groupID string) (*asc.BetaGroupResponse, error) {
	c.called = true
	return c.BetaGroupsClient.GetBetaGroup(ctx, groupID)
}

func (c *trackedBetaGroupsClient) GetBetaGroupApp(ctx context.Context, groupID string) (*asc.AppResponse, error) {
	c.called = true
	return c.BetaGroupsClient.GetBetaGroupApp(ctx, groupID)
}
