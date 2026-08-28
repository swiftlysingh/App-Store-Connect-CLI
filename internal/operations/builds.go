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
	maxOperationBuildFilterValues = 50
	maxOperationBuildTextLength   = 255
	maxOperationBuildNextURLSize  = 4096
)

var buildProcessingStateValues = []string{
	asc.BuildProcessingStateProcessing,
	asc.BuildProcessingStateFailed,
	asc.BuildProcessingStateInvalid,
	asc.BuildProcessingStateValid,
}

var buildSortValues = []string{
	"version",
	"-version",
	"uploadedDate",
	"-uploadedDate",
	"preReleaseVersion",
	"-preReleaseVersion",
}

// BuildProcessingStateValues returns the accepted builds.list processing states.
func BuildProcessingStateValues() []string {
	return slices.Clone(buildProcessingStateValues)
}

// BuildSortValues returns the accepted builds.list sort values.
func BuildSortValues() []string {
	return slices.Clone(buildSortValues)
}

// BuildsClient is the request-scoped ASC client surface used by build operations.
type BuildsClient interface {
	GetBuilds(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error)
}

// BuildInfoClient is the request-scoped ASC client surface used by the
// app-bound direct build lookup. The app lookup proves a build belongs to the
// selected app before its details are returned.
type BuildInfoClient interface {
	GetBuild(context.Context, string) (*asc.BuildResponse, error)
	GetBuildApp(context.Context, string) (*asc.AppResponse, error)
}

// BuildBetaDetailClient is the request-scoped ASC client surface used by the
// app-bound build beta detail lookup.
type BuildBetaDetailClient interface {
	GetBuildApp(context.Context, string) (*asc.AppResponse, error)
	GetBuildBuildBetaDetail(context.Context, string) (*asc.BuildBetaDetailResponse, error)
}

// ListBuildsInput is the typed input for builds.list.
type ListBuildsInput struct {
	AppID            string
	BuildNumber      string
	ProcessingStates []string
	Sort             string
	ExcludeExpired   bool
	Limit            int
	NextURL          string
}

// BuildInfoInput is the deliberately narrow input for builds.info. The CLI's
// other selector modes remain unexposed until they have their own bounded
// hosted designs.
type BuildInfoInput struct {
	AppID   string
	BuildID string
}

// BuildBetaDetailInput is the deliberately narrow input for
// builds.build-beta-detail.view. The hosted operation accepts only an exact
// build ID under an exact app ID.
type BuildBetaDetailInput struct {
	AppID   string
	BuildID string
}

// ListBuilds executes the builds.list operation without reading CLI or
// process-global state.
func ListBuilds(ctx context.Context, client BuildsClient, input ListBuildsInput) (*asc.BuildsResponse, error) {
	if client == nil || isNilBuildClient(client) {
		return nil, fmt.Errorf("builds client is required")
	}
	input, err := validateListBuildsInput(input)
	if err != nil {
		return nil, err
	}
	return client.GetBuilds(ctx, input.AppID, listBuildsOptions(input)...)
}

// GetBuildInfo reads one build only after ASC confirms that its related app is
// the exact app selected by the caller.
func GetBuildInfo(ctx context.Context, client BuildInfoClient, input BuildInfoInput) (*asc.BuildResponse, error) {
	if client == nil || isNilBuildClient(client) {
		return nil, fmt.Errorf("build info client is required")
	}
	input, err := validateBuildInfoInput(input)
	if err != nil {
		return nil, err
	}

	app, err := client.GetBuildApp(ctx, input.BuildID)
	if err != nil {
		return nil, err
	}
	if app == nil || app.Data.Type != asc.ResourceTypeApps {
		return nil, fmt.Errorf("build app lookup returned an invalid app")
	}
	resolvedAppID, err := asc.ValidateStableIdentifier(app.Data.ID)
	if err != nil || resolvedAppID != input.AppID {
		return nil, fmt.Errorf("build does not belong to the selected app")
	}

	build, err := client.GetBuild(ctx, input.BuildID)
	if err != nil {
		return nil, err
	}
	if build == nil || build.Data.Type != asc.ResourceTypeBuilds {
		return nil, fmt.Errorf("build lookup returned an invalid build")
	}
	resolvedBuildID, err := asc.ValidateStableIdentifier(build.Data.ID)
	if err != nil || resolvedBuildID != input.BuildID {
		return nil, fmt.Errorf("build lookup returned an unexpected build")
	}
	return build, nil
}

