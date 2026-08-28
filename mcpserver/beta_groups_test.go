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

type fakeMCPBetaGroupsClient struct {
	getGroups   func(context.Context, string, ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error)
	getGroup    func(context.Context, string) (*asc.BetaGroupResponse, error)
	getGroupApp func(context.Context, string) (*asc.AppResponse, error)
}

func (c *fakeMCPBetaGroupsClient) GetBetaGroups(ctx context.Context, appID string, options ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error) {
	if c.getGroups == nil {
		return &asc.BetaGroupsResponse{}, nil
	}
	return c.getGroups(ctx, appID, options...)
}

func (c *fakeMCPBetaGroupsClient) GetBetaGroup(ctx context.Context, groupID string) (*asc.BetaGroupResponse, error) {
	if c.getGroup == nil {
		return &asc.BetaGroupResponse{}, nil
	}
	return c.getGroup(ctx, groupID)
}

func (c *fakeMCPBetaGroupsClient) GetBetaGroupApp(ctx context.Context, groupID string) (*asc.AppResponse, error) {
	if c.getGroupApp == nil {
		return &asc.AppResponse{}, nil
	}
	return c.getGroupApp(ctx, groupID)
}

func newBetaGroupsTestServer(t *testing.T, options Options, client operations.BetaGroupsClient) *server {
	t.Helper()
	server, err := newServer(options)
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	server.betaGroupsClientFactory = func(_ string, _ string, _ []byte, _ time.Duration) (operations.BetaGroupsClient, error) {
		return client, nil
	}
	return server
}

func TestTestFlightBetaGroupToolsDiscoveryIsStrictAndReadOnly(t *testing.T) {
	server := newBetaGroupsTestServer(t, testOptions(), &fakeMCPBetaGroupsClient{})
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
		"asc_testflight_groups_list": {"app_id", "limit", "cursor"},
		"asc_testflight_groups_view": {"app_id", "group_id"},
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
			if field == "app_id" || field == "group_id" {
				if property["minLength"] != float64(1) || property["maxLength"] != float64(asc.MaxStableIdentifierLength) {
					t.Fatalf("%s %s schema = %#v", name, field, property)
				}
			}
		}
		for _, field := range []string{"next", "paginate", "include", "output", "argv", "url", "path", "global", "testers", "public_link"} {
			if _, ok := properties[field]; ok {
				t.Fatalf("%s unexpectedly exposes %q", name, field)
			}
		}
	}
	listOutput := tools["asc_testflight_groups_list"].OutputSchema["properties"].(map[string]any)
	groups, ok := listOutput["groups"].(map[string]any)
	if !ok || groups["maxItems"] != float64(maxBetaGroupsResponseItems) {
		t.Fatalf("list output = %#v", listOutput)
	}
	viewOutput := tools["asc_testflight_groups_view"].OutputSchema["properties"].(map[string]any)
	if _, ok := viewOutput["group"]; !ok || len(viewOutput) != 1 {
		t.Fatalf("view output = %#v", viewOutput)
	}
}

