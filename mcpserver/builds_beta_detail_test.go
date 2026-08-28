package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

type fakeMCPBuildBetaDetailClient struct {
	getBuildApp        func(context.Context, string) (*asc.AppResponse, error)
	getBuildBetaDetail func(context.Context, string) (*asc.BuildBetaDetailResponse, error)
}

func (c *fakeMCPBuildBetaDetailClient) GetBuildApp(ctx context.Context, buildID string) (*asc.AppResponse, error) {
	if c.getBuildApp == nil {
		return &asc.AppResponse{}, nil
	}
	return c.getBuildApp(ctx, buildID)
}

func (c *fakeMCPBuildBetaDetailClient) GetBuildBuildBetaDetail(ctx context.Context, buildID string) (*asc.BuildBetaDetailResponse, error) {
	if c.getBuildBetaDetail == nil {
		return &asc.BuildBetaDetailResponse{}, nil
	}
	return c.getBuildBetaDetail(ctx, buildID)
}

func newBuildBetaDetailTestServer(t *testing.T, options Options, client operations.BuildBetaDetailClient) *server {
	t.Helper()
	server, err := newServer(options)
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	server.buildBetaDetailClientFactory = func(_ string, _ string, _ []byte, _ time.Duration) (operations.BuildBetaDetailClient, error) {
		return client, nil
	}
	return server
}

