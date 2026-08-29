package mcpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

func TestServeHTTPRequiresOneCanonicalProtocolHeader(t *testing.T) {
	server := newTestServer(t, &fakeAppsClient{})
	methods := []struct {
		method string
		name   string
		args   any
	}{
		{method: "server/discover"},
		{method: "tools/list"},
		{method: "tools/call", name: "asc_capabilities", args: map[string]any{}},
	}
	for _, test := range methods {
		t.Run(test.method+" canonical", func(t *testing.T) {
			response := invokeCatalogWithProtocol(t, server, testPrincipal, test.method, test.name, test.args, "2026-07-28", "")
			if response.Code != http.StatusOK {
				t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
			}
		})
		for _, invalid := range []struct {
			name   string
			first  string
			second string
		}{
			{name: "missing"},
			{name: "legacy", first: "2025-11-25"},
			{name: "duplicate", first: "2026-07-28", second: "2025-11-25"},
		} {
			t.Run(test.method+" "+invalid.name, func(t *testing.T) {
				response := invokeCatalogWithProtocol(t, server, testPrincipal, test.method, test.name, test.args, invalid.first, invalid.second)
				if response.Code != http.StatusBadRequest {
					t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
				}
				if strings.Contains(response.Body.String(), "2025-11-25") || strings.Contains(response.Body.String(), "asc_capabilities") {
					t.Fatalf("protocol rejection reflected request data: %s", response.Body.String())
				}
			})
		}
	}
}

func invokeCatalogWithProtocol(t *testing.T, handler http.Handler, principal Principal, method, tool string, arguments any, firstProtocol, secondProtocol string) *httptest.ResponseRecorder {
	t.Helper()
	params := map[string]any{
		"_meta": map[string]any{
			"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
			"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "catalog-test", "version": "1"},
			"io.modelcontextprotocol/clientCapabilities": map[string]any{},
		},
	}
	if method == "tools/call" {
		params["name"] = tool
		params["arguments"] = arguments
	}
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body)).WithContext(WithPrincipal(context.Background(), principal))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Mcp-Method", method)
	if tool != "" {
		request.Header.Set("Mcp-Name", tool)
	}
	if firstProtocol != "" {
		request.Header.Add("Mcp-Protocol-Version", firstProtocol)
	}
	if secondProtocol != "" {
		request.Header.Add("Mcp-Protocol-Version", secondProtocol)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

func TestCatalogToolsAreCredentiallessBoundedAndAudited(t *testing.T) {
	resolver := &fakeResolver{lease: newFakeLease()}
	authorizer := &recordingAuthorizer{}
	audit := &fakeAudit{}
	server := newTestServerWith(t, testOptionsWith(resolver, authorizer, audit), &fakeAppsClient{})
	server.clientFactory = func(string, string, []byte, time.Duration) (operations.AppsClient, error) {
		panic("catalog tools must not create an Apple client")
	}

	for _, invocation := range []struct {
		name string
		args any
	}{
		{name: "asc_catalog_search", args: map[string]any{"query": "metadata", "field": "operation_id", "limit": 2}},
		{name: "asc_command_spec", args: map[string]any{"operation_id": "apps.list"}},
		{name: "asc_capabilities", args: map[string]any{}},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", invocation.name, invocation.args))
		if result.IsError {
			t.Fatalf("%s returned error: %s", invocation.name, result.text())
		}
	}
	if got := resolver.callCount(); got != 0 {
		t.Fatalf("resolver calls = %d, want 0", got)
	}
	requests := authorizer.requests()
	if len(requests) != 3 {
		t.Fatalf("authorization requests = %#v", requests)
	}
	for index, operation := range []string{catalogSearchOperation, commandSpecOperation, capabilitiesOperation} {
		if requests[index].Operation != operation || requests[index].AppID != "" || requests[index].Principal != testPrincipal {
			t.Fatalf("authorization request[%d] = %#v", index, requests[index])
		}
	}
	records := audit.records()
	if len(records) != 3 {
		t.Fatalf("audit records = %#v", records)
	}
	for index, operation := range []string{catalogSearchOperation, commandSpecOperation, capabilitiesOperation} {
		if records[index].Operation != operation || records[index].Subject != testPrincipal.Subject || records[index].Organization != testPrincipal.Organization || records[index].Outcome != "success" || records[index].Code != "ok" || records[index].CredentialProfileID != "" {
			t.Fatalf("audit record[%d] = %#v", index, records[index])
		}
	}
}

func TestCatalogAuthorizationDenialIsAuditedBeforeAnyResolver(t *testing.T) {
	resolver := &fakeResolver{lease: newFakeLease()}
	audit := &fakeAudit{}
	server := newTestServerWith(t, testOptionsWith(resolver, denyAuthorizer{err: errors.New("AUTH_CANARY")}, audit), &fakeAppsClient{})
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_capabilities", map[string]any{}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) || strings.Contains(result.text(), "AUTH_CANARY") {
		t.Fatalf("result = %#v", result)
	}
	if resolver.callCount() != 0 {
		t.Fatalf("resolver calls = %d, want 0", resolver.callCount())
	}
	records := audit.records()
	if len(records) != 1 || records[0].Operation != capabilitiesOperation || records[0].Code != string(codePermissionDenied) {
		t.Fatalf("audit records = %#v", records)
	}
}

