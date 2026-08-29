package mcpserver

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

var testPrincipal = Principal{Subject: "user_123", Organization: "org_123"}

func TestNewRejectsInvalidOptions(t *testing.T) {
	options := testOptions()
	tests := []struct {
		name   string
		mutate func(*Options)
	}{
		{"version", func(options *Options) { options.Version = "" }},
		{"credentials", func(options *Options) { options.Credentials = nil }},
		{"authorizer", func(options *Options) { options.Authorizer = nil }},
		{"audit", func(options *Options) { options.Audit = nil }},
		{"cursor key", func(options *Options) { options.CursorKey = make([]byte, 31) }},
		{"zero timeout", func(options *Options) { options.RequestTimeout = 0 }},
		{"long timeout", func(options *Options) { options.RequestTimeout = maxRequestTimeout + time.Nanosecond }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := options
			test.mutate(&got)
			if _, err := New(got); err == nil {
				t.Fatal("New() error = nil, want invalid options error")
			}
		})
	}
	if _, err := New(options); err != nil {
		t.Fatalf("New() error = %v", err)
	}
}

func TestNewRejectsTypedNilDependencies(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Options)
	}{
		{
			name: "credentials",
			mutate: func(options *Options) {
				var resolver *typedNilResolver
				options.Credentials = resolver
			},
		},
		{
			name: "authorizer",
			mutate: func(options *Options) {
				var authorizer *typedNilAuthorizer
				options.Authorizer = authorizer
			},
		},
		{
			name: "audit",
			mutate: func(options *Options) {
				var audit *typedNilAudit
				options.Audit = audit
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			options := testOptions()
			test.mutate(&options)
			if _, err := New(options); err == nil {
				t.Fatal("New() error = nil, want typed-nil dependency rejection")
			}
		})
	}
}

