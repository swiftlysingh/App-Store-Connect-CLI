package mcpserver

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

type fakeMCPBuildsClient struct {
	getBuilds func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error)
}

func (c *fakeMCPBuildsClient) GetBuilds(ctx context.Context, appID string, options ...asc.BuildsOption) (*asc.BuildsResponse, error) {
	if c.getBuilds == nil {
		return &asc.BuildsResponse{}, nil
	}
	return c.getBuilds(ctx, appID, options...)
}

func newBuildsTestServer(t *testing.T, options Options, builds operations.BuildsClient) *server {
	t.Helper()
	server, err := newServer(options)
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	server.clientFactory = func(_ string, _ string, _ []byte, _ time.Duration) (operations.AppsClient, error) {
		return &fakeAppsClient{}, nil
	}
	server.buildsClientFactory = func(_ string, _ string, _ []byte, _ time.Duration) (operations.BuildsClient, error) {
		return builds, nil
	}
	return server
}

func TestBuildsListToolDiscoveryIsStrictAndReadOnly(t *testing.T) {
	server := newBuildsTestServer(t, testOptions(), &fakeMCPBuildsClient{})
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
	found := false
	for _, candidate := range result.Result.Tools {
		if candidate.Name == "asc_builds_list" {
			tool.Annotations = candidate.Annotations
			tool.InputSchema = candidate.InputSchema
			tool.OutputSchema = candidate.OutputSchema
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("asc_builds_list absent from %#v", result.Result.Tools)
	}
	if tool.Annotations["readOnlyHint"] != true || tool.Annotations["idempotentHint"] != true || tool.Annotations["destructiveHint"] != false || tool.Annotations["openWorldHint"] != true {
		t.Fatalf("annotations = %#v", tool.Annotations)
	}
	if tool.InputSchema["additionalProperties"] != false {
		t.Fatalf("input schema is not strict: %#v", tool.InputSchema)
	}
	properties, ok := tool.InputSchema["properties"].(map[string]any)
	if !ok || len(properties) != 7 {
		t.Fatalf("properties = %#v", tool.InputSchema["properties"])
	}
	for _, field := range []string{"app_id", "build_number", "processing_states", "sort", "exclude_expired", "limit", "cursor"} {
		if _, ok := properties[field]; !ok {
			t.Fatalf("missing property %q", field)
		}
	}
	for _, field := range []string{"next_url", "paginate", "include", "output", "file", "argv", "url", "path"} {
		if _, ok := properties[field]; ok {
			t.Fatalf("unexpected property %q", field)
		}
	}
	required, ok := tool.InputSchema["required"].([]any)
	if !ok || len(required) != 1 || required[0] != "app_id" {
		t.Fatalf("required = %#v", tool.InputSchema["required"])
	}
	if properties["limit"].(map[string]any)["minimum"] != float64(1) || properties["limit"].(map[string]any)["maximum"] != float64(maxBuildsResponseItems) {
		t.Fatalf("limit schema = %#v", properties["limit"])
	}
	outputProperties, ok := tool.OutputSchema["properties"].(map[string]any)
	if !ok || tool.OutputSchema["additionalProperties"] != false {
		t.Fatalf("output schema = %#v", tool.OutputSchema)
	}
	buildsSchema, ok := outputProperties["builds"].(map[string]any)
	if !ok || buildsSchema["maxItems"] != float64(maxBuildsResponseItems) {
		t.Fatalf("builds output schema = %#v", buildsSchema)
	}
	itemSchema, ok := buildsSchema["items"].(map[string]any)
	if !ok {
		t.Fatalf("build output item schema = %#v", buildsSchema["items"])
	}
	itemProperties, ok := itemSchema["properties"].(map[string]any)
	if !ok || itemProperties["id"].(map[string]any)["maxLength"] != float64(asc.MaxStableIdentifierLength) || itemProperties["build_number"].(map[string]any)["maxLength"] != float64(maxBuildTextLength) {
		t.Fatalf("build output properties = %#v", itemSchema)
	}
}

func TestListBuildsMapsOnlySafeFieldsAndSealsBoundCursor(t *testing.T) {
	var attributes asc.BuildAttributes
	if err := json.Unmarshal([]byte(`{"version":"42","uploadedDate":"2026-08-28T12:00:00Z","expirationDate":"2026-09-28T12:00:00Z","processingState":"VALID","expired":false,"buildAudienceType":"INTERNAL_ONLY","usesNonExemptEncryption":true,"iconAssetToken":{"templateUrl":"ICON_CANARY","width":1,"height":1}}`), &attributes); err != nil {
		t.Fatalf("decode build attributes: %v", err)
	}
	builds := &fakeMCPBuildsClient{getBuilds: func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error) {
		return &asc.BuildsResponse{
			Data: []asc.Resource[asc.BuildAttributes]{{
				Type:          asc.ResourceTypeBuilds,
				ID:            "build_1",
				Attributes:    attributes,
				Relationships: json.RawMessage(`{"app":"RELATIONSHIP_CANARY"}`),
				Links:         json.RawMessage(`{"self":"LINK_CANARY"}`),
			}},
			Included: json.RawMessage(`[{"included":"INCLUDED_CANARY"}]`),
			Links:    asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/builds?filter%5Bapp%5D=app_1&filter%5Bversion%5D=42&cursor=provider-secret"},
		}, nil
	}}
	server := newBuildsTestServer(t, testOptions(), builds)

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1", "build_number": "42"}))
	if result.IsError || result.Meta["external_untrusted"] != true {
		t.Fatalf("result = %#v", result)
	}
	var output ListBuildsOutput
	decodeStructured(t, result.StructuredContent, &output)
	if len(output.Builds) != 1 {
		t.Fatalf("output = %#v", output)
	}
	build := output.Builds[0]
	if build.ID != "build_1" || build.BuildNumber != "42" || build.ProcessingState != "VALID" || build.Expired == nil || *build.Expired || build.UsesNonExemptEncryption == nil || !*build.UsesNonExemptEncryption {
		t.Fatalf("build = %#v", build)
	}
	if output.Cursor == "" || strings.Contains(output.Cursor, "provider-secret") || strings.Contains(output.Cursor, "api.appstoreconnect") {
		t.Fatalf("opaque cursor = %q", output.Cursor)
	}
	if nextURL, err := server.cursors.openBound(testPrincipal, buildsListOperation, "app_1", output.Cursor); err != nil || !strings.Contains(nextURL, "provider-secret") {
		t.Fatalf("cursor open = %q, %v", nextURL, err)
	}
	for _, unsafe := range []string{"ICON_CANARY", "RELATIONSHIP_CANARY", "LINK_CANARY", "INCLUDED_CANARY", "provider-secret", "links", "included", "relationships", "iconAssetToken"} {
		if bytes.Contains(result.StructuredContent, []byte(unsafe)) {
			t.Fatalf("unsafe provider field %q escaped: %s", unsafe, result.StructuredContent)
		}
	}
}

