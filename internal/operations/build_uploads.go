package operations

import (
	"context"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

const maxBuildUploadOwnershipLinks = 200

var buildUploadPlatformValues = []string{
	string(asc.PlatformIOS),
	string(asc.PlatformMacOS),
	string(asc.PlatformTVOS),
	string(asc.PlatformVisionOS),
}

var buildUploadStateValues = []string{
	"AWAITING_UPLOAD",
	"PROCESSING",
	"FAILED",
	"COMPLETE",
}

var buildUploadSortValues = []string{
	"cfBundleVersion",
	"-cfBundleVersion",
	"uploadedDate",
	"-uploadedDate",
}

// BuildUploadPlatformValues returns the accepted build upload platforms.
func BuildUploadPlatformValues() []string {
	return slices.Clone(buildUploadPlatformValues)
}

// BuildUploadStateValues returns the accepted build upload states.
func BuildUploadStateValues() []string {
	return slices.Clone(buildUploadStateValues)
}

// BuildUploadSortValues returns the accepted build upload sort expressions.
func BuildUploadSortValues() []string {
	return slices.Clone(buildUploadSortValues)
}

// BuildUploadsListClient is the request-scoped ASC client surface used by the
// app-bound build upload list.
type BuildUploadsListClient interface {
	GetBuildUploads(context.Context, string, ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error)
}

// BuildUploadViewClient is the request-scoped ASC client surface used by the
// app-bound build upload lookup. The bounded app linkage is a required proof
// before the unscoped upload detail endpoint can run.
type BuildUploadViewClient interface {
	GetAppBuildUploadsRelationships(context.Context, string, ...asc.LinkagesOption) (*asc.LinkagesResponse, error)
	GetBuildUpload(context.Context, string) (*asc.BuildUploadResponse, error)
}

// BuildUploadsClient is the combined request-scoped ASC client surface used
// by the MCP transport. Each operation keeps its narrower boundary above.
type BuildUploadsClient interface {
	BuildUploadsListClient
	BuildUploadViewClient
}

// ListBuildUploadsInput is the typed input for builds.uploads.list.
type ListBuildUploadsInput struct {
	AppID                 string
	CFBundleShortVersions []string
	CFBundleVersions      []string
	Platforms             []string
	States                []string
	Sort                  string
	Limit                 int
	NextURL               string
}

// ViewBuildUploadInput is the typed input for builds.uploads.view. It accepts
// only an exact upload ID under an exact app ID.
type ViewBuildUploadInput struct {
	AppID    string
	UploadID string
}

// ListBuildUploads reads one bounded build upload page without reading CLI or
// process-global state. The provider path itself is bound to the selected app.
func ListBuildUploads(ctx context.Context, client BuildUploadsListClient, input ListBuildUploadsInput) (*asc.BuildUploadsResponse, error) {
	if client == nil || isNilBuildUploadsClient(client) {
		return nil, fmt.Errorf("build uploads client is required")
	}
	input, err := ValidateListBuildUploadsInput(input)
	if err != nil {
		return nil, err
	}
	return client.GetBuildUploads(ctx, input.AppID, listBuildUploadsOptions(input)...)
}

// ViewBuildUpload reads one build upload only after the selected app's bounded
// buildUploads relationship contains the exact upload ID.
func ViewBuildUpload(ctx context.Context, client BuildUploadViewClient, input ViewBuildUploadInput) (*asc.BuildUploadResponse, error) {
	if client == nil || isNilBuildUploadsClient(client) {
		return nil, fmt.Errorf("build uploads client is required")
	}
	input, err := ValidateViewBuildUploadInput(input)
	if err != nil {
		return nil, err
	}

	linkages, err := client.GetAppBuildUploadsRelationships(ctx, input.AppID, asc.WithLinkagesLimit(maxBuildUploadOwnershipLinks))
	if err != nil {
		return nil, err
	}
	if !hasBuildUploadOwnership(linkages, input.UploadID) {
		return nil, fmt.Errorf("build upload does not belong to the selected app")
	}

	response, err := client.GetBuildUpload(ctx, input.UploadID)
	if err != nil {
		return nil, err
	}
	if response == nil || response.Data.Type != asc.ResourceTypeBuildUploads {
		return nil, fmt.Errorf("build upload lookup returned an invalid upload")
	}
	uploadID, err := asc.ValidateStableIdentifier(response.Data.ID)
	if err != nil || uploadID != input.UploadID {
		return nil, fmt.Errorf("build upload lookup returned an unexpected upload")
	}
	return response, nil
}

func isNilBuildUploadsClient(client any) bool {
	value := reflect.ValueOf(client)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// ValidateBuildUploadAppID returns the canonical app resource identifier
// accepted before authorization or credential resolution.
func ValidateBuildUploadAppID(value string) (string, error) {
	return ValidateBuildAppID(value)
}

// ValidateBuildUploadID returns the canonical direct build upload identifier
// accepted before authorization or credential resolution.
func ValidateBuildUploadID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("upload_id is required")
	}
	value, err := asc.ValidateResourcePathSegment(value)
	if err != nil {
		return "", fmt.Errorf("upload_id: %w", err)
	}
	value, err = asc.ValidateStableIdentifier(value)
	if err != nil {
		return "", fmt.Errorf("upload_id must be a stable identifier")
	}
	return value, nil
}

