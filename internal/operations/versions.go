package operations

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

const (
	maxOperationVersionFilterValues = 50
	maxOperationVersionTextLength   = 255
	maxOperationVersionNextURLSize  = 4096
)

var versionPlatformValues = []string{
	string(asc.PlatformIOS),
	string(asc.PlatformMacOS),
	string(asc.PlatformTVOS),
	string(asc.PlatformVisionOS),
}

var versionStateValues = []string{
	"ACCEPTED",
	"DEVELOPER_REMOVED_FROM_SALE",
	"DEVELOPER_REJECTED",
	"IN_REVIEW",
	"INVALID_BINARY",
	"METADATA_REJECTED",
	"PENDING_APPLE_RELEASE",
	"PENDING_CONTRACT",
	"PENDING_DEVELOPER_RELEASE",
	"PREPARE_FOR_SUBMISSION",
	"PREORDER_READY_FOR_SALE",
	"PROCESSING_FOR_DISTRIBUTION",
	"PROCESSING_FOR_APP_STORE",
	"READY_FOR_DISTRIBUTION",
	"READY_FOR_REVIEW",
	"READY_FOR_SALE",
	"REJECTED",
	"REMOVED_FROM_SALE",
	"WAITING_FOR_EXPORT_COMPLIANCE",
	"WAITING_FOR_REVIEW",
	"REPLACED_WITH_NEW_VERSION",
	"NOT_APPLICABLE",
}

// VersionPlatformValues returns the supported App Store version platforms.
func VersionPlatformValues() []string {
	return slices.Clone(versionPlatformValues)
}

// VersionStateValues returns the supported App Store version state filters.
func VersionStateValues() []string {
	return slices.Clone(versionStateValues)
}

// VersionsClient is the request-scoped ASC client surface used by the bounded
// App Store version read operations.
type VersionsClient interface {
	GetAppStoreVersions(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error)
	GetAppStoreVersion(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error)
}

// ListVersionsInput is the typed input for versions.list.
type ListVersionsInput struct {
	AppID          string
	Platforms      []string
	VersionStrings []string
	States         []string
	Limit          int
	NextURL        string
}

// ViewVersionInput is the typed input for versions.view. It deliberately
// accepts only an exact version ID under an exact app ID.
type ViewVersionInput struct {
	AppID     string
	VersionID string
}

// ListVersions executes one bounded App Store version page without reading
// CLI or process-global state.
func ListVersions(ctx context.Context, client VersionsClient, input ListVersionsInput) (*asc.AppStoreVersionsResponse, error) {
	if client == nil || isNilVersionsClient(client) {
		return nil, fmt.Errorf("versions client is required")
	}
	input, err := ValidateListVersionsInput(input)
	if err != nil {
		return nil, err
	}
	return client.GetAppStoreVersions(ctx, input.AppID, listVersionsOptions(input)...)
}

// ViewVersion reads one version only after the response proves that the exact
// requested version belongs to the exact selected app.
func ViewVersion(ctx context.Context, client VersionsClient, input ViewVersionInput) (*asc.AppStoreVersionResponse, error) {
	if client == nil || isNilVersionsClient(client) {
		return nil, fmt.Errorf("versions client is required")
	}
	input, err := ValidateViewVersionInput(input)
	if err != nil {
		return nil, err
	}

	response, err := client.GetAppStoreVersion(ctx, input.VersionID, asc.WithAppStoreVersionInclude([]string{"app"}))
	if err != nil {
		return nil, err
	}
	if response == nil || response.Data.Type != asc.ResourceTypeAppStoreVersions {
		return nil, fmt.Errorf("version lookup returned an invalid version")
	}
	versionID, err := asc.ValidateStableIdentifier(response.Data.ID)
	if err != nil || versionID != input.VersionID {
		return nil, fmt.Errorf("version lookup returned an unexpected version")
	}
	appID, err := asc.AppStoreVersionAppID(response)
	if err != nil || appID != input.AppID {
		return nil, fmt.Errorf("version does not belong to the selected app")
	}
	return response, nil
}

