// Package mcpserver exposes a small, request-safe MCP boundary for ASC.
package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

const (
	appsListOperation                       = "apps.list"
	appsViewOperation                       = "apps.view"
	buildsBuildBetaDetailViewOperation      = "builds.build-beta-detail.view"
	buildsInfoOperation                     = "builds.info"
	buildsListOperation                     = "builds.list"
	buildsUploadsListOperation              = "builds.uploads.list"
	buildsUploadsViewOperation              = "builds.uploads.view"
	testFlightGroupsListOperation           = "testflight.groups.list"
	testFlightGroupsViewOperation           = "testflight.groups.view"
	testFlightPreReleaseBuildsListOperation = "testflight.pre-release.builds.list"
	testFlightPreReleaseListOperation       = "testflight.pre-release.list"
	testFlightPreReleaseViewOperation       = "testflight.pre-release.view"
	versionsListOperation                   = "versions.list"
	versionsViewOperation                   = "versions.view"
	versionLocalizationsListOperation       = "localizations.list"

	maxRequestTimeout    = 2 * time.Minute
	maxFilterValues      = 50
	maxFilterLength      = 255
	maxAppIDLength       = asc.MaxStableIdentifierLength
	maxCursorLength      = maxCursorSize
	maxAppsResponseItems = 200

	maxMCPProviderResponseBodyBytes      = 8 << 20
	maxMCPProviderErrorResponseBodyBytes = 64 << 10
)

type operationDescriptor struct {
	id             string
	credentialKind CredentialKind
	operationClass OperationClass
	appScoped      bool
	credentialless bool
}