// ValidateListBuildUploadsInput validates the bounded list before a provider
// client is resolved. A continuation URL is only an internal cursor payload
// and cannot be combined with fresh list options.
func ValidateListBuildUploadsInput(input ListBuildUploadsInput) (ListBuildUploadsInput, error) {
	var err error
	input.AppID, err = ValidateBuildUploadAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.CFBundleShortVersions, err = normalizeBuildUploadValues("cf_bundle_short_versions", input.CFBundleShortVersions, nil)
	if err != nil {
		return input, err
	}
	input.CFBundleVersions, err = normalizeBuildUploadValues("cf_bundle_versions", input.CFBundleVersions, nil)
	if err != nil {
		return input, err
	}
	input.Platforms, err = normalizeBuildUploadValues("platforms", input.Platforms, buildUploadPlatformValues)
	if err != nil {
		return input, err
	}
	input.States, err = normalizeBuildUploadValues("states", input.States, buildUploadStateValues)
	if err != nil {
		return input, err
	}
	input.Sort = strings.TrimSpace(input.Sort)
	if input.Sort != "" && !slices.Contains(buildUploadSortValues, input.Sort) {
		return input, fmt.Errorf("sort must be one of: %s", strings.Join(buildUploadSortValues, ", "))
	}
	if input.Limit != 0 && (input.Limit < 1 || input.Limit > maxBuildUploadOwnershipLinks) {
		return input, fmt.Errorf("limit must be between 1 and %d", maxBuildUploadOwnershipLinks)
	}

	input.NextURL = strings.TrimSpace(input.NextURL)
	if input.NextURL == "" {
		return input, nil
	}
	if err := ValidateBuildUploadsNextURL(input.NextURL, input.AppID); err != nil {
		return input, err
	}
	for _, conflict := range []struct {
		field string
		set   bool
	}{
		{"cf_bundle_short_versions", len(input.CFBundleShortVersions) > 0},
		{"cf_bundle_versions", len(input.CFBundleVersions) > 0},
		{"platforms", len(input.Platforms) > 0},
		{"states", len(input.States) > 0},
		{"sort", input.Sort != ""},
		{"limit", input.Limit != 0},
	} {
		if conflict.set {
			return input, fmt.Errorf("next_url cannot be combined with %s", conflict.field)
		}
	}
	return input, nil
}

// ValidateViewBuildUploadInput validates the exact app and upload IDs before a
// credential is resolved.
func ValidateViewBuildUploadInput(input ViewBuildUploadInput) (ViewBuildUploadInput, error) {
	var err error
	input.AppID, err = ValidateBuildUploadAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.UploadID, err = ValidateBuildUploadID(input.UploadID)
	if err != nil {
		return input, err
	}
	return input, nil
}

