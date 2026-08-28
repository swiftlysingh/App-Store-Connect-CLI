package mcpserver

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

func TestAppScopeCopiesIDsAndDefaultsToDeny(t *testing.T) {
	ids := []string{"app_1"}
	scope, err := NewAppScope(false, ids)
	if err != nil {
		t.Fatalf("NewAppScope() error = %v", err)
	}
	ids[0] = "app_2"
	got := scope.AppIDs()
	got[0] = "app_3"
	if scope.AllowAllApps() || !scope.Allows("app_1") || scope.Allows(" app_1 ") || scope.Allows("app_2") || scope.Allows("app_3") {
		t.Fatalf("scope did not retain an immutable app ID set: %#v", scope.AppIDs())
	}
	if (AppScope{}).Allows("app_1") {
		t.Fatal("zero AppScope allows an app, want deny")
	}
	if _, err := NewAppScope(true, []string{"app_1"}); err == nil {
		t.Fatal("NewAppScope() accepted both allow-all and explicit IDs")
	}
	for _, appID := range []string{"app?cursor=escape", "app\n1", "app,1", "äpp"} {
		if _, err := NewAppScope(false, []string{appID}); err == nil {
			t.Fatalf("NewAppScope() accepted unsafe app ID %q", appID)
		}
	}
}

func TestCredentialRequestUsesServerSelectedMetadata(t *testing.T) {
	for _, invocation := range []struct {
		name      string
		tool      string
		arguments map[string]any
		operation string
		appID     string
	}{
		{name: "list", tool: "asc_apps_list", arguments: map[string]any{}, operation: appsListOperation},
		{name: "view", tool: "asc_apps_view", arguments: map[string]any{"id": "app_1"}, operation: appsViewOperation, appID: "app_1"},
	} {
		t.Run(invocation.name, func(t *testing.T) {
			resolver := &recordingCredentialResolver{lease: newFakeLease()}
			apps := &fakeAppsClient{}
			if invocation.appID != "" {
				apps.getApp = func(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error) {
					return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{ID: invocation.appID}}, nil
				}
			}
			server := newTestServerWith(t, testOptionsWith(resolver, allowAuthorizer{}, &fakeAudit{}), apps)
			result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", invocation.tool, invocation.arguments))
			if result.IsError {
				t.Fatalf("tool result = %#v", result)
			}
			request := resolver.lastRequest(t)
			if request.Operation != invocation.operation || request.AppID != invocation.appID || request.CredentialKind != CredentialKindASCAPI || request.OperationClass != OperationClassRead {
				t.Fatalf("credential request = %#v", request)
			}
		})
	}
}

func TestAppScopeIsEnforcedBeforeAppleCalls(t *testing.T) {
	t.Run("view", func(t *testing.T) {
		lease := newFakeLease()
		lease.scope = mustAppScope(t, false, []string{"app_1"})
		audit := &fakeAudit{}
		server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), &fakeAppsClient{
			getApp: func(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error) {
				t.Fatal("Apple call for an out-of-scope app")
				return nil, nil
			},
		})

		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_view", map[string]any{"id": "app_2"}))
		if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) {
			t.Fatalf("result = %#v", result)
		}
		assertAuditProfile(t, audit.records(), "profile_123")
	})

	t.Run("empty list scope", func(t *testing.T) {
		lease := newFakeLease()
		lease.scope = mustAppScope(t, false, nil)
		audit := &fakeAudit{}
		server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), &fakeAppsClient{
			getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
				t.Fatal("Apple call for an empty app scope")
				return nil, nil
			},
		})

		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) {
			t.Fatalf("result = %#v", result)
		}
		assertAuditProfile(t, audit.records(), "profile_123")
	})

	t.Run("wrong credential kind", func(t *testing.T) {
		lease := newFakeLease()
		lease.kind = CredentialKind("other")
		audit := &fakeAudit{}
		server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), &fakeAppsClient{
			getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
				t.Fatal("Apple call for the wrong credential kind")
				return nil, nil
			},
		})

		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		if !result.IsError || !strings.Contains(result.text(), string(codeCredentialInvalid)) {
			t.Fatalf("result = %#v", result)
		}
		assertAuditProfile(t, audit.records(), "profile_123")
	})
}

