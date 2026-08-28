package operations

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

const maxOperationPreReleaseNextURLSize = 4096

// PreReleaseVersionsClient is the request-scoped ASC client surface used by
// the app-bound TestFlight pre-release version list.
type PreReleaseVersionsClient interface {
	GetAppPreReleaseVersions(context.Context, string, ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error)
}

// PreReleaseVersionClient is the request-scoped ASC client surface used by
// the app-bound TestFlight pre-release version lookup.
type PreReleaseVersionClient interface {
	GetPreReleaseVersion(context.Context, string) (*asc.PreReleaseVersionResponse, error)
	GetPreReleaseVersionApp(context.Context, string) (*asc.AppResponse, error)
}

// PreReleaseVersionBuildsClient is the request-scoped ASC client surface used
// by an app-bound list of builds for one TestFlight pre-release version.
type PreReleaseVersionBuildsClient interface {
	GetPreReleaseVersionApp(context.Context, string) (*asc.AppResponse, error)
	GetPreReleaseVersionBuilds(context.Context, string, ...asc.PreReleaseVersionBuildsOption) (*asc.BuildsResponse, error)
}

// PreReleaseClient is the combined request-scoped ASC client surface used by
// the MCP transport. Individual operations keep their narrower interfaces
// above so they cannot acquire unrelated provider capabilities.
type PreReleaseClient interface {
	PreReleaseVersionsClient
	PreReleaseVersionClient
	PreReleaseVersionBuildsClient
}

// ListPreReleaseVersionsInput is the typed input for the app-bound
// TestFlight pre-release version list. It deliberately exposes only one
// bounded app collection page, not the CLI's raw next URL or pagination mode.
type ListPreReleaseVersionsInput struct {
	AppID   string
	Limit   int
	NextURL string
}

// ViewPreReleaseVersionInput is the typed input for one exact TestFlight
// pre-release version under one exact app.
type ViewPreReleaseVersionInput struct {
	AppID               string
	PreReleaseVersionID string
}

// ListPreReleaseVersionBuildsInput is the typed input for one bounded build
// page under one exact TestFlight pre-release version and app.
type ListPreReleaseVersionBuildsInput struct {
	AppID               string
	PreReleaseVersionID string
	Limit               int
	NextURL             string
}

// ListPreReleaseVersions reads one app-scoped page without reading CLI or
// process-global state. The provider path itself is bound to the selected app.
func ListPreReleaseVersions(ctx context.Context, client PreReleaseVersionsClient, input ListPreReleaseVersionsInput) (*asc.PreReleaseVersionsResponse, error) {
	if client == nil || isNilPreReleaseClient(client) {
		return nil, fmt.Errorf("pre-release versions client is required")
	}
	input, err := ValidateListPreReleaseVersionsInput(input)
	if err != nil {
		return nil, err
	}
	return client.GetAppPreReleaseVersions(ctx, input.AppID,
		asc.WithAppPreReleaseVersionsLimit(input.Limit),
		asc.WithAppPreReleaseVersionsNextURL(input.NextURL),
	)
}

// ViewPreReleaseVersion reads one version only after ASC confirms that its
// related app is exactly the app selected by the caller.
func ViewPreReleaseVersion(ctx context.Context, client PreReleaseVersionClient, input ViewPreReleaseVersionInput) (*asc.PreReleaseVersionResponse, error) {
	if client == nil || isNilPreReleaseClient(client) {
		return nil, fmt.Errorf("pre-release versions client is required")
	}
	input, err := ValidateViewPreReleaseVersionInput(input)
	if err != nil {
		return nil, err
	}
	if err := requirePreReleaseVersionApp(ctx, client, input.AppID, input.PreReleaseVersionID); err != nil {
		return nil, err
	}
	response, err := client.GetPreReleaseVersion(ctx, input.PreReleaseVersionID)
	if err != nil {
		return nil, err
	}
	if response == nil || response.Data.Type != asc.ResourceTypePreReleaseVersions {
		return nil, fmt.Errorf("pre-release version lookup returned an invalid version")
	}
	versionID, err := asc.ValidateStableIdentifier(response.Data.ID)
	if err != nil || versionID != input.PreReleaseVersionID {
		return nil, fmt.Errorf("pre-release version lookup returned an unexpected version")
	}
	return response, nil
}