// GetBuildBetaDetail reads one build beta detail only after ASC confirms that
// the selected build belongs to the exact app selected by the caller.
func GetBuildBetaDetail(ctx context.Context, client BuildBetaDetailClient, input BuildBetaDetailInput) (*asc.BuildBetaDetailResponse, error) {
	if client == nil || isNilBuildClient(client) {
		return nil, fmt.Errorf("build beta detail client is required")
	}
	input, err := validateBuildBetaDetailInput(input)
	if err != nil {
		return nil, err
	}

	app, err := client.GetBuildApp(ctx, input.BuildID)
	if err != nil {
		return nil, err
	}
	if app == nil || app.Data.Type != asc.ResourceTypeApps {
		return nil, fmt.Errorf("build app lookup returned an invalid app")
	}
	resolvedAppID, err := asc.ValidateStableIdentifier(app.Data.ID)
	if err != nil || resolvedAppID != input.AppID {
		return nil, fmt.Errorf("build does not belong to the selected app")
	}

	detail, err := client.GetBuildBuildBetaDetail(ctx, input.BuildID)
	if err != nil {
		return nil, err
	}
	if detail == nil || detail.Data.Type != asc.ResourceTypeBuildBetaDetails {
		return nil, fmt.Errorf("build beta detail lookup returned an invalid detail")
	}
	if _, err := asc.ValidateStableIdentifier(detail.Data.ID); err != nil {
		return nil, fmt.Errorf("build beta detail lookup returned an invalid detail")
	}
	return detail, nil
}

func isNilBuildClient(client any) bool {
	value := reflect.ValueOf(client)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func validateListBuildsInput(input ListBuildsInput) (ListBuildsInput, error) {
	var err error
	input.AppID, err = normalizeBuildAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.BuildNumber, err = normalizeBuildText("build_number", input.BuildNumber)
	if err != nil {
		return input, err
	}
	input.ProcessingStates, err = normalizeBuildProcessingStates(input.ProcessingStates)
	if err != nil {
		return input, err
	}
	input.Sort = strings.TrimSpace(input.Sort)
	if input.Sort != "" && !slices.Contains(buildSortValues, input.Sort) {
		return input, fmt.Errorf("sort must be one of: %s", strings.Join(buildSortValues, ", "))
	}
	if input.Limit != 0 && (input.Limit < 1 || input.Limit > 200) {
		return input, fmt.Errorf("limit must be between 1 and 200")
	}

	input.NextURL = strings.TrimSpace(input.NextURL)
	if input.NextURL == "" {
		return input, nil
	}
	if err := ValidateBuildsNextURL(input.NextURL, input.AppID); err != nil {
		return input, err
	}
	for _, conflict := range []struct {
		field string
		set   bool
	}{
		{"build_number", input.BuildNumber != ""},
		{"processing_states", len(input.ProcessingStates) > 0},
		{"sort", input.Sort != ""},
		{"exclude_expired", input.ExcludeExpired},
		{"limit", input.Limit != 0},
	} {
		if conflict.set {
			return input, fmt.Errorf("next_url cannot be combined with %s", conflict.field)
		}
	}
	return input, nil
}

func validateBuildInfoInput(input BuildInfoInput) (BuildInfoInput, error) {
	var err error
	input.AppID, err = normalizeBuildAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.BuildID, err = normalizeBuildID(input.BuildID)
	if err != nil {
		return input, err
	}
	return input, nil
}

func validateBuildBetaDetailInput(input BuildBetaDetailInput) (BuildBetaDetailInput, error) {
	var err error
	input.AppID, err = normalizeBuildAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.BuildID, err = normalizeBuildID(input.BuildID)
	if err != nil {
		return input, err
	}
	return input, nil
}

func normalizeBuildAppID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("app_id is required")
	}
	value, err := asc.ValidateResourcePathSegment(value)
	if err != nil {
		return "", fmt.Errorf("app_id: %w", err)
	}
	value, err = asc.ValidateStableIdentifier(value)
	if err != nil {
		return "", fmt.Errorf("app_id must be a stable identifier")
	}
	return value, nil
}

// ValidateBuildAppID returns the canonical app resource identifier accepted by
// builds.list before authorization or credential resolution.
func ValidateBuildAppID(value string) (string, error) {
	return normalizeBuildAppID(value)
}

func normalizeBuildID(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("build_id is required")
	}
	value, err := asc.ValidateResourcePathSegment(value)
	if err != nil {
		return "", fmt.Errorf("build_id: %w", err)
	}
	value, err = asc.ValidateStableIdentifier(value)
	if err != nil {
		return "", fmt.Errorf("build_id must be a stable identifier")
	}
	return value, nil
}

// ValidateBuildID returns the canonical direct build identifier accepted by
// builds.info before authorization or credential resolution.
func ValidateBuildID(value string) (string, error) {
	return normalizeBuildID(value)
}

// IsSafeBuildText reports whether a build filter or projected provider string
// is bounded and free of control and bidirectional-format characters.
func IsSafeBuildText(value string) bool {
	if len(value) > maxOperationBuildTextLength || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) || isBidiControl(character) {
			return false
		}
	}
	return true
}