var (
	appsListDescriptor = operationDescriptor{
		id:             appsListOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	appsViewDescriptor = operationDescriptor{
		id:             appsViewOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	buildsListDescriptor = operationDescriptor{
		id:             buildsListOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	buildsUploadsListDescriptor = operationDescriptor{
		id:             buildsUploadsListOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	buildsUploadsViewDescriptor = operationDescriptor{
		id:             buildsUploadsViewOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	buildsInfoDescriptor = operationDescriptor{
		id:             buildsInfoOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	buildsBuildBetaDetailViewDescriptor = operationDescriptor{
		id:             buildsBuildBetaDetailViewOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	versionsListDescriptor = operationDescriptor{
		id:             versionsListOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	versionsViewDescriptor = operationDescriptor{
		id:             versionsViewOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	versionLocalizationsListDescriptor = operationDescriptor{
		id:             versionLocalizationsListOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	testFlightGroupsListDescriptor = operationDescriptor{
		id:             testFlightGroupsListOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	testFlightGroupsViewDescriptor = operationDescriptor{
		id:             testFlightGroupsViewOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	testFlightPreReleaseListDescriptor = operationDescriptor{
		id:             testFlightPreReleaseListOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	testFlightPreReleaseViewDescriptor = operationDescriptor{
		id:             testFlightPreReleaseViewOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	testFlightPreReleaseBuildsListDescriptor = operationDescriptor{
		id:             testFlightPreReleaseBuildsListOperation,
		credentialKind: CredentialKindASCAPI,
		operationClass: OperationClassRead,
		appScoped:      true,
	}
	catalogSearchDescriptor = operationDescriptor{
		id:             catalogSearchOperation,
		credentialKind: CredentialKindNone,
		operationClass: OperationClassRead,
		credentialless: true,
	}
	commandSpecDescriptor = operationDescriptor{
		id:             commandSpecOperation,
		credentialKind: CredentialKindNone,
		operationClass: OperationClassRead,
		credentialless: true,
	}
	capabilitiesDescriptor = operationDescriptor{
		id:             capabilitiesOperation,
		credentialKind: CredentialKindNone,
		operationClass: OperationClassRead,
		credentialless: true,
	}
)

var (
	// ErrCredentialUnavailable lets resolvers classify an unavailable credential
	// without exposing provider-specific failure details through MCP.
	ErrCredentialUnavailable = errors.New("credential unavailable")
	// ErrCredentialInvalid lets resolvers classify a malformed or revoked
	// credential without exposing provider-specific failure details through MCP.
	ErrCredentialInvalid = errors.New("credential invalid")
)

// Principal identifies the authenticated user and organization for one request.
type Principal struct {
	Subject      string
	Organization string
}

type principalContextKey struct{}

// WithPrincipal attaches an immutable authenticated principal to a request context.
func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, principal)
}

// CredentialLease makes one short-lived ASC credential available for an operation.
// ProfileID must be a non-empty printable ASCII opaque identifier no longer
// than 128 bytes; it is used only for audit and usage attribution.
type CredentialLease interface {
	ProfileID() string
	Kind() CredentialKind
	AppScope() AppScope
	KeyID() string
	IssuerID() string
	PrivateKeyPEM() []byte
	Close() error
}

// CredentialRequest describes the credential required for one operation.
type CredentialRequest struct {
	Principal      Principal
	Operation      string
	AppID          string
	CredentialKind CredentialKind
	OperationClass OperationClass
}

// CredentialResolver resolves an operation-scoped ASC credential lease.
type CredentialResolver interface {
	Resolve(context.Context, CredentialRequest) (CredentialLease, error)
}

// AuthorizationRequest identifies an MCP operation before credential access.
type AuthorizationRequest struct {
	Principal Principal
	Operation string
	AppID     string
}

// Authorizer permits or denies one typed MCP operation.
type Authorizer interface {
	Authorize(context.Context, AuthorizationRequest) error
}

// AuditEvent contains only the identifiers and outcome required for audit.
type AuditEvent struct {
	Subject             string
	Organization        string
	Operation           string
	AppID               string
	CredentialProfileID string
	Outcome             string
	Code                string
	Duration            time.Duration
}

// AuditSink persists a sanitized operation outcome.
type AuditSink interface {
	Record(context.Context, AuditEvent) error
}

// Options configures the public MCP server.
type Options struct {
	Version string
	// AppsHTTPClient is an optional client for the apps provider boundary.
	// Nil preserves the bounded production client. Callers should use this
	// only for controlled integration transports, such as a private test CA.
	AppsHTTPClient *http.Client
	Credentials    CredentialResolver
	Authorizer     Authorizer
	Audit          AuditSink
	CursorKey      []byte
	RequestTimeout time.Duration
}

// ListAppsInput is the strict input for asc_apps_list.
type ListAppsInput struct {
	BundleIDs              []string `json:"bundle_ids,omitempty"`
	Names                  []string `json:"names,omitempty"`
	SKUs                   []string `json:"skus,omitempty"`
	VersionStates          []string `json:"version_states,omitempty"`
	ReviewSubmissionStates []string `json:"review_submission_states,omitempty"`
	Sort                   string   `json:"sort,omitempty"`
	Limit                  int      `json:"limit,omitempty"`
	Cursor                 string   `json:"cursor,omitempty"`
}

// ViewAppInput is the strict input for asc_apps_view.
type ViewAppInput struct {
	ID string `json:"id"`
}

// App is the safe public representation of an ASC app.
type App struct {
	ID                       string  `json:"id"`
	Name                     string  `json:"name"`
	BundleID                 string  `json:"bundle_id"`
	SKU                      string  `json:"sku"`
	PrimaryLocale            string  `json:"primary_locale"`
	ContentRightsDeclaration *string `json:"content_rights_declaration,omitempty"`
}

// ListAppsOutput is the safe output for asc_apps_list.
type ListAppsOutput struct {
	Apps   []App  `json:"apps"`
	Cursor string `json:"cursor,omitempty"`
}

// ViewAppOutput is the safe output for asc_apps_view.
type ViewAppOutput struct {
	App App `json:"app"`
}

type safeCode string

const (
	codeUnauthenticated       safeCode = "unauthenticated"
	codePermissionDenied      safeCode = "permission_denied"
	codeCredentialUnavailable safeCode = "credential_unavailable"
	codeCredentialInvalid     safeCode = "credential_invalid"
	codeInvalidInput          safeCode = "invalid_input"
	codeProviderFailed        safeCode = "provider_request_failed"
	codeAuditUnavailable      safeCode = "audit_unavailable"
)

type safeError struct{ code safeCode }

func (e *safeError) Error() string {
	return string(e.code) + ": " + safeMessage(e.code)
}

func safeMessage(code safeCode) string {
	switch code {
	case codeUnauthenticated:
		return "Authentication is required."
	case codePermissionDenied:
		return "You do not have permission to perform this operation."
	case codeCredentialUnavailable:
		return "No usable credential is available."
	case codeCredentialInvalid:
		return "The resolved credential is invalid."
	case codeInvalidInput:
		return "The input is invalid."
	case codeProviderFailed:
		return "The provider request failed."
	case codeAuditUnavailable:
		return "The audit service is unavailable."
	default:
		return "The operation failed."
	}
}

func newSafeError(code safeCode) *safeError { return &safeError{code: code} }

type clientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.AppsClient, error)

type buildsClientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BuildsClient, error)

type buildUploadsClientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BuildUploadsClient, error)

type buildInfoClientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BuildInfoClient, error)

type buildBetaDetailClientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BuildBetaDetailClient, error)

type versionsClientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.VersionsClient, error)

type localizationsClientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.VersionLocalizationsClient, error)

type betaGroupsClientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BetaGroupsClient, error)

type preReleaseClientFactory func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.PreReleaseClient, error)

type server struct {
	version                          string
	credentials                      CredentialResolver
	authorizer                       Authorizer
	audit                            AuditSink
	requestTimeout                   time.Duration
	cursors                          cursorCodec
	clock                            func() time.Time
	clientFactory                    clientFactory
	buildsClientFactory              buildsClientFactory
	buildUploadsClientFactory        buildUploadsClientFactory
	buildInfoClientFactory           buildInfoClientFactory
	buildBetaDetailClientFactory     buildBetaDetailClientFactory
	versionsClientFactory            versionsClientFactory
	localizationsClientFactory       localizationsClientFactory
	betaGroupsClientFactory          betaGroupsClientFactory
	preReleaseClientFactory          preReleaseClientFactory
	listSchema                       *jsonschema.Schema
	viewSchema                       *jsonschema.Schema
	buildsInfoSchema                 *jsonschema.Schema
	buildsInfoOutputSchema           *jsonschema.Schema
	buildBetaDetailViewSchema        *jsonschema.Schema
	buildBetaDetailViewOutputSchema  *jsonschema.Schema
	buildsListSchema                 *jsonschema.Schema
	buildsOutputSchema               *jsonschema.Schema
	buildUploadsListSchema           *jsonschema.Schema
	buildUploadsListOutputSchema     *jsonschema.Schema
	buildUploadsViewSchema           *jsonschema.Schema
	buildUploadsViewOutputSchema     *jsonschema.Schema
	versionsListSchema               *jsonschema.Schema
	versionsListOutputSchema         *jsonschema.Schema
	versionsViewSchema               *jsonschema.Schema
	versionsViewOutputSchema         *jsonschema.Schema
	localizationsListSchema          *jsonschema.Schema
	localizationsListOutputSchema    *jsonschema.Schema
	betaGroupsListSchema             *jsonschema.Schema
	betaGroupsListOutputSchema       *jsonschema.Schema
	betaGroupsViewSchema             *jsonschema.Schema
	betaGroupsViewOutputSchema       *jsonschema.Schema
	preReleaseListSchema             *jsonschema.Schema
	preReleaseListOutputSchema       *jsonschema.Schema
	preReleaseViewSchema             *jsonschema.Schema
	preReleaseViewOutputSchema       *jsonschema.Schema
	preReleaseBuildsListSchema       *jsonschema.Schema
	preReleaseBuildsListOutputSchema *jsonschema.Schema
	searchSchema                     *jsonschema.Schema
	specSchema                       *jsonschema.Schema
	capabilitiesSchema               *jsonschema.Schema
	catalog                          *catalogIndex
	streamable                       http.Handler
}

// New returns a stateless Streamable HTTP MCP handler.
func New(options Options) (http.Handler, error) {
	return newServer(options)
}

func newServer(options Options) (*server, error) {
	if strings.TrimSpace(options.Version) == "" {
		return nil, fmt.Errorf("mcp version is required")
	}
	if isNil(options.Credentials) {
		return nil, fmt.Errorf("credential resolver is required")
	}
	if isNil(options.Authorizer) {
		return nil, fmt.Errorf("authorizer is required")
	}
	if isNil(options.Audit) {
		return nil, fmt.Errorf("audit sink is required")
	}
	if len(options.CursorKey) != 32 {
		return nil, fmt.Errorf("cursor key must be exactly 32 bytes")
	}
	if options.RequestTimeout <= 0 || options.RequestTimeout > maxRequestTimeout {
		return nil, fmt.Errorf("request timeout must be greater than zero and at most %s", maxRequestTimeout)
	}
	catalog, err := loadCatalog(embeddedCatalogJSON)
	if err != nil {
		return nil, err
	}
	if err := catalog.validateNamedToolPolicies(); err != nil {
		return nil, err
	}
	listSchema, err := newListAppsSchema()
	if err != nil {
		return nil, err
	}
	viewSchema, err := newViewAppSchema()
	if err != nil {
		return nil, err
	}
	buildsListSchema, err := newListBuildsSchema()
	if err != nil {
		return nil, err
	}
	buildsInfoSchema, err := newBuildInfoSchema()
	if err != nil {
		return nil, err
	}
	buildsInfoOutputSchema, err := newBuildInfoOutputSchema()
	if err != nil {
		return nil, err
	}
	buildBetaDetailViewSchema, err := newBuildBetaDetailViewSchema()
	if err != nil {
		return nil, err
	}
	buildBetaDetailViewOutputSchema, err := newBuildBetaDetailViewOutputSchema()
	if err != nil {
		return nil, err
	}
	buildsOutputSchema, err := newListBuildsOutputSchema()
	if err != nil {
		return nil, err
	}
	buildUploadsListSchema, err := newListBuildUploadsSchema()
	if err != nil {
		return nil, err
	}
	buildUploadsListOutputSchema, err := newListBuildUploadsOutputSchema()
	if err != nil {
		return nil, err
	}
	buildUploadsViewSchema, err := newViewBuildUploadSchema()
	if err != nil {
		return nil, err
	}
	buildUploadsViewOutputSchema, err := newViewBuildUploadOutputSchema()
	if err != nil {
		return nil, err
	}
	versionsListSchema, err := newListVersionsSchema()
	if err != nil {
		return nil, err
	}
	versionsListOutputSchema, err := newListVersionsOutputSchema()
	if err != nil {
		return nil, err
	}
	versionsViewSchema, err := newViewVersionSchema()
	if err != nil {
		return nil, err
	}
	versionsViewOutputSchema, err := newViewVersionOutputSchema()
	if err != nil {
		return nil, err
	}
	versionLocalizationsListSchema, err := newListVersionLocalizationsSchema()
	if err != nil {
		return nil, err
	}
	versionLocalizationsListOutputSchema, err := newListVersionLocalizationsOutputSchema()
	if err != nil {
		return nil, err
	}
	betaGroupsListSchema, err := newListBetaGroupsSchema()
	if err != nil {
		return nil, err
	}
	betaGroupsListOutputSchema, err := newListBetaGroupsOutputSchema()
	if err != nil {
		return nil, err
	}
	betaGroupsViewSchema, err := newViewBetaGroupSchema()
	if err != nil {
		return nil, err
	}
	betaGroupsViewOutputSchema, err := newViewBetaGroupOutputSchema()
	if err != nil {
		return nil, err
	}
	preReleaseListSchema, err := newListPreReleaseVersionsSchema()
	if err != nil {
		return nil, err
	}
	preReleaseListOutputSchema, err := newListPreReleaseVersionsOutputSchema()
	if err != nil {
		return nil, err
	}
	preReleaseViewSchema, err := newViewPreReleaseVersionSchema()
	if err != nil {
		return nil, err
	}
	preReleaseViewOutputSchema, err := newViewPreReleaseVersionOutputSchema()
	if err != nil {
		return nil, err
	}
	preReleaseBuildsListSchema, err := newListPreReleaseVersionBuildsSchema()
	if err != nil {
		return nil, err
	}
	preReleaseBuildsListOutputSchema, err := newListBuildsOutputSchema()
	if err != nil {
		return nil, err
	}
	searchSchema, specSchema, capabilitiesSchema, err := newCatalogSchemas()
	if err != nil {
		return nil, err
	}
	s := &server{
		version:                          strings.TrimSpace(options.Version),
		credentials:                      options.Credentials,
		authorizer:                       options.Authorizer,
		audit:                            options.Audit,
		requestTimeout:                   options.RequestTimeout,
		clock:                            time.Now,
		clientFactory:                    newAppsClient,
		buildsClientFactory:              newBuildsClient,
		buildUploadsClientFactory:        newBuildUploadsClient,
		buildInfoClientFactory:           newBuildInfoClient,
		buildBetaDetailClientFactory:     newBuildBetaDetailClient,
		versionsClientFactory:            newVersionsClient,
		localizationsClientFactory:       newVersionLocalizationsClient,
		betaGroupsClientFactory:          newBetaGroupsClient,
		preReleaseClientFactory:          newPreReleaseClient,
		listSchema:                       listSchema,
		viewSchema:                       viewSchema,
		buildsInfoSchema:                 buildsInfoSchema,
		buildsInfoOutputSchema:           buildsInfoOutputSchema,
		buildBetaDetailViewSchema:        buildBetaDetailViewSchema,
		buildBetaDetailViewOutputSchema:  buildBetaDetailViewOutputSchema,
		buildsListSchema:                 buildsListSchema,
		buildsOutputSchema:               buildsOutputSchema,
		buildUploadsListSchema:           buildUploadsListSchema,
		buildUploadsListOutputSchema:     buildUploadsListOutputSchema,
		buildUploadsViewSchema:           buildUploadsViewSchema,
		buildUploadsViewOutputSchema:     buildUploadsViewOutputSchema,
		versionsListSchema:               versionsListSchema,
		versionsListOutputSchema:         versionsListOutputSchema,
		versionsViewSchema:               versionsViewSchema,
		versionsViewOutputSchema:         versionsViewOutputSchema,
		localizationsListSchema:          versionLocalizationsListSchema,
		localizationsListOutputSchema:    versionLocalizationsListOutputSchema,
		betaGroupsListSchema:             betaGroupsListSchema,
		betaGroupsListOutputSchema:       betaGroupsListOutputSchema,
		betaGroupsViewSchema:             betaGroupsViewSchema,
		betaGroupsViewOutputSchema:       betaGroupsViewOutputSchema,
		preReleaseListSchema:             preReleaseListSchema,
		preReleaseListOutputSchema:       preReleaseListOutputSchema,
		preReleaseViewSchema:             preReleaseViewSchema,
		preReleaseViewOutputSchema:       preReleaseViewOutputSchema,
		preReleaseBuildsListSchema:       preReleaseBuildsListSchema,
		preReleaseBuildsListOutputSchema: preReleaseBuildsListOutputSchema,
		searchSchema:                     searchSchema,
		specSchema:                       specSchema,
		capabilitiesSchema:               capabilitiesSchema,
		catalog:                          catalog,
	}
	if options.AppsHTTPClient != nil {
		s.clientFactory = newAppsClientWithHTTPClient(options.AppsHTTPClient)
	}
	s.cursors = cursorCodec{key: bytes.Clone(options.CursorKey), clock: func() time.Time { return s.clock() }}
	s.streamable = mcp.NewStreamableHTTPHandler(s.newMCPServer, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		JSONResponse:                 true,
		MaxRequestBodyBytes:          1 << 20,
		PropagateRequestCancellation: true,
	})
	return s, nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	if request.Method == http.MethodPost && !hasCanonicalProtocolHeader(request.Header) {
		http.Error(w, "unsupported MCP protocol version", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), s.requestTimeout)
	defer cancel()
	s.streamable.ServeHTTP(w, request.WithContext(ctx))
}

func hasCanonicalProtocolHeader(header http.Header) bool {
	values := header.Values("Mcp-Protocol-Version")
	return len(values) == 1 && values[0] == "2026-07-28"
}

func (s *server) newMCPServer(*http.Request) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "asc-mcp", Version: s.version}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{},
	})
	readOnly := false
	openWorld := true
	annotations := &mcp.ToolAnnotations{
		ReadOnlyHint:    true,
		IdempotentHint:  true,
		DestructiveHint: &readOnly,
		OpenWorldHint:   &openWorld,
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_apps_list",
		Description: "List App Store Connect apps using bounded filters and an opaque cursor.",
		Annotations: annotations,
		InputSchema: s.listSchema.CloneSchemas(),
	}, s.listApps)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_apps_view",
		Description: "View one App Store Connect app by its identifier.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema: s.viewSchema.CloneSchemas(),
	}, s.viewApp)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_builds_info",
		Description: "View one app-bound App Store Connect build by its identifier.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.buildsInfoSchema.CloneSchemas(),
		OutputSchema: s.buildsInfoOutputSchema.CloneSchemas(),
	}, s.buildInfo)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_builds_beta_detail_view",
		Description: "View one app-bound App Store Connect build beta detail by build identifier.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.buildBetaDetailViewSchema.CloneSchemas(),
		OutputSchema: s.buildBetaDetailViewOutputSchema.CloneSchemas(),
	}, s.buildBetaDetailView)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_builds_list",
		Description: "List one app's App Store Connect builds using bounded filters and an opaque cursor.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.buildsListSchema.CloneSchemas(),
		OutputSchema: s.buildsOutputSchema.CloneSchemas(),
	}, s.listBuilds)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_builds_uploads_list",
		Description: "List one app's App Store Connect build uploads using bounded filters and an opaque cursor.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.buildUploadsListSchema.CloneSchemas(),
		OutputSchema: s.buildUploadsListOutputSchema.CloneSchemas(),
	}, s.listBuildUploads)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_builds_uploads_view",
		Description: "View one app-bound App Store Connect build upload by its identifier.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.buildUploadsViewSchema.CloneSchemas(),
		OutputSchema: s.buildUploadsViewOutputSchema.CloneSchemas(),
	}, s.viewBuildUpload)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_versions_list",
		Description: "List one app's App Store Connect versions using bounded filters and an opaque cursor.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.versionsListSchema.CloneSchemas(),
		OutputSchema: s.versionsListOutputSchema.CloneSchemas(),
	}, s.listVersions)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_versions_view",
		Description: "View one app-bound App Store Connect version by its identifier.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.versionsViewSchema.CloneSchemas(),
		OutputSchema: s.versionsViewOutputSchema.CloneSchemas(),
	}, s.viewVersion)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_localizations_list",
		Description: "List bounded metadata for one app-bound App Store version's localizations using an opaque cursor.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.localizationsListSchema.CloneSchemas(),
		OutputSchema: s.localizationsListOutputSchema.CloneSchemas(),
	}, s.listVersionLocalizations)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_testflight_groups_list",
		Description: "List one app's TestFlight beta groups using an opaque cursor.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.betaGroupsListSchema.CloneSchemas(),
		OutputSchema: s.betaGroupsListOutputSchema.CloneSchemas(),
	}, s.listTestFlightBetaGroups)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_testflight_groups_view",
		Description: "View one app-bound TestFlight beta group by its identifier.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.betaGroupsViewSchema.CloneSchemas(),
		OutputSchema: s.betaGroupsViewOutputSchema.CloneSchemas(),
	}, s.viewTestFlightBetaGroup)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_testflight_prerelease_list",
		Description: "List one app's TestFlight pre-release versions using an opaque cursor.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.preReleaseListSchema.CloneSchemas(),
		OutputSchema: s.preReleaseListOutputSchema.CloneSchemas(),
	}, s.listTestFlightPreReleaseVersions)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_testflight_prerelease_view",
		Description: "View one app-bound TestFlight pre-release version by its identifier.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.preReleaseViewSchema.CloneSchemas(),
		OutputSchema: s.preReleaseViewOutputSchema.CloneSchemas(),
	}, s.viewTestFlightPreReleaseVersion)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_testflight_prerelease_builds_list",
		Description: "List one app-bound TestFlight pre-release version's builds using an opaque cursor.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    true,
			IdempotentHint:  true,
			DestructiveHint: &readOnly,
			OpenWorldHint:   &openWorld,
		},
		InputSchema:  s.preReleaseBuildsListSchema.CloneSchemas(),
		OutputSchema: s.preReleaseBuildsListOutputSchema.CloneSchemas(),
	}, s.listTestFlightPreReleaseVersionBuilds)
	staticWorld := false
	staticAnnotations := &mcp.ToolAnnotations{
		ReadOnlyHint:    true,
		IdempotentHint:  true,
		DestructiveHint: &readOnly,
		OpenWorldHint:   &staticWorld,
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_catalog_search",
		Description: "Search the locked ASC command catalog by operation ID, CLI path, family, lifecycle, or short summary.",
		Annotations: staticAnnotations,
		InputSchema: s.searchSchema.CloneSchemas(),
	}, s.searchCatalog)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_command_spec",
		Description: "Return the exact locked source facts, flags, aliases, and hosted policy for one operation ID.",
		Annotations: staticAnnotations,
		InputSchema: s.specSchema.CloneSchemas(),
	}, s.commandSpec)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "asc_capabilities",
		Description: "Report the locked ASC release, catalog counts, protocol support, named tools, and pending or unavailable coverage.",
		Annotations: staticAnnotations,
		InputSchema: s.capabilitiesSchema.CloneSchemas(),
	}, s.capabilities)
	return server
}