// ListPreReleaseVersionBuilds reads one build page only after ASC confirms
// that the selected pre-release version belongs to the selected app.
func ListPreReleaseVersionBuilds(ctx context.Context, client PreReleaseVersionBuildsClient, input ListPreReleaseVersionBuildsInput) (*asc.BuildsResponse, error) {
	if client == nil || isNilPreReleaseClient(client) {
		return nil, fmt.Errorf("pre-release versions client is required")
	}
	input, err := ValidateListPreReleaseVersionBuildsInput(input)
	if err != nil {
		return nil, err
	}
	if err := requirePreReleaseVersionApp(ctx, client, input.AppID, input.PreReleaseVersionID); err != nil {
		return nil, err
	}
	return client.GetPreReleaseVersionBuilds(ctx, input.PreReleaseVersionID,
		asc.WithPreReleaseVersionBuildsLimit(input.Limit),
		asc.WithPreReleaseVersionBuildsNextURL(input.NextURL),
	)
}

func isNilPreReleaseClient(client any) bool {
	value := reflect.ValueOf(client)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// ValidatePreReleaseAppID returns the canonical app resource identifier
// accepted before authorization or credential resolution.
func ValidatePreReleaseAppID(value string) (string, error) {
	return normalizePreReleaseID("app_id", value)
}

// ValidatePreReleaseVersionID returns the canonical TestFlight pre-release
// version identifier accepted before authorization or credential resolution.
func ValidatePreReleaseVersionID(value string) (string, error) {
	return normalizePreReleaseID("pre_release_version_id", value)
}

func normalizePreReleaseID(field, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s is required", field)
	}
	value, err := asc.ValidateResourcePathSegment(value)
	if err != nil {
		return "", fmt.Errorf("%s: %w", field, err)
	}
	value, err = asc.ValidateStableIdentifier(value)
	if err != nil {
		return "", fmt.Errorf("%s must be a stable identifier", field)
	}
	return value, nil
}

// ValidateListPreReleaseVersionsInput validates the bounded list before a
// provider client is resolved. A continuation URL is only an internal cursor
// payload and can never be combined with fresh list options.
func ValidateListPreReleaseVersionsInput(input ListPreReleaseVersionsInput) (ListPreReleaseVersionsInput, error) {
	var err error
	input.AppID, err = ValidatePreReleaseAppID(input.AppID)
	if err != nil {
		return input, err
	}
	if input.Limit != 0 && (input.Limit < 1 || input.Limit > 200) {
		return input, fmt.Errorf("limit must be between 1 and 200")
	}
	input.NextURL = strings.TrimSpace(input.NextURL)
	if input.NextURL == "" {
		return input, nil
	}
	if err := ValidatePreReleaseVersionsNextURL(input.NextURL, input.AppID); err != nil {
		return input, err
	}
	if input.Limit != 0 {
		return input, fmt.Errorf("next_url cannot be combined with limit")
	}
	return input, nil
}

// ValidateViewPreReleaseVersionInput validates the direct lookup before a
// provider client is resolved.
func ValidateViewPreReleaseVersionInput(input ViewPreReleaseVersionInput) (ViewPreReleaseVersionInput, error) {
	var err error
	input.AppID, err = ValidatePreReleaseAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.PreReleaseVersionID, err = ValidatePreReleaseVersionID(input.PreReleaseVersionID)
	if err != nil {
		return input, err
	}
	return input, nil
}

// ValidateListPreReleaseVersionBuildsInput validates the bounded related
// build list before a provider client is resolved.
func ValidateListPreReleaseVersionBuildsInput(input ListPreReleaseVersionBuildsInput) (ListPreReleaseVersionBuildsInput, error) {
	var err error
	input.AppID, err = ValidatePreReleaseAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.PreReleaseVersionID, err = ValidatePreReleaseVersionID(input.PreReleaseVersionID)
	if err != nil {
		return input, err
	}
	if input.Limit != 0 && (input.Limit < 1 || input.Limit > 200) {
		return input, fmt.Errorf("limit must be between 1 and 200")
	}
	input.NextURL = strings.TrimSpace(input.NextURL)
	if input.NextURL == "" {
		return input, nil
	}
	if err := ValidatePreReleaseVersionBuildsNextURL(input.NextURL, input.PreReleaseVersionID); err != nil {
		return input, err
	}
	if input.Limit != 0 {
		return input, fmt.Errorf("next_url cannot be combined with limit")
	}
	return input, nil
}