func TestCredentiallessDescriptorWhitelistRejectsUnknownAndAlteredDescriptors(t *testing.T) {
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newTestServerWith(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), &fakeAppsClient{})
	altered := catalogSearchDescriptor
	altered.appScoped = true
	tests := []operationDescriptor{
		{id: "catalog.unknown", credentialKind: CredentialKindNone, operationClass: OperationClassRead, credentialless: true},
		altered,
	}
	for _, descriptor := range tests {
		t.Run(descriptor.id, func(t *testing.T) {
			validated := false
			called := false
			err := server.executeCredentialless(WithPrincipal(context.Background(), testPrincipal), descriptor, func(Principal) *safeError {
				validated = true
				return nil
			}, func(context.Context) *safeError {
				called = true
				return nil
			})
			if err == nil || err.code != codeCredentialInvalid {
				t.Fatalf("error = %#v, want credential invalid", err)
			}
			if validated || called {
				t.Fatalf("invalid descriptor reached callbacks: validated=%t called=%t", validated, called)
			}
		})
	}
	if got := resolver.callCount(); got != 0 {
		t.Fatalf("resolver calls = %d, want 0", got)
	}
}

func TestCatalogSearchIsDeterministicAndCursorBound(t *testing.T) {
	server := newTestServer(t, &fakeAppsClient{})
	arguments := map[string]any{"query": "metadata", "field": "operation_id", "limit": 2}
	firstResult := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_catalog_search", arguments))
	if firstResult.IsError {
		t.Fatalf("first search error: %s", firstResult.text())
	}
	var first CatalogSearchOutput
	decodeStructured(t, firstResult.StructuredContent, &first)
	if len(first.Results) != 2 || first.Cursor == "" {
		t.Fatalf("first page = %#v", first)
	}
	if first.Results[0].OperationID >= first.Results[1].OperationID {
		t.Fatalf("results are not ordered: %#v", first.Results)
	}
	secondArgs := map[string]any{"query": "metadata", "field": "operation_id", "limit": 2, "cursor": first.Cursor}
	secondResult := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_catalog_search", secondArgs))
	if secondResult.IsError {
		t.Fatalf("second search error: %s", secondResult.text())
	}
	var second CatalogSearchOutput
	decodeStructured(t, secondResult.StructuredContent, &second)
	if len(second.Results) != 2 || second.Results[0].OperationID <= first.Results[len(first.Results)-1].OperationID {
		t.Fatalf("second page = %#v after %#v", second, first)
	}

	raw, err := base64.RawURLEncoding.DecodeString(first.Cursor)
	if err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	raw[len(raw)-1] ^= 1
	tampered := base64.RawURLEncoding.EncodeToString(raw)
	for name, args := range map[string]map[string]any{
		"tampered":          {"query": "metadata", "field": "operation_id", "limit": 2, "cursor": tampered},
		"query binding":     {"query": "apps", "field": "operation_id", "limit": 2, "cursor": first.Cursor},
		"field binding":     {"query": "metadata", "field": "family", "limit": 2, "cursor": first.Cursor},
		"limit binding":     {"query": "metadata", "field": "operation_id", "limit": 1, "cursor": first.Cursor},
		"principal binding": {"query": "metadata", "field": "operation_id", "limit": 2, "cursor": first.Cursor},
	} {
		principal := testPrincipal
		if name == "principal binding" {
			principal.Subject = "other-user"
		}
		result := toolResult(t, invoke(t, server, principal, "tools/call", "asc_catalog_search", args))
		if !result.IsError || !strings.Contains(result.text(), string(codeInvalidInput)) {
			t.Fatalf("%s result = %#v", name, result)
		}
	}
}

