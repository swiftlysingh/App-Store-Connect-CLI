package operations

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

const maxOperationVersionLocalizationsNextURLSize = 4096

// VersionLocalizationsClient is the request-scoped ASC client surface used by
// the bounded App Store version localization list operation.
type VersionLocalizationsClient interface {
	VersionsClient
	GetAppStoreVersionLocalizations(context.Context, string, ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error)
}

// ListVersionLocalizationsInput is the typed input for localizations.list.
type ListVersionLocalizationsInput struct {
	AppID     string
	VersionID string
	Limit     int
	NextURL   string
}

// ListVersionLocalizations proves the selected version belongs to the selected
// app before reading one bounded page from that version's relationship path.
func ListVersionLocalizations(ctx context.Context, client VersionLocalizationsClient, input ListVersionLocalizationsInput) (*asc.AppStoreVersionLocalizationsResponse, error) {
	if client == nil || isNilVersionsClient(client) {
		return nil, fmt.Errorf("version localizations client is required")
	}
	input, err := ValidateListVersionLocalizationsInput(input)
	if err != nil {
		return nil, err
	}
	if _, err := ViewVersion(ctx, client, ViewVersionInput{AppID: input.AppID, VersionID: input.VersionID}); err != nil {
		return nil, err
	}
	return client.GetAppStoreVersionLocalizations(ctx, input.VersionID, listVersionLocalizationsOptions(input)...)
}

// ValidateListVersionLocalizationsInput validates the operation before
// authorization or credential resolution.
func ValidateListVersionLocalizationsInput(input ListVersionLocalizationsInput) (ListVersionLocalizationsInput, error) {
	var err error
	input.AppID, err = ValidateVersionAppID(input.AppID)
	if err != nil {
		return input, err
	}
	input.VersionID, err = ValidateVersionID(input.VersionID)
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
	if input.Limit != 0 {
		return input, fmt.Errorf("next_url cannot be combined with limit")
	}
	if err := ValidateVersionLocalizationsNextURL(input.NextURL, input.VersionID); err != nil {
		return input, err
	}
	return input, nil
}

// ValidateVersionLocalizationsNextURL permits only the exact selected
// version's localization relationship path and provider pagination fields.
func ValidateVersionLocalizationsNextURL(nextURL, versionID string) error {
	versionID, err := ValidateVersionID(versionID)
	if err != nil {
		return err
	}
	nextURL = strings.TrimSpace(nextURL)
	if nextURL == "" || len(nextURL) > maxOperationVersionLocalizationsNextURLSize || strings.Contains(nextURL, "#") {
		return fmt.Errorf("next_url is invalid")
	}
	parsed, err := url.ParseRequestURI(nextURL)
	if err != nil {
		return fmt.Errorf("next_url is invalid: %w", err)
	}
	if parsed.Fragment != "" || parsed.User != nil || parsed.Opaque != "" || parsed.RawPath != "" {
		return fmt.Errorf("next_url must identify the version localization collection")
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
	if parsed.Path != "/v1/appStoreVersions/"+versionID+"/appStoreVersionLocalizations" {
		return fmt.Errorf("next_url must identify localizations for the selected version")
	}
	values, err := url.ParseQuery(parsed.RawQuery)
	if err != nil {
		return fmt.Errorf("next_url query is invalid: %w", err)
	}
	for name, entries := range values {
		if (name != "cursor" && name != "limit") || len(entries) != 1 || entries[0] == "" {
			return fmt.Errorf("next_url query is invalid")
		}
	}
	if len(values["cursor"]) != 1 {
		return fmt.Errorf("next_url cursor is required")
	}
	if limits := values["limit"]; len(limits) == 1 {
		limit, err := strconv.Atoi(limits[0])
		if err != nil || limit < 1 || limit > 200 {
			return fmt.Errorf("next_url limit is invalid")
		}
	}
	return nil
}

// IsSafeVersionLocalizationText reports whether projected provider text is
// valid, bounded, and free of control and bidirectional-format characters.
func IsSafeVersionLocalizationText(value string, maxLength int) bool {
	if maxLength < 0 || !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxLength {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) || isVersionBidiControl(character) {
			return false
		}
	}
	return true
}

func listVersionLocalizationsOptions(input ListVersionLocalizationsInput) []asc.AppStoreVersionLocalizationsOption {
	if input.NextURL != "" {
		return []asc.AppStoreVersionLocalizationsOption{asc.WithAppStoreVersionLocalizationsNextURL(input.NextURL)}
	}
	if input.Limit != 0 {
		return []asc.AppStoreVersionLocalizationsOption{asc.WithAppStoreVersionLocalizationsLimit(input.Limit)}
	}
	return nil
}
