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

type fakeMCPVersionsClient struct {
	getVersions func(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error)
	getVersion  func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error)
}

func (c *fakeMCPVersionsClient) GetAppStoreVersions(ctx context.Context, appID string, options ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
	if c.getVersions == nil {
		return &asc.AppStoreVersionsResponse{}, nil
	}
	return c.getVersions(ctx, appID, options...)
}

func (c *fakeMCPVersionsClient) GetAppStoreVersion(ctx context.Context, versionID string, options ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
	if c.getVersion == nil {
		return &asc.AppStoreVersionResponse{}, nil
	}
	return c.getVersion(ctx, versionID, options...)
}

func newVersionsTestServer(t *testing.T, options Options, client operations.VersionsClient) *server {
	t.Helper()
	server, err := newServer(options)
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	server.versionsClientFactory = func(_ string, _ string, _ []byte, _ time.Duration) (operations.VersionsClient, error) {
		return client, nil
	}
	return server
}

func TestVersionsToolsDiscoveryIsStrictAndReadOnly(t *testing.T) {
	server := newVersionsTestServer(t, testOptions(), &fakeMCPVersionsClient{})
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
	})
	for _, tool := range result.Result.Tools {
		tools[tool.Name] = struct {
			Annotations  map[string]any
			InputSchema  map[string]any
			OutputSchema map[string]any
		}{tool.Annotations, tool.InputSchema, tool.OutputSchema}
	}
	list, ok := tools["asc_versions_list"]
	if !ok {
		t.Fatalf("asc_versions_list absent from %#v", result.Result.Tools)
	}
	view, ok := tools["asc_versions_view"]
	if !ok {
		t.Fatalf("asc_versions_view absent from %#v", result.Result.Tools)
	}
	for name, tool := range map[string]struct {
		Annotations  map[string]any
		InputSchema  map[string]any
		OutputSchema map[string]any
	}{"list": list, "view": view} {
		if tool.Annotations["readOnlyHint"] != true || tool.Annotations["idempotentHint"] != true || tool.Annotations["destructiveHint"] != false || tool.Annotations["openWorldHint"] != true {
			t.Fatalf("%s annotations = %#v", name, tool.Annotations)
		}
		if tool.InputSchema["additionalProperties"] != false || tool.OutputSchema["additionalProperties"] != false {
			t.Fatalf("%s schema is not strict: input=%#v output=%#v", name, tool.InputSchema, tool.OutputSchema)
		}
	}
	listProperties, ok := list.InputSchema["properties"].(map[string]any)
	if !ok || len(listProperties) != 6 {
		t.Fatalf("list properties = %#v", list.InputSchema["properties"])
	}
	for _, field := range []string{"app_id", "platforms", "version_strings", "states", "limit", "cursor"} {
		if _, ok := listProperties[field]; !ok {
			t.Fatalf("missing list property %q", field)
		}
	}
	for _, field := range []string{"latest", "paginate", "next", "include", "include_sensitive", "output", "app", "argv", "url", "path"} {
		if _, ok := listProperties[field]; ok {
			t.Fatalf("unexpected list property %q", field)
		}
	}
	if listProperties["limit"].(map[string]any)["minimum"] != float64(1) || listProperties["limit"].(map[string]any)["maximum"] != float64(maxVersionsResponseItems) {
		t.Fatalf("limit schema = %#v", listProperties["limit"])
	}
	viewProperties, ok := view.InputSchema["properties"].(map[string]any)
	if !ok || len(viewProperties) != 2 {
		t.Fatalf("view properties = %#v", view.InputSchema["properties"])
	}
	for _, field := range []string{"app_id", "version_id"} {
		if property, ok := viewProperties[field].(map[string]any); !ok || property["minLength"] != float64(1) || property["maxLength"] != float64(asc.MaxStableIdentifierLength) {
			t.Fatalf("view %s schema = %#v", field, viewProperties[field])
		}
	}
	versionsSchema, ok := list.OutputSchema["properties"].(map[string]any)["versions"].(map[string]any)
	if !ok || versionsSchema["maxItems"] != float64(maxVersionsResponseItems) {
		t.Fatalf("list output schema = %#v", list.OutputSchema)
	}
	item, ok := versionsSchema["items"].(map[string]any)
	if !ok {
		t.Fatalf("version item schema = %#v", versionsSchema)
	}
	itemProperties, ok := item["properties"].(map[string]any)
	if !ok || itemProperties["id"].(map[string]any)["maxLength"] != float64(asc.MaxStableIdentifierLength) || itemProperties["platform"].(map[string]any)["enum"] == nil || itemProperties["state"].(map[string]any)["maxLength"] != float64(maxVersionTextLength) {
		t.Fatalf("version output properties = %#v", item)
	}
}