func (s *server) listApps(ctx context.Context, _ *mcp.CallToolRequest, input ListAppsInput) (*mcp.CallToolResult, ListAppsOutput, error) {
	var operationInput operations.ListAppsInput
	var output ListAppsOutput
	var principal Principal
	err := s.execute(ctx, appsListDescriptor, "", func(authenticated Principal) *safeError {
		principal = authenticated
		if err := validateListAppsInput(input); err != nil {
			return newSafeError(codeInvalidInput)
		}
		nextURL := ""
		if input.Cursor != "" {
			var err error
			nextURL, err = s.cursors.open(principal, appsListOperation, input.Cursor)
			if err != nil {
				return newSafeError(codeInvalidInput)
			}
		}
		operationInput = operations.ListAppsInput{
			BundleIDs:              trimmedValues(input.BundleIDs),
			Names:                  trimmedValues(input.Names),
			SKUs:                   trimmedValues(input.SKUs),
			VersionStates:          trimmedValues(input.VersionStates),
			ReviewSubmissionStates: trimmedValues(input.ReviewSubmissionStates),
			Sort:                   strings.TrimSpace(input.Sort),
			Limit:                  input.Limit,
			NextURL:                nextURL,
		}
		return nil
	}, func(ctx context.Context, client operations.AppsClient, scope AppScope) *safeError {
		if !scope.AllowAllApps() {
			if operationInput.NextURL != "" {
				if !scope.allowsNextURL(operationInput.NextURL) {
					return newSafeError(codePermissionDenied)
				}
			} else {
				operationInput.IDs = scope.AppIDs()
			}
		}
		tracked := &trackedAppsClient{AppsClient: client}
		response, err := operations.ListApps(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil {
			return newSafeError(codeProviderFailed)
		}
		if len(response.Data) > maxAppsResponseItems {
			return newSafeError(codeProviderFailed)
		}
		resources := response.Data
		if !scope.AllowAllApps() {
			resources = scopedApps(scope, resources)
		}
		output = ListAppsOutput{Apps: publicApps(resources)}
		if response.Links.Next != "" {
			if err := operations.ValidateAppsNextURL(response.Links.Next); err != nil {
				return newSafeError(codeProviderFailed)
			}
			if !scope.AllowAllApps() && !scope.allowsNextURL(response.Links.Next) {
				return newSafeError(codeProviderFailed)
			}
			cursor, err := s.cursors.seal(principal, appsListOperation, response.Links.Next)
			if err != nil {
				return newSafeError(codeProviderFailed)
			}
			output.Cursor = cursor
		}
		return nil
	})
	if err != nil {
		return nil, ListAppsOutput{}, err
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func (s *server) viewApp(ctx context.Context, _ *mcp.CallToolRequest, input ViewAppInput) (*mcp.CallToolResult, ViewAppOutput, error) {
	var operationInput operations.ViewAppInput
	var output ViewAppOutput
	appID := input.ID
	if _, err := asc.ValidateStableIdentifier(appID); err != nil {
		appID = ""
	}
	err := s.execute(ctx, appsViewDescriptor, appID, func(Principal) *safeError {
		id, err := asc.ValidateStableIdentifier(input.ID)
		if err != nil {
			return newSafeError(codeInvalidInput)
		}
		operationInput = operations.ViewAppInput{ID: id}
		return nil
	}, func(ctx context.Context, client operations.AppsClient, scope AppScope) *safeError {
		tracked := &trackedAppsClient{AppsClient: client}
		response, err := operations.ViewApp(ctx, tracked, operationInput)
		if err != nil {
			if !tracked.called {
				return newSafeError(codeInvalidInput)
			}
			return newSafeError(codeProviderFailed)
		}
		if response == nil {
			return newSafeError(codeProviderFailed)
		}
		if response.Data.ID != operationInput.ID || !scope.Allows(response.Data.ID) {
			return newSafeError(codeProviderFailed)
		}
		output = ViewAppOutput{App: publicApp(response.Data)}
		return nil
	})
	if err != nil {
		return nil, ViewAppOutput{}, err
	}
	return &mcp.CallToolResult{Meta: mcp.Meta{"external_untrusted": true}}, output, nil
}

func (s *server) execute(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.AppsClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.clientFactory, validate, call)
}

func (s *server) executeBuilds(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.BuildsClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.buildsClientFactory, validate, call)
}

func (s *server) executeBuildUploads(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.BuildUploadsClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.buildUploadsClientFactory, validate, call)
}