func TestCatalogSearchBoundsAndLiteralFields(t *testing.T) {
	server := newTestServer(t, &fakeAppsClient{})
	for name, arguments := range map[string]map[string]any{
		"query too long":    {"query": strings.Repeat("x", maxCatalogQueryLength+1)},
		"family path":       {"family": "apps/../root"},
		"invalid lifecycle": {"lifecycle": "unknown"},
		"invalid field":     {"field": "argv"},
		"limit too large":   {"limit": maxCatalogPageItems + 1},
	} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_catalog_search", arguments))
		if !result.IsError {
			t.Fatalf("%s result = %#v", name, result)
		}
	}
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_catalog_search", map[string]any{"query": "canonical", "field": "short_summary", "limit": 1}))
	if result.IsError {
		t.Fatalf("literal search error: %s", result.text())
	}
	var output CatalogSearchOutput
	decodeStructured(t, result.StructuredContent, &output)
	if len(output.Results) == 0 || !strings.Contains(strings.ToLower(output.Results[0].ShortSummary), "canonical") {
		t.Fatalf("literal search output = %#v", output)
	}
}

func TestCommandSpecReturnsExactSafeFactsWithoutLongHelp(t *testing.T) {
	server := newTestServer(t, &fakeAppsClient{})
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_command_spec", map[string]any{"operation_id": "apps.list"}))
	if result.IsError {
		t.Fatalf("spec error: %s", result.text())
	}
	if bytes.Contains(result.StructuredContent, []byte("long_help")) || bytes.Contains(result.StructuredContent, []byte("private_key")) || bytes.Contains(result.StructuredContent, []byte("api.appstoreconnect.apple.com")) {
		t.Fatalf("unsafe or verbose spec fields escaped: %s", result.StructuredContent)
	}
	var output CommandSpecOutput
	decodeStructured(t, result.StructuredContent, &output)
	if output.Source.OperationID != "apps.list" || output.Source.CLIPath != "asc apps list" || output.Source.Family != "apps" || output.HostedPolicy.Status != "reviewed" || output.HostedPolicy.Category == nil || *output.HostedPolicy.Category != "render_api" || output.HostedPolicy.RequiredPermission == nil || *output.HostedPolicy.RequiredPermission != "asc:mcp:read" {
		t.Fatalf("spec source/policy = %#v", output)
	}
	if len(output.Flags) == 0 {
		t.Fatal("spec has no flags")
	}
	for _, flag := range output.Flags {
		if flag.Source.Name == "" || len(flag.Source.Usage) > 4096 || strings.ContainsAny(flag.Source.Usage, "\x00\r\n") {
			t.Fatalf("unsafe flag = %#v", flag)
		}
	}
	assertCommandSpecFlagBehavior(t, output, "output", "output")
	metadata := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_command_spec", map[string]any{"operation_id": "metadata.validate"}))
	if metadata.IsError {
		t.Fatalf("metadata.validate spec error: %s", metadata.text())
	}
	var metadataOutput CommandSpecOutput
	decodeStructured(t, metadata.StructuredContent, &metadataOutput)
	if metadataOutput.Source.OperationID != "metadata.validate" {
		t.Fatalf("metadata.validate spec = %#v", metadataOutput.Source)
	}
	compatibility := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_command_spec", map[string]any{"operation_id": "migrate.metadata.pull"}))
	if compatibility.IsError {
		t.Fatalf("migrate.metadata.pull spec error: %s", compatibility.text())
	}
	var compatibilityOutput CommandSpecOutput
	decodeStructured(t, compatibility.StructuredContent, &compatibilityOutput)
	assertCommandSpecFlagBehavior(t, compatibilityOutput, "output", "compatibility_only")
	unknown := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_command_spec", map[string]any{"operation_id": "not-a-command"}))
	if !unknown.IsError || !strings.Contains(unknown.text(), string(codeInvalidInput)) {
		t.Fatalf("unknown spec = %#v", unknown)
	}
}

