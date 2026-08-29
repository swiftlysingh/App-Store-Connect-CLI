package mcpserver

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/auth"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

const (
	maxCredentialPEMBytes        = 64 << 10
	maxCredentialProfileIDLength = 128
	credentialProbeTimeout       = 15 * time.Second
)

// CredentialKind identifies the server-selected provider credential type.
type CredentialKind string

const (
	// CredentialKindNone marks a read-only host-owned operation that never
	// resolves or touches an Apple credential.
	CredentialKindNone CredentialKind = "none"
	// CredentialKindASCAPI is an App Store Connect API key credential.
	CredentialKindASCAPI CredentialKind = "asc_api"
)

// OperationClass identifies the server-selected policy class for an operation.
type OperationClass string

const (
	// OperationClassRead identifies a non-mutating provider operation.
	OperationClassRead OperationClass = "read"
)

// AppScope limits a credential to explicit App Store Connect app IDs, or to all
// apps when AllowAllApps is true. Its constructors and accessors copy slices so
// callers cannot mutate the stored scope.
type AppScope struct {
	allowAllApps bool
	appIDs       []string
}

// NewAppScope creates an immutable app scope. Explicit app scopes are bounded
// to the same filter limit used by the MCP list tool.
func NewAppScope(allowAllApps bool, appIDs []string) (AppScope, error) {
	if len(appIDs) > maxFilterValues || (allowAllApps && len(appIDs) > 0) {
		return AppScope{}, fmt.Errorf("app scope is invalid")
	}
	if allowAllApps {
		return AppScope{allowAllApps: true}, nil
	}
	ids := make([]string, 0, len(appIDs))
	seen := make(map[string]struct{}, len(appIDs))
	for _, appID := range appIDs {
		if _, err := asc.ValidateStableIdentifier(appID); err != nil {
			return AppScope{}, fmt.Errorf("app scope is invalid")
		}
		if _, duplicate := seen[appID]; duplicate {
			continue
		}
		seen[appID] = struct{}{}
		ids = append(ids, appID)
	}
	slices.Sort(ids)
	return AppScope{appIDs: ids}, nil
}

// AllowAllApps reports whether this scope grants access to every app.
func (scope AppScope) AllowAllApps() bool {
	return scope.allowAllApps
}

// AppIDs returns a defensive copy of the explicitly allowed app IDs.
func (scope AppScope) AppIDs() []string {
	return slices.Clone(scope.appIDs)
}

// Allows reports whether this scope grants access to appID. The zero scope
// denies every app.
func (scope AppScope) Allows(appID string) bool {
	return scope.allowAllApps || slices.Contains(scope.appIDs, appID)
}

func (scope AppScope) hasExplicitApps() bool {
	return len(scope.appIDs) > 0
}

func (scope AppScope) allowsNextURL(nextURL string) bool {
	if scope.allowAllApps {
		return true
	}
	parsed, err := url.ParseRequestURI(nextURL)
	if err != nil {
		return false
	}
	values := parsed.Query()["filter[id]"]
	if len(values) != 1 || values[0] == "" {
		return false
	}
	nextScope, err := NewAppScope(false, strings.Split(values[0], ","))
	if err != nil || !nextScope.hasExplicitApps() {
		return false
	}
	for _, appID := range nextScope.appIDs {
		if !scope.Allows(appID) {
			return false
		}
	}
	return true
}

// CredentialMaterial is an ASC API credential passed to ProbeCredential.
// ProbeCredential clears PrivateKeyPEM before it returns.
type CredentialMaterial struct {
	KeyID         string
	IssuerID      string
	PrivateKeyPEM []byte
}

// CredentialProbeErrorKind classifies a safe credential probe failure.
type CredentialProbeErrorKind string

const (
	// CredentialProbeInvalidMaterial indicates invalid or unsupported credential material.
	CredentialProbeInvalidMaterial CredentialProbeErrorKind = "invalid_material"
	// CredentialProbeRejected indicates that Apple definitively rejected the credential.
	CredentialProbeRejected CredentialProbeErrorKind = "credential_rejected"
	// CredentialProbeProviderFailed indicates that the fixed Apple probe did not succeed.
	CredentialProbeProviderFailed CredentialProbeErrorKind = "provider_failed"
)