func requirePreReleaseVersionApp(ctx context.Context, client interface {
	GetPreReleaseVersionApp(context.Context, string) (*asc.AppResponse, error)
}, appID, versionID string) error {
	app, err := client.GetPreReleaseVersionApp(ctx, versionID)
	if err != nil {
		return err
	}
	if app == nil || app.Data.Type != asc.ResourceTypeApps {
		return fmt.Errorf("pre-release version app lookup returned an invalid app")
	}
	resolvedAppID, err := asc.ValidateStableIdentifier(app.Data.ID)
	if err != nil || resolvedAppID != appID {
		return fmt.Errorf("pre-release version does not belong to the selected app")
	}
	return nil
}

// ValidatePreReleaseVersionsNextURL validates the opaque provider
// continuation before it is stored in an authenticated MCP cursor. It permits
// only the selected app's exact pre-release version collection and the query
// fields supported by the app relationship endpoint.
func ValidatePreReleaseVersionsNextURL(nextURL, appID string) error {
	appID, err := ValidatePreReleaseAppID(appID)
	if err != nil {
		return err
	}
	return validatePreReleaseNextURL(nextURL, "/v1/apps/"+appID+"/preReleaseVersions")
}

// ValidatePreReleaseVersionBuildsNextURL validates the opaque provider
// continuation for exactly one pre-release version's build collection.
func ValidatePreReleaseVersionBuildsNextURL(nextURL, versionID string) error {
	versionID, err := ValidatePreReleaseVersionID(versionID)
	if err != nil {
		return err
	}
	return validatePreReleaseNextURL(nextURL, "/v1/preReleaseVersions/"+versionID+"/builds")
}

func validatePreReleaseNextURL(nextURL, expectedPath string) error {
	nextURL = strings.TrimSpace(nextURL)
	if nextURL == "" || len(nextURL) > maxOperationPreReleaseNextURLSize || strings.Contains(nextURL, "#") {
		return fmt.Errorf("next_url is invalid")
	}
	parsed, err := url.ParseRequestURI(nextURL)
	if err != nil {
		return fmt.Errorf("next_url is invalid: %w", err)
	}
	if parsed.Fragment != "" || parsed.User != nil || parsed.Opaque != "" || parsed.RawPath != "" {
		return fmt.Errorf("next_url must identify the selected collection")
	}
	if parsed.IsAbs() {
		base, err := url.Parse(asc.BaseURL)
		if err != nil {
			return fmt.Errorf("invalid ASC base URL: %w", err)
		}
		if parsed.Scheme != base.Scheme || parsed.Host != base.Host {
			return fmt.Errorf("next_url must use %s", asc.BaseURL)
		}
	} else if parsed.Scheme != "" || parsed.Host != "" || !strings.HasPrefix(parsed.Path, "/") {
		return fmt.Errorf("next_url must be an absolute ASC URL or an absolute path")
	}
	if parsed.Path != expectedPath {
		return fmt.Errorf("next_url must identify the selected collection")
	}
	return validatePreReleaseNextQuery(parsed.RawQuery)
}

func validatePreReleaseNextQuery(rawQuery string) error {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return fmt.Errorf("next_url query is invalid: %w", err)
	}
	for key, entries := range values {
		if (key != "cursor" && key != "limit") || len(entries) != 1 {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	cursor, ok := values["cursor"]
	if !ok || len(cursor) != 1 || strings.TrimSpace(cursor[0]) == "" || len(cursor[0]) > maxOperationPreReleaseNextURLSize || !IsSafeVersionText(cursor[0]) {
		return fmt.Errorf("next_url query is invalid")
	}
	if limit, ok := values["limit"]; ok {
		value, err := strconv.Atoi(limit[0])
		if err != nil || value < 1 || value > 200 {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	return nil
}