func TestTestFlightBetaGroupListMapsOnlySafeFieldsAndSealsBoundCursor(t *testing.T) {
	client := &fakeMCPBetaGroupsClient{getGroups: func(context.Context, string, ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error) {
		return &asc.BetaGroupsResponse{
			Data: []asc.Resource[asc.BetaGroupAttributes]{{
				Type: asc.ResourceTypeBetaGroups,
				ID:   "group_1",
				Attributes: asc.BetaGroupAttributes{
					Name:                 "External Testers",
					CreatedDate:          "2026-08-29T00:00:00Z",
					IsInternalGroup:      false,
					HasAccessToAllBuilds: true,
					FeedbackEnabled:      true,
					PublicLinkID:         "PUBLIC_LINK_ID_CANARY",
					PublicLink:           "PUBLIC_LINK_CANARY",
				},
				Relationships: json.RawMessage(`{"betaTesters":"TESTER_CANARY"}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}},
			Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`),
			Links:    asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps/app_1/betaGroups?cursor=provider-secret"},
		}, nil
	}}
	server := newBetaGroupsTestServer(t, testOptions(), client)
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_groups_list", map[string]any{"app_id": "app_1"}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ListBetaGroupsOutput
	decodeStructured(t, result.StructuredContent, &output)
	if len(output.Groups) != 1 {
		t.Fatalf("output = %#v", output)
	}
	group := output.Groups[0]
	if group.ID != "group_1" || group.Name != "External Testers" || group.CreatedDate != "2026-08-29T00:00:00Z" || group.IsInternalGroup || !group.HasAccessToAllBuilds || !group.FeedbackEnabled {
		t.Fatalf("group = %#v", group)
	}
	if output.Cursor == "" || strings.Contains(output.Cursor, "provider-secret") || strings.Contains(output.Cursor, "api.appstoreconnect") {
		t.Fatalf("opaque cursor = %q", output.Cursor)
	}
	if nextURL, err := server.cursors.openBound(testPrincipal, testFlightGroupsListOperation, "app_1", output.Cursor); err != nil || !strings.Contains(nextURL, "provider-secret") {
		t.Fatalf("cursor open = %q, %v", nextURL, err)
	}
	for _, unsafe := range []string{"PUBLIC_LINK_ID_CANARY", "PUBLIC_LINK_CANARY", "TESTER_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "provider-secret", "relationships", "links", "included", "public_link"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestTestFlightBetaGroupListCursorBindingAndExactSecondPage(t *testing.T) {
	const nextURL = "https://api.appstoreconnect.apple.com/v1/apps/app_1/betaGroups?cursor=provider-secret"
	requests := make([]string, 0, 2)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		body := `{"data":[],"links":{"next":"` + nextURL + `"}}`
		if len(requests) == 2 {
			body = `{"data":[{"type":"betaGroups","id":"group_2","attributes":{"name":"Internal","createdDate":"2026-08-29T00:00:00Z","isInternalGroup":true}}],"links":{}}`
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: request}, nil
	})
	server := newBetaGroupsTestServer(t, testOptions(), client)
	server.betaGroupsClientFactory = func(string, string, []byte, time.Duration) (operations.BetaGroupsClient, error) { return client, nil }

	first := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_groups_list", map[string]any{"app_id": "app_1"}))
	if first.IsError {
		t.Fatalf("first page = %#v", first)
	}
	var firstOutput ListBetaGroupsOutput
	decodeStructured(t, first.StructuredContent, &firstOutput)
	if firstOutput.Cursor == "" {
		t.Fatal("first cursor is empty")
	}
	for _, arguments := range []map[string]any{
		{"app_id": "app_2", "cursor": firstOutput.Cursor},
		{"app_id": "app_1", "cursor": firstOutput.Cursor, "limit": 1},
		{"app_id": "app_1", "cursor": firstOutput.Cursor + "x"},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_groups_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	second := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_groups_list", map[string]any{"app_id": "app_1", "cursor": firstOutput.Cursor}))
	if second.IsError {
		t.Fatalf("second page = %#v", second)
	}
	var secondOutput ListBetaGroupsOutput
	decodeStructured(t, second.StructuredContent, &secondOutput)
	if len(secondOutput.Groups) != 1 || secondOutput.Groups[0].ID != "group_2" || secondOutput.Cursor != "" {
		t.Fatalf("second output = %#v", secondOutput)
	}
	if got, want := strings.Join(requests, ","), "https://api.appstoreconnect.apple.com/v1/apps/app_1/betaGroups,"+nextURL; got != want {
		t.Fatalf("provider requests = %q, want %q", got, want)
	}
}

func TestTestFlightBetaGroupListRejectsHostileProviderData(t *testing.T) {
	for name, response := range map[string]*asc.BetaGroupsResponse{
		"other host next": {Links: asc.Links{Next: "https://attacker.example/v1/apps/app_1/betaGroups?cursor=provider-secret"}},
		"wrong app next":  {Links: asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps/app_2/betaGroups?cursor=provider-secret"}},
		"unsafe name":     {Data: []asc.Resource[asc.BetaGroupAttributes]{{Type: asc.ResourceTypeBetaGroups, ID: "group_1", Attributes: asc.BetaGroupAttributes{Name: "External\u202esecret"}}}},
		"control name":    {Data: []asc.Resource[asc.BetaGroupAttributes]{{Type: asc.ResourceTypeBetaGroups, ID: "group_1", Attributes: asc.BetaGroupAttributes{Name: "External\x1b[31m"}}}},
		"wrong type":      {Data: []asc.Resource[asc.BetaGroupAttributes]{{Type: asc.ResourceTypeBuilds, ID: "group_1", Attributes: asc.BetaGroupAttributes{Name: "External"}}}},
		"oversized ID":    {Data: []asc.Resource[asc.BetaGroupAttributes]{{Type: asc.ResourceTypeBetaGroups, ID: strings.Repeat("a", asc.MaxStableIdentifierLength+1), Attributes: asc.BetaGroupAttributes{Name: "External"}}}},
		"bad date":        {Data: []asc.Resource[asc.BetaGroupAttributes]{{Type: asc.ResourceTypeBetaGroups, ID: "group_1", Attributes: asc.BetaGroupAttributes{Name: "External", CreatedDate: "DATE_CANARY"}}}},
		"too many":        {Data: make([]asc.Resource[asc.BetaGroupAttributes], maxBetaGroupsResponseItems+1)},
	} {
		t.Run(name, func(t *testing.T) {
			client := &fakeMCPBetaGroupsClient{getGroups: func(context.Context, string, ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error) {
				return response, nil
			}}
			result := toolResult(t, invoke(t, newBetaGroupsTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_testflight_groups_list", map[string]any{"app_id": "app_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "secret") || strings.Contains(result.text(), "provider-secret") || strings.Contains(result.text(), "CANARY") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestTestFlightBetaGroupRejectsInvalidInputBeforeAuthorizationCredentialOrAudit(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newBetaGroupsTestServer(t, testOptionsWith(resolver, authorizer, audit), &fakeMCPBetaGroupsClient{})
	factoryCalls := 0
	server.betaGroupsClientFactory = func(string, string, []byte, time.Duration) (operations.BetaGroupsClient, error) {
		factoryCalls++
		return &fakeMCPBetaGroupsClient{}, nil
	}
	for _, invocation := range []struct {
		tool      string
		arguments map[string]any
	}{
		{"asc_testflight_groups_list", map[string]any{}},
		{"asc_testflight_groups_list", map[string]any{"app_id": "."}},
		{"asc_testflight_groups_list", map[string]any{"app_id": "app_1", "limit": 201}},
		{"asc_testflight_groups_list", map[string]any{"app_id": "app_1", "cursor": "x", "limit": 1}},
		{"asc_testflight_groups_list", map[string]any{"app_id": "app_1", "global": true}},
		{"asc_testflight_groups_view", map[string]any{}},
		{"asc_testflight_groups_view", map[string]any{"app_id": "app_1", "group_id": "../escape"}},
		{"asc_testflight_groups_view", map[string]any{"app_id": "app_1", "group_id": "group_1", "include": "betaTesters"}},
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

func TestTestFlightBetaGroupChecksAppScopeBeforeFactoryOrProvider(t *testing.T) {
	scope, err := NewAppScope(false, []string{"app_2"})
	if err != nil {
		t.Fatalf("NewAppScope() error = %v", err)
	}
	lease := newFakeLease()
	lease.scope = scope
	resolver := &fakeResolver{lease: lease}
	client := &fakeMCPBetaGroupsClient{getGroupApp: func(context.Context, string) (*asc.AppResponse, error) {
		t.Fatal("provider called despite app scope denial")
		return nil, nil
	}}
	server := newBetaGroupsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), client)
	factoryCalls := 0
	server.betaGroupsClientFactory = func(string, string, []byte, time.Duration) (operations.BetaGroupsClient, error) {
		factoryCalls++
		return client, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_groups_view", map[string]any{"app_id": "app_1", "group_id": "group_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) || resolver.callCount() != 1 || factoryCalls != 0 {
		t.Fatalf("result=%#v resolver=%d factory=%d", result, resolver.callCount(), factoryCalls)
	}
}

func TestTestFlightBetaGroupViewProvesOwnershipAndMapsOnlySafeFields(t *testing.T) {
	calls := make([]string, 0, 2)
	client := &fakeMCPBetaGroupsClient{
		getGroupApp: func(_ context.Context, groupID string) (*asc.AppResponse, error) {
			if groupID != "group_1" {
				t.Fatalf("GetBetaGroupApp(%q)", groupID)
			}
			calls = append(calls, "app")
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app_1", Attributes: asc.AppAttributes{Name: "APP_CANARY"}}}, nil
		},
		getGroup: func(_ context.Context, groupID string) (*asc.BetaGroupResponse, error) {
			if groupID != "group_1" {
				t.Fatalf("GetBetaGroup(%q)", groupID)
			}
			calls = append(calls, "group")
			return &asc.BetaGroupResponse{Data: asc.Resource[asc.BetaGroupAttributes]{
				Type: asc.ResourceTypeBetaGroups,
				ID:   "group_1",
				Attributes: asc.BetaGroupAttributes{
					Name:                 "External Testers",
					CreatedDate:          "2026-08-29T00:00:00Z",
					HasAccessToAllBuilds: true,
					PublicLinkID:         "PUBLIC_LINK_ID_CANARY",
					PublicLink:           "PUBLIC_LINK_CANARY",
				},
				Relationships: json.RawMessage(`{"betaTesters":"TESTER_CANARY"}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}, Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`)}, nil
		},
	}
	result := toolResult(t, invoke(t, newBetaGroupsTestServer(t, testOptions(), client), testPrincipal, "tools/call", "asc_testflight_groups_view", map[string]any{"app_id": "app_1", "group_id": "group_1"}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ViewBetaGroupOutput
	decodeStructured(t, result.StructuredContent, &output)
	if output.Group.ID != "group_1" || output.Group.Name != "External Testers" || output.Group.CreatedDate != "2026-08-29T00:00:00Z" || !output.Group.HasAccessToAllBuilds {
		t.Fatalf("output = %#v", output)
	}
	if got, want := strings.Join(calls, ","), "app,group"; got != want {
		t.Fatalf("provider calls = %q, want %q", got, want)
	}
	for _, unsafe := range []string{"APP_CANARY", "PUBLIC_LINK_ID_CANARY", "PUBLIC_LINK_CANARY", "TESTER_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "relationships", "links", "included", "public_link"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestTestFlightBetaGroupViewFailsClosedOnMalformedAppProofOrDetail(t *testing.T) {
	validApp := &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app_1"}}
	validGroup := &asc.BetaGroupResponse{Data: asc.Resource[asc.BetaGroupAttributes]{Type: asc.ResourceTypeBetaGroups, ID: "group_1", Attributes: asc.BetaGroupAttributes{Name: "External"}}}
	for _, test := range []struct {
		name  string
		app   *asc.AppResponse
		group *asc.BetaGroupResponse
	}{
		{"missing app", nil, validGroup},
		{"wrong app type", &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeBuilds, ID: "app_1"}}, validGroup},
		{"wrong app", &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app_2"}}, validGroup},
		{"invalid app ID", &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app?CANARY"}}, validGroup},
		{"missing detail", validApp, nil},
		{"wrong detail type", validApp, &asc.BetaGroupResponse{Data: asc.Resource[asc.BetaGroupAttributes]{Type: asc.ResourceTypeBuilds, ID: "group_1"}}},
		{"wrong detail ID", validApp, &asc.BetaGroupResponse{Data: asc.Resource[asc.BetaGroupAttributes]{Type: asc.ResourceTypeBetaGroups, ID: "group_2"}}},
		{"unsafe detail", validApp, &asc.BetaGroupResponse{Data: asc.Resource[asc.BetaGroupAttributes]{Type: asc.ResourceTypeBetaGroups, ID: "group_1", Attributes: asc.BetaGroupAttributes{Name: "External\u202eCANARY"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &fakeMCPBetaGroupsClient{
				getGroupApp: func(context.Context, string) (*asc.AppResponse, error) { return test.app, nil },
				getGroup: func(context.Context, string) (*asc.BetaGroupResponse, error) {
					if test.app == nil || test.app.Data.Type != asc.ResourceTypeApps || test.app.Data.ID != "app_1" {
						t.Fatal("detail called after malformed app proof")
					}
					return test.group, nil
				},
			}
			audit := &fakeAudit{}
			result := toolResult(t, invoke(t, newBetaGroupsTestServer(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), client), testPrincipal, "tools/call", "asc_testflight_groups_view", map[string]any{"app_id": "app_1", "group_id": "group_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "CANARY") {
				t.Fatalf("result = %#v", result)
			}
			records := audit.records()
			if len(records) != 1 || records[0].Operation != testFlightGroupsViewOperation || records[0].Code != string(codeProviderFailed) {
				t.Fatalf("audit records = %#v", records)
			}
		})
	}
}

func TestTestFlightBetaGroupProviderErrorsAreRedactedAndAudited(t *testing.T) {
	audit := &fakeAudit{}
	client := &fakeMCPBetaGroupsClient{getGroups: func(context.Context, string, ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error) {
		return nil, errors.New("PROVIDER_CANARY")
	}}
	result := toolResult(t, invoke(t, newBetaGroupsTestServer(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), client), testPrincipal, "tools/call", "asc_testflight_groups_list", map[string]any{"app_id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "PROVIDER_CANARY") {
		t.Fatalf("result = %#v", result)
	}
	records := audit.records()
	if len(records) != 1 || records[0].Operation != testFlightGroupsListOperation || records[0].Code != string(codeProviderFailed) {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestTestFlightBetaGroupRejectsTypedNilFactoryClient(t *testing.T) {
	server := newBetaGroupsTestServer(t, testOptions(), &fakeMCPBetaGroupsClient{})
	server.betaGroupsClientFactory = func(string, string, []byte, time.Duration) (operations.BetaGroupsClient, error) {
		var typedNil *fakeMCPBetaGroupsClient
		return typedNil, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_testflight_groups_list", map[string]any{"app_id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeCredentialInvalid)) {
		t.Fatalf("result = %#v", result)
	}
}

func TestTestFlightBetaGroupViewCancellationReachesAppProofAndAudits(t *testing.T) {
	started := make(chan struct{})
	client := &fakeMCPBetaGroupsClient{
		getGroupApp: func(ctx context.Context, _ string) (*asc.AppResponse, error) {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		getGroup: func(context.Context, string) (*asc.BetaGroupResponse, error) {
			t.Fatal("detail called after cancelled app proof")
			return nil, nil
		},
	}
	lease := newFakeLease()
	audit := &fakeAudit{}
	server := newBetaGroupsTestServer(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), client)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	finished := make(chan error, 1)
	go func() {
		response, err := invokeRequest(server, ctx, testPrincipal, "tools/call", "asc_testflight_groups_view", map[string]any{"app_id": "app_1", "group_id": "group_1"})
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
		if len(records) != 1 || records[0].Operation != testFlightGroupsViewOperation || records[0].Code != string(codeProviderFailed) {
			t.Fatalf("audit records = %#v", records)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("request did not finish after cancellation")
	}
}
