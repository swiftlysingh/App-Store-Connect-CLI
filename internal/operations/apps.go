package operations

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

var appSortValues = []string{"name", "-name", "bundleId", "-bundleId", "sku", "-sku"}

var appVersionStateValues = []string{
	"ACCEPTED",
	"DEVELOPER_REJECTED",
	"IN_REVIEW",
	"INVALID_BINARY",
	"METADATA_REJECTED",
	"PENDING_APPLE_RELEASE",
	"PENDING_DEVELOPER_RELEASE",
	"PREPARE_FOR_SUBMISSION",
	"PROCESSING_FOR_DISTRIBUTION",
	"READY_FOR_DISTRIBUTION",
	"READY_FOR_REVIEW",
	"REJECTED",
	"REPLACED_WITH_NEW_VERSION",
	"WAITING_FOR_EXPORT_COMPLIANCE",
	"WAITING_FOR_REVIEW",
}

var reviewSubmissionStateValues = []string{
	"READY_FOR_REVIEW",
	"WAITING_FOR_REVIEW",
	"IN_REVIEW",
	"UNRESOLVED_ISSUES",
	"CANCELING",
	"COMPLETING",
	"COMPLETE",
}

var (
	appInfoFieldValues              = []string{"kidsAgeBand"}
	appInAppPurchaseFieldValues     = []string{"versions"}
	appSubscriptionGroupFieldValues = []string{"versions"}
)

// AppVersionStateValues returns the accepted apps.list version-state values.
func AppVersionStateValues() []string {
	return slices.Clone(appVersionStateValues)
}

// ReviewSubmissionStateValues returns the accepted apps.list review states.
func ReviewSubmissionStateValues() []string {
	return slices.Clone(reviewSubmissionStateValues)
}

// AppInfoFieldValues returns the accepted sparse fields for included app infos.
func AppInfoFieldValues() []string {
	return slices.Clone(appInfoFieldValues)
}

// AppInAppPurchaseFieldValues returns the accepted sparse fields for included in-app purchases.
func AppInAppPurchaseFieldValues() []string {
	return slices.Clone(appInAppPurchaseFieldValues)
}

// AppSubscriptionGroupFieldValues returns the accepted sparse fields for included subscription groups.
func AppSubscriptionGroupFieldValues() []string {
	return slices.Clone(appSubscriptionGroupFieldValues)
}

// AppsClient is the request-scoped ASC client surface used by app operations.
type AppsClient interface {
	GetApps(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error)
	GetAppWithOptions(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error)
}

// ListAppsInput is the typed input for apps.list.
type ListAppsInput struct {
	IDs                     []string
	BundleIDs               []string
	Names                   []string
	SKUs                    []string
	VersionStates           []string
	ReviewSubmissionStates  []string
	Sort                    string
	Limit                   int
	NextURL                 string
	Paginate                bool
	AppInfoFields           []string
	InAppPurchaseFields     []string
	SubscriptionGroupFields []string
}

// ViewAppInput is the typed input for apps.view.
type ViewAppInput struct {
	ID                      string
	AppInfoFields           []string
	InAppPurchaseFields     []string
	SubscriptionGroupFields []string
}

// ListApps executes the apps.list operation without reading CLI or process-global state.
func ListApps(ctx context.Context, client AppsClient, input ListAppsInput) (*asc.AppsResponse, error) {
	if client == nil {
		return nil, fmt.Errorf("apps client is required")
	}
	input, err := validateListAppsInput(input)
	if err != nil {
		return nil, err
	}

	opts := listAppsOptions(input)
	if !input.Paginate {
		result, err := client.GetApps(ctx, opts...)
		if err != nil {
			return nil, err
		}
		return result, nil
	}

	firstPage, err := client.GetApps(ctx, append(opts, asc.WithAppsLimit(200))...)
	if err != nil {
		return nil, err
	}
	aggregated, err := asc.PaginateAll(ctx, firstPage, func(ctx context.Context, nextURL string) (asc.PaginatedResponse, error) {
		if err := validateAppsNextURL(nextURL); err != nil {
			return nil, err
		}
		return client.GetApps(ctx, asc.WithAppsNextURL(nextURL))
	})
	if err != nil {
		return nil, err
	}
	result, ok := aggregated.(*asc.AppsResponse)
	if !ok {
		return nil, fmt.Errorf("apps.list: unexpected pagination result %T", aggregated)
	}
	return result, nil
}