func TestScopedListFiltersResultsAndProtectsCursors(t *testing.T) {
	var providerCalls int
	newLease := func() CredentialLease {
		lease := newFakeLease()
		lease.scope = mustAppScope(t, false, []string{"app_1"})
		return lease
	}
	server := newTestServerWith(t, testOptionsWith(&fakeResolver{newLease: newLease}, allowAuthorizer{}, &fakeAudit{}), &fakeAppsClient{
		getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
			providerCalls++
			return &asc.AppsResponse{
				Data: []asc.Resource[asc.AppAttributes]{
					{ID: "app_1", Attributes: asc.AppAttributes{Name: "Allowed"}},
					{ID: "app_2", Attributes: asc.AppAttributes{Name: "Forbidden"}},
				},
				Links: asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps?filter%5Bid%5D=app_1&cursor=next"},
			}, nil
		},
	})

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
	if result.IsError {
		t.Fatalf("list result = %#v", result)
	}
	var output ListAppsOutput
	decodeStructured(t, result.StructuredContent, &output)
	if len(output.Apps) != 1 || output.Apps[0].ID != "app_1" || output.Cursor == "" {
		t.Fatalf("scoped list output = %#v", output)
	}

	cursor, err := server.cursors.seal(testPrincipal, appsListOperation, "https://api.appstoreconnect.apple.com/v1/apps?filter%5Bid%5D=app_2&cursor=escape")
	if err != nil {
		t.Fatalf("seal cursor: %v", err)
	}
	result = toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{"cursor": cursor}))
	if !result.IsError || !strings.Contains(result.text(), string(codePermissionDenied)) {
		t.Fatalf("out-of-scope cursor result = %#v", result)
	}
	if providerCalls != 1 {
		t.Fatalf("provider calls = %d, want only the scoped initial request", providerCalls)
	}
}

func TestScopedListRejectsNextURLThatDropsScope(t *testing.T) {
	lease := newFakeLease()
	lease.scope = mustAppScope(t, false, []string{"app_1"})
	server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, &fakeAudit{}), &fakeAppsClient{
		getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
			return &asc.AppsResponse{Links: asc.Links{Next: "https://api.appstoreconnect.apple.com/v1/apps?cursor=PROVIDER_CANARY"}}, nil
		},
	})

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
	if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) || strings.Contains(result.text(), "PROVIDER_CANARY") {
		t.Fatalf("result = %#v", result)
	}
}

func TestScopedViewRejectsUnexpectedProviderApp(t *testing.T) {
	lease := newFakeLease()
	lease.scope = mustAppScope(t, false, []string{"app_1"})
	server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, &fakeAudit{}), &fakeAppsClient{
		getApp: func(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error) {
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{ID: "app_2"}}, nil
		},
	})

	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_view", map[string]any{"id": "app_1"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeProviderFailed)) {
		t.Fatalf("result = %#v", result)
	}
}

func TestAuditCredentialProfileFollowsResolution(t *testing.T) {
	t.Run("authorization and validation failures", func(t *testing.T) {
		deniedAudit := &fakeAudit{}
		denied := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, denyAuthorizer{err: errors.New("deny")}, deniedAudit), &fakeAppsClient{})
		_ = toolResult(t, invoke(t, denied, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		assertAuditProfile(t, deniedAudit.records(), "")

		validationAudit := &fakeAudit{}
		validationResolver := &fakeResolver{lease: newFakeLease()}
		validation := newTestServerWith(t, testOptionsWith(validationResolver, allowAuthorizer{}, validationAudit), &fakeAppsClient{})
		if _, _, err := validation.listApps(WithPrincipal(context.Background(), testPrincipal), nil, ListAppsInput{Limit: -1}); err == nil {
			t.Fatal("listApps() accepted invalid input")
		}
		if validationResolver.callCount() != 0 {
			t.Fatalf("resolver calls = %d, want 0 after validation failure", validationResolver.callCount())
		}
		assertAuditProfile(t, validationAudit.records(), "")
	})

	t.Run("resolved lease", func(t *testing.T) {
		audit := &fakeAudit{}
		server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: newFakeLease()}, allowAuthorizer{}, audit), &fakeAppsClient{})
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		if result.IsError {
			t.Fatalf("result = %#v", result)
		}
		assertAuditProfile(t, audit.records(), "profile_123")
	})

	t.Run("invalid profile ID", func(t *testing.T) {
		lease := newFakeLease()
		lease.profileID = "profile\ncanary"
		audit := &fakeAudit{}
		server := newTestServerWith(t, testOptionsWith(&fakeResolver{lease: lease}, allowAuthorizer{}, audit), &fakeAppsClient{
			getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
				t.Fatal("Apple call for an invalid credential profile ID")
				return nil, nil
			},
		})
		result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_list", map[string]any{}))
		if !result.IsError || !strings.Contains(result.text(), string(codeCredentialInvalid)) {
			t.Fatalf("result = %#v", result)
		}
		assertAuditProfile(t, audit.records(), "")
	})
}