func TestVersionsListMapsOnlySafeFieldsAndSealsBoundCursor(t *testing.T) {
	attributes := asc.AppStoreVersionAttributes{
		VersionString:       "1.2.3",
		Platform:            asc.PlatformIOS,
		AppStoreState:       "READY_FOR_SALE",
		AppVersionState:     "READY_FOR_DISTRIBUTION",
		Copyright:           "Copyright 2026 Example",
		CreatedDate:         "2026-08-29T12:00:00Z",
		ReleaseType:         "MANUAL",
		EarliestReleaseDate: "2026-09-01T12:00:00Z",
	}
	client := &fakeMCPVersionsClient{getVersions: func(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
		return &asc.AppStoreVersionsResponse{
			Data: []asc.Resource[asc.AppStoreVersionAttributes]{{
				Type:          asc.ResourceTypeAppStoreVersions,
				ID:            "version_1",
				Attributes:    attributes,
				Relationships: json.RawMessage(`{"app":"RELATIONSHIP_CANARY"}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}},
			Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`),
			Links:    asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps/app_1/appStoreVersions?filter%5Bplatform%5D=IOS&cursor=provider-secret"},
		}, nil
	}}
	server := newVersionsTestServer(t, testOptions(), client)

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_list", map[string]any{"app_id": "app_1", "platforms": []string{"IOS"}}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ListVersionsOutput
	decodeStructured(t, result.StructuredContent, &output)
	if len(output.Versions) != 1 {
		t.Fatalf("output = %#v", output)
	}
	version := output.Versions[0]
	if version.ID != "version_1" || version.VersionString != "1.2.3" || version.Platform != "IOS" || version.State != "READY_FOR_DISTRIBUTION" || version.CreatedDate != "2026-08-29T12:00:00Z" {
		t.Fatalf("version = %#v", version)
	}
	if output.Cursor == "" || strings.Contains(output.Cursor, "provider-secret") || strings.Contains(output.Cursor, "api.appstoreconnect") {
		t.Fatalf("opaque cursor = %q", output.Cursor)
	}
	if nextURL, err := server.cursors.openBound(testPrincipal, versionsListOperation, "app_1", output.Cursor); err != nil || !strings.Contains(nextURL, "provider-secret") {
		t.Fatalf("cursor open = %q, %v", nextURL, err)
	}
	for _, unsafe := range []string{"RELATIONSHIP_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "provider-secret", "relationships", "links", "included"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestVersionsListCursorBindingAndSecondPage(t *testing.T) {
	const nextURL = "https://api.appstoreconnect.apple.com/v1/apps/app_1/appStoreVersions?filter%5Bplatform%5D=IOS&cursor=provider-secret"
	requests := make([]string, 0, 2)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		body := `{"data":[],"links":{"next":"` + nextURL + `"}}`
		if len(requests) == 2 {
			body = `{"data":[{"type":"appStoreVersions","id":"version_2","attributes":{"versionString":"2.0","platform":"IOS"}}],"links":{}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})
	server := newVersionsTestServer(t, testOptions(), client)
	server.versionsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionsClient, error) {
		return client, nil
	}

	first := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_list", map[string]any{"app_id": "app_1", "platforms": []string{"IOS"}}))
	if first.IsError {
		t.Fatalf("first page = %#v", first)
	}
	var firstOutput ListVersionsOutput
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
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	second := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_list", map[string]any{"app_id": "app_1", "cursor": firstOutput.Cursor}))
	if second.IsError {
		t.Fatalf("second page = %#v", second)
	}
	var secondOutput ListVersionsOutput
	decodeStructured(t, second.StructuredContent, &secondOutput)
	if len(secondOutput.Versions) != 1 || secondOutput.Versions[0].ID != "version_2" || secondOutput.Cursor != "" {
		t.Fatalf("second output = %#v", secondOutput)
	}
	if len(requests) != 2 || requests[0] != "https://api.appstoreconnect.apple.com/v1/apps/app_1/appStoreVersions?filter%5Bplatform%5D=IOS" || requests[1] != nextURL {
		t.Fatalf("provider requests = %#v", requests)
	}
}

func TestVersionsListRejectsHostileProviderNextURLs(t *testing.T) {
	for _, nextURL := range []string{
		"https://attacker.example/v1/apps/app_1/appStoreVersions?cursor=provider-secret",
		"https://user@api.appstoreconnect.apple.com/v1/apps/app_1/appStoreVersions?cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/apps/app_2/appStoreVersions?cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/apps/app_1/appStoreVersions?include=app&cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/apps/app_1/appStoreVersions?cursor=one&cursor=two",
	} {
		t.Run(nextURL, func(t *testing.T) {
			client := &fakeMCPVersionsClient{getVersions: func(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
				return &asc.AppStoreVersionsResponse{Links: asc.Links{Next: nextURL}}, nil
			}}
			result := toolResult(t, invoke(t, newVersionsTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_versions_list", map[string]any{"app_id": "app_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "provider-secret") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestVersionsListRejectsInvalidInputBeforeAuthorizationCredentialOrAudit(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newVersionsTestServer(t, testOptionsWith(resolver, authorizer, audit), &fakeMCPVersionsClient{})
	factoryCalls := 0
	server.versionsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionsClient, error) {
		factoryCalls++
		return &fakeMCPVersionsClient{}, nil
	}
	for _, arguments := range []map[string]any{
		{},
		{"app_id": "."},
		{"app_id": "app_1", "platforms": []string{"ios"}},
		{"app_id": "app_1", "version_strings": []string{"1.2.3\u202esecret"}},
		{"app_id": "app_1", "states": []string{"READY_FOR_SALE", "READY_FOR_DISTRIBUTION"}},
		{"app_id": "app_1", "cursor": "x", "limit": 1},
		{"app_id": "app_1", "latest": true},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	if resolver.callCount() != 0 || authorizer.callCount() != 0 || factoryCalls != 0 || len(audit.records()) != 0 {
		t.Fatalf("resolver=%d authorizer=%d factory=%d audit=%#v", resolver.callCount(), authorizer.callCount(), factoryCalls, audit.records())
	}
}

func TestVersionsListChecksAppScopeBeforeFactoryOrProvider(t *testing.T) {
	scope, err := NewAppScope(false, []string{"app_2"})
	if err != nil {
		t.Fatalf("NewAppScope() error = %v", err)
	}
	lease := newFakeLease()
	lease.scope = scope
	resolver := &fakeResolver{lease: lease}
	client := &fakeMCPVersionsClient{getVersions: func(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
		t.Fatal("provider called despite app scope denial")
		return nil, nil
	}}
	server := newVersionsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), client)
	factoryCalls := 0
	server.versionsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionsClient, error) {
		factoryCalls++
		return client, nil
	}

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_list", map[string]any{"app_id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) {
		t.Fatalf("result = %#v", result)
	}
	if resolver.callCount() != 1 || factoryCalls != 0 {
		t.Fatalf("resolver calls = %d, factory calls = %d", resolver.callCount(), factoryCalls)
	}
}

func TestVersionsListRejectsUnsafeProviderVersion(t *testing.T) {
	for name, attributes := range map[string]asc.AppStoreVersionAttributes{
		"wrong platform": {VersionString: "1.0", Platform: "ANDROID"},
		"bidi text":      {VersionString: "1.0\u202esecret", Platform: asc.PlatformIOS},
		"bad date":       {VersionString: "1.0", Platform: asc.PlatformIOS, CreatedDate: "DATE_CANARY"},
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeMCPVersionsClient{getVersions: func(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
				return &asc.AppStoreVersionsResponse{Data: []asc.Resource[asc.AppStoreVersionAttributes]{{Type: asc.ResourceTypeAppStoreVersions, ID: "version_1", Attributes: attributes}}}, nil
			}}
			result := toolResult(t, invoke(t, newVersionsTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_versions_list", map[string]any{"app_id": "app_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "CANARY") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestVersionsViewProvesOwnershipAndMapsOnlySafeFields(t *testing.T) {
	attributes := asc.AppStoreVersionAttributes{VersionString: "1.2.3", Platform: asc.PlatformIOS, AppStoreState: "READY_FOR_SALE", CreatedDate: "2026-08-29T12:00:00Z"}
	client := &fakeMCPVersionsClient{getVersion: func(_ context.Context, versionID string, _ ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
		if versionID != "version_1" {
			t.Fatalf("GetAppStoreVersion(%q)", versionID)
		}
		return &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{
			Type:          asc.ResourceTypeAppStoreVersions,
			ID:            "version_1",
			Attributes:    attributes,
			Relationships: json.RawMessage(`{"app":{"data":{"type":"apps","id":"app_1"}},"review":{"CANARY":"SECRET"}}`),
			Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
		}, Included: json.RawMessage(`[{"type":"apps","id":"app_1","attributes":{"name":"APP_CANARY"}}]`)}, nil
	}}

	result := toolResult(t, invoke(t, newVersionsTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_versions_view", map[string]any{"app_id": "app_1", "version_id": "version_1"}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ViewVersionOutput
	decodeStructured(t, result.StructuredContent, &output)
	if output.Version.ID != "version_1" || output.Version.State != "READY_FOR_SALE" || output.Version.VersionString != "1.2.3" {
		t.Fatalf("output = %#v", output)
	}
	for _, unsafe := range []string{"SECRET", "LINK_CANARY", "APP_CANARY", "relationships", "links", "included"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestVersionsViewUsesExactIncludedAppRequest(t *testing.T) {
	requests := make([]string, 0, 1)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"data":{"type":"appStoreVersions","id":"version_1","attributes":{"versionString":"1.0","platform":"IOS"},"relationships":{"app":{"data":{"type":"apps","id":"app_1"}}},"links":{"self":"PROVIDER_CANARY"}},"included":[{"type":"apps","id":"app_1"}]}`)), Request: request}, nil
	})
	server := newVersionsTestServer(t, testOptions(), client)
	server.versionsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionsClient, error) { return client, nil }
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_view", map[string]any{"app_id": "app_1", "version_id": "version_1"}))
	if result.IsError {
		t.Fatalf("result = %#v", result)
	}
	if got, want := strings.Join(requests, ","), "https://api.appstoreconnect.apple.com/v1/appStoreVersions/version_1?include=app"; got != want {
		t.Fatalf("provider requests = %q, want %q", got, want)
	}
}