func (s *server) executeBuildInfo(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.BuildInfoClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.buildInfoClientFactory, validate, call)
}

func (s *server) executeBuildBetaDetail(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.BuildBetaDetailClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.buildBetaDetailClientFactory, validate, call)
}

func (s *server) executeVersions(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.VersionsClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.versionsClientFactory, validate, call)
}

func (s *server) executeVersionLocalizations(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.VersionLocalizationsClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.localizationsClientFactory, validate, call)
}

func (s *server) executeBetaGroups(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.BetaGroupsClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.betaGroupsClientFactory, validate, call)
}

func (s *server) executePreRelease(ctx context.Context, operation operationDescriptor, appID string, validate func(Principal) *safeError, call func(context.Context, operations.PreReleaseClient, AppScope) *safeError) *safeError {
	return executeProvider(s, ctx, operation, appID, s.preReleaseClientFactory, validate, call)
}

func executeProvider[C any](s *server, ctx context.Context, operation operationDescriptor, appID string, factory func(string, string, []byte, time.Duration) (C, error), validate func(Principal) *safeError, call func(context.Context, C, AppScope) *safeError) *safeError {
	principal, ok := principalFromContext(ctx)
	if !ok {
		return newSafeError(codeUnauthenticated)
	}
	started := s.clock()
	credentialProfileID := ""
	finish := func(operationErr *safeError) *safeError {
		outcome, code := "success", "ok"
		if operationErr != nil {
			outcome, code = "failure", string(operationErr.code)
		}
		duration := s.clock().Sub(started)
		if duration < 0 {
			duration = 0
		}
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.requestTimeout)
		defer cancel()
		if err := s.audit.Record(auditCtx, AuditEvent{
			Subject:             principal.Subject,
			Organization:        principal.Organization,
			Operation:           operation.id,
			AppID:               appID,
			CredentialProfileID: credentialProfileID,
			Outcome:             outcome,
			Code:                code,
			Duration:            duration,
		}); err != nil && operationErr == nil {
			return newSafeError(codeAuditUnavailable)
		}
		return operationErr
	}
	if err := s.authorizer.Authorize(ctx, AuthorizationRequest{
		Principal: principal,
		Operation: operation.id,
		AppID:     appID,
	}); err != nil {
		return finish(newSafeError(codePermissionDenied))
	}
	if operationErr := validate(principal); operationErr != nil {
		return finish(operationErr)
	}
	lease, err := s.credentials.Resolve(ctx, CredentialRequest{
		Principal:      principal,
		Operation:      operation.id,
		AppID:          appID,
		CredentialKind: operation.credentialKind,
		OperationClass: operation.operationClass,
	})
	if err != nil || isNil(lease) {
		if !isNil(lease) {
			_ = lease.Close()
		}
		if errors.Is(err, ErrCredentialInvalid) {
			return finish(newSafeError(codeCredentialInvalid))
		}
		return finish(newSafeError(codeCredentialUnavailable))
	}

	var privateKeyPEM []byte
	cleaned := false
	cleanup := func() error {
		if cleaned {
			return nil
		}
		cleaned = true
		clear(privateKeyPEM)
		return lease.Close()
	}
	// Register cleanup before accessing any lease data so a panic cannot retain
	// the credential or PEM bytes.
	defer func() { _ = cleanup() }()

	operationErr := (*safeError)(nil)
	resolvedProfileID := lease.ProfileID()
	if validCredentialProfileID(resolvedProfileID) {
		credentialProfileID = resolvedProfileID
	}
	credentialKind := lease.Kind()
	scope := lease.AppScope()
	if !validCredentialProfileID(resolvedProfileID) || credentialKind != operation.credentialKind {
		operationErr = newSafeError(codeCredentialInvalid)
	} else if operation.appScoped && ((appID != "" && !scope.Allows(appID)) || (appID == "" && !scope.AllowAllApps() && !scope.hasExplicitApps())) {
		operationErr = newSafeError(codePermissionDenied)
	} else {
		keyID, keyIDErr := asc.ValidateStableIdentifier(lease.KeyID())
		issuerID, issuerIDErr := asc.ValidateStableIdentifier(lease.IssuerID())
		privateKeyPEM = lease.PrivateKeyPEM()
		if keyIDErr != nil || issuerIDErr != nil || len(privateKeyPEM) == 0 {
			operationErr = newSafeError(codeCredentialInvalid)
		} else {
			client, err := factory(keyID, issuerID, privateKeyPEM, s.requestTimeout)
			if err != nil || isNil(client) {
				operationErr = newSafeError(codeCredentialInvalid)
			} else {
				operationErr = call(ctx, client, scope)
			}
		}
	}
	if err := cleanup(); err != nil && operationErr == nil {
		operationErr = newSafeError(codeCredentialUnavailable)
	}
	return finish(operationErr)
}

