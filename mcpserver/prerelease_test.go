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

type fakeMCPPreReleaseClient struct {
	getAppVersions func(context.Context, string, ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error)
	getVersion     func(context.Context, string) (*asc.PreReleaseVersionResponse, error)
	getVersionApp  func(context.Context, string) (*asc.AppResponse, error)
	getBuilds      func(context.Context, string, ...asc.PreReleaseVersionBuildsOption) (*asc.BuildsResponse, error)
}

func (c *fakeMCPPreReleaseClient) GetAppPreReleaseVersions(ctx context.Context, appID string, options ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error) {
	if c.getAppVersions == nil {
		return &asc.PreReleaseVersionsResponse{}, nil
	}
	return c.getAppVersions(ctx, appID, options...)
}

func (c *fakeMCPPreReleaseClient) GetPreReleaseVersion(ctx context.Context, versionID string) (*asc.PreReleaseVersionResponse, error) {
	if c.getVersion == nil {
		return &asc.PreReleaseVersionResponse{}, nil
	}
	return c.getVersion(ctx, versionID)
}

func (c *fakeMCPPreReleaseClient) GetPreReleaseVersionApp(ctx context.Context, versionID string) (*asc.AppResponse, error) {
	if c.getVersionApp == nil {
		return &asc.AppResponse{}, nil
	}
	return c.getVersionApp(ctx, versionID)
}

func (c *fakeMCPPreReleaseClient) GetPreReleaseVersionBuilds(ctx context.Context, versionID string, options ...asc.PreReleaseVersionBuildsOption) (*asc.BuildsResponse, error) {
	if c.getBuilds == nil {
		return &asc.BuildsResponse{}, nil
	}
	return c.getBuilds(ctx, versionID, options...)
}

func newPreReleaseTestServer(t *testing.T, options Options, client operations.PreReleaseClient) *server {
	t.Helper()
	server, err := newServer(options)
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	server.preReleaseClientFactory = func(_ string, _ string, _ []byte, _ time.Duration) (operations.PreReleaseClient, error) {
		return client, nil
	}
	return server
}

func TestTestFlightPreReleaseToolsDiscoveryIsStrictAndReadOnly(t *testing.T) {
	server := newPreReleaseTestServer(t, testOptions(), &fakeMCPPreReleaseClient{})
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
	for name, fields := range map[string][]string{
		"asc_testflight_prerelease_list":        {"app_id", "limit", "cursor"},
		"asc_testflight_prerelease_view":        {"app_id", "pre_release_version_id"},
		"asc_testflight_prerelease_builds_list": {"app_id", "pre_release_version_id", "limit", "cursor"},
	} {
		tool, ok := tools[name]
		if !ok {
			t.Fatalf("%s absent from %#v", name, result.Result.Tools)
		}
		if tool.Annotations["readOnlyHint"] != true || tool.Annotations["idempotentHint"] != true || tool.Annotations["destructiveHint"] != false || tool.Annotations["openWorldHint"] != true {
			t.Fatalf("%s annotations = %#v", name, tool.Annotations)
		}
		if tool.InputSchema["additionalProperties"] != false || tool.OutputSchema["additionalProperties"] != false {
			t.Fatalf("%s schema is not strict: input=%#v output=%#v", name, tool.InputSchema, tool.OutputSchema)
		}
		properties, ok := tool.InputSchema["properties"].(map[string]any)
		if !ok || len(properties) != len(fields) {
			t.Fatalf("%s properties = %#v", name, tool.InputSchema["properties"])
		}
		for _, field := range fields {
			property, ok := properties[field].(map[string]any)
			if !ok {
				t.Fatalf("%s is missing %q", name, field)
			}
			if field == "app_id" || field == "pre_release_version_id" {
				if property["minLength"] != float64(1) || property["maxLength"] != float64(asc.MaxStableIdentifierLength) {
					t.Fatalf("%s %s schema = %#v", name, field, property)
				}
			}
		}
		for _, field := range []string{"platform", "version", "next", "paginate", "include", "output", "argv", "url", "path"} {
			if _, ok := properties[field]; ok {
				t.Fatalf("%s unexpectedly exposes %q", name, field)
			}
		}
	}
	listOutput := tools["asc_testflight_prerelease_list"].OutputSchema["properties"].(map[string]any)
	versions, ok := listOutput["pre_release_versions"].(map[string]any)
	if !ok || versions["maxItems"] != float64(maxPreReleaseResponseItems) {
		t.Fatalf("list output = %#v", listOutput)
	}
	viewOutput := tools["asc_testflight_prerelease_view"].OutputSchema["properties"].(map[string]any)
	if _, ok := viewOutput["pre_release_version"]; !ok || len(viewOutput) != 1 {
		t.Fatalf("view output = %#v", viewOutput)
	}
	buildsOutput := tools["asc_testflight_prerelease_builds_list"].OutputSchema["properties"].(map[string]any)
	if _, ok := buildsOutput["builds"]; !ok || len(buildsOutput) != 2 {
		t.Fatalf("builds output = %#v", buildsOutput)
	}
}

