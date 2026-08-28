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

type fakeMCPBuildUploadsClient struct {
	getUploads  func(context.Context, string, ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error)
	getLinkages func(context.Context, string, ...asc.LinkagesOption) (*asc.LinkagesResponse, error)
	getUpload   func(context.Context, string) (*asc.BuildUploadResponse, error)
}

func (c *fakeMCPBuildUploadsClient) GetBuildUploads(ctx context.Context, appID string, options ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
	if c.getUploads == nil {
		return &asc.BuildUploadsResponse{}, nil
	}
	return c.getUploads(ctx, appID, options...)
}

func (c *fakeMCPBuildUploadsClient) GetAppBuildUploadsRelationships(ctx context.Context, appID string, options ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
	if c.getLinkages == nil {
		return &asc.LinkagesResponse{}, nil
	}
	return c.getLinkages(ctx, appID, options...)
}

func (c *fakeMCPBuildUploadsClient) GetBuildUpload(ctx context.Context, uploadID string) (*asc.BuildUploadResponse, error) {
	if c.getUpload == nil {
		return &asc.BuildUploadResponse{}, nil
	}
	return c.getUpload(ctx, uploadID)
}

func newBuildUploadsTestServer(t *testing.T, options Options, client operations.BuildUploadsClient) *server {
	t.Helper()
	server, err := newServer(options)
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	server.buildUploadsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildUploadsClient, error) {
		return client, nil
	}
	return server
}

func TestBuildUploadsToolsAdvertiseStrictSchemas(t *testing.T) {
	server := newBuildUploadsTestServer(t, testOptions(), &fakeMCPBuildUploadsClient{})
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
	tools := make(map[string]struct {
		Annotations  map[string]any
		InputSchema  map[string]any
		OutputSchema map[string]any
	}, len(result.Result.Tools))
	for _, tool := range result.Result.Tools {
		tools[tool.Name] = struct {
			Annotations  map[string]any
			InputSchema  map[string]any
			OutputSchema map[string]any
		}{tool.Annotations, tool.InputSchema, tool.OutputSchema}
	}
	for name, expectedInput := range map[string][]string{
		"asc_builds_uploads_list": {"app_id", "cf_bundle_short_versions", "cf_bundle_versions", "platforms", "states", "sort", "limit", "cursor"},
		"asc_builds_uploads_view": {"app_id", "upload_id"},
	} {
		tool, ok := tools[name]
		if !ok {
			t.Fatalf("%s absent from %#v", name, result.Result.Tools)
		}
		if tool.Annotations["readOnlyHint"] != true || tool.Annotations["idempotentHint"] != true || tool.Annotations["destructiveHint"] != false || tool.Annotations["openWorldHint"] != true {
			t.Fatalf("%s annotations = %#v", name, tool.Annotations)
		}
		properties, ok := tool.InputSchema["properties"].(map[string]any)
		if !ok {
			t.Fatalf("%s input schema = %#v", name, tool.InputSchema)
		}
		if len(properties) != len(expectedInput) {
			t.Fatalf("%s input properties = %#v", name, properties)
		}
		for _, property := range expectedInput {
			if _, ok := properties[property]; !ok {
				t.Fatalf("%s is missing %s", name, property)
			}
		}
	}
	listOutput := tools["asc_builds_uploads_list"].OutputSchema["properties"].(map[string]any)
	if _, ok := listOutput["build_uploads"]; !ok {
		t.Fatalf("list output = %#v", listOutput)
	}
	viewOutput := tools["asc_builds_uploads_view"].OutputSchema["properties"].(map[string]any)
	if _, ok := viewOutput["build_upload"]; !ok {
		t.Fatalf("view output = %#v", viewOutput)
	}
}