// executeCredentialless is the deliberately separate path for host-owned
// read-only catalog tools. It performs the same principal, authorization, and
// sanitized audit checks as provider-backed operations, but has no credential
// resolver or provider client callback at all.
func (s *server) executeCredentialless(ctx context.Context, operation operationDescriptor, validate func(Principal) *safeError, call func(context.Context) *safeError) *safeError {
	principal, ok := principalFromContext(ctx)
	if !ok {
		return newSafeError(codeUnauthenticated)
	}
	started := s.clock()
	finish := func(operationErr *safeError) *safeError {
		outcome, code := "success", "ok"
		if operationErr != nil {
			outcome, code = "failure", string(operationErr.code)
		}
		duration := s.clock().Sub(started)
		if duration < 0 {
			duration = 0
		}
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.requestTimeout)
		defer cancel()
		if err := s.audit.Record(auditCtx, AuditEvent{
			Subject:      principal.Subject,
			Organization: principal.Organization,
			Operation:    operation.id,
			Outcome:      outcome,
			Code:         code,
			Duration:     duration,
		}); err != nil && operationErr == nil {
			return newSafeError(codeAuditUnavailable)
		}
		return operationErr
	}
	if !validCredentiallessDescriptor(operation) {
		return finish(newSafeError(codeCredentialInvalid))
	}
	if err := s.authorizer.Authorize(ctx, AuthorizationRequest{
		Principal: principal,
		Operation: operation.id,
	}); err != nil {
		return finish(newSafeError(codePermissionDenied))
	}
	if operationErr := validate(principal); operationErr != nil {
		return finish(operationErr)
	}
	return finish(call(ctx))
}

