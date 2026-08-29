package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

type fakeMCPVersionLocalizationsClient struct {
	getVersion       func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error)
	getLocalizations func(context.Context, string, ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error)
}

func (c *fakeMCPVersionLocalizationsClient) GetAppStoreVersions(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
	return &asc.AppStoreVersionsResponse{}, nil
}

func (c *fakeMCPVersionLocalizationsClient) GetAppStoreVersion(ctx context.Context, versionID string, options ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
	if c.getVersion == nil {
		return ownedVersion(versionID, "app_1"), nil
	}
	return c.getVersion(ctx, versionID, options...)
}

func (c *fakeMCPVersionLocalizationsClient) GetAppStoreVersionLocalizations(ctx context.Context, versionID string, options ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error) {
	if c.getLocalizations == nil {
		return &asc.AppStoreVersionLocalizationsResponse{}, nil
	}
	return c.getLocalizations(ctx, versionID, options...)
}

func ownedVersion(versionID, appID string) *asc.AppStoreVersionResponse {
	return &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{
		Type:          asc.ResourceTypeAppStoreVersions,
		ID:            versionID,
		Relationships: json.RawMessage(`{"app":{"data":{"type":"apps","id":"` + appID + `"}}}`),
	}}
}

func newVersionLocalizationsTestServer(t *testing.T, options Options, client operations.VersionLocalizationsClient) *server {
	t.Helper()
	server, err := newServer(options)
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	server.localizationsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionLocalizationsClient, error) {
		return client, nil
	}
	return server
}

func TestVersionLocalizationsToolDiscoveryIsStrictAndBounded(t *testing.T) {
	server := newVersionLocalizationsTestServer(t, testOptions(), &fakeMCPVersionLocalizationsClient{})
	response := invoke(t, server, testPrincipal, "tools/list", "", nil)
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
	for _, tool := range result.Result.Tools {
		if tool.Name != "asc_localizations_list" {
			continue
		}
		if tool.Annotations["readOnlyHint"] != true || tool.Annotations["idempotentHint"] != true || tool.Annotations["destructiveHint"] != false || tool.Annotations["openWorldHint"] != true {
			t.Fatalf("annotations = %#v", tool.Annotations)
		}
		if tool.InputSchema["additionalProperties"] != false || tool.OutputSchema["additionalProperties"] != false {
			t.Fatalf("schemas are not strict: input=%#v output=%#v", tool.InputSchema, tool.OutputSchema)
		}
		properties := tool.InputSchema["properties"].(map[string]any)
		if len(properties) != 4 {
			t.Fatalf("input properties = %#v", properties)
		}
		for _, field := range []string{"app_id", "version_id", "limit", "cursor"} {
			if _, ok := properties[field]; !ok {
				t.Fatalf("missing input property %q", field)
			}
		}
		for _, field := range []string{"locale", "include", "next", "paginate", "url", "path", "argv"} {
			if _, ok := properties[field]; ok {
				t.Fatalf("unexpected input property %q", field)
			}
		}
		items := tool.OutputSchema["properties"].(map[string]any)["localizations"].(map[string]any)
		if items["maxItems"] != float64(maxVersionLocalizationsResponseItems) {
			t.Fatalf("output items = %#v", items)
		}
		fields := items["items"].(map[string]any)["properties"].(map[string]any)
		if fields["description"].(map[string]any)["maxLength"] != float64(maxLocalizationDescriptionLength) || fields["keywords"].(map[string]any)["maxLength"] != float64(maxLocalizationKeywordsLength) || fields["promotional_text"].(map[string]any)["maxLength"] != float64(maxLocalizationPromotionalTextLength) || fields["whats_new"].(map[string]any)["maxLength"] != float64(maxLocalizationWhatsNewLength) {
			t.Fatalf("output fields = %#v", fields)
		}
		return
	}
	t.Fatal("asc_localizations_list is absent")
}