func TestBuildUploadsListMapsOnlySafeFieldsAndSealsCursor(t *testing.T) {
	state := "PROCESSING"
	created := "2026-08-29T12:00:00Z"
	uploaded := "2026-08-29T12:01:00Z"
	client := &fakeMCPBuildUploadsClient{getUploads: func(context.Context, string, ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
		return &asc.BuildUploadsResponse{
			Data: []asc.Resource[asc.BuildUploadAttributes]{{
				Type: asc.ResourceTypeBuildUploads,
				ID:   "upload_1",
				Attributes: asc.BuildUploadAttributes{
					CFBundleShortVersionString: "1.2.3",
					CFBundleVersion:            "42",
					Platform:                   asc.PlatformIOS,
					State:                      &asc.AppMediaAssetState{State: &state, Errors: []asc.StateDetail{{Description: "ERROR_CANARY"}}},
					CreatedDate:                &created,
					UploadedDate:               &uploaded,
				},
				Relationships: json.RawMessage(`{"build":{"CANARY":"RELATIONSHIP_CANARY"}}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}},
			Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`),
			Links:    asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps/app_1/buildUploads?filter%5Bplatform%5D=IOS&cursor=provider-secret"},
		}, nil
	}}
	server := newBuildUploadsTestServer(t, testOptions(), client)

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_list", map[string]any{"app_id": "app_1", "platforms": []string{"IOS"}}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ListBuildUploadsOutput
	decodeStructured(t, result.StructuredContent, &output)
	if len(output.BuildUploads) != 1 {
		t.Fatalf("output = %#v", output)
	}
	upload := output.BuildUploads[0]
	if upload.ID != "upload_1" || upload.CFBundleShortVersion != "1.2.3" || upload.CFBundleVersion != "42" || upload.Platform != "IOS" || upload.State != "PROCESSING" || upload.CreatedDate != created || upload.UploadedDate != uploaded {
		t.Fatalf("upload = %#v", upload)
	}
	if output.Cursor == "" || strings.Contains(output.Cursor, "provider-secret") || strings.Contains(output.Cursor, "api.appstoreconnect") {
		t.Fatalf("opaque cursor = %q", output.Cursor)
	}
	if nextURL, err := server.cursors.openBound(testPrincipal, buildsUploadsListOperation, "app_1", output.Cursor); err != nil || !strings.Contains(nextURL, "provider-secret") {
		t.Fatalf("cursor open = %q, %v", nextURL, err)
	}
	for _, unsafe := range []string{"ERROR_CANARY", "RELATIONSHIP_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "provider-secret", "relationships", "links", "included"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestBuildUploadsListCursorBindingAndSecondPage(t *testing.T) {
	const nextURL = "https://api.appstoreconnect.apple.com/v1/apps/app_1/buildUploads?filter%5Bplatform%5D=IOS&cursor=provider-secret"
	requests := make([]string, 0, 2)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		body := `{"data":[],"links":{"next":"` + nextURL + `"}}`
		if len(requests) == 2 {
			body = `{"data":[{"type":"buildUploads","id":"upload_2","attributes":{"cfBundleShortVersionString":"2.0","cfBundleVersion":"43","platform":"IOS"}}],"links":{}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})
	server := newBuildUploadsTestServer(t, testOptions(), client)
	server.buildUploadsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildUploadsClient, error) {
		return client, nil
	}

	first := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_list", map[string]any{"app_id": "app_1", "platforms": []string{"IOS"}}))
	if first.IsError {
		t.Fatalf("first page = %#v", first)
	}
	var firstOutput ListBuildUploadsOutput
	decodeStructured(t, first.StructuredContent, &firstOutput)
	if firstOutput.Cursor == "" {
		t.Fatal("first cursor is empty")
	}
	for _, arguments := range []map[string]any{
		{"app_id": "app_2", "cursor": firstOutput.Cursor},
		{"app_id": "app_1", "cursor": firstOutput.Cursor, "platforms": []string{"IOS"}},
		{"app_id": "app_1", "cursor": firstOutput.Cursor, "limit": 1},
		{"app_id": "app_1", "cursor": firstOutput.Cursor + "x"},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	second := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_list", map[string]any{"app_id": "app_1", "cursor": firstOutput.Cursor}))
	if second.IsError {
		t.Fatalf("second page = %#v", second)
	}
	var secondOutput ListBuildUploadsOutput
	decodeStructured(t, second.StructuredContent, &secondOutput)
	if len(secondOutput.BuildUploads) != 1 || secondOutput.BuildUploads[0].ID != "upload_2" || secondOutput.Cursor != "" {
		t.Fatalf("second output = %#v", secondOutput)
	}
	if len(requests) != 2 || requests[0] != "https://api.appstoreconnect.apple.com/v1/apps/app_1/buildUploads?filter%5Bplatform%5D=IOS" || requests[1] != nextURL {
		t.Fatalf("provider requests = %#v", requests)
	}
}

func TestBuildUploadsListRejectsHostileProviderNextURLs(t *testing.T) {
	for _, nextURL := range []string{
		"https://attacker.example/v1/apps/app_1/buildUploads?cursor=provider-secret",
		"https://user@api.appstoreconnect.apple.com/v1/apps/app_1/buildUploads?cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/apps/app_2/buildUploads?cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/apps/app_1/buildUploads?include=build&cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/apps/app_1/buildUploads?cursor=one&cursor=two",
	} {
		t.Run(nextURL, func(t *testing.T) {
			client := &fakeMCPBuildUploadsClient{getUploads: func(context.Context, string, ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
				return &asc.BuildUploadsResponse{Links: asc.Links{Next: nextURL}}, nil
			}}
			result := toolResult(t, invoke(t, newBuildUploadsTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_builds_uploads_list", map[string]any{"app_id": "app_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "provider-secret") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestBuildUploadsListRejectsInvalidInputBeforeAuthorizationCredentialOrAudit(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newBuildUploadsTestServer(t, testOptionsWith(resolver, authorizer, audit), &fakeMCPBuildUploadsClient{})
	factoryCalls := 0
	server.buildUploadsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildUploadsClient, error) {
		factoryCalls++
		return &fakeMCPBuildUploadsClient{}, nil
	}
	for _, arguments := range []map[string]any{
		{},
		{"app_id": "."},
		{"app_id": "app_1", "platforms": []string{"ios"}},
		{"app_id": "app_1", "cf_bundle_short_versions": []string{"1.0\u202esecret"}},
		{"app_id": "app_1", "states": []string{"uploaded"}},
		{"app_id": "app_1", "sort": "createdDate"},
		{"app_id": "app_1", "cursor": "x", "limit": 1},
		{"app_id": "app_1", "next": "https://attacker.example"},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	if resolver.callCount() != 0 || authorizer.callCount() != 0 || factoryCalls != 0 || len(audit.records()) != 0 {
		t.Fatalf("resolver=%d authorizer=%d factory=%d audit=%#v", resolver.callCount(), authorizer.callCount(), factoryCalls, audit.records())
	}
}

func TestBuildUploadsListChecksAppScopeBeforeFactoryOrProvider(t *testing.T) {
	scope, err := NewAppScope(false, []string{"app_2"})
	if err != nil {
		t.Fatalf("NewAppScope() error = %v", err)
	}
	lease := newFakeLease()
	lease.scope = scope
	resolver := &fakeResolver{lease: lease}
	client := &fakeMCPBuildUploadsClient{getUploads: func(context.Context, string, ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
		t.Fatal("provider called despite app scope denial")
		return nil, nil
	}}
	server := newBuildUploadsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), client)
	factoryCalls := 0
	server.buildUploadsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildUploadsClient, error) {
		factoryCalls++
		return client, nil
	}

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_list", map[string]any{"app_id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) {
		t.Fatalf("result = %#v", result)
	}
	if resolver.callCount() != 1 || factoryCalls != 0 {
		t.Fatalf("resolver calls = %d, factory calls = %d", resolver.callCount(), factoryCalls)
	}
}

func TestBuildUploadsListRejectsUnsafeOrOversizedProviderData(t *testing.T) {
	tests := map[string]*asc.BuildUploadsResponse{
		"wrong platform": &asc.BuildUploadsResponse{Data: []asc.Resource[asc.BuildUploadAttributes]{{Type: asc.ResourceTypeBuildUploads, ID: "upload_1", Attributes: asc.BuildUploadAttributes{CFBundleShortVersionString: "1.0", CFBundleVersion: "42", Platform: "ANDROID"}}}},
		"bidi text":      &asc.BuildUploadsResponse{Data: []asc.Resource[asc.BuildUploadAttributes]{{Type: asc.ResourceTypeBuildUploads, ID: "upload_1", Attributes: asc.BuildUploadAttributes{CFBundleShortVersionString: "1.0\u202esecret", CFBundleVersion: "42", Platform: asc.PlatformIOS}}}},
		"bad date":       &asc.BuildUploadsResponse{Data: []asc.Resource[asc.BuildUploadAttributes]{{Type: asc.ResourceTypeBuildUploads, ID: "upload_1", Attributes: asc.BuildUploadAttributes{CFBundleShortVersionString: "1.0", CFBundleVersion: "42", Platform: asc.PlatformIOS, CreatedDate: stringPointer("DATE_CANARY")}}}},
		"bad state":      &asc.BuildUploadsResponse{Data: []asc.Resource[asc.BuildUploadAttributes]{{Type: asc.ResourceTypeBuildUploads, ID: "upload_1", Attributes: asc.BuildUploadAttributes{CFBundleShortVersionString: "1.0", CFBundleVersion: "42", Platform: asc.PlatformIOS, State: &asc.AppMediaAssetState{State: stringPointer("UNKNOWN")}}}}},
		"too many":       &asc.BuildUploadsResponse{Data: make([]asc.Resource[asc.BuildUploadAttributes], maxBuildUploadsResponseItems+1)},
	}
	for name, response := range tests {
		t.Run(name, func(t *testing.T) {
			client := &fakeMCPBuildUploadsClient{getUploads: func(context.Context, string, ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
				return response, nil
			}}
			result := toolResult(t, invoke(t, newBuildUploadsTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_builds_uploads_list", map[string]any{"app_id": "app_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "CANARY") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestBuildUploadsViewProvesMembershipAndMapsOnlySafeFields(t *testing.T) {
	state := "COMPLETE"
	created := "2026-08-29T12:00:00Z"
	uploaded := "2026-08-29T12:01:00Z"
	client := &fakeMCPBuildUploadsClient{
		getLinkages: func(_ context.Context, appID string, _ ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
			if appID != "app_1" {
				t.Fatalf("app ID = %q", appID)
			}
			return &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuildUploads, ID: "upload_1"}}}, nil
		},
		getUpload: func(_ context.Context, uploadID string) (*asc.BuildUploadResponse, error) {
			if uploadID != "upload_1" {
				t.Fatalf("upload ID = %q", uploadID)
			}
			return &asc.BuildUploadResponse{Data: asc.Resource[asc.BuildUploadAttributes]{
				Type: asc.ResourceTypeBuildUploads,
				ID:   "upload_1",
				Attributes: asc.BuildUploadAttributes{
					CFBundleShortVersionString: "1.2.3",
					CFBundleVersion:            "42",
					Platform:                   asc.PlatformIOS,
					State:                      &asc.AppMediaAssetState{State: &state, Errors: []asc.StateDetail{{Description: "ERROR_CANARY"}}},
					CreatedDate:                &created,
					UploadedDate:               &uploaded,
				},
				Relationships: json.RawMessage(`{"build":{"CANARY":"RELATIONSHIP_CANARY"}}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}}, nil
		},
	}

	result := toolResult(t, invoke(t, newBuildUploadsTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_builds_uploads_view", map[string]any{"app_id": "app_1", "upload_id": "upload_1"}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ViewBuildUploadOutput
	decodeStructured(t, result.StructuredContent, &output)
	if output.BuildUpload.ID != "upload_1" || output.BuildUpload.CFBundleVersion != "42" || output.BuildUpload.State != "COMPLETE" {
		t.Fatalf("output = %#v", output)
	}
	for _, unsafe := range []string{"ERROR_CANARY", "RELATIONSHIP_CANARY", "LINK_CANARY", "relationships", "links"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestBuildUploadsViewUsesBoundedMembershipRequestBeforeDetail(t *testing.T) {
	requests := make([]string, 0, 2)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		body := `{"data":{"type":"buildUploads","id":"upload_1","attributes":{"cfBundleShortVersionString":"1.0","cfBundleVersion":"42","platform":"IOS"}}}`
		if request.URL.Path == "/v1/apps/app_1/relationships/buildUploads" {
			body = `{"data":[{"type":"buildUploads","id":"upload_1"}],"links":{}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})
	server := newBuildUploadsTestServer(t, testOptions(), client)
	server.buildUploadsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildUploadsClient, error) { return client, nil }
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_view", map[string]any{"app_id": "app_1", "upload_id": "upload_1"}))
	if result.IsError {
		t.Fatalf("result = %#v", result)
	}
	if got, want := strings.Join(requests, ","), "https://api.appstoreconnect.apple.com/v1/apps/app_1/relationships/buildUploads?limit=200,https://api.appstoreconnect.apple.com/v1/buildUploads/upload_1"; got != want {
		t.Fatalf("provider requests = %q, want %q", got, want)
	}
}

func TestBuildUploadsViewRejectsInvalidInputBeforeAuthorizationCredentialOrAudit(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newBuildUploadsTestServer(t, testOptionsWith(resolver, authorizer, audit), &fakeMCPBuildUploadsClient{})
	factoryCalls := 0
	server.buildUploadsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildUploadsClient, error) {
		factoryCalls++
		return &fakeMCPBuildUploadsClient{}, nil
	}
	for _, arguments := range []map[string]any{
		{}, {"app_id": "app_1"}, {"app_id": ".", "upload_id": "upload_1"}, {"app_id": "app_1", "upload_id": "upload?cursor=escape"}, {"app_id": "app_1", "upload_id": "upload_1", "include": "build"},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_view", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	if resolver.callCount() != 0 || authorizer.callCount() != 0 || factoryCalls != 0 || len(audit.records()) != 0 {
		t.Fatalf("resolver=%d authorizer=%d factory=%d audit=%#v", resolver.callCount(), authorizer.callCount(), factoryCalls, audit.records())
	}
}

func TestBuildUploadsViewFailsClosedOnMalformedMembershipOrDetail(t *testing.T) {
	validMembership := &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuildUploads, ID: "upload_1"}}}
	validUpload := &asc.BuildUploadResponse{Data: asc.Resource[asc.BuildUploadAttributes]{Type: asc.ResourceTypeBuildUploads, ID: "upload_1", Attributes: asc.BuildUploadAttributes{CFBundleShortVersionString: "1.0", CFBundleVersion: "42", Platform: asc.PlatformIOS}}}
	for _, test := range []struct {
		name       string
		membership *asc.LinkagesResponse
		upload     *asc.BuildUploadResponse
	}{
		{"missing membership", nil, validUpload},
		{"wrong membership type", &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuilds, ID: "upload_1"}}}, validUpload},
		{"malformed membership ID", &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuildUploads, ID: "upload?canary"}}}, validUpload},
		{"different membership", &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuildUploads, ID: "upload_2"}}}, validUpload},
		{"too many membership links", &asc.LinkagesResponse{Data: make([]asc.ResourceData, maxBuildUploadsResponseItems+1)}, validUpload},
		{"missing detail", validMembership, nil},
		{"wrong detail type", validMembership, &asc.BuildUploadResponse{Data: asc.Resource[asc.BuildUploadAttributes]{Type: asc.ResourceTypeBuilds, ID: "upload_1"}}},
		{"wrong detail ID", validMembership, &asc.BuildUploadResponse{Data: asc.Resource[asc.BuildUploadAttributes]{Type: asc.ResourceTypeBuildUploads, ID: "upload_2"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			audit := &fakeAudit{}
			detailCalls := 0
			client := &fakeMCPBuildUploadsClient{
				getLinkages: func(context.Context, string, ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
					return test.membership, nil
				},
				getUpload: func(context.Context, string) (*asc.BuildUploadResponse, error) {
					detailCalls++
					return test.upload, nil
				},
			}
			result := toolResult(t, invoke(t, newBuildUploadsTestServer(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), client), testPrincipal, "tools/call", "asc_builds_uploads_view", map[string]any{"app_id": "app_1", "upload_id": "upload_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) {
				t.Fatalf("result = %#v", result)
			}
			if test.membership == nil || len(test.membership.Data) != 1 || test.membership.Data[0].Type != asc.ResourceTypeBuildUploads || test.membership.Data[0].ID != "upload_1" {
				if detailCalls != 0 {
					t.Fatalf("detail calls = %d, want 0 after failed membership", detailCalls)
				}
			}
			records := audit.records()
			if len(records) != 1 || records[0].Operation != buildsUploadsViewOperation || records[0].Code != string(codeProviderFailed) {
				t.Fatalf("audit records = %#v", records)
			}
		})
	}
}

func TestBuildUploadsViewChecksAppScopeAndAudits(t *testing.T) {
	scope, err := NewAppScope(false, []string{"app_2"})
	if err != nil {
		t.Fatalf("NewAppScope() error = %v", err)
	}
	lease := newFakeLease()
	lease.scope = scope
	resolver := &recordingBuildResolver{lease: lease}
	client := &fakeMCPBuildUploadsClient{getLinkages: func(context.Context, string, ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
		t.Fatal("provider called despite app scope denial")
		return nil, nil
	}}
	server := newBuildUploadsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), client)
	factoryCalls := 0
	server.buildUploadsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildUploadsClient, error) {
		factoryCalls++
		return client, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_uploads_view", map[string]any{"app_id": "app_1", "upload_id": "upload_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) || factoryCalls != 0 {
		t.Fatalf("result=%#v factory=%d", result, factoryCalls)
	}
	requests := resolver.recordedRequests()
	if len(requests) != 1 || requests[0].Operation != buildsUploadsViewOperation || requests[0].AppID != "app_1" || requests[0].CredentialKind != CredentialKindASCAPI || requests[0].OperationClass != OperationClassRead {
		t.Fatalf("credential requests = %#v", requests)
	}
}

func TestBuildUploadsRejectTypedNilFactoryClient(t *testing.T) {
	server := newBuildUploadsTestServer(t, testOptions(), &fakeMCPBuildUploadsClient{})
	server.buildUploadsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildUploadsClient, error) {
		var typedNil *fakeMCPBuildUploadsClient
		return typedNil, nil
	}
	for name, arguments := range map[string]map[string]any{
		"list": {"app_id": "app_1"},
		"view": {"app_id": "app_1", "upload_id": "upload_1"},
	} {
		t.Run(name, func(t *testing.T) {
			tool := "asc_builds_uploads_" + name
			result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", tool, arguments))
			if !result.IsError || !strings.Contains(result.text(), string(codeCredentialInvalid)) {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestBuildUploadsViewCancellationReachesProviderAndAudits(t *testing.T) {
	started := make(chan struct{})
	client := &fakeMCPBuildUploadsClient{getLinkages: func(ctx context.Context, _ string, _ ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	lease := newFakeLease()
	audit := &fakeAudit{}
	server := newBuildUploadsTestServer(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), client)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	finished := make(chan error, 1)
	go func() {
		response, err := invokeRequest(server, ctx, testPrincipal, "tools/call", "asc_builds_uploads_view", map[string]any{"app_id": "app_1", "upload_id": "upload_1"})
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
		if len(records) != 1 || records[0].Operation != buildsUploadsViewOperation || records[0].Code != string(codeProviderFailed) {
			t.Fatalf("audit records = %#v", records)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request did not finish after cancellation")
	}
}

func stringPointer(value string) *string {
	return &value
}