// ViewApp executes the apps.view operation without reading CLI or process-global state.
func ViewApp(ctx context.Context, client AppsClient, input ViewAppInput) (*asc.AppResponse, error) {
	if client == nil {
		return nil, fmt.Errorf("apps client is required")
	}
	input, err := validateViewAppInput(input)
	if err != nil {
		return nil, err
	}

	include := appIncludes(input.AppInfoFields, input.InAppPurchaseFields, input.SubscriptionGroupFields)
	result, err := client.GetAppWithOptions(
		ctx,
		input.ID,
		asc.WithAppAppInfoFields(input.AppInfoFields),
		asc.WithAppInAppPurchaseFields(input.InAppPurchaseFields),
		asc.WithAppSubscriptionGroupFields(input.SubscriptionGroupFields),
		asc.WithAppInclude(include),
	)
	if err != nil {
		return nil, err
	}
	return result, nil
}

func validateListAppsInput(input ListAppsInput) (ListAppsInput, error) {
	if input.Limit != 0 && (input.Limit < 1 || input.Limit > 200) {
		return input, fmt.Errorf("limit must be between 1 and 200")
	}
	input.Sort = strings.TrimSpace(input.Sort)
	if input.Sort != "" && !slices.Contains(appSortValues, input.Sort) {
		return input, fmt.Errorf("sort must be one of: %s", strings.Join(appSortValues, ", "))
	}

	var err error
	if input.IDs, err = normalizeStableIdentifiers(input.IDs); err != nil {
		return input, err
	}
	if input.BundleIDs, err = normalizeValues("bundle_ids", input.BundleIDs, nil); err != nil {
		return input, err
	}
	if input.Names, err = normalizeValues("names", input.Names, nil); err != nil {
		return input, err
	}
	if input.SKUs, err = normalizeValues("skus", input.SKUs, nil); err != nil {
		return input, err
	}
	if input.VersionStates, err = normalizeValues("version_states", input.VersionStates, appVersionStateValues); err != nil {
		return input, err
	}
	if input.ReviewSubmissionStates, err = normalizeValues("review_submission_states", input.ReviewSubmissionStates, reviewSubmissionStateValues); err != nil {
		return input, err
	}
	if input.AppInfoFields, err = normalizeValues("app_info_fields", input.AppInfoFields, appInfoFieldValues); err != nil {
		return input, err
	}
	if input.InAppPurchaseFields, err = normalizeValues("in_app_purchase_fields", input.InAppPurchaseFields, appInAppPurchaseFieldValues); err != nil {
		return input, err
	}
	if input.SubscriptionGroupFields, err = normalizeValues("subscription_group_fields", input.SubscriptionGroupFields, appSubscriptionGroupFieldValues); err != nil {
		return input, err
	}

	input.NextURL = strings.TrimSpace(input.NextURL)
	if input.NextURL != "" {
		if err := validateAppsNextURL(input.NextURL); err != nil {
			return input, err
		}
		for _, conflict := range []struct {
			field string
			set   bool
		}{
			{"ids", len(input.IDs) > 0},
			{"bundle_ids", len(input.BundleIDs) > 0},
			{"names", len(input.Names) > 0},
			{"skus", len(input.SKUs) > 0},
			{"version_states", len(input.VersionStates) > 0},
			{"review_submission_states", len(input.ReviewSubmissionStates) > 0},
			{"sort", input.Sort != ""},
			{"limit", input.Limit != 0},
			{"app_info_fields", len(input.AppInfoFields) > 0},
			{"in_app_purchase_fields", len(input.InAppPurchaseFields) > 0},
			{"subscription_group_fields", len(input.SubscriptionGroupFields) > 0},
		} {
			if conflict.set {
				return input, fmt.Errorf("next_url cannot be combined with %s", conflict.field)
			}
		}
	}
	return input, nil
}

func normalizeStableIdentifiers(values []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	normalized := make([]string, len(values))
	for index, value := range values {
		stable, err := asc.ValidateStableIdentifier(value)
		if err != nil {
			return nil, fmt.Errorf("ids must contain stable identifiers")
		}
		normalized[index] = stable
	}
	return normalized, nil
}