func TestBuildsBetaDetailViewToolDiscoveryIsStrictAndReadOnly(t *testing.T) {
	server := newBuildBetaDetailTestServer(t, testOptions(), &fakeMCPBuildBetaDetailClient{})
	response := invoke(t, server, testPrincipal, "tools/list", "", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("tools/list status = %d, body = %s", response.Code, response.Body.String())
	}
	var result struct {
		Result struct {
			Tools []struct {
				Name         string         `json:"name"`
				Annotations  map[string]any `json:"annotations"`
				InputSchema  map[string]any `json:"inputSchema"`
				OutputSchema map[string]any `json:"outputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	decodeResponse(t, response, &result)
	var tool struct {
		Annotations  map[string]any
		InputSchema  map[string]any
		OutputSchema map[string]any
	}
	for _, candidate := range result.Result.Tools {
		if candidate.Name == "asc_builds_beta_detail_view" {
			tool.Annotations = candidate.Annotations
			tool.InputSchema = candidate.InputSchema
			tool.OutputSchema = candidate.OutputSchema
			break
		}
	}
	if tool.InputSchema == nil {
		t.Fatalf("asc_builds_beta_detail_view absent from %#v", result.Result.Tools)
	}
	if tool.Annotations["readOnlyHint"] != true || tool.Annotations["idempotentHint"] != true || tool.Annotations["destructiveHint"] != false || tool.Annotations["openWorldHint"] != true {
		t.Fatalf("annotations = %#v", tool.Annotations)
	}
	if tool.InputSchema["additionalProperties"] != false {
		t.Fatalf("input schema is not strict: %#v", tool.InputSchema)
	}
	properties, ok := tool.InputSchema["properties"].(map[string]any)
	if !ok || len(properties) != 2 {
		t.Fatalf("properties = %#v", tool.InputSchema["properties"])
	}
	for _, field := range []string{"app_id", "build_id"} {
		property, ok := properties[field].(map[string]any)
		if !ok || property["minLength"] != float64(1) || property["maxLength"] != float64(asc.MaxStableIdentifierLength) {
			t.Fatalf("%s schema = %#v", field, properties[field])
		}
	}
	for _, field := range []string{"latest", "build_number", "version", "platform", "output", "argv", "url", "path"} {
		if _, ok := properties[field]; ok {
			t.Fatalf("unexpected property %q", field)
		}
	}
	required, ok := tool.InputSchema["required"].([]any)
	if !ok || len(required) != 2 || required[0] != "app_id" || required[1] != "build_id" {
		t.Fatalf("required = %#v", tool.InputSchema["required"])
	}
	outputProperties, ok := tool.OutputSchema["properties"].(map[string]any)
	if !ok || tool.OutputSchema["additionalProperties"] != false || len(outputProperties) != 1 {
		t.Fatalf("output schema = %#v", tool.OutputSchema)
	}
	detail, ok := outputProperties["build_beta_detail"].(map[string]any)
	if !ok || detail["additionalProperties"] != false {
		t.Fatalf("build beta detail output schema = %#v", outputProperties["build_beta_detail"])
	}
	detailProperties, ok := detail["properties"].(map[string]any)
	if !ok || len(detailProperties) != 4 || detailProperties["id"].(map[string]any)["maxLength"] != float64(asc.MaxStableIdentifierLength) || detailProperties["internal_build_state"].(map[string]any)["maxLength"] != float64(maxBuildTextLength) || detailProperties["external_build_state"].(map[string]any)["maxLength"] != float64(maxBuildTextLength) {
		t.Fatalf("build beta detail output properties = %#v", detailProperties)
	}
}

func TestBuildsBetaDetailViewProvesAppBeforeReturningSafeDetail(t *testing.T) {
	var attributes asc.BuildBetaDetailAttributes
	if err := json.Unmarshal([]byte(`{"autoNotifyEnabled":true,"internalBuildState":"PROCESSING","externalBuildState":"READY_FOR_TESTING","extra":"ATTRIBUTE_CANARY"}`), &attributes); err != nil {
		t.Fatalf("decode detail attributes: %v", err)
	}
	calls := make([]string, 0, 2)
	client := &fakeMCPBuildBetaDetailClient{
		getBuildApp: func(_ context.Context, buildID string) (*asc.AppResponse, error) {
			if buildID != "build_1" {
				t.Fatalf("GetBuildApp build ID = %q", buildID)
			}
			calls = append(calls, "app")
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{
				Type:       asc.ResourceTypeApps,
				ID:         "app_1",
				Attributes: asc.AppAttributes{Name: "APP_CANARY"},
			}}, nil
		},
		getBuildBetaDetail: func(_ context.Context, buildID string) (*asc.BuildBetaDetailResponse, error) {
			if buildID != "build_1" {
				t.Fatalf("GetBuildBuildBetaDetail build ID = %q", buildID)
			}
			calls = append(calls, "detail")
			return &asc.BuildBetaDetailResponse{Data: asc.Resource[asc.BuildBetaDetailAttributes]{
				Type:          asc.ResourceTypeBuildBetaDetails,
				ID:            "detail_1",
				Attributes:    attributes,
				Relationships: json.RawMessage(`{"build":"RELATIONSHIP_CANARY"}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}, Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`)}, nil
		},
	}

	result := toolResult(t, invoke(t, newBuildBetaDetailTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_builds_beta_detail_view", map[string]any{"app_id": "app_1", "build_id": "build_1"}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output BuildBetaDetailViewOutput
	decodeStructured(t, result.StructuredContent, &output)
	if output.BuildBetaDetail.ID != "detail_1" || !output.BuildBetaDetail.AutoNotifyEnabled || output.BuildBetaDetail.InternalBuildState != "PROCESSING" || output.BuildBetaDetail.ExternalBuildState != "READY_FOR_TESTING" {
		t.Fatalf("output = %#v", output)
	}
	if got, want := strings.Join(calls, ","), "app,detail"; got != want {
		t.Fatalf("provider calls = %q, want %q", got, want)
	}
	for _, unsafe := range []string{"APP_CANARY", "ATTRIBUTE_CANARY", "RELATIONSHIP_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "relationships", "links", "included"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestBuildsBetaDetailViewUsesBoundedASCAppProofThenDetailRequest(t *testing.T) {
	requests := make([]string, 0, 2)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		body := `{"data":{"type":"apps","id":"app_1","attributes":{}}}`
		if request.URL.Path == "/v1/builds/build_1/buildBetaDetail" {
			body = `{"data":{"type":"buildBetaDetails","id":"detail_1","attributes":{"autoNotifyEnabled":true,"internalBuildState":"PROCESSING","externalBuildState":"READY_FOR_TESTING"}}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    request,
		}, nil
	})
	server := newBuildBetaDetailTestServer(t, testOptions(), client)
	server.buildBetaDetailClientFactory = func(string, string, []byte, time.Duration) (operations.BuildBetaDetailClient, error) {
		return client, nil
	}

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_beta_detail_view", map[string]any{"app_id": "app_1", "build_id": "build_1"}))
	if result.IsError {
		t.Fatalf("result = %#v", result)
	}
	if got, want := strings.Join(requests, ","), "https://api.appstoreconnect.apple.com/v1/builds/build_1/app,https://api.appstoreconnect.apple.com/v1/builds/build_1/buildBetaDetail"; got != want {
		t.Fatalf("provider requests = %q, want %q", got, want)
	}
}