func TestToolDiscoveryIsStrictAndReadOnly(t *testing.T) {
	server := newTestServer(t, &fakeAppsClient{})
	response := invoke(t, server, testPrincipal, "server/discover", "", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("discover status = %d, body = %s", response.Code, response.Body.String())
	}
	var result struct {
		Result struct {
			Meta              map[string]json.RawMessage `json:"_meta"`
			SupportedVersions []string                   `json:"supportedVersions"`
		} `json:"result"`
	}
	decodeResponse(t, response, &result)
	var serverInfo struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(result.Result.Meta["io.modelcontextprotocol/serverInfo"], &serverInfo); err != nil {
		t.Fatalf("decode server info: %v", err)
	}
	if serverInfo.Name != "asc-mcp" || serverInfo.Version != "test" {
		t.Fatalf("server info = %#v", serverInfo)
	}
	modern := false
	for _, version := range result.Result.SupportedVersions {
		modern = modern || version == "2026-07-28"
	}
	if !modern {
		t.Fatalf("supported versions = %#v", result.Result.SupportedVersions)
	}

	listResponse := invoke(t, server, testPrincipal, "tools/list", "", nil)
	if listResponse.Code != http.StatusOK {
		t.Fatalf("tools/list status = %d, body = %s", listResponse.Code, listResponse.Body.String())
	}
	var listResult struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Annotations map[string]any `json:"annotations"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	decodeResponse(t, listResponse, &listResult)
	if len(listResult.Result.Tools) != 18 {
		t.Fatalf("tool count = %d, want 18", len(listResult.Result.Tools))
	}
	tools := make(map[string]struct {
		Annotations map[string]any
		InputSchema map[string]any
	}, len(listResult.Result.Tools))
	for _, tool := range listResult.Result.Tools {
		tools[tool.Name] = struct {
			Annotations map[string]any
			InputSchema map[string]any
		}{tool.Annotations, tool.InputSchema}
	}
	for _, name := range []string{"asc_apps_list", "asc_apps_view", "asc_builds_beta_detail_view", "asc_builds_info", "asc_builds_list", "asc_builds_uploads_list", "asc_builds_uploads_view", "asc_versions_list", "asc_versions_view", "asc_localizations_list", "asc_testflight_groups_list", "asc_testflight_groups_view", "asc_testflight_prerelease_list", "asc_testflight_prerelease_view", "asc_testflight_prerelease_builds_list"} {
		tool, ok := tools[name]
		if !ok {
			t.Fatalf("missing tool %q", name)
		}
		if tool.Annotations["readOnlyHint"] != true || tool.Annotations["idempotentHint"] != true || tool.Annotations["destructiveHint"] != false || tool.Annotations["openWorldHint"] != true {
			t.Fatalf("%s annotations = %#v", name, tool.Annotations)
		}
		if tool.InputSchema["additionalProperties"] != false {
			t.Fatalf("%s input schema is not strict: %#v", name, tool.InputSchema)
		}
	}
	for _, name := range []string{"asc_catalog_search", "asc_command_spec", "asc_capabilities"} {
		tool, ok := tools[name]
		if !ok {
			t.Fatalf("missing tool %q", name)
		}
		if tool.Annotations["readOnlyHint"] != true || tool.Annotations["idempotentHint"] != true || tool.Annotations["destructiveHint"] != false || tool.Annotations["openWorldHint"] != false {
			t.Fatalf("%s annotations = %#v", name, tool.Annotations)
		}
		if tool.InputSchema["additionalProperties"] != false {
			t.Fatalf("%s input schema is not strict: %#v", name, tool.InputSchema)
		}
	}
	listProperties := tools["asc_apps_list"].InputSchema["properties"].(map[string]any)
	if len(listProperties) != 8 {
		t.Fatalf("list schema properties = %#v", listProperties)
	}
	for _, unexpected := range []string{"next_url", "app_info_fields", "argv", "url", "path"} {
		if _, ok := listProperties[unexpected]; ok {
			t.Fatalf("unexpected list input property %q", unexpected)
		}
	}
	if listProperties["limit"].(map[string]any)["minimum"] != float64(1) || listProperties["limit"].(map[string]any)["maximum"] != float64(200) {
		t.Fatalf("limit schema = %#v", listProperties["limit"])
	}
}

func TestListAndViewMapOnlySafeAppFields(t *testing.T) {
	rights := asc.ContentRightsDeclarationUsesThirdPartyContent
	apps := &fakeAppsClient{
		getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
			return &asc.AppsResponse{
				Data: []asc.Resource[asc.AppAttributes]{{
					ID: "app_1",
					Attributes: asc.AppAttributes{
						Name:                     "Example",
						BundleID:                 "com.example.app",
						SKU:                      "EXAMPLE",
						PrimaryLocale:            "en-US",
						ContentRightsDeclaration: &rights,
					},
				}},
				Links: asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps?cursor=provider-secret"},
			}, nil
		},
		getApp: func(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error) {
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{
				ID: "app_1",
				Attributes: asc.AppAttributes{
					Name:          "Example",
					BundleID:      "com.example.app",
					SKU:           "EXAMPLE",
					PrimaryLocale: "en-US",
				},
			}}, nil
		},
	}
	server := newTestServer(t, apps)

	listResponse := invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{"limit": 1})
	listResult := toolResult(t, listResponse)
	if listResult.IsError || listResult.Meta["external_untrusted"] != true {
		t.Fatalf("list result = %#v", listResult)
	}
	var listOutput ListAppsOutput
	decodeStructured(t, listResult.StructuredContent, &listOutput)
	if len(listOutput.Apps) != 1 || listOutput.Apps[0].BundleID != "com.example.app" || listOutput.Apps[0].ContentRightsDeclaration == nil {
		t.Fatalf("list output = %#v", listOutput)
	}
	if listOutput.Cursor == "" || strings.Contains(listOutput.Cursor, "provider-secret") || strings.Contains(listOutput.Cursor, "api.appstoreconnect") {
		t.Fatalf("opaque cursor = %q", listOutput.Cursor)
	}
	if nextURL, err := server.cursors.open(testPrincipal, appsListOperation, listOutput.Cursor); err != nil || nextURL != "https://api.appstoreconnect.apple.com/v1/apps?cursor=provider-secret" {
		t.Fatalf("cursor open = %q, %v", nextURL, err)
	}
	if bytes.Contains(listResult.StructuredContent, []byte("links")) || bytes.Contains(listResult.StructuredContent, []byte("included")) || bytes.Contains(listResult.StructuredContent, []byte("provider-secret")) {
		t.Fatalf("unsafe provider fields escaped: %s", listResult.StructuredContent)
	}

	viewResponse := invoke(t, server, testPrincipal, "tools/call", "asc_apps_view", map[string]any{"id": "app_1"})
	viewResult := toolResult(t, viewResponse)
	if viewResult.IsError || viewResult.Meta["external_untrusted"] != true {
		t.Fatalf("view result = %#v", viewResult)
	}
	var viewOutput ViewAppOutput
	decodeStructured(t, viewResult.StructuredContent, &viewOutput)
	if viewOutput.App.ID != "app_1" || viewOutput.App.Name != "Example" || viewOutput.App.ContentRightsDeclaration != nil {
		t.Fatalf("view output = %#v", viewOutput)
	}
}

func TestCursorRejectsWrongBindingExpiryTamperingAndOversizeValues(t *testing.T) {
	now := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)
	codec := cursorCodec{key: bytes.Repeat([]byte{1}, 32), clock: func() time.Time { return now }}
	cursor, err := codec.seal(testPrincipal, appsListOperation, "/v1/apps?cursor=next")
	if err != nil {
		t.Fatalf("seal() error = %v", err)
	}
	if strings.Contains(cursor, "/v1/apps") {
		t.Fatalf("cursor leaks next URL: %q", cursor)
	}
	if got, err := codec.open(testPrincipal, appsListOperation, cursor); err != nil || got != "/v1/apps?cursor=next" {
		t.Fatalf("open() = %q, %v", got, err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	raw[len(raw)-1] ^= 1
	tampered := base64.RawURLEncoding.EncodeToString(raw)
	for _, test := range []struct {
		name      string
		principal Principal
		operation string
		cursor    string
	}{
		{"subject", Principal{Subject: "another", Organization: testPrincipal.Organization}, appsListOperation, cursor},
		{"organization", Principal{Subject: testPrincipal.Subject, Organization: "other"}, appsListOperation, cursor},
		{"operation", testPrincipal, appsViewOperation, cursor},
		{"tampered", testPrincipal, appsListOperation, tampered},
		{"oversize", testPrincipal, appsListOperation, strings.Repeat("a", maxCursorSize+1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := codec.open(test.principal, test.operation, test.cursor); err == nil {
				t.Fatal("open() error = nil, want rejection")
			}
		})
	}
	now = now.Add(cursorTTL)
	if _, err := codec.open(testPrincipal, appsListOperation, cursor); err == nil {
		t.Fatal("open() error = nil after expiry")
	}
	if _, err := codec.seal(testPrincipal, appsListOperation, strings.Repeat("x", maxCursorSize)); err == nil {
		t.Fatal("seal() error = nil for oversized cursor")
	}
}

func TestInvalidInputsAreRejectedWithoutCredentialResolution(t *testing.T) {
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newTestServerWith(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), &fakeAppsClient{})
	for _, arguments := range []map[string]any{
		{"unknown": "field"},
		{"bundle_ids": repeatedStrings(maxFilterValues + 1)},
		{"cursor": "x", "limit": 1},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", arguments))
		if !result.IsError {
			t.Fatalf("arguments %#v accepted", arguments)
		}
	}
	if got := resolver.callCount(); got != 0 {
		t.Fatalf("resolver calls = %d, want 0", got)
	}
}

func TestMissingPrincipalIsRejectedBeforeAuthorizationAndAudit(t *testing.T) {
	resolver := &fakeResolver{lease: newFakeLease()}
	authorizer := &recordingAuthorizer{}
	audit := &fakeAudit{}
	server := newTestServerWith(t, testOptionsWith(resolver, authorizer, audit), &fakeAppsClient{})

	result := toolResult(t, invoke(t, server, Principal{}, "tools/call", "asc_apps_list", map[string]any{}))
	if !result.IsError || !strings.Contains(result.text(), string(codeUnauthenticated)) {
		t.Fatalf("result = %#v", result)
	}
	if resolver.callCount() != 0 || authorizer.callCount() != 0 || len(audit.records()) != 0 {
		t.Fatalf("resolver=%d authorizer=%d audit=%#v", resolver.callCount(), authorizer.callCount(), audit.records())
	}
}

func TestAuthorizationRunsBeforeCredentialsAndAuditsDenial(t *testing.T) {
	resolver := &fakeResolver{lease: newFakeLease()}
	audit := &fakeAudit{}
	server := newTestServerWith(t, testOptionsWith(resolver, denyAuthorizer{err: errors.New("AUTH_CANARY")}, audit), &fakeAppsClient{})
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) || strings.Contains(result.text(), "AUTH_CANARY") {
		t.Fatalf("result = %#v", result)
	}
	if got := resolver.callCount(); got != 0 {
		t.Fatalf("resolver calls = %d, want 0", got)
	}
	records := audit.records()
	if len(records) != 1 || records[0].Code != string(codePermissionDenied) || records[0].Outcome != "failure" {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestSuccessfulOperationFailsSafelyWhenAuditIsUnavailable(t *testing.T) {
	audit := &fakeAudit{err: errors.New("AUDIT_CANARY")}
	server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), &fakeAppsClient{})

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
	if !result.IsError || !strings.Contains(result.text(), string(codeAuditUnavailable)) || strings.Contains(result.text(), "AUDIT_CANARY") {
		t.Fatalf("result = %#v", result)
	}
	records := audit.records()
	if len(records) != 1 || records[0].Outcome != "success" || records[0].Code != "ok" {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestUnsafeProviderNextURLIsRejectedBeforeCursorIssuance(t *testing.T) {
	apps := &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
		return &asc.AppsResponse{Links: asc.Links{Next: "https://attacker.example/v1/apps?cursor=provider-secret"}}, nil
	}}
	server := newTestServer(t, apps)

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
	if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "attacker.example") || strings.Contains(result.text(), "provider-secret") {
		t.Fatalf("result = %#v", result)
	}
}

func TestSafeErrorsLeaseCleanupAndPEMZeroing(t *testing.T) {
	t.Run("resolver error stays safe", func(t *testing.T) {
		resolver := &fakeResolver{err: errors.New("RESOLVER_CANARY")}
		server := newTestServerWith(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), &fakeAppsClient{})
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		if !result.IsError || !strings.Contains(result.text(), string(codeCredentialUnavailable)) || strings.Contains(result.text(), "RESOLVER_CANARY") {
			t.Fatalf("result = %#v", result)
		}
	})

	t.Run("provider error stays safe and closes zeroed lease", func(t *testing.T) {
		lease := newFakeLease()
		resolver := &fakeResolver{lease: lease}
		var factoryPEM []byte
		audit := &fakeAudit{onRecord: func(AuditEvent) {
			if lease.closeCount() != 1 || len(factoryPEM) == 0 || !allZero(factoryPEM) {
				t.Errorf("audit saw lease close = %d, zeroed PEM = %v", lease.closeCount(), allZero(factoryPEM))
			}
		}}
		server := newTestServerWith(t, testOptionsWith(resolver, allowAuthorizer{}, audit), &fakeAppsClient{})
		server.clientFactory = func(_ string, _ string, privateKeyPEM []byte, _ time.Duration) (operations.AppsClient, error) {
			factoryPEM = privateKeyPEM
			return &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
				return nil, errors.New("PROVIDER_CANARY")
			}}, nil
		}
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "PROVIDER_CANARY") {
			t.Fatalf("result = %#v", result)
		}
		if lease.closeCount() != 1 || len(factoryPEM) == 0 || !allZero(factoryPEM) {
			t.Fatalf("lease close = %d, zeroed PEM = %v", lease.closeCount(), allZero(factoryPEM))
		}
	})

	t.Run("oversized provider response stays safe", func(t *testing.T) {
		server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, &fakeAudit{}), &fakeAppsClient{
			getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
				return nil, fmt.Errorf("read apps response: %w", asc.ErrResponseBodyTooLarge)
			},
		})
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "response body") {
			t.Fatalf("result = %#v", result)
		}
	})

	t.Run("close error remains safe", func(t *testing.T) {
		lease := newFakeLease()
		lease.closeErr = errors.New("CLOSE_CANARY")
		server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, &fakeAudit{}), &fakeAppsClient{})
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		if !result.IsError || !strings.Contains(result.text(), string(codeCredentialUnavailable)) || strings.Contains(result.text(), "CLOSE_CANARY") {
			t.Fatalf("result = %#v", result)
		}
	})
}

func TestCredentialLeaseCleanupSurvivesPanic(t *testing.T) {
	lease := newFakeLease()
	audit := &fakeAudit{}
	server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), &fakeAppsClient{})
	var factoryPEM []byte
	server.clientFactory = func(_ string, _ string, privateKeyPEM []byte, _ time.Duration) (operations.AppsClient, error) {
		factoryPEM = privateKeyPEM
		return &fakeAppsClient{}, nil
	}

	const panicValue = "PANIC_CANARY"
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_ = server.execute(
			WithPrincipal(context.Background(), testPrincipal),
			appsListDescriptor,
			"",
			func(Principal) *safeError { return nil },
			func(context.Context, operations.AppsClient, AppScope) *safeError { panic(panicValue) },
		)
	}()

	if recovered != panicValue {
		t.Fatalf("recovered panic = %#v, want %q", recovered, panicValue)
	}
	if lease.closeCount() != 1 {
		t.Fatalf("lease close count = %d, want 1", lease.closeCount())
	}
	if len(factoryPEM) == 0 || !allZero(factoryPEM) {
		t.Fatalf("zeroed PEM = %v", allZero(factoryPEM))
	}
	if records := audit.records(); len(records) != 0 {
		t.Fatalf("audit records = %#v, want none after panic", records)
	}
}

func TestListAppsRejectsOversizedProviderResult(t *testing.T) {
	apps := make([]asc.Resource[asc.AppAttributes], maxAppsResponseItems+1)
	for index := range apps {
		apps[index] = asc.Resource[asc.AppAttributes]{ID: fmt.Sprintf("app_%d", index)}
	}
	audit := &fakeAudit{}
	server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), &fakeAppsClient{
		getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
			return &asc.AppsResponse{Data: apps}, nil
		},
	})

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
	if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "app_200") {
		t.Fatalf("result = %#v", result)
	}
	records := audit.records()
	if len(records) != 1 || records[0].Code != string(codeProviderFailed) {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestRequestCancellationReachesOperation(t *testing.T) {
	started := make(chan struct{})
	lease := newFakeLease()
	audit := &fakeAudit{}
	apps := &fakeAppsClient{getApps: func(ctx context.Context, _ ...asc.AppsOption) (*asc.AppsResponse, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), apps)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	type invocation struct {
		response *httptest.ResponseRecorder
		err      error
	}
	done := make(chan invocation, 1)
	go func() {
		response, err := invokeRequest(server, ctx, testPrincipal, "tools/call", "asc_apps_list", map[string]any{})
		done <- invocation{response: response, err: err}
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(3 * time.Second):
		cancel()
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

func TestRequestTimeoutCancelsOperationAndAudits(t *testing.T) {
	observed := make(chan error, 1)
	lease := newFakeLease()
	audit := &fakeAudit{}
	apps := &fakeAppsClient{getApps: func(ctx context.Context, _ ...asc.AppsOption) (*asc.AppsResponse, error) {
		<-ctx.Done()
		observed <- ctx.Err()
		return nil, ctx.Err()
	}}
	options := testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit)
	options.RequestTimeout = 500 * time.Millisecond
	server := newTestServerWith(t, options, apps)

	started := time.Now()
	if _, err := invokeRequest(server, context.Background(), testPrincipal, "tools/call", "asc_apps_list", map[string]any{}); err != nil {
		t.Fatalf("invoke request: %v", err)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("request timeout took %s", elapsed)
	}
	select {
	case err := <-observed:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("operation context error = %v, want deadline exceeded", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("operation did not observe request timeout")
	}
	if lease.closeCount() != 1 {
		t.Fatalf("lease close count = %d, want 1", lease.closeCount())
	}
	records := audit.records()
	if len(records) != 1 || records[0].Code != string(codeProviderFailed) {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestConcurrentStatelessCalls(t *testing.T) {
	resolver := &fakeResolver{newLease: func() CredentialLease { return newFakeLease() }}
	apps := &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
		return &asc.AppsResponse{}, nil
	}}
	server := newTestServerWith(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), apps)
	server.clientFactory = func(_ string, _ string, _ []byte, _ time.Duration) (operations.AppsClient, error) { return apps, nil }
	var wait sync.WaitGroup
	errCh := make(chan error, 24)
	for range 24 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			response, err := invokeRequest(server, context.Background(), testPrincipal, "tools/call", "asc_apps_list", map[string]any{})
			if err != nil {
				errCh <- err
				return
			}
			result, err := parseToolResult(response)
			if err != nil {
				errCh <- err
				return
			}
			if result.IsError {
				errCh <- errors.New(result.text())
			}
		}()
	}
	wait.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
	if got := resolver.callCount(); got != 24 {
		t.Fatalf("resolver calls = %d, want 24", got)
	}
}

type fakeResolver struct {
	mu       sync.Mutex
	lease    CredentialLease
	newLease func() CredentialLease
	err      error
	calls    int
}

type typedNilResolver struct{}

func (*typedNilResolver) Resolve(context.Context, CredentialRequest) (CredentialLease, error) {
	panic("typed-nil resolver should have been rejected")
}

func (r *fakeResolver) Resolve(_ context.Context, _ CredentialRequest) (CredentialLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.newLease != nil {
		return r.newLease(), r.err
	}
	return r.lease, r.err
}

func (r *fakeResolver) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

type fakeLease struct {
	mu        sync.Mutex
	profileID string
	kind      CredentialKind
	scope     AppScope
	keyID     string
	issuerID  string
	pem       []byte
	closeErr  error
	closes    int
}

func newFakeLease() *fakeLease {
	return &fakeLease{
		profileID: "profile_123",
		kind:      CredentialKindASCAPI,
		scope:     AppScope{allowAllApps: true},
		keyID:     "KEY",
		issuerID:  "ISSUER",
		pem:       []byte("PRIVATE_KEY_CANARY"),
	}
}

func (l *fakeLease) ProfileID() string     { return l.profileID }
func (l *fakeLease) Kind() CredentialKind  { return l.kind }
func (l *fakeLease) AppScope() AppScope    { return l.scope }
func (l *fakeLease) KeyID() string         { return l.keyID }
func (l *fakeLease) IssuerID() string      { return l.issuerID }
func (l *fakeLease) PrivateKeyPEM() []byte { return l.pem }
func (l *fakeLease) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closes++
	return l.closeErr
}

func (l *fakeLease) closeCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closes
}

type fakeAppsClient struct {
	getApps func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error)
	getApp  func(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error)
}

func (c *fakeAppsClient) GetApps(ctx context.Context, options ...asc.AppsOption) (*asc.AppsResponse, error) {
	if c.getApps == nil {
		return &asc.AppsResponse{}, nil
	}
	return c.getApps(ctx, options...)
}

func (c *fakeAppsClient) GetAppWithOptions(ctx context.Context, id string, options ...asc.AppOption) (*asc.AppResponse, error) {
	if c.getApp == nil {
		return &asc.AppResponse{}, nil
	}
	return c.getApp(ctx, id, options...)
}

type allowAuthorizer struct{}

func (allowAuthorizer) Authorize(context.Context, AuthorizationRequest) error { return nil }

type typedNilAuthorizer struct{}

func (*typedNilAuthorizer) Authorize(context.Context, AuthorizationRequest) error {
	panic("typed-nil authorizer should have been rejected")
}

type denyAuthorizer struct{ err error }

func (a denyAuthorizer) Authorize(context.Context, AuthorizationRequest) error { return a.err }

type recordingAuthorizer struct {
	mu         sync.Mutex
	calls      int
	requestLog []AuthorizationRequest
}

func (a *recordingAuthorizer) Authorize(_ context.Context, request AuthorizationRequest) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	a.requestLog = append(a.requestLog, request)
	return nil
}

func (a *recordingAuthorizer) callCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

func (a *recordingAuthorizer) requests() []AuthorizationRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]AuthorizationRequest(nil), a.requestLog...)
}

type fakeAudit struct {
	mu       sync.Mutex
	events   []AuditEvent
	err      error
	onRecord func(AuditEvent)
}

type typedNilAudit struct{}

func (*typedNilAudit) Record(context.Context, AuditEvent) error {
	panic("typed-nil audit sink should have been rejected")
}

func (a *fakeAudit) Record(_ context.Context, event AuditEvent) error {
	a.mu.Lock()
	a.events = append(a.events, event)
	err := a.err
	onRecord := a.onRecord
	a.mu.Unlock()
	if onRecord != nil {
		onRecord(event)
	}
	return err
}

func (a *fakeAudit) records() []AuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]AuditEvent(nil), a.events...)
}

func testOptions() Options {
	return testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, &fakeAudit{})
}

func testOptionsWith(resolver CredentialResolver, authorizer Authorizer, audit AuditSink) Options {
	return Options{
		Version:        "test",
		Credentials:    resolver,
		Authorizer:     authorizer,
		Audit:          audit,
		CursorKey:      bytes.Repeat([]byte{7}, 32),
		RequestTimeout: time.Second,
	}
}

func newTestServer(t *testing.T, apps operations.AppsClient) *server {
	t.Helper()
	return newTestServerWith(t, testOptions(), apps)
}

func newTestServerWith(t *testing.T, options Options, apps operations.AppsClient) *server {
	t.Helper()
	server, err := newServer(options)
	if err != nil {
		t.Fatalf("newServer() error = %v", err)
	}
	server.clientFactory = func(_ string, _ string, _ []byte, _ time.Duration) (operations.AppsClient, error) { return apps, nil }
	return server
}

func invoke(t *testing.T, handler http.Handler, principal Principal, method, tool string, arguments any) *httptest.ResponseRecorder {
	t.Helper()
	return invokeWithContext(t, handler, context.Background(), principal, method, tool, arguments)
}

func invokeWithContext(t *testing.T, handler http.Handler, ctx context.Context, principal Principal, method, tool string, arguments any) *httptest.ResponseRecorder {
	t.Helper()
	response, err := invokeRequest(handler, ctx, principal, method, tool, arguments)
	if err != nil {
		t.Fatalf("invoke request: %v", err)
	}
	return response
}

func invokeRequest(handler http.Handler, ctx context.Context, principal Principal, method, tool string, arguments any) (*httptest.ResponseRecorder, error) {
	params := map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}
	if method == "tools/call" {
		params["name"] = tool
		params["arguments"] = arguments
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body)).WithContext(WithPrincipal(ctx, principal))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	request.Header.Set("Mcp-Method", method)
	if tool != "" {
		request.Header.Set("Mcp-Name", tool)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response, nil
}

type decodedToolResult struct {
	IsError bool           `json:"isError"`
	Meta    map[string]any `json:"_meta"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
}