func validateViewAppInput(input ViewAppInput) (ViewAppInput, error) {
	input.ID = strings.TrimSpace(input.ID)
	if input.ID == "" {
		return input, fmt.Errorf("id is required")
	}
	var err error
	input.ID, err = asc.ValidateResourcePathSegment(input.ID)
	if err != nil {
		return input, fmt.Errorf("id: %w", err)
	}
	input.ID, err = asc.ValidateStableIdentifier(input.ID)
	if err != nil {
		return input, fmt.Errorf("id must be a stable identifier")
	}
	if input.AppInfoFields, err = normalizeValues("app_info_fields", input.AppInfoFields, appInfoFieldValues); err != nil {
		return input, err
	}
	if input.InAppPurchaseFields, err = normalizeValues("in_app_purchase_fields", input.InAppPurchaseFields, appInAppPurchaseFieldValues); err != nil {
		return input, err
	}
	if input.SubscriptionGroupFields, err = normalizeValues("subscription_group_fields", input.SubscriptionGroupFields, appSubscriptionGroupFieldValues); err != nil {
		return input, err
	}
	return input, nil
}

func validateAppsNextURL(nextURL string) error {
	parsed, err := url.ParseRequestURI(nextURL)
	if err != nil {
		return fmt.Errorf("next_url is invalid: %w", err)
	}
	if parsed.Fragment != "" || parsed.User != nil {
		return fmt.Errorf("next_url must identify the apps collection")
	}
	if parsed.IsAbs() {
		base, err := url.Parse(asc.BaseURL)
		if err != nil {
			return fmt.Errorf("invalid ASC base URL: %w", err)
		}
		if parsed.Scheme != base.Scheme || parsed.Host != base.Host {
			return fmt.Errorf("next_url must use %s", asc.BaseURL)
		}
	} else if !strings.HasPrefix(nextURL, "/") {
		return fmt.Errorf("next_url must be an absolute ASC URL or an absolute path")
	}
	if parsed.Path != "/v1/apps" {
		return fmt.Errorf("next_url must identify /v1/apps")
	}
	return nil
}

// ValidateAppsNextURL validates an apps collection pagination URL before it is
// retained for a later request.
func ValidateAppsNextURL(nextURL string) error {
	return validateAppsNextURL(nextURL)
}

func listAppsOptions(input ListAppsInput) []asc.AppsOption {
	opts := []asc.AppsOption{
		asc.WithAppsIDs(input.IDs),
		asc.WithAppsBundleIDs(input.BundleIDs),
		asc.WithAppsNames(input.Names),
		asc.WithAppsSKUs(input.SKUs),
		asc.WithAppsVersionStates(input.VersionStates),
		asc.WithAppsReviewSubmissionStates(input.ReviewSubmissionStates),
		asc.WithAppsLimit(input.Limit),
		asc.WithAppsNextURL(input.NextURL),
		asc.WithAppsAppInfoFields(input.AppInfoFields),
		asc.WithAppsInAppPurchaseFields(input.InAppPurchaseFields),
		asc.WithAppsSubscriptionGroupFields(input.SubscriptionGroupFields),
		asc.WithAppsInclude(appIncludes(input.AppInfoFields, input.InAppPurchaseFields, input.SubscriptionGroupFields)),
	}
	if input.Sort != "" {
		opts = append(opts, asc.WithAppsSort(input.Sort))
	}
	return opts
}

func appIncludes(appInfoFields, inAppPurchaseFields, subscriptionGroupFields []string) []string {
	include := make([]string, 0, 3)
	if len(appInfoFields) > 0 {
		include = append(include, "appInfos")
	}
	if len(inAppPurchaseFields) > 0 {
		include = append(include, "inAppPurchases")
	}
	if len(subscriptionGroupFields) > 0 {
		include = append(include, "subscriptionGroups")
	}
	return include
}

func normalizeValues(field string, values, allowed []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	normalized := make([]string, len(values))
	for index, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil, fmt.Errorf("%s must not contain empty values", field)
		}
		if len(allowed) > 0 && !slices.Contains(allowed, value) {
			return nil, fmt.Errorf("%s must be one of: %s", field, strings.Join(allowed, ", "))
		}
		normalized[index] = value
	}
	return normalized, nil
}