func TestListBuildsRejectsCursorTamperingFiltersAndAppRebinding(t *testing.T) {
	builds := &fakeMCPBuildsClient{getBuilds: func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error) {
		return &asc.BuildsResponse{Links: asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps/app_1/builds?cursor=provider-secret"}}, nil
	}}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newBuildsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), builds)
	first := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"}))
	if first.IsError {
		t.Fatalf("first result = %#v", first)
	}
	var firstOutput ListBuildsOutput
	decodeStructured(t, first.StructuredContent, &firstOutput)
	if firstOutput.Cursor == "" {
		t.Fatal("first cursor is empty")
	}
	raw, err := base64.RawURLEncoding.DecodeString(firstOutput.Cursor)
	if err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	raw[len(raw)-1] ^= 1
	tampered := base64.RawURLEncoding.EncodeToString(raw)

	for _, arguments := range []map[string]any{
		{"app_id": "app_2", "cursor": firstOutput.Cursor},
		{"app_id": "app_1", "cursor": firstOutput.Cursor, "sort": "version"},
		{"app_id": "app_1", "cursor": tampered},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", arguments))
		if !result.IsError || !strings.Contains(result.text(), string(codeInvalidInput)) {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
}

func TestListBuildsCursorPerformsServerSideSecondPageRequest(t *testing.T) {
	const nextURL = "https://api.appstoreconnect.apple.com/v1/apps/app_1/builds?cursor=provider-secret"
	requests := make([]string, 0, 2)
	client := newMCPBuildsHTTPClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.String())
		body := `{"data":[],"links":{"next":"` + nextURL + `"}}`
		if len(requests) == 2 {
			body = `{"data":[{"type":"builds","id":"build_2","attributes":{"version":"43","processingState":"VALID"}}],"links":{}}`
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    request,
		}, nil
	})
	server := newBuildsTestServer(t, testOptions(), client)
	server.buildsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildsClient, error) {
		return client, nil
	}

	first := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"}))
	if first.IsError {
		t.Fatalf("first page = %#v", first)
	}
	var firstOutput ListBuildsOutput
	decodeStructured(t, first.StructuredContent, &firstOutput)
	if firstOutput.Cursor == "" || strings.Contains(firstOutput.Cursor, "provider-secret") {
		t.Fatalf("first cursor = %q", firstOutput.Cursor)
	}

	second := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1", "cursor": firstOutput.Cursor}))
	if second.IsError {
		t.Fatalf("second page = %#v", second)
	}
	var secondOutput ListBuildsOutput
	decodeStructured(t, second.StructuredContent, &secondOutput)
	if len(secondOutput.Builds) != 1 || secondOutput.Builds[0].ID != "build_2" || secondOutput.Cursor != "" {
		t.Fatalf("second output = %#v", secondOutput)
	}
	if len(requests) != 2 || requests[0] != "https://api.appstoreconnect.apple.com/v1/apps/app_1/builds" || requests[1] != nextURL {
		t.Fatalf("provider requests = %#v", requests)
	}
}