func isNilVersionsClient(client any) bool {
	value := reflect.ValueOf(client)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// ValidateVersionAppID returns the canonical app ID accepted before
// authorization or credential resolution.
func ValidateVersionAppID(value string) (string, error) {
	return normalizeVersionID("app_id", value)
}

// ValidateVersionID returns the canonical direct App Store version ID
// accepted before authorization or credential resolution.
func ValidateVersionID(value string) (string, error) {
	return normalizeVersionID("version_id", value)
}

func normalizeVersionID(field, value string) (string, error) {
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

// ValidateListVersionsInput validates the bounded operation input without
// requiring a provider client. MCP validates it before credential resolution.
func ValidateListVersionsInput(input ListVersionsInput) (ListVersionsInput, error) {
	var err error
	input.AppID, err = ValidateVersionAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.Platforms, err = normalizeVersionValues("platforms", input.Platforms, versionPlatformValues)
	if err != nil {
		return input, err
	}
	input.VersionStrings, err = normalizeVersionValues("version_strings", input.VersionStrings, nil)
	if err != nil {
		return input, err
	}
	input.States, err = normalizeVersionValues("states", input.States, versionStateValues)
	if err != nil {
		return input, err
	}
	if err := validateVersionStateCombination(input.States); err != nil {
		return input, err
	}
	if input.Limit != 0 && (input.Limit < 1 || input.Limit > 200) {
		return input, fmt.Errorf("limit must be between 1 and 200")
	}

	input.NextURL = strings.TrimSpace(input.NextURL)
	if input.NextURL == "" {
		return input, nil
	}
	if err := ValidateVersionsNextURL(input.NextURL, input.AppID); err != nil {
		return input, err
	}
	for _, conflict := range []struct {
		field string
		set   bool
	}{
		{"platforms", len(input.Platforms) > 0},
		{"version_strings", len(input.VersionStrings) > 0},
		{"states", len(input.States) > 0},
		{"limit", input.Limit != 0},
	} {
		if conflict.set {
			return input, fmt.Errorf("next_url cannot be combined with %s", conflict.field)
		}
	}
	return input, nil
}

// ValidateViewVersionInput validates the exact app and version IDs before a
// credential is resolved.
func ValidateViewVersionInput(input ViewVersionInput) (ViewVersionInput, error) {
	var err error
	input.AppID, err = ValidateVersionAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.VersionID, err = ValidateVersionID(input.VersionID)
	if err != nil {
		return input, err
	}
	return input, nil
}

// IsSafeVersionText reports whether a version filter or projected provider
// string is bounded and free of control and bidirectional-format characters.
func IsSafeVersionText(value string) bool {
	if len(value) > maxOperationVersionTextLength || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) || isVersionBidiControl(character) {
			return false
		}
	}
	return true
}

func isVersionBidiControl(character rune) bool {
	return character == '\u061c' || character == '\u200e' || character == '\u200f' ||
		(character >= '\u202a' && character <= '\u202e') ||
		(character >= '\u2066' && character <= '\u2069')
}

func normalizeVersionValues(field string, values, allowed []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) > maxOperationVersionFilterValues {
		return nil, fmt.Errorf("too many %s", field)
	}
	normalized := make([]string, len(values))
	seen := make(map[string]struct{}, len(values))
	for index, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || strings.Contains(value, ",") || !IsSafeVersionText(value) {
			return nil, fmt.Errorf("%s is invalid", field)
		}
		if len(allowed) > 0 && !slices.Contains(allowed, value) {
			return nil, fmt.Errorf("%s is invalid", field)
		}
		if _, duplicate := seen[value]; duplicate {
			return nil, fmt.Errorf("%s must not contain duplicate values", field)
		}
		seen[value] = struct{}{}
		normalized[index] = value
	}
	return normalized, nil
}

func validateVersionStateCombination(values []string) error {
	hasAppVersionOnly := false
	hasAppStoreOnly := false
	for _, value := range values {
		switch value {
		case "PROCESSING_FOR_DISTRIBUTION", "READY_FOR_DISTRIBUTION":
			hasAppVersionOnly = true
		case "DEVELOPER_REMOVED_FROM_SALE", "PENDING_CONTRACT", "PREORDER_READY_FOR_SALE", "PROCESSING_FOR_APP_STORE", "READY_FOR_SALE", "REMOVED_FROM_SALE", "NOT_APPLICABLE":
			hasAppStoreOnly = true
		}
	}
	if hasAppVersionOnly && hasAppStoreOnly {
		return fmt.Errorf("states cannot mix appVersionState-only and appStoreState-only values")
	}
	return nil
}