func isBidiControl(character rune) bool {
	return character == '\u061c' || character == '\u200e' || character == '\u200f' ||
		(character >= '\u202a' && character <= '\u202e') ||
		(character >= '\u2066' && character <= '\u2069')
}

func normalizeBuildText(field, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if !IsSafeBuildText(value) {
		return "", fmt.Errorf("%s is invalid", field)
	}
	return value, nil
}

func normalizeBuildProcessingStates(values []string) ([]string, error) {
	if len(values) > maxOperationBuildFilterValues {
		return nil, fmt.Errorf("too many processing_states")
	}
	normalized, err := normalizeValues("processing_states", values, buildProcessingStateValues)
	if err != nil {
		return nil, err
	}
	for _, value := range normalized {
		if len(value) > maxOperationBuildTextLength {
			return nil, fmt.Errorf("processing_states is invalid")
		}
	}
	return normalized, nil
}

// ValidateBuildsNextURL validates a builds pagination URL before it is
// retained for a later request. It only permits the exact app collection or
// the top-level collection scoped to the same app.
func ValidateBuildsNextURL(nextURL, appID string) error {
	appID, err := normalizeBuildAppID(appID)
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
		return fmt.Errorf("next_url must identify the builds collection")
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

	appPath := "/v1/apps/" + appID + "/builds"
	switch parsed.Path {
	case appPath:
		return validateBuildsNextQuery(parsed.RawQuery, appID, false)
	case "/v1/builds":
		return validateBuildsNextQuery(parsed.RawQuery, appID, true)
	default:
		return fmt.Errorf("next_url must identify builds for the selected app")
	}
}

func validateBuildsNextQuery(rawQuery, appID string, topLevel bool) error {
	values, err := url.ParseQuery(rawQuery)
	if err != nil {
		return fmt.Errorf("next_url query is invalid: %w", err)
	}
	allowed := map[string]struct{}{
		"cursor": {},
		"limit":  {},
	}
	if topLevel {
		for _, key := range []string{"filter[app]", "filter[version]", "filter[processingState]", "filter[expired]", "sort"} {
			allowed[key] = struct{}{}
		}
	}
	for key, entries := range values {
		if _, ok := allowed[key]; !ok || len(entries) != 1 {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	cursor, ok := singleBuildQueryValue(values, "cursor")
	if !ok || strings.TrimSpace(cursor) == "" || len(cursor) > maxOperationBuildNextURLSize {
		return fmt.Errorf("next_url query is invalid")
	}
	if limit, ok := values["limit"]; ok {
		value, err := strconv.Atoi(limit[0])
		if err != nil || value < 1 || value > 200 {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	if !topLevel {
		return nil
	}
	filterApp, ok := singleBuildQueryValue(values, "filter[app]")
	if !ok || filterApp != appID {
		return fmt.Errorf("next_url must remain scoped to the selected app")
	}
	if value, ok := values["filter[version]"]; ok {
		if normalized, err := normalizeBuildText("build_number", value[0]); err != nil || normalized != value[0] {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	if value, ok := values["filter[processingState]"]; ok {
		states := strings.Split(value[0], ",")
		if len(states) == 0 || len(states) > maxOperationBuildFilterValues {
			return fmt.Errorf("next_url query is invalid")
		}
		seen := make(map[string]struct{}, len(states))
		for _, state := range states {
			if !slices.Contains(buildProcessingStateValues, state) {
				return fmt.Errorf("next_url query is invalid")
			}
			if _, duplicate := seen[state]; duplicate {
				return fmt.Errorf("next_url query is invalid")
			}
			seen[state] = struct{}{}
		}
	}
	if value, ok := values["filter[expired]"]; ok && value[0] != "false" {
		return fmt.Errorf("next_url query is invalid")
	}
	if value, ok := values["sort"]; ok && !slices.Contains(buildSortValues, value[0]) {
		return fmt.Errorf("next_url query is invalid")
	}
	return nil
}

func singleBuildQueryValue(values url.Values, key string) (string, bool) {
	entries, ok := values[key]
	returnValue := ""
	if ok && len(entries) == 1 {
		returnValue = entries[0]
	}
	return returnValue, ok && len(entries) == 1
}

func listBuildsOptions(input ListBuildsInput) []asc.BuildsOption {
	options := []asc.BuildsOption{
		asc.WithBuildsLimit(input.Limit),
		asc.WithBuildsNextURL(input.NextURL),
	}
	if input.Sort != "" {
		options = append(options, asc.WithBuildsSort(input.Sort))
	}
	if input.BuildNumber != "" {
		options = append(options, asc.WithBuildsBuildNumber(input.BuildNumber))
	}
	if len(input.ProcessingStates) > 0 {
		options = append(options, asc.WithBuildsProcessingStates(input.ProcessingStates))
	}
	if input.ExcludeExpired {
		options = append(options, asc.WithBuildsExpired(false))
	}
	return options
}