func validCredentiallessDescriptor(operation operationDescriptor) bool {
	if !operation.credentialless || operation.credentialKind != CredentialKindNone || operation.operationClass != OperationClassRead || operation.appScoped {
		return false
	}
	switch operation.id {
	case catalogSearchOperation:
		return operation == catalogSearchDescriptor
	case commandSpecOperation:
		return operation == commandSpecDescriptor
	case capabilitiesOperation:
		return operation == capabilitiesDescriptor
	default:
		return false
	}
}

func newAppsClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.AppsClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newAppsClientWithHTTPClient(httpClient *http.Client) clientFactory {
	clientCopy := *httpClient
	return func(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.AppsClient, error) {
		return newASCClientWithHTTPClient(keyID, issuerID, privateKeyPEM, timeout, &clientCopy)
	}
}

func newBuildsClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BuildsClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newBuildUploadsClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BuildUploadsClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newBuildInfoClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BuildInfoClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newBuildBetaDetailClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BuildBetaDetailClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newVersionsClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.VersionsClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newVersionLocalizationsClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.VersionLocalizationsClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newBetaGroupsClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.BetaGroupsClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newPreReleaseClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (operations.PreReleaseClient, error) {
	return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
}

func newASCClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration) (*asc.Client, error) {
	return asc.NewClientFromPEMBytesWithTimeoutAndResponseBodyLimits(
		keyID,
		issuerID,
		privateKeyPEM,
		timeout,
		maxMCPProviderResponseBodyBytes,
		maxMCPProviderErrorResponseBodyBytes,
	)
}