func TestBuildsBetaDetailViewRejectsUnsafeIDsBeforeAuthorizationCredentialOrAudit(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newBuildBetaDetailTestServer(t, testOptionsWith(resolver, authorizer, audit), &fakeMCPBuildBetaDetailClient{})
	factoryCalls := 0
	server.buildBetaDetailClientFactory = func(string, string, []byte, time.Duration) (operations.BuildBetaDetailClient, error) {
		factoryCalls++
		return &fakeMCPBuildBetaDetailClient{}, nil
	}
	for _, arguments := range []map[string]any{
		{"app_id": "app_1", "build_id": "."}, {"app_id": "app_1", "build_id": ".."}, {"app_id": "app_1", "build_id": "build?cursor=escape"}, {"app_id": ".", "build_id": "build_1"},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_beta_detail_view", arguments))
		if !result.IsError || !strings.Contains(result.text(), string(codeInvalidInput)) {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	for _, arguments := range []map[string]any{
		{}, {"app_id": "app_1"}, {"app_id": "app_1", "build_id": "build_1", "latest": true},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_beta_detail_view", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	if resolver.callCount() != 0 || authorizer.callCount() != 0 || factoryCalls != 0 || len(audit.records()) != 0 {
		t.Fatalf("resolver=%d authorizer=%d factory=%d audit=%#v", resolver.callCount(), authorizer.callCount(), factoryCalls, audit.records())
	}
}

func TestBuildsBetaDetailViewChecksAppScopeBeforeFactoryOrProvider(t *testing.T) {
	scope, err := NewAppScope(false, []string{"app_2"})
	if err != nil {
		t.Fatalf("NewAppScope() error: %v", err)
	}
	lease := newFakeLease()
	lease.scope = scope
	resolver := &fakeResolver{lease: lease}
	client := &fakeMCPBuildBetaDetailClient{
		getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
			t.Fatal("provider called despite app scope denial")
			return nil, nil
		},
	}
	server := newBuildBetaDetailTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), client)
	factoryCalls := 0
	server.buildBetaDetailClientFactory = func(string, string, []byte, time.Duration) (operations.BuildBetaDetailClient, error) {
		factoryCalls++
		return client, nil
	}

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_beta_detail_view", map[string]any{"app_id": "app_1", "build_id": "build_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) {
		t.Fatalf("result = %#v", result)
	}
	if resolver.callCount() != 1 || factoryCalls != 0 {
		t.Fatalf("resolver calls = %d, factory calls = %d", resolver.callCount(), factoryCalls)
	}
}

func TestBuildsBetaDetailViewFailsClosedOnAppProofMismatch(t *testing.T) {
	client := &fakeMCPBuildBetaDetailClient{
		getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app_2", Attributes: asc.AppAttributes{Name: "OTHER_APP_CANARY"}}}, nil
		},
		getBuildBetaDetail: func(context.Context, string) (*asc.BuildBetaDetailResponse, error) {
			t.Fatal("GetBuildBuildBetaDetail called after mismatched app proof")
			return nil, nil
		},
	}
	result := toolResult(t, invoke(t, newBuildBetaDetailTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_builds_beta_detail_view", map[string]any{"app_id": "app_1", "build_id": "build_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "OTHER_APP_CANARY") {
		t.Fatalf("result = %#v", result)
	}
}

