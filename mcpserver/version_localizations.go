package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

const (
	maxVersionLocalizationsResponseItems = 200
	maxLocalizationLocaleLength          = 64
	maxLocalizationDescriptionLength     = 4000
	maxLocalizationKeywordsLength        = 100
	maxLocalizationPromotionalTextLength = 170
	maxLocalizationWhatsNewLength        = 4000
)

// ListVersionLocalizationsInput is the strict input for asc_localizations_list.
type ListVersionLocalizationsInput struct {
	AppID     string `json:"app_id"`
	VersionID string `json:"version_id"`
	Limit     int    `json:"limit,omitempty"`
	Cursor    string `json:"cursor,omitempty"`
}

// VersionLocalization is the bounded public localization metadata projection.
// Provider relationships, links, includes, and URL fields are never returned.
type VersionLocalization struct {
	ID              string `json:"id"`
	Locale          string `json:"locale"`
	Description     string `json:"description,omitempty"`
	Keywords        string `json:"keywords,omitempty"`
	PromotionalText string `json:"promotional_text,omitempty"`
	WhatsNew        string `json:"whats_new,omitempty"`
}

// ListVersionLocalizationsOutput is the safe output for asc_localizations_list.
type ListVersionLocalizationsOutput struct {
	Localizations []VersionLocalization `json:"localizations"`
	Cursor        string                `json:"cursor,omitempty"`
}

