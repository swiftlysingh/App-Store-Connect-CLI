package mcpserver

import (
	"context"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

// BuildBetaDetailViewInput is the strict input for
// asc_builds_beta_detail_view. It supports only an exact build ID under an
// exact app ID.
type BuildBetaDetailViewInput struct {
	AppID   string `json:"app_id"`
	BuildID string `json:"build_id"`
}

// BuildBetaDetail is the bounded public representation of an ASC build beta
// detail.
type BuildBetaDetail struct {
	ID                 string `json:"id"`
	AutoNotifyEnabled  bool   `json:"auto_notify_enabled"`
	InternalBuildState string `json:"internal_build_state"`
	ExternalBuildState string `json:"external_build_state"`
}

// BuildBetaDetailViewOutput is the safe output for
// asc_builds_beta_detail_view.
type BuildBetaDetailViewOutput struct {
	BuildBetaDetail BuildBetaDetail `json:"build_beta_detail"`
}

func (s *server) buildBetaDetailView(ctx context.Context, _ *mcp.CallToolRequest, input BuildBetaDetailViewInput) (*mcp.CallToolResult, BuildBetaDetailViewOutput, error) {
	appID, appErr := operations.ValidateBuildAppID(input.AppID)
	buildID, buildErr := operations.ValidateBuildID(input.BuildID)
	if appErr != nil || buildErr != nil {
		return nil, BuildBetaDetailViewOutput{}, newSafeError(codeInvalidInput)
	}

	operationInput := operations.BuildBetaDetailInput{AppID: appID, BuildID: buildID}
	var output BuildBetaDetailViewOutput
	executionErr := s.executeBuildBetaDetail(ctx, buildsBuildBetaDetailViewDescriptor, appID, func(Principal) *safeError {
		if _, err := operations.ValidateBuildAppID(input.AppID); err != nil {
			return newSafeError(codeInvalidInput)
		}
		if _, err := operations.ValidateBuildID(input.BuildID); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.BuildBetaDetailClient, _ AppScope) *safeError {
		tracked := &trackedBuildBetaDetailClient{BuildBetaDetailClient: client}
		response, err := operations.GetBuildBetaDetail(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil {
			return newSafeError(codeProviderFailed)
		}
		detail, ok := publicBuildBetaDetail(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = BuildBetaDetailViewOutput{BuildBetaDetail: detail}
		return nil
	})
	if executionErr != nil {
		return nil, BuildBetaDetailViewOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func publicBuildBetaDetail(resource asc.Resource[asc.BuildBetaDetailAttributes]) (BuildBetaDetail, bool) {
	if resource.Type != asc.ResourceTypeBuildBetaDetails {
		return BuildBetaDetail{}, false
	}
	id, err := asc.ValidateStableIdentifier(resource.ID)
	if err != nil {
		return BuildBetaDetail{}, false
	}
	attributes := resource.Attributes
	if !operations.IsSafeBuildText(attributes.InternalBuildState) || !operations.IsSafeBuildText(attributes.ExternalBuildState) {
		return BuildBetaDetail{}, false
	}
	return BuildBetaDetail{
		ID:                 id,
		AutoNotifyEnabled:  attributes.AutoNotifyEnabled,
		InternalBuildState: attributes.InternalBuildState,
		ExternalBuildState: attributes.ExternalBuildState,
	}, true
}

func newBuildBetaDetailViewSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[BuildBetaDetailViewInput](nil)
	if err != nil {
		return nil, fmt.Errorf("build beta detail view schema: %w", err)
	}
	for _, field := range []string{"app_id", "build_id"} {
		property := schema.Properties[field]
		if property == nil {
			return nil, fmt.Errorf("build beta detail view schema is missing %s", field)
		}
		property.MinLength = jsonschema.Ptr(1)
		property.MaxLength = jsonschema.Ptr(maxAppIDLength)
	}
	return schema, nil
}

func newBuildBetaDetailViewOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[BuildBetaDetailViewOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("build beta detail view output schema: %w", err)
	}
	detail := schema.Properties["build_beta_detail"]
	if detail == nil {
		return nil, fmt.Errorf("build beta detail view output schema is missing build_beta_detail")
	}
	id := detail.Properties["id"]
	if id == nil {
		return nil, fmt.Errorf("build beta detail view output schema is missing id")
	}
	id.MinLength = jsonschema.Ptr(1)
	id.MaxLength = jsonschema.Ptr(asc.MaxStableIdentifierLength)
	for _, field := range []string{"internal_build_state", "external_build_state"} {
		property := detail.Properties[field]
		if property == nil {
			return nil, fmt.Errorf("build beta detail view output schema is missing %s", field)
		}
		property.MaxLength = jsonschema.Ptr(maxBuildTextLength)
	}
	return schema, nil
}

type trackedBuildBetaDetailClient struct {
	operations.BuildBetaDetailClient
	called bool
}

func (c *trackedBuildBetaDetailClient) GetBuildApp(ctx context.Context, buildID string) (*asc.AppResponse, error) {
	c.called = true
	return c.BuildBetaDetailClient.GetBuildApp(ctx, buildID)
}

func (c *trackedBuildBetaDetailClient) GetBuildBuildBetaDetail(ctx context.Context, buildID string) (*asc.BuildBetaDetailResponse, error) {
	c.called = true
	return c.BuildBetaDetailClient.GetBuildBuildBetaDetail(ctx, buildID)
}