func TestBuildsBetaDetailViewFailsClosedOnMalformedDetails(t *testing.T) {
	validApp := func(context.Context, string) (*asc.AppResponse, error) {
		return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app_1"}}, nil
	}
	tests := []struct {
		name   string
		detail *asc.BuildBetaDetailResponse
	}{
		{name: "missing"},
		{name: "wrong type", detail: &asc.BuildBetaDetailResponse{Data: asc.Resource[asc.BuildBetaDetailAttributes]{Type: asc.ResourceTypeBuilds, ID: "detail_1"}}},
		{name: "malformed ID", detail: &asc.BuildBetaDetailResponse{Data: asc.Resource[asc.BuildBetaDetailAttributes]{Type: asc.ResourceTypeBuildBetaDetails, ID: "detail?canary"}}},
		{name: "unsafe state", detail: &asc.BuildBetaDetailResponse{Data: asc.Resource[asc.BuildBetaDetailAttributes]{Type: asc.ResourceTypeBuildBetaDetails, ID: "detail_1", Attributes: asc.BuildBetaDetailAttributes{InternalBuildState: strings.Repeat("x", maxBuildTextLength+1)}}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			audit := &fakeAudit{}
			client := &fakeMCPBuildBetaDetailClient{getBuildApp: validApp, getBuildBetaDetail: func(context.Context, string) (*asc.BuildBetaDetailResponse, error) {
				return test.detail, nil
			}}
			result := toolResult(t, invoke(t, newBuildBetaDetailTestServer(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), client), testPrincipal, "tools/call", "asc_builds_beta_detail_view", map[string]any{"app_id": "app_1", "build_id": "build_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "canary") {
				t.Fatalf("result = %#v", result)
			}
			records := audit.records()
			if len(records) != 1 || records[0].Operation != buildsBuildBetaDetailViewOperation || records[0].Code != string(codeProviderFailed) {
				t.Fatalf("audit records = %#v", records)
			}
		})
	}
}

func TestBuildsBetaDetailViewUsesAppScopedCredentialAndAudits(t *testing.T) {
	resolver := &recordingBuildResolver{lease: newFakeLease()}
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	client := &fakeMCPBuildBetaDetailClient{
		getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
			if authorizer.callCount() != 1 {
				t.Fatal("provider call occurred before authorization")
			}
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app_1"}}, nil
		},
		getBuildBetaDetail: func(context.Context, string) (*asc.BuildBetaDetailResponse, error) {
			return &asc.BuildBetaDetailResponse{Data: asc.Resource[asc.BuildBetaDetailAttributes]{Type: asc.ResourceTypeBuildBetaDetails, ID: "detail_1"}}, nil
		},
	}
	server := newBuildBetaDetailTestServer(t, testOptionsWith(resolver, authorizer, audit), client)
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_beta_detail_view", map[string]any{"app_id": "app_1", "build_id": "build_1"}))
	if result.IsError {
		t.Fatalf("result = %#v", result)
	}
	requests := resolver.recordedRequests()
	if len(requests) != 1 || requests[0].Operation != buildsBuildBetaDetailViewOperation || requests[0].AppID != "app_1" || requests[0].CredentialKind != CredentialKindASCAPI || requests[0].OperationClass != OperationClassRead {
		t.Fatalf("credential requests = %#v", requests)
	}
	records := audit.records()
	if len(records) != 1 || records[0].Operation != buildsBuildBetaDetailViewOperation || records[0].AppID != "app_1" || records[0].Outcome != "success" || records[0].Code != "ok" {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestBuildsBetaDetailViewRejectsTypedNilFactoryClient(t *testing.T) {
	server := newBuildBetaDetailTestServer(t, testOptions(), &fakeMCPBuildBetaDetailClient{})
	server.buildBetaDetailClientFactory = func(string, string, []byte, time.Duration) (operations.BuildBetaDetailClient, error) {
		var typedNil *fakeMCPBuildBetaDetailClient
		return typedNil, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_beta_detail_view", map[string]any{"app_id": "app_1", "build_id": "build_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeCredentialInvalid)) {
		t.Fatalf("result = %#v", result)
	}
}

func TestBuildsBetaDetailViewCancellationReachesAppProof(t *testing.T) {
	started := make(chan struct{})
	client := &fakeMCPBuildBetaDetailClient{
		getBuildApp: func(ctx context.Context, _ string) (*asc.AppResponse, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		getBuildBetaDetail: func(context.Context, string) (*asc.BuildBetaDetailResponse, error) {
			t.Fatal("GetBuildBuildBetaDetail called after cancelled app proof")
			return nil, nil
		},
	}
	lease := newFakeLease()
	audit := &fakeAudit{}
	server := newBuildBetaDetailTestServer(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), client)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	finished := make(chan error, 1)
	go func() {
		response, err := invokeRequest(server, ctx, testPrincipal, "tools/call", "asc_builds_beta_detail_view", map[string]any{"app_id": "app_1", "build_id": "build_1"})
		if err == nil && response.Code != http.StatusOK {
			err = errors.New("unexpected response status")
		}
		finished <- err
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("operation did not start")
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("invoke request: %v", err)
		}
		if lease.closeCount() != 1 {
			t.Fatalf("lease close count = %d, want 1", lease.closeCount())
		}
		records := audit.records()
		if len(records) != 1 || records[0].Code != string(codeProviderFailed) {
			t.Fatalf("audit records = %#v", records)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request did not finish after cancellation")
	}
}