// CredentialProbeError is the only error returned by ProbeCredential.
type CredentialProbeError struct {
	Kind CredentialProbeErrorKind
}

func (err *CredentialProbeError) Error() string {
	switch err.Kind {
	case CredentialProbeInvalidMaterial:
		return "credential probe failed: invalid material"
	case CredentialProbeRejected:
		return "credential probe failed: credential rejected"
	case CredentialProbeProviderFailed:
		return "credential probe failed: provider request failed"
	default:
		return "credential probe failed"
	}
}

func newCredentialProbeError(kind CredentialProbeErrorKind) *CredentialProbeError {
	return &CredentialProbeError{Kind: kind}
}

// ProbeCredential validates one ASC API credential with exactly one bounded
// apps.list read. It returns only a classified CredentialProbeError and never
// exposes provider response data or error bodies.
func ProbeCredential(ctx context.Context, material CredentialMaterial) error {
	return ProbeCredentialWithHTTPClient(ctx, material, nil)
}

// ProbeCredentialWithHTTPClient validates one ASC API credential with an
// optional controlled apps transport. A nil HTTP client preserves the bounded
// production client. It clears material.PrivateKeyPEM before returning.
func ProbeCredentialWithHTTPClient(ctx context.Context, material CredentialMaterial, httpClient *http.Client) error {
	factory := probeClientFactory(newAppsClient)
	if httpClient != nil {
		factory = probeClientFactory(newAppsClientWithHTTPClient(httpClient))
	}
	return probeCredential(ctx, material, factory)
}

type probeClientFactory func(string, string, []byte, time.Duration) (operations.AppsClient, error)

func probeCredential(ctx context.Context, material CredentialMaterial, factory probeClientFactory) error {
	privateKeyPEM := material.PrivateKeyPEM
	defer clear(privateKeyPEM)
	if ctx == nil || factory == nil {
		return newCredentialProbeError(CredentialProbeProviderFailed)
	}
	keyID, keyIDErr := asc.ValidateStableIdentifier(material.KeyID)
	issuerID, issuerIDErr := asc.ValidateStableIdentifier(material.IssuerID)
	if keyIDErr != nil || issuerIDErr != nil || !isSingleP256PEM(privateKeyPEM) {
		return newCredentialProbeError(CredentialProbeInvalidMaterial)
	}
	client, err := factory(keyID, issuerID, privateKeyPEM, credentialProbeTimeout)
	if err != nil {
		return newCredentialProbeError(CredentialProbeInvalidMaterial)
	}
	probeCtx, cancel := context.WithTimeout(asc.WithRetriesDisabled(ctx), credentialProbeTimeout)
	defer cancel()
	response, err := operations.ListApps(probeCtx, client, operations.ListAppsInput{Limit: 1})
	if err != nil {
		var statusErr interface{ HTTPStatusCode() int }
		if errors.As(err, &statusErr) && (statusErr.HTTPStatusCode() == http.StatusUnauthorized || statusErr.HTTPStatusCode() == http.StatusForbidden) {
			return newCredentialProbeError(CredentialProbeRejected)
		}
		return newCredentialProbeError(CredentialProbeProviderFailed)
	}
	if response == nil || len(response.Data) > 1 {
		return newCredentialProbeError(CredentialProbeProviderFailed)
	}
	return nil
}

func isSingleP256PEM(data []byte) bool {
	if len(data) == 0 || len(data) > maxCredentialPEMBytes {
		return false
	}
	block, rest := pem.Decode(data)
	if block == nil {
		return false
	}
	defer clear(block.Bytes)
	if len(bytes.TrimSpace(rest)) != 0 {
		return false
	}
	_, err := auth.LoadPrivateKeyFromPEM(data)
	return err == nil
}

func validCredentialProfileID(profileID string) bool {
	if profileID == "" || len(profileID) > maxCredentialProfileIDLength || strings.TrimSpace(profileID) != profileID {
		return false
	}
	for _, value := range profileID {
		if value < 0x21 || value > 0x7e {
			return false
		}
	}
	return true
}