func newASCClientWithHTTPClient(keyID, issuerID string, privateKeyPEM []byte, timeout time.Duration, httpClient *http.Client) (*asc.Client, error) {
	if httpClient == nil {
		return newASCClient(keyID, issuerID, privateKeyPEM, timeout)
	}
	return asc.NewClientFromPEMBytesWithHTTPClientAndResponseBodyLimits(
		keyID,
		issuerID,
		privateKeyPEM,
		httpClient,
		maxMCPProviderResponseBodyBytes,
		maxMCPProviderErrorResponseBodyBytes,
	)
}

type trackedAppsClient struct {
	operations.AppsClient
	called bool
}

func (c *trackedAppsClient) GetApps(ctx context.Context, options ...asc.AppsOption) (*asc.AppsResponse, error) {
	c.called = true
	return c.AppsClient.GetApps(ctx, options...)
}

func (c *trackedAppsClient) GetAppWithOptions(ctx context.Context, id string, options ...asc.AppOption) (*asc.AppResponse, error) {
	c.called = true
	return c.AppsClient.GetAppWithOptions(ctx, id, options...)
}

func publicApps(resources []asc.Resource[asc.AppAttributes]) []App {
	apps := make([]App, len(resources))
	for index, resource := range resources {
		apps[index] = publicApp(resource)
	}
	return apps
}

