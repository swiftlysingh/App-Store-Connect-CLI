package apps

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/operations"
)

// appVersionStateFilterList mirrors the enum documented for
// filter[appStoreVersions.appVersionState] on GET /v1/apps. It is deliberately
// narrower than the states accepted by the App Store version endpoints.
func appVersionStateFilterList() []string {
	return operations.AppVersionStateValues()
}

// reviewSubmissionStateFilterList mirrors the enum documented for
// filter[reviewSubmissions.state] on GET /v1/apps.
func reviewSubmissionStateFilterList() []string {
	return operations.ReviewSubmissionStateValues()
}

func normalizeAppVersionStateFilters(values []string) ([]string, error) {
	return normalizeStateFilters(values, "--version-state", appVersionStateFilterList())
}

func normalizeReviewSubmissionStateFilters(values []string) ([]string, error) {
	return normalizeStateFilters(values, "--review-submission-state", reviewSubmissionStateFilterList())
}

func normalizeStateFilters(values []string, flagName string, allowed []string) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	for _, value := range values {
		if !slices.Contains(allowed, value) {
			return nil, fmt.Errorf("%s must be one of: %s", flagName, strings.Join(allowed, ", "))
		}
	}
	return values, nil
}
