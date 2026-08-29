package mcpserver_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/mcpserver"
)

func TestOptionsAppsHTTPClientRoutesAppsListOverTLS(t *testing.T) {
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/v1/apps" {
			http.NotFound(w, request)
			return
		}
		if request.Header.Get("Authorization") == "" {
			http.Error(w, "missing authorization", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"type":"apps","id":"app_123","attributes":{"name":"TLS Test App","bundleId":"com.example.tls","sku":"tls-test","primaryLocale":"en-US"}}],"links":{"self":"https://api.appstoreconnect.apple.com/v1/apps"}}`))
	}))
	defer provider.Close()

	target, err := url.Parse(provider.URL)
	if err != nil {
		t.Fatalf("parse provider URL: %v", err)
	}
	router := &testRouteTransport{target: target, next: provider.Client().Transport}
	privateKeyPEM := newP256PEM(t)
	lease := &testCredentialLease{
		profileID: "profile_123",
		keyID:     "KEY_CANARY",
		issuerID:  "ISSUER_CANARY",
		pem:       append([]byte(nil), privateKeyPEM...),
	}
	audit := &testAuditSink{}
	handler, err := mcpserver.New(mcpserver.Options{
		Version:        "test",
		Credentials:    testResolver{lease: lease},
		Authorizer:     testAuthorizer{},
		Audit:          audit,
		CursorKey:      bytes.Repeat([]byte{7}, 32),
		RequestTimeout: time.Second,
		AppsHTTPClient: &http.Client{Transport: router},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	response := callAppsList(t, handler)
	if response.Code != http.StatusOK {
		t.Fatalf("apps.list status = %d, body = %s", response.Code, response.Body.String())
	}
	if responseText := response.Body.String(); !strings.Contains(responseText, "app_123") || strings.Contains(responseText, string(privateKeyPEM)) {
		t.Fatalf("apps.list response leaked a credential or missed the app: %s", responseText)
	}
	if calls := router.calls(); len(calls) != 1 {
		t.Fatalf("provider calls = %#v, want one", calls)
	} else {
		call := calls[0]
		if call.Method != http.MethodGet || call.Host != "api.appstoreconnect.apple.com" || call.Path != "/v1/apps" || !strings.HasPrefix(call.Authorization, "Bearer ") {
			t.Fatalf("provider request = %#v", call)
		}
		if strings.Contains(call.Authorization, string(privateKeyPEM)) || strings.Contains(call.Authorization, "KEY_CANARY") || strings.Contains(call.Authorization, "ISSUER_CANARY") {
			t.Fatalf("provider request retained a credential canary: %#v", call)
		}
	}
	if !allZero(lease.pem) {
		t.Fatal("MCP handler did not clear leased PEM bytes")
	}
	if events := audit.events(); len(events) != 1 || events[0].Operation != "apps.list" || events[0].Outcome != "success" || events[0].CredentialProfileID != lease.profileID {
		t.Fatalf("audit events = %#v", events)
	}
}
func TestProbeCredentialWithHTTPClientRoutesBoundedReadOverTLS(t *testing.T) {
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet || request.URL.Path != "/v1/apps" || request.URL.Query().Get("limit") != "1" {
			http.NotFound(w, request)
			return
		}
		if request.Header.Get("Authorization") == "" {
			http.Error(w, "missing authorization", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer provider.Close()

	target, err := url.Parse(provider.URL)
	if err != nil {
		t.Fatalf("parse provider URL: %v", err)
	}
	router := &testRouteTransport{target: target, next: provider.Client().Transport}
	material := mcpserver.CredentialMaterial{
		KeyID:         "KEY_CANARY",
		IssuerID:      "ISSUER_CANARY",
		PrivateKeyPEM: newP256PEM(t),
	}
	privateKeyPEM := append([]byte(nil), material.PrivateKeyPEM...)
	if err := mcpserver.ProbeCredentialWithHTTPClient(context.Background(), material, &http.Client{Transport: router}); err != nil {
		t.Fatalf("ProbeCredentialWithHTTPClient: %v", err)
	}
	if !allZero(material.PrivateKeyPEM) {
		t.Fatal("credential probe did not clear PEM bytes")
	}
	if calls := router.calls(); len(calls) != 1 {
		t.Fatalf("provider calls = %#v, want one", calls)
	} else {
		call := calls[0]
		if call.Method != http.MethodGet || call.Host != "api.appstoreconnect.apple.com" || call.Path != "/v1/apps" || call.Query != "limit=1" || !strings.HasPrefix(call.Authorization, "Bearer ") {
			t.Fatalf("provider request = %#v", call)
		}
		if strings.Contains(call.Authorization, string(privateKeyPEM)) || strings.Contains(call.Authorization, "KEY_CANARY") || strings.Contains(call.Authorization, "ISSUER_CANARY") {
			t.Fatalf("provider request retained a credential canary: %#v", call)
		}
	}
}

func callAppsList(t *testing.T, handler http.Handler) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"_meta": map[string]any{
				"io.modelcontextprotocol/protocolVersion":    "2026-07-28",
				"io.modelcontextprotocol/clientInfo":         map[string]any{"name": "test", "version": "1"},
				"io.modelcontextprotocol/clientCapabilities": map[string]any{},
			},
			"name":      "asc_apps_list",
			"arguments": map[string]any{"limit": 1},
		},
	})
	if err != nil {
		t.Fatalf("marshal MCP request: %v", err)
	}
	request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body)).WithContext(mcpserver.WithPrincipal(context.Background(), mcpserver.Principal{
		Subject:      "user_123",
		Organization: "org_123",
	}))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	request.Header.Set("Mcp-Method", "tools/call")
	request.Header.Set("Mcp-Name", "asc_apps_list")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

type testRouteTransport struct {
	target *url.URL
	next   http.RoundTripper

	mu       sync.Mutex
	requests []testProviderCall
}

type testProviderCall struct {
	Method        string
	Host          string
	Path          string
	Query         string
	Authorization string
}

func (transport *testRouteTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.mu.Lock()
	transport.requests = append(transport.requests, testProviderCall{
		Method:        request.Method,
		Host:          request.URL.Host,
		Path:          request.URL.Path,
		Query:         request.URL.RawQuery,
		Authorization: request.Header.Get("Authorization"),
	})
	transport.mu.Unlock()

	clone := request.Clone(request.Context())
	cloneURL := *request.URL
	cloneURL.Scheme = transport.target.Scheme
	cloneURL.Host = transport.target.Host
	clone.URL = &cloneURL
	clone.Host = ""
	return transport.next.RoundTrip(clone)
}

func (transport *testRouteTransport) calls() []testProviderCall {
	transport.mu.Lock()
	defer transport.mu.Unlock()
	return append([]testProviderCall(nil), transport.requests...)
}

type testResolver struct{ lease *testCredentialLease }

func (resolver testResolver) Resolve(context.Context, mcpserver.CredentialRequest) (mcpserver.CredentialLease, error) {
	return resolver.lease, nil
}

type testCredentialLease struct {
	profileID string
	keyID     string
	issuerID  string
	pem       []byte
}

func (lease *testCredentialLease) ProfileID() string { return lease.profileID }
func (*testCredentialLease) Kind() mcpserver.CredentialKind {
	return mcpserver.CredentialKindASCAPI
}
func (*testCredentialLease) AppScope() mcpserver.AppScope {
	scope, _ := mcpserver.NewAppScope(true, nil)
	return scope
}
func (lease *testCredentialLease) KeyID() string         { return lease.keyID }
func (lease *testCredentialLease) IssuerID() string      { return lease.issuerID }
func (lease *testCredentialLease) PrivateKeyPEM() []byte { return lease.pem }
func (*testCredentialLease) Close() error                { return nil }

type testAuthorizer struct{}

func (testAuthorizer) Authorize(context.Context, mcpserver.AuthorizationRequest) error { return nil }

type testAuditSink struct {
	mu     sync.Mutex
	record []mcpserver.AuditEvent
}

func (sink *testAuditSink) Record(_ context.Context, event mcpserver.AuditEvent) error {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	sink.record = append(sink.record, event)
	return nil
}

func (sink *testAuditSink) events() []mcpserver.AuditEvent {
	sink.mu.Lock()
	defer sink.mu.Unlock()
	return append([]mcpserver.AuditEvent(nil), sink.record...)
}

func newP256PEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate private key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func allZero(values []byte) bool {
	for _, value := range values {
		if value != 0 {
			return false
		}
	}
	return true
}