func TestVersionsViewRejectsInvalidInputBeforeAuthorizationCredentialOrAudit(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newVersionsTestServer(t, testOptionsWith(resolver, authorizer, audit), &fakeMCPVersionsClient{})
	factoryCalls := 0
	server.versionsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionsClient, error) {
		factoryCalls++
		return &fakeMCPVersionsClient{}, nil
	}
	for _, arguments := range []map[string]any{
		{}, {"app_id": "app_1"}, {"app_id": ".", "version_id": "version_1"}, {"app_id": "app_1", "version_id": "version?cursor=escape"}, {"app_id": "app_1", "version_id": "version_1", "include": "app"},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_view", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	if resolver.callCount() != 0 || authorizer.callCount() != 0 || factoryCalls != 0 || len(audit.records()) != 0 {
		t.Fatalf("resolver=%d authorizer=%d factory=%d audit=%#v", resolver.callCount(), authorizer.callCount(), factoryCalls, audit.records())
	}
}

func TestVersionsViewFailsClosedOnMalformedOwnership(t *testing.T) {
	validRelationship := json.RawMessage(`{"app":{"data":{"type":"apps","id":"app_1"}}}`)
	tests := []struct {
		name     string
		response *asc.AppStoreVersionResponse
	}{
		{"missing", nil},
		{"wrong type", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeApps, ID: "version_1", Relationships: validRelationship}}},
		{"wrong ID", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version_2", Relationships: validRelationship}}},
		{"missing relationship", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version_1"}}},
		{"wrong relationship type", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version_1", Relationships: json.RawMessage(`{"app":{"data":{"type":"builds","id":"app_1"}}}`)}}},
		{"wrong app", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version_1", Relationships: json.RawMessage(`{"app":{"data":{"type":"apps","id":"app_2"}}}`)}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			audit := &fakeAudit{}
			client := &fakeMCPVersionsClient{getVersion: func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
				return test.response, nil
			}}
			result := toolResult(t, invoke(t, newVersionsTestServer(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), client), testPrincipal, "tools/call", "asc_versions_view", map[string]any{"app_id": "app_1", "version_id": "version_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) {
				t.Fatalf("result = %#v", result)
			}
			records := audit.records()
			if len(records) != 1 || records[0].Operation != versionsViewOperation || records[0].Code != string(codeProviderFailed) {
				t.Fatalf("audit records = %#v", records)
			}
		})
	}
}