func toolResult(t *testing.T, response *httptest.ResponseRecorder) decodedToolResult {
	t.Helper()
	result, err := parseToolResult(response)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func parseToolResult(response *httptest.ResponseRecorder) (decodedToolResult, error) {
	if response.Code != http.StatusOK {
		return decodedToolResult{}, fmt.Errorf("tool status = %d, body = %s", response.Code, response.Body.String())
	}
	var envelope struct {
		Result decodedToolResult `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		return decodedToolResult{}, fmt.Errorf("decode response %q: %w", response.Body.String(), err)
	}
	return envelope.Result, nil
}

func (r decodedToolResult) text() string {
	var text strings.Builder
	for _, content := range r.Content {
		text.WriteString(content.Text)
	}
	return text.String()
}

func decodeResponse(t *testing.T, response *httptest.ResponseRecorder, target any) {
	t.Helper()
	if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
		t.Fatalf("decode response %q: %v", response.Body.String(), err)
	}
}

func decodeStructured(t *testing.T, raw json.RawMessage, target any) {
	t.Helper()
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatalf("decode structured content %q: %v", raw, err)
	}
}

func repeatedStrings(count int) []string {
	values := make([]string, count)
	for index := range values {
		values[index] = "value"
	}
	return values
}

func allZero(values []byte) bool {
	for _, value := range values {
		if value != 0 {
			return false
		}
	}
	return true
}