func TestProbeCredentialUsesOneBoundedReadAndClearsPEM(t *testing.T) {
	material := testCredentialMaterial(t)
	var calls int
	var factoryPEM []byte
	client := &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
		calls++
		return &asc.AppsResponse{}, nil
	}}
	err := probeCredential(context.Background(), material, func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.AppsClient, error) {
		if keyID != "KEY123" || issuerID != "issuer" || timeout != credentialProbeTimeout {
			t.Fatalf("probe factory input = (%q, %q, %s)", keyID, issuerID, timeout)
		}
		factoryPEM = privateKeyPEM
		return client, nil
	})
	if err != nil {
		t.Fatalf("probeCredential() error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("probe calls = %d, want 1", calls)
	}
	if !allZero(material.PrivateKeyPEM) || !allZero(factoryPEM) {
		t.Fatal("ProbeCredential() did not clear the supplied PEM bytes")
	}
}

func TestProbeCredentialReturnsOnlySafeClassifiedErrors(t *testing.T) {
	for _, test := range []struct {
		name     string
		material func(*testing.T) CredentialMaterial
	}{
		{name: "multiple PEM blocks", material: func(t *testing.T) CredentialMaterial {
			material := testCredentialMaterial(t)
			material.PrivateKeyPEM = append(material.PrivateKeyPEM, material.PrivateKeyPEM...)
			return material
		}},
		{name: "non P-256 PEM", material: func(t *testing.T) CredentialMaterial {
			return testCredentialMaterialForCurve(t, elliptic.P384())
		}},
		{name: "empty issuer", material: func(t *testing.T) CredentialMaterial {
			material := testCredentialMaterial(t)
			material.IssuerID = ""
			return material
		}},
		{name: "control in key ID", material: func(t *testing.T) CredentialMaterial {
			material := testCredentialMaterial(t)
			material.KeyID = "KEY\n123"
			return material
		}},
		{name: "query delimiter in issuer", material: func(t *testing.T) CredentialMaterial {
			material := testCredentialMaterial(t)
			material.IssuerID = "issuer?next=escape"
			return material
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			material := test.material(t)
			factoryCalls := 0
			err := probeCredential(context.Background(), material, func(string, string, []byte, time.Duration) (operations.AppsClient, error) {
				factoryCalls++
				return nil, nil
			})
			assertProbeError(t, err, CredentialProbeInvalidMaterial, "PRIVATE KEY")
			if factoryCalls != 0 {
				t.Fatalf("probe factory calls = %d, want 0", factoryCalls)
			}
			if !allZero(material.PrivateKeyPEM) {
				t.Fatal("ProbeCredential() did not clear invalid PEM bytes")
			}
		})
	}

	t.Run("provider error", func(t *testing.T) {
		material := testCredentialMaterial(t)
		calls := 0
		err := probeCredential(context.Background(), material, func(string, string, []byte, time.Duration) (operations.AppsClient, error) {
			return &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
				calls++
				return nil, errors.New("PROVIDER_CANARY")
			}}, nil
		})
		assertProbeError(t, err, CredentialProbeProviderFailed, "PROVIDER_CANARY")
		if calls != 1 {
			t.Fatalf("provider calls = %d, want 1", calls)
		}
		if !allZero(material.PrivateKeyPEM) {
			t.Fatal("ProbeCredential() did not clear PEM after provider failure")
		}
	})

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprintf("credential rejected %d", status), func(t *testing.T) {
			material := testCredentialMaterial(t)
			err := probeCredential(context.Background(), material, func(string, string, []byte, time.Duration) (operations.AppsClient, error) {
				return &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
					return nil, &asc.APIError{StatusCode: status, Detail: "PROVIDER_CANARY"}
				}}, nil
			})
			assertProbeError(t, err, CredentialProbeRejected, "PROVIDER_CANARY")
			if !allZero(material.PrivateKeyPEM) {
				t.Fatal("ProbeCredential() did not clear PEM after credential rejection")
			}
		})
	}

	for _, test := range []string{"success body cap", "error body cap"} {
		t.Run(test, func(t *testing.T) {
			material := testCredentialMaterial(t)
			calls := 0
			err := probeCredential(context.Background(), material, func(string, string, []byte, time.Duration) (operations.AppsClient, error) {
				return &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
					calls++
					return nil, fmt.Errorf("limited provider body: %w", asc.ErrResponseBodyTooLarge)
				}}, nil
			})
			assertProbeError(t, err, CredentialProbeProviderFailed, "maximum")
			if calls != 1 {
				t.Fatalf("provider calls = %d, want 1", calls)
			}
		})
	}
}