func (s *server) listVersionLocalizations(ctx context.Context, _ *mcp.CallToolRequest, input ListVersionLocalizationsInput) (*mcp.CallToolResult, ListVersionLocalizationsOutput, error) {
	if err := validateListVersionLocalizationsMCPInput(input); err != nil {
		return nil, ListVersionLocalizationsOutput{}, newSafeError(codeInvalidInput)
	}
	appID, _ := operations.ValidateVersionAppID(input.AppID)
	versionID, _ := operations.ValidateVersionID(input.VersionID)
	binding := versionLocalizationCursorBinding(appID, versionID)

	var operationInput operations.ListVersionLocalizationsInput
	var output ListVersionLocalizationsOutput
	var principal Principal
	executionErr := s.executeVersionLocalizations(ctx, versionLocalizationsListDescriptor, appID, func(authenticated Principal) *safeError {
		principal = authenticated
		nextURL := ""
		if input.Cursor != "" {
			var cursorErr error
			nextURL, cursorErr = s.cursors.openBound(principal, versionLocalizationsListOperation, binding, input.Cursor)
			if cursorErr != nil || operations.ValidateVersionLocalizationsNextURL(nextURL, versionID) != nil {
				return newSafeError(codeInvalidInput)
			}
		}
		operationInput = operations.ListVersionLocalizationsInput{
			AppID: appID, VersionID: versionID, Limit: input.Limit, NextURL: nextURL,
		}
		if _, err := operations.ValidateListVersionLocalizationsInput(operationInput); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.VersionLocalizationsClient, _ AppScope) *safeError {
		tracked := &trackedVersionLocalizationsClient{VersionLocalizationsClient: client}
		response, err := operations.ListVersionLocalizations(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil || len(response.Data) > maxVersionLocalizationsResponseItems {
			return newSafeError(codeProviderFailed)
		}
		localizations, ok := publicVersionLocalizations(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = ListVersionLocalizationsOutput{Localizations: localizations}
		if response.Links.Next != "" {
			if err := operations.ValidateVersionLocalizationsNextURL(response.Links.Next, versionID); err != nil {
				return newSafeError(codeProviderFailed)
			}
			cursor, err := s.cursors.sealBound(principal, versionLocalizationsListOperation, binding, response.Links.Next)
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		return nil
	})
	if executionErr != nil {
		return nil, ListVersionLocalizationsOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func validateListVersionLocalizationsMCPInput(input ListVersionLocalizationsInput) error {
	if input.Cursor != "" {
		if input.Cursor != strings.TrimSpace(input.Cursor) || len(input.Cursor) > maxCursorLength {
			return fmt.Errorf("cursor is invalid")
		}
		if input.Limit != 0 {
			return fmt.Errorf("cursor cannot be combined with limit")
		}
	}
	_, err := operations.ValidateListVersionLocalizationsInput(operations.ListVersionLocalizationsInput{
		AppID: input.AppID, VersionID: input.VersionID, Limit: input.Limit,
	})
	return err
}

func publicVersionLocalizations(resources []asc.Resource[asc.AppStoreVersionLocalizationAttributes]) ([]VersionLocalization, bool) {
	localizations := make([]VersionLocalization, len(resources))
	for index, resource := range resources {
		localization, ok := publicVersionLocalization(resource)
		if !ok {
			return nil, false
		}
		localizations[index] = localization
	}
	return localizations, true
}

func publicVersionLocalization(resource asc.Resource[asc.AppStoreVersionLocalizationAttributes]) (VersionLocalization, bool) {
	if resource.Type != asc.ResourceTypeAppStoreVersionLocalizations {
		return VersionLocalization{}, false
	}
	id, err := asc.ValidateStableIdentifier(resource.ID)
	if err != nil {
		return VersionLocalization{}, false
	}
	attributes := resource.Attributes
	if attributes.Locale == "" ||
		!operations.IsSafeVersionLocalizationText(attributes.Locale, maxLocalizationLocaleLength) ||
		!operations.IsSafeVersionLocalizationText(attributes.Description, maxLocalizationDescriptionLength) ||
		!operations.IsSafeVersionLocalizationText(attributes.Keywords, maxLocalizationKeywordsLength) ||
		!operations.IsSafeVersionLocalizationText(attributes.PromotionalText, maxLocalizationPromotionalTextLength) ||
		!operations.IsSafeVersionLocalizationText(attributes.WhatsNew, maxLocalizationWhatsNewLength) {
		return VersionLocalization{}, false
	}
	return VersionLocalization{
		ID:              id,
		Locale:          attributes.Locale,
		Description:     attributes.Description,
		Keywords:        attributes.Keywords,
		PromotionalText: attributes.PromotionalText,
		WhatsNew:        attributes.WhatsNew,
	}, true
}

func versionLocalizationCursorBinding(appID, versionID string) string {
	return appID + "/" + versionID
}

func newListVersionLocalizationsSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListVersionLocalizationsInput](nil)
	if err != nil {
		return nil, fmt.Errorf("list version localizations schema: %w", err)
	}
	for _, field := range []string{"app_id", "version_id"} {
		property := schema.Properties[field]
		if property == nil {
			return nil, fmt.Errorf("list version localizations schema is missing %s", field)
		}
		property.MinLength = jsonschema.Ptr(1)
		property.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	}
	limit := schema.Properties["limit"]
	if limit == nil {
		return nil, fmt.Errorf("list version localizations schema is missing limit")
	}
	limit.Minimum = jsonschema.Ptr(1.0)
	limit.Maximum = jsonschema.Ptr(float64(maxVersionLocalizationsResponseItems))
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list version localizations schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	return schema, nil
}

func newListVersionLocalizationsOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListVersionLocalizationsOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("list version localizations output schema: %w", err)
	}
	localizations := schema.Properties["localizations"]
	if localizations == nil || localizations.Items == nil {
		return nil, fmt.Errorf("list version localizations output schema is missing localizations")
	}
	localizations.MaxItems = jsonschema.Ptr(maxVersionLocalizationsResponseItems)
	fields := localizations.Items.Properties
	bounds := map[string]int{
		"id":               asc.MaxStableIdentifierLength,
		"locale":           maxLocalizationLocaleLength,
		"description":      maxLocalizationDescriptionLength,
		"keywords":         maxLocalizationKeywordsLength,
		"promotional_text": maxLocalizationPromotionalTextLength,
		"whats_new":        maxLocalizationWhatsNewLength,
	}
	for field, maximum := range bounds {
		property := fields[field]
		if property == nil {
			return nil, fmt.Errorf("list version localizations output schema is missing %s", field)
		}
		property.MaxLength = jsonschema.Ptr(maximum)
	}
	fields["id"].MinLength = jsonschema.Ptr(1)
	fields["locale"].MinLength = jsonschema.Ptr(1)
	cursor := schema.Properties["cursor"]
	if cursor == nil {
		return nil, fmt.Errorf("list version localizations output schema is missing cursor")
	}
	cursor.MinLength = jsonschema.Ptr(1)
	cursor.MaxLength = jsonschema.Ptr(maxCursorLength)
	return schema, nil
}

type trackedVersionLocalizationsClient struct {
	operations.VersionLocalizationsClient
	called bool
}

func (c *trackedVersionLocalizationsClient) GetAppStoreVersion(ctx context.Context, versionID string, options ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
	c.called = true
	return c.VersionLocalizationsClient.GetAppStoreVersion(ctx, versionID, options...)
}

func (c *trackedVersionLocalizationsClient) GetAppStoreVersionLocalizations(ctx context.Context, versionID string, options ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error) {
	c.called = true
	return c.VersionLocalizationsClient.GetAppStoreVersionLocalizations(ctx, versionID, options...)
}