func TestVersionLocalizationsListMapsSafeMetadataAndSealsAppVersionCursor(t *testing.T) {
	client := &fakeMCPVersionLocalizationsClient{getLocalizations: func(context.Context, string, ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error) {
		return &asc.AppStoreVersionLocalizationsResponse{
			Data: []asc.Resource[asc.AppStoreVersionLocalizationAttributes]{
				{
					Type: asc.ResourceTypeAppStoreVersionLocalizations,
					ID:   "localization_1",
					Attributes: asc.AppStoreVersionLocalizationAttributes{
						Locale: "en-US", Description: "Description", Keywords: "one,two", MarketingURL: "https://MARKETING_CANARY.example", PromotionalText: "Promotion", SupportURL: "https://SUPPORT_CANARY.example", WhatsNew: "New things",
					},
					Relationships: json.RawMessage(`{"appStoreVersion":"RELATIONSHIP_CANARY"}`),
					Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
				},
			},
			Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`),
			Links:    asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/appStoreVersions/version_1/appStoreVersionLocalizations?limit=25&cursor=provider-secret"},
		}, nil
	}}
	server := newVersionLocalizationsTestServer(t, testOptions(), client)
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_localizations_list", map[string]any{"app_id": "app_1", "version_id": "version_1", "limit": 25}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ListVersionLocalizationsOutput
	decodeStructured(t, result.StructuredContent, &output)
	if len(output.Localizations) != 1 {
		t.Fatalf("output = %#v", output)
	}
	localization := output.Localizations[0]
	if localization.ID != "localization_1" || localization.Locale != "en-US" || localization.Description != "Description" || localization.Keywords != "one,two" || localization.PromotionalText != "Promotion" || localization.WhatsNew != "New things" {
		t.Fatalf("localization = %#v", localization)
	}
	if output.Cursor == "" || strings.Contains(output.Cursor, "provider-secret") {
		t.Fatalf("opaque cursor = %q", output.Cursor)
	}
	binding := versionLocalizationCursorBinding("app_1", "version_1")
	if nextURL, err := server.cursors.openBound(testPrincipal, versionLocalizationsListOperation, binding, output.Cursor); err != nil || !strings.Contains(nextURL, "provider-secret") {
		t.Fatalf("cursor open = %q, %v", nextURL, err)
	}
	for _, unsafe := range []string{"MARKETING_CANARY", "SUPPORT_CANARY", "RELATIONSHIP_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "provider-secret", "relationships", "links", "included"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestVersionLocalizationsListCursorIsBoundAndUsesExactNextURL(t *testing.T) {
	const nextURL = "https://api.appstoreconnect.apple.com/v1/appStoreVersions/version_1/appStoreVersionLocalizations?limit=25&cursor=provider-secret"
	requests := make([]string, 0, 4)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		var body string
		switch len(requests) {
		case 1, 3:
			body = `{"data":{"type":"appStoreVersions","id":"version_1","attributes":{},"relationships":{"app":{"data":{"type":"apps","id":"app_1"}}}}}`
		case 2:
			body = `{"data":[],"links":{"next":"` + nextURL + `"}}`
		case 4:
			body = `{"data":[{"type":"appStoreVersionLocalizations","id":"localization_2","attributes":{"locale":"ja"}}],"links":{}}`
		default:
			t.Fatalf("unexpected request %s", request.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})
	server := newVersionLocalizationsTestServer(t, testOptions(), client)
	first := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_localizations_list", map[string]any{"app_id": "app_1", "version_id": "version_1", "limit": 25}))
	var firstOutput ListVersionLocalizationsOutput
	decodeStructured(t, first.StructuredContent, &firstOutput)
	for _, arguments := range []map[string]any{
		{"app_id": "app_2", "version_id": "version_1", "cursor": firstOutput.Cursor},
		{"app_id": "app_1", "version_id": "version_2", "cursor": firstOutput.Cursor},
		{"app_id": "app_1", "version_id": "version_1", "cursor": firstOutput.Cursor, "limit": 1},
		{"app_id": "app_1", "version_id": "version_1", "cursor": firstOutput.Cursor + "x"},
	} {
		if result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_localizations_list", arguments)); !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	second := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_localizations_list", map[string]any{"app_id": "app_1", "version_id": "version_1", "cursor": firstOutput.Cursor}))
	if second.IsError {
		t.Fatalf("second page = %#v", second)
	}
	var secondOutput ListVersionLocalizationsOutput
	decodeStructured(t, second.StructuredContent, &secondOutput)
	if len(secondOutput.Localizations) != 1 || secondOutput.Localizations[0].ID != "localization_2" || secondOutput.Cursor != "" {
		t.Fatalf("second output = %#v", secondOutput)
	}
	want := []string{
		"https://api.appstoreconnect.apple.com/v1/appStoreVersions/version_1?include=app",
		"https://api.appstoreconnect.apple.com/v1/appStoreVersions/version_1/appStoreVersionLocalizations?limit=25",
		"https://api.appstoreconnect.apple.com/v1/appStoreVersions/version_1?include=app",
		nextURL,
	}
	if len(requests) != len(want) {
		t.Fatalf("provider requests = %#v", requests)
	}
	for index := range want {
		if requests[index] != want[index] {
			t.Fatalf("provider request %d = %q, want %q", index, requests[index], want[index])
		}
	}
}

func TestVersionLocalizationsListRejectsInvalidInputBeforeAuthorizationCredentialOrAudit(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newVersionLocalizationsTestServer(t, testOptionsWith(resolver, authorizer, audit), &fakeMCPVersionLocalizationsClient{})
	factoryCalls := 0
	server.localizationsClientFactory = func(string, string, []byte, time.Duration) (operations.VersionLocalizationsClient, error) {
		factoryCalls++
		return &fakeMCPVersionLocalizationsClient{}, nil
	}
	for _, arguments := range []map[string]any{
		{},
		{"app_id": ".", "version_id": "version_1"},
		{"app_id": "app_1", "version_id": ".."},
		{"app_id": "app_1", "version_id": "version_1", "limit": 201},
		{"app_id": "app_1", "version_id": "version_1", "cursor": "x", "limit": 1},
		{"app_id": "app_1", "version_id": "version_1", "url": "https://attacker.example"},
	} {
		if result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_localizations_list", arguments)); !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	if resolver.callCount() != 0 || authorizer.callCount() != 0 || factoryCalls != 0 || len(audit.records()) != 0 {
		t.Fatalf("resolver=%d authorizer=%d factory=%d audit=%#v", resolver.callCount(), authorizer.callCount(), factoryCalls, audit.records())
	}
}

func TestVersionLocalizationsListFailsClosedOnOwnershipAndUnsafeProviderText(t *testing.T) {
	tests := []struct {
		name   string
		client *fakeMCPVersionLocalizationsClient
	}{
		{
			name: "wrong app owner",
			client: &fakeMCPVersionLocalizationsClient{getVersion: func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
				return ownedVersion("version_1", "app_2"), nil
			}},
		},
		{
			name: "unsafe provider text",
			client: &fakeMCPVersionLocalizationsClient{getLocalizations: func(context.Context, string, ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error) {
				return &asc.AppStoreVersionLocalizationsResponse{Data: []asc.Resource[asc.AppStoreVersionLocalizationAttributes]{{
					Type: asc.ResourceTypeAppStoreVersionLocalizations, ID: "localization_1", Attributes: asc.AppStoreVersionLocalizationAttributes{Locale: "en-US", Description: "safe\u202esecret"},
				}}}, nil
			}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := toolResult(t, invoke(t, newVersionLocalizationsTestServer(t, testOptions(), test.client), testPrincipal, "tools/call", "asc_localizations_list", map[string]any{"app_id": "app_1", "version_id": "version_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "secret") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}