// ValidateVersionsNextURL validates the opaque provider continuation before it
// is stored in an authenticated MCP cursor. It permits only the selected app's
// exact collection path and the query shape produced by this operation.
func ValidateVersionsNextURL(nextURL, appID string) error {
	appID, err := ValidateVersionAppID(appID)
	if err != nil {
		return err
	}
	nextURL = strings.TrimSpace(nextURL)
	if nextURL == "" || len(nextURL) > maxOperationVersionNextURLSize || strings.Contains(nextURL, "#") {
		return fmt.Errorf("next_url is invalid")
	}
	parsed, err := url.ParseRequestURI(nextURL)
	if err != nil {
		return fmt.Errorf("next_url is invalid: %w", err)
	}
	if parsed.Fragment != "" || parsed.User != nil || parsed.Opaque != "" || parsed.RawPath != "" {
		return fmt.Errorf("next_url must identify the version collection")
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
	if parsed.Path != "/v1/apps/"+appID+"/appStoreVersions" {
		return fmt.Errorf("next_url must identify versions for the selected app")
	}
	return validateVersionsNextQuery(parsed.RawQuery)
}

func validateVersionsNextQuery(rawQuery string) error {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return fmt.Errorf("next_url query is invalid: %w", err)
	}
	allowed := map[string]struct{}{
		"cursor":                  {},
		"limit":                   {},
		"filter[platform]":        {},
		"filter[versionString]":   {},
		"filter[appStoreState]":   {},
		"filter[appVersionState]": {},
	}
	for key, entries := range values {
		if _, ok := allowed[key]; !ok || len(entries) != 1 {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	cursor, ok := singleVersionQueryValue(values, "cursor")
	if !ok || strings.TrimSpace(cursor) == "" || len(cursor) > maxOperationVersionNextURLSize || !IsSafeVersionText(cursor) {
		return fmt.Errorf("next_url query is invalid")
	}
	if limit, ok := values["limit"]; ok {
		value, err := strconv.Atoi(limit[0])
		if err != nil || value < 1 || value > 200 {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	if platforms, ok := values["filter[platform]"]; ok {
		if _, err := normalizeVersionCSV("platforms", platforms[0], versionPlatformValues); err != nil {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	if versions, ok := values["filter[versionString]"]; ok {
		if _, err := normalizeVersionCSV("version_strings", versions[0], nil); err != nil {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	appStoreStates, hasAppStoreStates := values["filter[appStoreState]"]
	appVersionStates, hasAppVersionStates := values["filter[appVersionState]"]
	if hasAppStoreStates && hasAppVersionStates {
		return fmt.Errorf("next_url query is invalid")
	}
	if hasAppStoreStates {
		states, err := normalizeVersionCSV("states", appStoreStates[0], versionStateValues)
		if err != nil || hasVersionStateOnly(states) {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	if hasAppVersionStates {
		states, err := normalizeVersionCSV("states", appVersionStates[0], versionStateValues)
		if err != nil || !allVersionStateFilterValues(states) {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	return nil
}

func singleVersionQueryValue(values url.Values, key string) (string, bool) {
	entries, ok := values[key]
	if !ok || len(entries) != 1 {
		return "", false
	}
	return entries[0], true
}

func normalizeVersionCSV(field, value string, allowed []string) ([]string, error) {
	values := strings.Split(value, ",")
	return normalizeVersionValues(field, values, allowed)
}

func hasVersionStateOnly(values []string) bool {
	for _, value := range values {
		if value == "PROCESSING_FOR_DISTRIBUTION" || value == "READY_FOR_DISTRIBUTION" {
			return true
		}
	}
	return false
}

func allVersionStateFilterValues(values []string) bool {
	for _, value := range values {
		switch value {
		case "ACCEPTED", "DEVELOPER_REJECTED", "IN_REVIEW", "INVALID_BINARY", "METADATA_REJECTED", "PENDING_APPLE_RELEASE", "PENDING_DEVELOPER_RELEASE", "PREPARE_FOR_SUBMISSION", "PROCESSING_FOR_DISTRIBUTION", "READY_FOR_DISTRIBUTION", "READY_FOR_REVIEW", "REJECTED", "REPLACED_WITH_NEW_VERSION", "WAITING_FOR_EXPORT_COMPLIANCE", "WAITING_FOR_REVIEW":
		default:
			return false
		}
	}
	return true
}

func listVersionsOptions(input ListVersionsInput) []asc.AppStoreVersionsOption {
	options := []asc.AppStoreVersionsOption{
		asc.WithAppStoreVersionsLimit(input.Limit),
		asc.WithAppStoreVersionsNextURL(input.NextURL),
	}
	if input.NextURL != "" {
		return options
	}
	return append(
		options,
		asc.WithAppStoreVersionsPlatforms(input.Platforms),
		asc.WithAppStoreVersionsVersionStrings(input.VersionStrings),
		asc.WithAppStoreVersionsStates(input.States),
	)
}
