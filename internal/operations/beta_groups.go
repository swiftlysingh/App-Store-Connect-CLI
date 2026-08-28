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

const maxOperationBetaGroupsNextURLSize = 4096

// BetaGroupsListClient is the request-scoped ASC client surface used by the
// app-rooted TestFlight beta group list.
type BetaGroupsListClient interface {
	GetBetaGroups(context.Context, string, ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error)
}

// BetaGroupViewClient is the request-scoped ASC client surface used by the
// app-bound beta group lookup. The app endpoint proves ownership before the
// unscoped detail endpoint runs.
type BetaGroupViewClient interface {
	GetBetaGroup(context.Context, string) (*asc.BetaGroupResponse, error)
	GetBetaGroupApp(context.Context, string) (*asc.AppResponse, error)
}

// BetaGroupsClient is the combined request-scoped ASC client surface used by
// the MCP transport. Each operation keeps its narrower boundary above.
type BetaGroupsClient interface {
	BetaGroupsListClient
	BetaGroupViewClient
}

// ListBetaGroupsInput is the typed input for testflight.groups.list. It
// exposes one app-rooted collection page only.
type ListBetaGroupsInput struct {
	AppID   string
	Limit   int
	NextURL string
}

// ViewBetaGroupInput is the typed input for testflight.groups.view. It
// accepts one exact beta group under one exact app.
type ViewBetaGroupInput struct {
	AppID   string
	GroupID string
}

// ListBetaGroups reads one app-rooted beta group page without reading CLI or
// process-global state.
func ListBetaGroups(ctx context.Context, client BetaGroupsListClient, input ListBetaGroupsInput) (*asc.BetaGroupsResponse, error) {
	if client == nil || isNilBetaGroupsClient(client) {
		return nil, fmt.Errorf("beta groups client is required")
	}
	input, err := ValidateListBetaGroupsInput(input)
	if err != nil {
		return nil, err
	}
	return client.GetBetaGroups(ctx, input.AppID,
		asc.WithBetaGroupsLimit(input.Limit),
		asc.WithBetaGroupsNextURL(input.NextURL),
	)
}

// ViewBetaGroup reads one beta group only after ASC confirms its related app
// is exactly the app selected by the caller.
func ViewBetaGroup(ctx context.Context, client BetaGroupViewClient, input ViewBetaGroupInput) (*asc.BetaGroupResponse, error) {
	if client == nil || isNilBetaGroupsClient(client) {
		return nil, fmt.Errorf("beta groups client is required")
	}
	input, err := ValidateViewBetaGroupInput(input)
	if err != nil {
		return nil, err
	}
	if err := requireBetaGroupApp(ctx, client, input.AppID, input.GroupID); err != nil {
		return nil, err
	}
	response, err := client.GetBetaGroup(ctx, input.GroupID)
	if err != nil {
		return nil, err
	}
	if response == nil || response.Data.Type != asc.ResourceTypeBetaGroups {
		return nil, fmt.Errorf("beta group lookup returned an invalid group")
	}
	groupID, err := asc.ValidateStableIdentifier(response.Data.ID)
	if err != nil || groupID != input.GroupID {
		return nil, fmt.Errorf("beta group lookup returned an unexpected group")
	}
	return response, nil
}

func isNilBetaGroupsClient(client any) bool {
	value := reflect.ValueOf(client)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

// ValidateBetaGroupAppID returns the canonical app resource identifier
// accepted before authorization or credential resolution.
func ValidateBetaGroupAppID(value string) (string, error) {
	return normalizeBetaGroupID("app_id", value)
}

// ValidateBetaGroupID returns the canonical beta group identifier accepted
// before authorization or credential resolution.
func ValidateBetaGroupID(value string) (string, error) {
	return normalizeBetaGroupID("group_id", value)
}

func normalizeBetaGroupID(field, value string) (string, error) {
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

// ValidateListBetaGroupsInput validates the bounded list before a provider
// client is resolved. A continuation URL is internal-only and cannot be
// combined with a fresh page size.
func ValidateListBetaGroupsInput(input ListBetaGroupsInput) (ListBetaGroupsInput, error) {
	var err error
	input.AppID, err = ValidateBetaGroupAppID(input.AppID)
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
	if err := ValidateBetaGroupsNextURL(input.NextURL, input.AppID); err != nil {
		return input, err
	}
	if input.Limit != 0 {
		return input, fmt.Errorf("next_url cannot be combined with limit")
	}
	return input, nil
}

// ValidateViewBetaGroupInput validates exact app and group IDs before a
// credential is resolved.
func ValidateViewBetaGroupInput(input ViewBetaGroupInput) (ViewBetaGroupInput, error) {
	var err error
	input.AppID, err = ValidateBetaGroupAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.GroupID, err = ValidateBetaGroupID(input.GroupID)
	if err != nil {
		return input, err
	}
	return input, nil
}

func requireBetaGroupApp(ctx context.Context, client interface {
	GetBetaGroupApp(context.Context, string) (*asc.AppResponse, error)
}, appID, groupID string) error {
	app, err := client.GetBetaGroupApp(ctx, groupID)
	if err != nil {
		return err
	}
	if app == nil || app.Data.Type != asc.ResourceTypeApps {
		return fmt.Errorf("beta group app lookup returned an invalid app")
	}
	resolvedAppID, err := asc.ValidateStableIdentifier(app.Data.ID)
	if err != nil || resolvedAppID != appID {
		return fmt.Errorf("beta group does not belong to the selected app")
	}
	return nil
}

// ValidateBetaGroupsNextURL validates the opaque provider continuation before
// it is stored in an authenticated MCP cursor. It permits only the selected
// app's exact beta group collection and its cursor and limit query fields.
func ValidateBetaGroupsNextURL(nextURL, appID string) error {
	appID, err := ValidateBetaGroupAppID(appID)
	if err != nil {
		return err
	}
	nextURL = strings.TrimSpace(nextURL)
	if nextURL == "" || len(nextURL) > maxOperationBetaGroupsNextURLSize || strings.Contains(nextURL, "#") {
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
	if parsed.Path != "/v1/apps/"+appID+"/betaGroups" {
		return fmt.Errorf("next_url must identify the selected collection")
	}
	values, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return fmt.Errorf("next_url query is invalid: %w", err)
	}
	for key, entries := range values {
		if (key != "cursor" && key != "limit") || len(entries) != 1 {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	cursor, ok := values["cursor"]
	if !ok || len(cursor) != 1 || strings.TrimSpace(cursor[0]) == "" || len(cursor[0]) > maxOperationBetaGroupsNextURLSize || !IsSafeVersionText(cursor[0]) {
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