func scopedApps(scope AppScope, resources []asc.Resource[asc.AppAttributes]) []asc.Resource[asc.AppAttributes] {
	filtered := make([]asc.Resource[asc.AppAttributes], 0, len(resources))
	for _, resource := range resources {
		if scope.Allows(resource.ID) {
			filtered = append(filtered, resource)
		}
	}
	return filtered
}

func publicApp(resource asc.Resource[asc.AppAttributes]) App {
	app := App{
		ID:            resource.ID,
		Name:          resource.Attributes.Name,
		BundleID:      resource.Attributes.BundleID,
		SKU:           resource.Attributes.SKU,
		PrimaryLocale: resource.Attributes.PrimaryLocale,
	}
	if resource.Attributes.ContentRightsDeclaration != nil {
		value := string(*resource.Attributes.ContentRightsDeclaration)
		app.ContentRightsDeclaration = &value
	}
	return app
}

func validateListAppsInput(input ListAppsInput) error {
	if input.Limit < 0 || input.Limit > maxAppsResponseItems {
		return fmt.Errorf("limit is invalid")
	}
	if input.Cursor != "" && (len(input.BundleIDs) > 0 || len(input.Names) > 0 || len(input.SKUs) > 0 || len(input.VersionStates) > 0 || len(input.ReviewSubmissionStates) > 0 || input.Sort != "" || input.Limit != 0) {
		return fmt.Errorf("cursor cannot be combined with filters")
	}
	for _, values := range [][]string{input.BundleIDs, input.Names, input.SKUs, input.VersionStates, input.ReviewSubmissionStates} {
		if len(values) > maxFilterValues {
			return fmt.Errorf("too many filter values")
		}
		for _, value := range values {
			if value = strings.TrimSpace(value); value == "" || len(value) > maxFilterLength {
				return fmt.Errorf("filter value is invalid")
			}
		}
	}
	if input.Cursor != "" && len(input.Cursor) > maxCursorLength {
		return fmt.Errorf("cursor is invalid")
	}
	if input.Sort != "" && !slices.Contains(appSortValues, strings.TrimSpace(input.Sort)) {
		return fmt.Errorf("sort is invalid")
	}
	if !allAllowed(input.VersionStates, operations.AppVersionStateValues()) || !allAllowed(input.ReviewSubmissionStates, operations.ReviewSubmissionStateValues()) {
		return fmt.Errorf("state is invalid")
	}
	return nil
}

func trimmedValues(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	trimmed := make([]string, len(values))
	for index, value := range values {
		trimmed[index] = strings.TrimSpace(value)
	}
	return trimmed
}

func allAllowed(values, allowed []string) bool {
	for _, value := range values {
		if !slices.Contains(allowed, strings.TrimSpace(value)) {
			return false
		}
	}
	return true
}

func principalFromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalContextKey{}).(Principal)
	if !ok {
		return Principal{}, false
	}
	principal.Subject = strings.TrimSpace(principal.Subject)
	principal.Organization = strings.TrimSpace(principal.Organization)
	return principal, principal.Subject != "" && principal.Organization != ""
}

func isNil(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}

var appSortValues = []string{"name", "-name", "bundleId", "-bundleId", "sku", "-sku"}

func newListAppsSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ListAppsInput](nil)
	if err != nil {
		return nil, fmt.Errorf("list apps schema: %w", err)
	}
	for _, property := range []string{"bundle_ids", "names", "skus", "version_states", "review_submission_states"} {
		field := schema.Properties[property]
		if field == nil || field.Items == nil {
			return nil, fmt.Errorf("list apps schema is missing %s", property)
		}
		field.MaxItems = jsonschema.Ptr(maxFilterValues)
		field.Items.MaxLength = jsonschema.Ptr(maxFilterLength)
		field.Items.MinLength = jsonschema.Ptr(1)
	}
	schema.Properties["version_states"].Items.Enum = stringsAsAny(operations.AppVersionStateValues())
	schema.Properties["review_submission_states"].Items.Enum = stringsAsAny(operations.ReviewSubmissionStateValues())
	schema.Properties["sort"].Enum = stringsAsAny(appSortValues)
	schema.Properties["sort"].MaxLength = jsonschema.Ptr(16)
	schema.Properties["limit"].Minimum = jsonschema.Ptr(1.0)
	schema.Properties["limit"].Maximum = jsonschema.Ptr(float64(maxAppsResponseItems))
	schema.Properties["cursor"].MinLength = jsonschema.Ptr(1)
	schema.Properties["cursor"].MaxLength = jsonschema.Ptr(maxCursorLength)
	return schema, nil
}

func newViewAppSchema() (*jsonschema.Schema, error) {
	schema, err := jsonschema.For[ViewAppInput](nil)
	if err != nil {
		return nil, fmt.Errorf("view app schema: %w", err)
	}
	field := schema.Properties["id"]
	if field == nil {
		return nil, fmt.Errorf("view app schema is missing id")
	}
	field.MinLength = jsonschema.Ptr(1)
	field.MaxLength = jsonschema.Ptr(maxAppIDLength)
	return schema, nil
}

func stringsAsAny(values []string) []any {
	result := make([]any, len(values))
	for index, value := range values {
		result[index] = value
	}
	return result
}