func TestListBuildsRejectsHostileProviderNextURLs(t *testing.T) {
	for _, nextURL := range []string{
		"https://attacker.example/v1/apps/app_1/builds?cursor=provider-secret",
		"https://user@api.appstoreconnect.apple.com/v1/apps/app_1/builds?cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/apps/app_2/builds?cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/builds?filter%5Bapp%5D=app_2&cursor=provider-secret",
		"https://api.appstoreconnect.apple.com/v1/builds?filter%5Bapp%5D=app_1&include=app&cursor=provider-secret",
	} {
		t.Run(nextURL, func(t *testing.T) {
			builds := &fakeMCPBuildsClient{getBuilds: func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error) {
				return &asc.BuildsResponse{Links: asc.Links{Next: nextURL}}, nil
			}}
			result := toolResult(t, invoke(t, newBuildsTestServer(t, testOptions(), builds), testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "provider-secret") {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

func TestListBuildsRejectsInvalidInputBeforeCredentialResolution(t *testing.T) {
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newBuildsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), &fakeMCPBuildsClient{})
	factoryCalls := 0
	server.buildsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildsClient, error) {
		factoryCalls++
		return &fakeMCPBuildsClient{}, nil
	}
	for _, arguments := range []map[string]any{
		{},
		{"app_id": "."},
		{"app_id": ".."},
		{"app_id": "app_1", "unknown": "field"},
		{"app_id": "app_1", "processing_states": repeatedStrings(maxFilterValues + 1)},
		{"app_id": "app_1", "cursor": "x", "exclude_expired": true},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v result = %#v", arguments, result)
		}
	}
	if got := resolver.callCount(); got != 0 || factoryCalls != 0 {
		t.Fatalf("resolver calls = %d, factory calls = %d; want 0, 0", got, factoryCalls)
	}
}

func TestListBuildsChecksAppScopeBeforeFactoryOrProvider(t *testing.T) {
	scope, err := NewAppScope(false, []string{"app_2"})
	if err != nil {
		t.Fatalf("NewAppScope() error: %v", err)
	}
	lease := newFakeLease()
	lease.scope = scope
	resolver := &fakeResolver{lease: lease}
	builds := &fakeMCPBuildsClient{getBuilds: func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error) {
		t.Fatal("provider called despite app scope denial")
		return nil, nil
	}}
	server := newBuildsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), builds)
	factoryCalls := 0
	server.buildsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildsClient, error) {
		factoryCalls++
		return builds, nil
	}

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) {
		t.Fatalf("result = %#v", result)
	}
	if resolver.callCount() != 1 || factoryCalls != 0 {
		t.Fatalf("resolver calls = %d, factory calls = %d", resolver.callCount(), factoryCalls)
	}
}

func TestListBuildsRejectsOversizedProviderResult(t *testing.T) {
	resources := make([]asc.Resource[asc.BuildAttributes], maxBuildsResponseItems+1)
	for index := range resources {
		resources[index] = asc.Resource[asc.BuildAttributes]{ID: "build_" + strings.Repeat("x", index+1)}
	}
	result := toolResult(t, invoke(t, newBuildsTestServer(t, testOptions(), &fakeMCPBuildsClient{
		getBuilds: func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error) {
			return &asc.BuildsResponse{Data: resources}, nil
		},
	}), testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) {
		t.Fatalf("result = %#v", result)
	}
}