func assertCommandSpecFlagBehavior(t *testing.T, output CommandSpecOutput, name, want string) {
	t.Helper()
	for _, commandFlag := range output.Flags {
		if commandFlag.Source.Name != name {
			continue
		}
		if commandFlag.Source.Behavior == nil || *commandFlag.Source.Behavior != want || commandFlag.HostedPolicy.Behavior == nil || *commandFlag.HostedPolicy.Behavior != want {
			t.Fatalf("%s --%s behavior source=%v policy=%v, want %q", output.Source.OperationID, name, commandFlag.Source.Behavior, commandFlag.HostedPolicy.Behavior, want)
		}
		return
	}
	t.Fatalf("%s does not expose --%s", output.Source.OperationID, name)
}

func TestEveryCatalogCommandSpecFitsOutputBound(t *testing.T) {
	server := newTestServer(t, &fakeAppsClient{})
	ctx := WithPrincipal(context.Background(), testPrincipal)
	for _, command := range server.catalog.envelope.Commands {
		_, output, err := server.commandSpec(ctx, nil, CommandSpecInput{OperationID: command.OperationID})
		if err != nil {
			t.Fatalf("command %q spec error: %v", command.OperationID, err)
		}
		encoded, err := json.Marshal(output)
		if err != nil {
			t.Fatalf("command %q spec marshal: %v", command.OperationID, err)
		}
		if len(encoded) > maxCatalogOutputBytes {
			t.Fatalf("command %q spec is %d bytes, max %d", command.OperationID, len(encoded), maxCatalogOutputBytes)
		}
	}
}

func TestCapabilitiesExposeLockPendingUnavailableAndNamedTools(t *testing.T) {
	server := newTestServer(t, &fakeAppsClient{})
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_capabilities", map[string]any{}))
	if result.IsError {
		t.Fatalf("capabilities error: %s", result.text())
	}
	var output CapabilitiesOutput
	decodeStructured(t, result.StructuredContent, &output)
	lock := LockedCatalog()
	capabilities := output.Capabilities
	if capabilities.ASCRelease != lock.ASCRelease || capabilities.UpstreamCommit != lock.UpstreamCommit || capabilities.ManifestSHA256 != lock.ManifestSHA256 || capabilities.PolicySHA256 != lock.Policy.SHA256 || capabilities.ReviewedOverlaySHA256 != lock.Policy.ReviewedOverlaySHA256 || capabilities.TagSigned {
		t.Fatalf("lock = %#v", capabilities)
	}
	if capabilities.CanonicalProtocol != "2026-07-28" || len(capabilities.SupportedProtocols) != 1 || capabilities.SupportedProtocols[0] != "2026-07-28" {
		t.Fatalf("protocols = %#v", capabilities)
	}
	wantTools := []string{"asc_apps_list", "asc_apps_view", "asc_builds_beta_detail_view", "asc_builds_info", "asc_builds_list", "asc_builds_uploads_list", "asc_builds_uploads_view", "asc_versions_list", "asc_versions_view", "asc_localizations_list", "asc_testflight_groups_list", "asc_testflight_groups_view", "asc_testflight_prerelease_list", "asc_testflight_prerelease_view", "asc_testflight_prerelease_builds_list", "asc_catalog_search", "asc_command_spec", "asc_capabilities"}
	if !slices.Equal(capabilities.NamedTools, wantTools) {
		t.Fatalf("named tools = %#v", capabilities.NamedTools)
	}
	if capabilities.Counts.Commands != 1844 || capabilities.Counts.Flags != 8963 || capabilities.Counts.ReviewedCommands != 66 || capabilities.Counts.PendingCommands != 1778 || capabilities.Counts.ReviewedFlags != 2751 || capabilities.Counts.PendingFlags != 6212 {
		t.Fatalf("counts = %#v", capabilities.Counts)
	}
	if capabilities.Unavailable.Commands != len(capabilities.Unavailable.OperationIDs) || capabilities.Unavailable.Commands != 0 || !capabilities.Unavailable.ReasonsProvided {
		t.Fatalf("unavailable = %#v", capabilities.Unavailable)
	}
}

