package mcpserver

import (
	"context"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

// BuildInfoInput is the strict input for asc_builds_info. It deliberately
// supports only an exact build ID under an exact app ID.
type BuildInfoInput struct {
	AppID   string `json:"app_id"`
	BuildID string `json:"build_id"`
}

// BuildInfoOutput is the safe output for asc_builds_info.
type BuildInfoOutput struct {
	Build Build `json:"build"`
}

func (s *server) buildInfo(ctx context.Context, _ *mcp.CallToolRequest, input BuildInfoInput) (*mcp.CallToolResult, BuildInfoOutput, error) {
	appID, appErr := operations.ValidateBuildAppID(input.AppID)
	buildID, buildErr := operations.ValidateBuildID(input.BuildID)
	if appErr != nil || buildErr != nil {
		return nil, BuildInfoOutput{}, newSafeError(codeInvalidInput)
	}

	operationInput := operations.BuildInfoInput{AppID: appID, BuildID: buildID}
	var output BuildInfoOutput
	executionErr := s.executeBuildInfo(ctx, buildsInfoDescriptor, appID, func(Principal) *safeError {
		if _, err := operations.ValidateBuildAppID(input.AppID); err != nil {
			return newSafeError(codeInvalidInput)
		}
		if _, err := operations.ValidateBuildID(input.BuildID); err != nil {
			return newSafeError(codeInvalidInput)
		}
		return nil
	}, func(ctx context.Context, client operations.BuildInfoClient, _ AppScope) *safeError {
		tracked := &trackedBuildInfoClient{BuildInfoClient: client}
		response, err := operations.GetBuildInfo(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil {
			return newSafeError(codeProviderFailed)
		}
		build, ok := publicBuild(response.Data)
		if !ok {
			return newSafeError(codeProviderFailed)
		}
		output = BuildInfoOutput{Build: build}
		return nil
	})
	if executionErr != nil {
		return nil, BuildInfoOutput{}, executionErr
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func newBuildInfoSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[BuildInfoInput](nil)
	if err != nil {
		return nil, fmt.Errorf("build info schema: %w", err)
	}
	for _, field := range []string{"app_id", "build_id"} {
		property := schema.Properties[field]
		if property == nil {
			return nil, fmt.Errorf("build info schema is missing %s", field)
		}
		property.MinLength = jsonschema.Ptr(1)
		property.MaxLength = jsonschema.Ptr(maxAppIDLength)
	}
	return schema, nil
}

func newBuildInfoOutputSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[BuildInfoOutput](nil)
	if err != nil {
		return nil, fmt.Errorf("build info output schema: %w", err)
	}
	build := schema.Properties["build"]
	if err := setBuildSchemaBounds(build, "build info output schema"); err != nil {
		return nil, err
	}
	return schema, nil
}

type trackedBuildInfoClient struct {
	operations.BuildInfoClient
	called bool
}

func (c *trackedBuildInfoClient) GetBuild(ctx context.Context, buildID string) (*asc.BuildResponse, error) {
	c.called = true
	return c.BuildInfoClient.GetBuild(ctx, buildID)
}

func (c *trackedBuildInfoClient) GetBuildApp(ctx context.Context, buildID string) (*asc.AppResponse, error) {
	c.called = true
	return c.BuildInfoClient.GetBuildApp(ctx, buildID)
}