func TestVersionsViewChecksAppScopeAndAudits(t *testing.T) {
	scope, err := NewAppScope(false, []string{"app_2"})
	if err != nil {
		t.Fatalf("NewAppScope() error = %v", err)
	}
	lease := newFakeLease()
	lease.scope = scope
	resolver := &recordingBuildResolver{lease: lease}
	client := &fakeMCPVersionsClient{getVersion: func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
		t.Fatal("provider called despite app scope denial")
		return nil, nil
	}}
	server := newVersionsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), client)
	factoryCalls := 0
	server.versionsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionsClient, error) {
		factoryCalls++
		return client, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_view", map[string]any{"app_id": "app_1", "version_id": "version_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) || factoryCalls != 0 {
		t.Fatalf("result=%#v factory=%d", result, factoryCalls)
	}
	requests := resolver.recordedRequests()
	if len(requests) != 1 || requests[0].Operation != versionsViewOperation || requests[0].AppID != "app_1" || requests[0].CredentialKind != CredentialKindASCAPI || requests[0].OperationClass != OperationClassRead {
		t.Fatalf("credential requests = %#v", requests)
	}
}

func TestVersionsViewRejectsTypedNilFactoryClient(t *testing.T) {
	server := newVersionsTestServer(t, testOptions(), &fakeMCPVersionsClient{})
	server.versionsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionsClient, error) {
		var typedNil *fakeMCPVersionsClient
		return typedNil, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_versions_view", map[string]any{"app_id": "app_1", "version_id": "version_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeCredentialInvalid)) {
		t.Fatalf("result = %#v", result)
	}
}

func TestVersionsViewCancellationReachesProviderAndAudits(t *testing.T) {
	started := make(chan struct{})
	client := &fakeMCPVersionsClient{getVersion: func(ctx context.Context, _ string, _ ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	lease := newFakeLease()
	audit := &fakeAudit{}
	server := newVersionsTestServer(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), client)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	finished := make(chan error, 1)
	go func() {
		response, err := invokeRequest(server, ctx, testPrincipal, "tools/call", "asc_versions_view", map[string]any{"app_id": "app_1", "version_id": "version_1"})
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
		if len(records) != 1 || records[0].Operation != versionsViewOperation || records[0].Code != string(codeProviderFailed) {
			t.Fatalf("audit records = %#v", records)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request did not finish after cancellation")
	}
}