func TestCatalogDataTamperAndGeneratedCountsAreRejected(t *testing.T) {
	data := append([]byte{}, embeddedCatalogJSON...)
	if _, err := loadCatalog(data); err != nil {
		t.Fatalf("loadCatalog() error = %v", err)
	}
	digest := sha256.Sum256(data)
	if hex.EncodeToString(digest[:]) != catalogDataSHA256 {
		t.Fatalf("catalog digest = %x, want %s", digest, catalogDataSHA256)
	}
	data[len(data)-1] ^= 1
	if _, err := loadCatalog(data); err == nil {
		t.Fatal("loadCatalog() accepted tampered bytes")
	}
	server := newTestServer(t, &fakeAppsClient{})
	if len(server.catalog.envelope.Commands) != 1844 || server.catalog.envelope.Counts.Flags != 8963 {
		t.Fatalf("catalog counts = %+v", server.catalog.envelope.Counts)
	}
}

func TestNamedToolsRequireExactReviewedPoliciesWhileUnclassifiedFlagsRemainPending(t *testing.T) {
	catalog, err := loadCatalog(embeddedCatalogJSON)
	if err != nil {
		t.Fatalf("loadCatalog() error = %v", err)
	}
	if err := catalog.validateNamedToolPolicies(); err != nil {
		t.Fatalf("validateNamedToolPolicies() error = %v", err)
	}
	for _, expected := range namedToolPolicyExpectations {
		command := catalog.envelope.Commands[catalog.byID[expected.operationID]]
		for _, commandFlag := range command.Flags {
			if commandFlag.Policy.Status != "reviewed" {
				continue
			}
			if commandFlag.Policy.Behavior == nil || (*commandFlag.Policy.Behavior != "output" && *commandFlag.Policy.Behavior != "compatibility_only") {
				t.Fatalf("raw non-output flag %s.%s was implicitly reviewed", expected.operationID, commandFlag.Name)
			}
		}
	}

	for _, test := range []struct {
		name   string
		mutate func(*catalogCommandRecord)
	}{
		{name: "pending", mutate: func(command *catalogCommandRecord) { command.Policy.Status = "needs_review" }},
		{name: "wrong category", mutate: func(command *catalogCommandRecord) {
			value := "render_job"
			command.Policy.Category = &value
		}},
		{name: "executable parent", mutate: func(command *catalogCommandRecord) { command.ExecutableParent = true }},
		{name: "output drift", mutate: func(command *catalogCommandRecord) {
			value := "unbounded"
			command.Policy.OutputLimit = &value
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			drifted := *catalog
			drifted.envelope = catalog.envelope
			drifted.envelope.Commands = append([]catalogCommandRecord(nil), catalog.envelope.Commands...)
			index := drifted.byID[buildsListOperation]
			test.mutate(&drifted.envelope.Commands[index])
			if err := drifted.validateNamedToolPolicies(); err == nil {
				t.Fatal("validateNamedToolPolicies() accepted drift")
			}
		})
	}
}

func TestCatalogToolsHaveNoProviderMetadata(t *testing.T) {
	server := newTestServer(t, &fakeAppsClient{})
	for _, name := range []string{"asc_catalog_search", "asc_command_spec", "asc_capabilities"} {
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", name, map[string]any{}))
		if result.Meta["external_untrusted"] != nil {
			t.Fatalf("%s metadata = %#v", name, result.Meta)
		}
	}
}