func TestUnsafeViewIDDoesNotReachAuditOrAuthorization(t *testing.T) {
	audit := &fakeAudit{}
	authorizer := &recordingAuthorizer{}
	resolver := &fakeResolver{lease: newFakeLease()}
	server := newTestServerWith(t, testOptionsWith(resolver, authorizer, audit), &fakeAppsClient{})
	result := toolResult(t, invoke(t, server, testPrincipal, "tools/call", "asc_apps_view", map[string]any{"id": "app?cursor=escape"}))
	if !result.IsError || !strings.Contains(result.text(), string(codeInvalidInput)) {
		t.Fatalf("result = %#v", result)
	}
	if resolver.callCount() != 0 {
		t.Fatalf("resolver calls = %d, want 0", resolver.callCount())
	}
	if requests := authorizer.requests(); len(requests) != 1 || requests[0].AppID != "" {
		t.Fatalf("authorization requests = %#v, want an empty app ID", requests)
	}
	if records := audit.records(); len(records) != 1 || records[0].AppID != "" {
		t.Fatalf("audit records = %#v, want an empty app ID", records)
	}
}

func mustAppScope(t *testing.T, allowAll bool, ids []string) AppScope {
	t.Helper()
	scope, err := NewAppScope(allowAll, ids)
	if err != nil {
		t.Fatalf("NewAppScope() error = %v", err)
	}
	return scope
}

func assertAuditProfile(t *testing.T, records []AuditEvent, want string) {
	t.Helper()
	if len(records) != 1 || records[0].CredentialProfileID != want {
		t.Fatalf("audit records = %#v, want one record for profile %q", records, want)
	}
}

type recordingCredentialResolver struct {
	mu       sync.Mutex
	lease    CredentialLease
	requests []CredentialRequest
}

func (r *recordingCredentialResolver) Resolve(_ context.Context, request CredentialRequest) (CredentialLease, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests = append(r.requests, request)
	return r.lease, nil
}

func (r *recordingCredentialResolver) lastRequest(t *testing.T) CredentialRequest {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.requests) == 0 {
		t.Fatal("resolver did not receive a request")
	}
	return r.requests[len(r.requests)-1]
}

func testCredentialMaterial(t *testing.T) CredentialMaterial {
	return testCredentialMaterialForCurve(t, elliptic.P256())
}

func testCredentialMaterialForCurve(t *testing.T, curve elliptic.Curve) CredentialMaterial {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	return CredentialMaterial{
		KeyID:         "KEY123",
		IssuerID:      "issuer",
		PrivateKeyPEM: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}),
	}
}

func assertProbeError(t *testing.T, err error, want CredentialProbeErrorKind, forbidden string) {
	t.Helper()
	var probeErr *CredentialProbeError
	if !errors.As(err, &probeErr) || probeErr.Kind != want {
		t.Fatalf("ProbeCredential() error = %v, want kind %q", err, want)
	}
	if forbidden != "" && strings.Contains(err.Error(), forbidden) {
		t.Fatalf("ProbeCredential() leaked %q: %v", forbidden, err)
	}
}