func TestTestFlightPreReleaseListMapsOnlySafeFieldsAndSealsBoundCursor(t *testing.T) {
	client := &fakeMCPPreReleaseClient{getAppVersions: func(context.Context, string, ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error) {
		return &asc.PreReleaseVersionsResponse{
			Data: []asc.PreReleaseVersion{{
				Type:          asc.ResourceTypePreReleaseVersions,
				ID:            "pre_release_1",
				Attributes:    asc.PreReleaseVersionAttributes{Version: "1.2.3", Platform: asc.PlatformIOS},
				Relationships: json.RawMessage(`{"app":"RELATIONSHIP_CANARY"}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}},
			Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`),
			Links:    asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps/app_1/preReleaseVersions?cursor=provider-secret"},
		}, nil
	}}
	server := newPreReleaseTestServer(t, testOptions(), client)
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_list", map[string]any{"app_id": "app_1"}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ListPreReleaseVersionsOutput
	decodeStructured(t, result.StructuredContent, &output)
	if len(output.PreReleaseVersions) != 1 || output.PreReleaseVersions[0].ID != "pre_release_1" || output.PreReleaseVersions[0].Version != "1.2.3" || output.PreReleaseVersions[0].Platform != "IOS" {
		t.Fatalf("output = %#v", output)
	}
	if output.Cursor == "" || strings.Contains(output.Cursor, "provider-secret") || strings.Contains(output.Cursor, "api.appstoreconnect") {
		t.Fatalf("opaque cursor = %q", output.Cursor)
	}
	if nextURL, err := server.cursors.openBound(testPrincipal, testFlightPreReleaseListOperation, "app_1", output.Cursor); err != nil || !strings.Contains(nextURL, "provider-secret") {
		t.Fatalf("cursor open = %q, %v", nextURL, err)
	}
	for _, unsafe := range []string{"RELATIONSHIP_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "provider-secret", "relationships", "links", "included"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestTestFlightPreReleaseListCursorBindingAndExactSecondPage(t *testing.T) {
	const nextURL = "https://api.appstoreconnect.apple.com/v1/apps/app_1/preReleaseVersions?cursor=provider-secret"
	requests := make([]string, 0, 2)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		body := `{"data":[],"links":{"next":"` + nextURL + `"}}`
		if len(requests) == 2 {
			body = `{"data":[{"type":"preReleaseVersions","id":"pre_release_2","attributes":{"version":"2.0","platform":"IOS"}}],"links":{}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})
	server := newPreReleaseTestServer(t, testOptions(), client)
	server.preReleaseClientFactory = func(string, string, []byte, time.Duration) (operations.PreReleaseClient, error) { return client, nil }

	first := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_list", map[string]any{"app_id": "app_1"}))
	if first.IsError {
		t.Fatalf("first page = %#v", first)
	}
	var firstOutput ListPreReleaseVersionsOutput
	decodeStructured(t, first.StructuredContent, &firstOutput)
	if firstOutput.Cursor == "" {
		t.Fatal("first cursor is empty")
	}
	for _, arguments := range []map[string]any{
		{"app_id": "app_2", "cursor": firstOutput.Cursor},
		{"app_id": "app_1", "cursor": firstOutput.Cursor, "limit": 1},
		{"app_id": "app_1", "cursor": firstOutput.Cursor + "x"},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	second := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_list", map[string]any{"app_id": "app_1", "cursor": firstOutput.Cursor}))
	if second.IsError {
		t.Fatalf("second page = %#v", second)
	}
	var secondOutput ListPreReleaseVersionsOutput
	decodeStructured(t, second.StructuredContent, &secondOutput)
	if len(secondOutput.PreReleaseVersions) != 1 || secondOutput.PreReleaseVersions[0].ID != "pre_release_2" || secondOutput.Cursor != "" {
		t.Fatalf("second output = %#v", secondOutput)
	}
	if got, want := strings.Join(requests, ","), "https://api.appstoreconnect.apple.com/v1/apps/app_1/preReleaseVersions,"+nextURL; got != want {
		t.Fatalf("provider requests = %q, want %q", got, want)
	}
}

func TestTestFlightPreReleaseListRejectsHostileProviderData(t *testing.T) {
	for name, response := range map[string]*asc.PreReleaseVersionsResponse{
		"other host next": {Links: asc.Links{Next: "https://attacker.example/v1/apps/app_1/preReleaseVersions?cursor=provider-secret"}},
		"wrong app next":  {Links: asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps/app_2/preReleaseVersions?cursor=provider-secret"}},
		"unsafe version":  {Data: []asc.PreReleaseVersion{{Type: asc.ResourceTypePreReleaseVersions, ID: "pre_release_1", Attributes: asc.PreReleaseVersionAttributes{Version: "1.0\u202esecret", Platform: asc.PlatformIOS}}}},
		"control version": {Data: []asc.PreReleaseVersion{{Type: asc.ResourceTypePreReleaseVersions, ID: "pre_release_1", Attributes: asc.PreReleaseVersionAttributes{Version: "1.0\x1b[31m", Platform: asc.PlatformIOS}}}},
		"wrong type":      {Data: []asc.PreReleaseVersion{{Type: asc.ResourceTypeBuilds, ID: "pre_release_1", Attributes: asc.PreReleaseVersionAttributes{Version: "1.0", Platform: asc.PlatformIOS}}}},
		"oversized ID":    {Data: []asc.PreReleaseVersion{{Type: asc.ResourceTypePreReleaseVersions, ID: strings.Repeat("a", asc.MaxStableIdentifierLength+1), Attributes: asc.PreReleaseVersionAttributes{Version: "1.0", Platform: asc.PlatformIOS}}}},
		"wrong platform":  {Data: []asc.PreReleaseVersion{{Type: asc.ResourceTypePreReleaseVersions, ID: "pre_release_1", Attributes: asc.PreReleaseVersionAttributes{Version: "1.0", Platform: "ANDROID"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeMCPPreReleaseClient{getAppVersions: func(context.Context, string, ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error) {
				return response, nil
			}}
			result := toolResult(t, invoke(t, newPreReleaseTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_testflight_prerelease_list", map[string]any{"app_id": "app_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "secret") || strings.Contains(result.text(), "provider-secret") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestTestFlightPreReleaseRejectsInvalidInputBeforeAuthorizationCredentialOrAudit(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newPreReleaseTestServer(t, testOptionsWith(resolver, authorizer, audit), &fakeMCPPreReleaseClient{})
	factoryCalls := 0
	server.preReleaseClientFactory = func(string, string, []byte, time.Duration) (operations.PreReleaseClient, error) {
		factoryCalls++
		return &fakeMCPPreReleaseClient{}, nil
	}
	for _, invocation := range []struct {
		tool      string
		arguments map[string]any
	}{
		{"asc_testflight_prerelease_list", map[string]any{}},
		{"asc_testflight_prerelease_list", map[string]any{"app_id": "."}},
		{"asc_testflight_prerelease_list", map[string]any{"app_id": "app_1", "limit": 201}},
		{"asc_testflight_prerelease_list", map[string]any{"app_id": "app_1", "cursor": "x", "limit": 1}},
		{"asc_testflight_prerelease_list", map[string]any{"app_id": "app_1", "platform": "IOS"}},
		{"asc_testflight_prerelease_view", map[string]any{}},
		{"asc_testflight_prerelease_view", map[string]any{"app_id": "app_1", "pre_release_version_id": "../escape"}},
		{"asc_testflight_prerelease_view", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1", "include": "app"}},
		{"asc_testflight_prerelease_builds_list", map[string]any{"app_id": "app_1"}},
		{"asc_testflight_prerelease_builds_list", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1", "limit": 201}},
		{"asc_testflight_prerelease_builds_list", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1", "cursor": "x", "limit": 1}},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", invocation.tool, invocation.arguments))
		if !result.IsError {
			t.Fatalf("%s %#v result = %#v", invocation.tool, invocation.arguments, result)
		}
	}
	if resolver.callCount() != 0 || authorizer.callCount() != 0 || factoryCalls != 0 || len(audit.records()) != 0 {
		t.Fatalf("resolver=%d authorizer=%d factory=%d audit=%#v", resolver.callCount(), authorizer.callCount(), factoryCalls, audit.records())
	}
}

func TestTestFlightPreReleaseChecksAppScopeBeforeFactoryOrProvider(t *testing.T) {
	scope, err := NewAppScope(false, []string{"app_2"})
	if err != nil {
		t.Fatalf("NewAppScope() error = %v", err)
	}
	lease := newFakeLease()
	lease.scope = scope
	resolver := &fakeResolver{lease: lease}
	client := &fakeMCPPreReleaseClient{getVersionApp: func(context.Context, string) (*asc.AppResponse, error) {
		t.Fatal("provider called despite app scope denial")
		return nil, nil
	}}
	server := newPreReleaseTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), client)
	factoryCalls := 0
	server.preReleaseClientFactory = func(string, string, []byte, time.Duration) (operations.PreReleaseClient, error) {
		factoryCalls++
		return client, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_view", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) || resolver.callCount() != 1 || factoryCalls != 0 {
		t.Fatalf("result=%#v resolver=%d factory=%d", result, resolver.callCount(), factoryCalls)
	}
}

func TestTestFlightPreReleaseViewProvesOwnershipAndMapsOnlySafeFields(t *testing.T) {
	calls := make([]string, 0, 2)
	client := &fakeMCPPreReleaseClient{
		getVersionApp: func(_ context.Context, versionID string) (*asc.AppResponse, error) {
			if versionID != "pre_release_1" {
				t.Fatalf("GetPreReleaseVersionApp(%q)", versionID)
			}
			calls = append(calls, "app")
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app_1", Attributes: asc.AppAttributes{Name: "APP_CANARY"}}}, nil
		},
		getVersion: func(_ context.Context, versionID string) (*asc.PreReleaseVersionResponse, error) {
			if versionID != "pre_release_1" {
				t.Fatalf("GetPreReleaseVersion(%q)", versionID)
			}
			calls = append(calls, "version")
			return &asc.PreReleaseVersionResponse{Data: asc.PreReleaseVersion{
				Type:          asc.ResourceTypePreReleaseVersions,
				ID:            "pre_release_1",
				Attributes:    asc.PreReleaseVersionAttributes{Version: "1.2.3", Platform: asc.PlatformIOS},
				Relationships: json.RawMessage(`{"app":"RELATIONSHIP_CANARY"}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}, Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`)}, nil
		},
	}
	result := toolResult(t, invoke(t, newPreReleaseTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_testflight_prerelease_view", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1"}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ViewPreReleaseVersionOutput
	decodeStructured(t, result.StructuredContent, &output)
	if output.PreReleaseVersion.ID != "pre_release_1" || output.PreReleaseVersion.Version != "1.2.3" || output.PreReleaseVersion.Platform != "IOS" {
		t.Fatalf("output = %#v", output)
	}
	if got, want := strings.Join(calls, ","), "app,version"; got != want {
		t.Fatalf("provider calls = %q, want %q", got, want)
	}
	for _, unsafe := range []string{"APP_CANARY", "RELATIONSHIP_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "relationships", "links", "included"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestTestFlightPreReleaseViewFailsClosedOnMalformedAppProof(t *testing.T) {
	for name, app := range map[string]*asc.AppResponse{
		"missing":        nil,
		"wrong type":     {Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeBuilds, ID: "app_1"}},
		"wrong app":      {Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app_2"}},
		"invalid app ID": {Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app?CANARY"}},
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeMCPPreReleaseClient{
				getVersionApp: func(context.Context, string) (*asc.AppResponse, error) { return app, nil },
				getVersion: func(context.Context, string) (*asc.PreReleaseVersionResponse, error) {
					t.Fatal("detail called after malformed app proof")
					return nil, nil
				},
			}
			audit := &fakeAudit{}
			result := toolResult(t, invoke(t, newPreReleaseTestServer(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), client), testPrincipal, "tools/call", "asc_testflight_prerelease_view", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "CANARY") {
				t.Fatalf("result = %#v", result)
			}
			records := audit.records()
			if len(records) != 1 || records[0].Operation != testFlightPreReleaseViewOperation || records[0].Code != string(codeProviderFailed) {
				t.Fatalf("audit records = %#v", records)
			}
		})
	}
}

func TestTestFlightPreReleaseBuildsListProvesOwnershipAndBindsCursor(t *testing.T) {
	const nextURL = "https://api.appstoreconnect.apple.com/v1/preReleaseVersions/pre_release_1/builds?cursor=provider-secret"
	requests := make([]string, 0, 4)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		body := `{"data":{"type":"apps","id":"app_1","attributes":{}}}`
		if strings.Contains(request.URL.Path, "/builds") {
			body = `{"data":[],"links":{"next":"` + nextURL + `"}}`
			if strings.Contains(request.URL.RawQuery, "cursor=provider-secret") {
				body = `{"data":[{"type":"builds","id":"build_2","attributes":{"version":"42"}}],"links":{}}`
			}
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})
	server := newPreReleaseTestServer(t, testOptions(), client)
	server.preReleaseClientFactory = func(string, string, []byte, time.Duration) (operations.PreReleaseClient, error) { return client, nil }
	first := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_builds_list", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1"}))
	if first.IsError {
		t.Fatalf("first page = %#v", first)
	}
	var firstOutput ListPreReleaseVersionBuildsOutput
	decodeStructured(t, first.StructuredContent, &firstOutput)
	if firstOutput.Cursor == "" {
		t.Fatal("first cursor is empty")
	}
	for _, arguments := range []map[string]any{
		{"app_id": "app_2", "pre_release_version_id": "pre_release_1", "cursor": firstOutput.Cursor},
		{"app_id": "app_1", "pre_release_version_id": "pre_release_2", "cursor": firstOutput.Cursor},
		{"app_id": "app_1", "pre_release_version_id": "pre_release_1", "cursor": firstOutput.Cursor, "limit": 1},
		{"app_id": "app_1", "pre_release_version_id": "pre_release_1", "cursor": firstOutput.Cursor + "x"},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_builds_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	second := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_builds_list", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1", "cursor": firstOutput.Cursor}))
	if second.IsError {
		t.Fatalf("second page = %#v", second)
	}
	var secondOutput ListPreReleaseVersionBuildsOutput
	decodeStructured(t, second.StructuredContent, &secondOutput)
	if len(secondOutput.Builds) != 1 || secondOutput.Builds[0].ID != "build_2" || secondOutput.Cursor != "" {
		t.Fatalf("second output = %#v", secondOutput)
	}
	want := strings.Join([]string{
		"https://api.appstoreconnect.apple.com/v1/preReleaseVersions/pre_release_1/app",
		"https://api.appstoreconnect.apple.com/v1/preReleaseVersions/pre_release_1/builds",
		"https://api.appstoreconnect.apple.com/v1/preReleaseVersions/pre_release_1/app",
		nextURL,
	}, ",")
	if got := strings.Join(requests, ","); got != want {
		t.Fatalf("provider requests = %q, want %q", got, want)
	}
}

func TestTestFlightPreReleaseRejectsTypedNilFactoryClient(t *testing.T) {
	server := newPreReleaseTestServer(t, testOptions(), &fakeMCPPreReleaseClient{})
	server.preReleaseClientFactory = func(string, string, []byte, time.Duration) (operations.PreReleaseClient, error) {
		var typedNil *fakeMCPPreReleaseClient
		return typedNil, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_prerelease_list", map[string]any{"app_id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeCredentialInvalid)) {
		t.Fatalf("result = %#v", result)
	}
}

func TestTestFlightPreReleaseViewCancellationReachesAppProofAndAudits(t *testing.T) {
	started := make(chan struct{})
	client := &fakeMCPPreReleaseClient{
		getVersionApp: func(ctx context.Context, _ string) (*asc.AppResponse, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		getVersion: func(context.Context, string) (*asc.PreReleaseVersionResponse, error) {
			t.Fatal("detail called after cancelled app proof")
			return nil, nil
		},
	}
	lease := newFakeLease()
	audit := &fakeAudit{}
	server := newPreReleaseTestServer(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), client)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	finished := make(chan error, 1)
	go func() {
		response, err := invokeRequest(server, ctx, testPrincipal, "tools/call", "asc_testflight_prerelease_view", map[string]any{"app_id": "app_1", "pre_release_version_id": "pre_release_1"})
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
		if len(records) != 1 || records[0].Operation != testFlightPreReleaseViewOperation || records[0].Code != string(codeProviderFailed) {
			t.Fatalf("audit records = %#v", records)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request did not finish after cancellation")
	}
}