func TestListBuildsRejectsProviderControlAndBidiText(t *testing.T) {
	for name, value := range map[string]string{
		"ansi":          "42\x1b[31m",
		"c1":            "42\u0085hidden",
		"bidi override": "42\u202esecret",
	} {
		t.Run(name, func(t *testing.T) {
			result := toolResult(t, invoke(t, newBuildsTestServer(t, testOptions(), &fakeMCPBuildsClient{
				getBuilds: func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error) {
					return &asc.BuildsResponse{Data: []asc.Resource[asc.BuildAttributes]{{
						Type:       asc.ResourceTypeBuilds,
						ID:         "build_1",
						Attributes: asc.BuildAttributes{Version: value},
					}}}, nil
				},
			}), testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"}))
			if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), value) {
				t.Fatalf("result = %#v", result)
			}
		})
	}
}

type mcpBuildsRoundTripFunc func(*http.Request) (*http.Response, error)

func (function mcpBuildsRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return function(request)
}

func newMCPBuildsHTTPClient(t *testing.T, roundTrip mcpBuildsRoundTripFunc) *asc.Client {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded})
	client, err := asc.NewClientFromPEMWithHTTPClient("KEY", "ISSUER", string(privateKey), &http.Client{Transport: roundTrip, Timeout: time.Second})
	clear(privateKey)
	if err != nil {
		t.Fatalf("new ASC client: %v", err)
	}
	return client
}

type recordingBuildResolver struct {
	mu       sync.Mutex
	lease    CredentialLease
	requests []CredentialRequest
}

func (r *recordingBuildResolver) Resolve(_ context.Context, request CredentialRequest) (CredentialLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, request)
	return r.lease, nil
}

func (r *recordingBuildResolver) recordedRequests() []CredentialRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]CredentialRequest(nil), r.requests...)
}

func TestListBuildsUsesAppScopedCredentialAndAudits(t *testing.T) {
	resolver := &recordingBuildResolver{lease: newFakeLease()}
	audit := &fakeAudit{}
	server := newBuildsTestServer(t, testOptionsWith(resolver, allowAuthorizer{}, audit), &fakeMCPBuildsClient{})
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"}))
	if result.IsError {
		t.Fatalf("result = %#v", result)
	}
	requests := resolver.recordedRequests()
	if len(requests) != 1 || requests[0].Operation != buildsListOperation || requests[0].AppID != "app_1" || requests[0].CredentialKind != CredentialKindASCAPI || requests[0].OperationClass != OperationClassRead {
		t.Fatalf("credential requests = %#v", requests)
	}
	records := audit.records()
	if len(records) != 1 || records[0].Operation != buildsListOperation || records[0].AppID != "app_1" || records[0].Outcome != "success" || records[0].Code != "ok" {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestListBuildsCancellationReachesProvider(t *testing.T) {
	started := make(chan struct{})
	builds := &fakeMCPBuildsClient{getBuilds: func(ctx context.Context, _ string, _ ...asc.BuildsOption) (*asc.BuildsResponse, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	lease := newFakeLease()
	audit := &fakeAudit{}
	server := newBuildsTestServer(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), builds)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	type invocation struct {
		response *httptest.ResponseRecorder
		err      error
	}
	done := make(chan invocation, 1)
	go func() {
		response, err := invokeRequest(server, ctx, testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"})
		done <- invocation{response: response, err: err}
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("operation did not start")
	}
	select {
	case invocation := <-done:
		if invocation.err != nil {
			t.Fatalf("invoke request: %v", invocation.err)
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

func TestListBuildsAuthorizesBeforeFactory(t *testing.T) {
	resolver := &fakeResolver{lease: newFakeLease()}
	builds := &fakeMCPBuildsClient{}
	server := newBuildsTestServer(t, testOptionsWith(resolver, denyAuthorizer{err: errors.New("AUTH_CANARY")}, &fakeAudit{}), builds)
	factoryCalls := 0
	server.buildsClientFactory = func(string, string, []byte, time.Duration) (operations.BuildsClient, error) {
		factoryCalls++
		return builds, nil
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_builds_list", map[string]any{"app_id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) || strings.Contains(result.text(), "AUTH_CANARY") {
		t.Fatalf("result = %#v", result)
	}
	if resolver.callCount() != 0 || factoryCalls != 0 {
		t.Fatalf("resolver calls = %d, factory calls = %d", resolver.callCount(), factoryCalls)
	}
}