func normalizeBuildUploadValues(field string, values, allowed []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	if len(values) > maxOperationBuildFilterValues {
		return nil, fmt.Errorf("too many %s", field)
	}
	normalized := make([]string, len(values))
	seen := make(map[string]struct{}, len(values))
	for index, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || strings.Contains(value, ",") || !IsSafeBuildText(value) {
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

// ValidateBuildUploadsNextURL validates the opaque provider continuation
// before it is stored in an authenticated MCP cursor. It permits only the
// selected app's exact build upload collection and this operation's query
// shape.
func ValidateBuildUploadsNextURL(nextURL, appID string) error {
	appID, err := ValidateBuildUploadAppID(appID)
	if err != nil {
		return err
	}
	nextURL = strings.TrimSpace(nextURL)
	if nextURL == "" || len(nextURL) > maxOperationBuildNextURLSize || strings.Contains(nextURL, "#") {
		return fmt.Errorf("next_url is invalid")
	}
	parsed, err := url.ParseRequestURI(nextURL)
	if err != nil {
		return fmt.Errorf("next_url is invalid: %w", err)
	}
	if parsed.Fragment != "" || parsed.User != nil || parsed.Opaque != "" || parsed.RawPath != "" {
		return fmt.Errorf("next_url must identify the build upload collection")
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
	if parsed.Path != "/v1/apps/"+appID+"/buildUploads" {
		return fmt.Errorf("next_url must identify build uploads for the selected app")
	}
	return validateBuildUploadsNextQuery(parsed.RawQuery)
}

func validateBuildUploadsNextQuery(rawQuery string) error {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return fmt.Errorf("next_url query is invalid: %w", err)
	}
	allowed := map[string]struct{}{
		"cursor":                             {},
		"limit":                              {},
		"filter[cfBundleShortVersionString]": {},
		"filter[cfBundleVersion]":            {},
		"filter[platform]":                   {},
		"filter[state]":                      {},
		"sort":                               {},
	}
	for key, entries := range values {
		if _, ok := allowed[key]; !ok || len(entries) != 1 {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	cursor, ok := singleBuildUploadQueryValue(values, "cursor")
	if !ok || strings.TrimSpace(cursor) == "" || len(cursor) > maxOperationBuildNextURLSize || !IsSafeBuildText(cursor) {
		return fmt.Errorf("next_url query is invalid")
	}
	if limit, ok := values["limit"]; ok {
		value, err := strconv.Atoi(limit[0])
		if err != nil || value < 1 || value > maxBuildUploadOwnershipLinks {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	for _, filter := range []struct {
		query   string
		field   string
		allowed []string
	}{
		{"filter[cfBundleShortVersionString]", "cf_bundle_short_versions", nil},
		{"filter[cfBundleVersion]", "cf_bundle_versions", nil},
		{"filter[platform]", "platforms", buildUploadPlatformValues},
		{"filter[state]", "states", buildUploadStateValues},
	} {
		if value, ok := values[filter.query]; ok {
			if _, err := normalizeBuildUploadValues(filter.field, strings.Split(value[0], ","), filter.allowed); err != nil {
				return fmt.Errorf("next_url query is invalid")
			}
		}
	}
	if sort, ok := values["sort"]; ok && !slices.Contains(buildUploadSortValues, sort[0]) {
		return fmt.Errorf("next_url query is invalid")
	}
	return nil
}

func singleBuildUploadQueryValue(values url.Values, key string) (string, bool) {
	entries, ok := values[key]
	if !ok || len(entries) != 1 {
		return "", false
	}
	return entries[0], true
}

func listBuildUploadsOptions(input ListBuildUploadsInput) []asc.BuildUploadsOption {
	options := []asc.BuildUploadsOption{
		asc.WithBuildUploadsLimit(input.Limit),
		asc.WithBuildUploadsNextURL(input.NextURL),
	}
	if input.NextURL != "" {
		return options
	}
	return append(options,
		asc.WithBuildUploadsCFBundleShortVersionStrings(input.CFBundleShortVersions),
		asc.WithBuildUploadsCFBundleVersions(input.CFBundleVersions),
		asc.WithBuildUploadsPlatforms(input.Platforms),
		asc.WithBuildUploadsStates(input.States),
		asc.WithBuildUploadsSort(input.Sort),
	)
}

func hasBuildUploadOwnership(linkages *asc.LinkagesResponse, uploadID string) bool {
	if linkages == nil || len(linkages.Data) > maxBuildUploadOwnershipLinks {
		return false
	}
	found := false
	for _, linkage := range linkages.Data {
		if linkage.Type != asc.ResourceTypeBuildUploads {
			return false
		}
		resolvedID, err := asc.ValidateStableIdentifier(linkage.ID)
		if err != nil {
			return false
		}
		if resolvedID == uploadID {
			found = true
		}
	}
	return found
}
