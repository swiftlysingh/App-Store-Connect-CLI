package operations

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

type fakeVersionsClient struct {
	getVersions func(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error)
	getVersion  func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error)
}

func (f *fakeVersionsClient) GetAppStoreVersions(ctx context.Context, appID string, options ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
	return f.getVersions(ctx, appID, options...)
}

func (f *fakeVersionsClient) GetAppStoreVersion(ctx context.Context, versionID string, options ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
	return f.getVersion(ctx, versionID, options...)
}

func TestListVersionsBuildsBoundedTypedRequest(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requestURL = request.URL
		return jsonResponse(`{"data":[{"type":"appStoreVersions","id":"version-1","attributes":{"versionString":"1.2.3","platform":"IOS"}}],"links":{}}`), nil
	})

	response, err := ListVersions(context.Background(), client, ListVersionsInput{
		AppID:          "app-1",
		Platforms:      []string{"IOS", "MAC_OS"},
		VersionStrings: []string{"1.2.3", "2.0"},
		States:         []string{"READY_FOR_REVIEW", "READY_FOR_DISTRIBUTION"},
		Limit:          10,
	})
	if err != nil {
		t.Fatalf("ListVersions() error = %v", err)
	}
	if len(response.Data) != 1 || response.Data[0].ID != "version-1" {
		t.Fatalf("ListVersions() data = %#v", response.Data)
	}
	if requestURL == nil || requestURL.Path != "/v1/apps/app-1/appStoreVersions" {
		t.Fatalf("request URL = %v", requestURL)
	}
	query := requestURL.Query()
	for key, want := range map[string]string{
		"filter[platform]":        "IOS,MAC_OS",
		"filter[versionString]":   "1.2.3,2.0",
		"filter[appVersionState]": "READY_FOR_REVIEW,READY_FOR_DISTRIBUTION",
		"limit":                   "10",
	} {
		if got := query.Get(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	for _, disallowed := range []string{"include", "fields[appStoreVersions]", "filter[appStoreState]", "sort"} {
		if got := query.Get(disallowed); got != "" {
			t.Fatalf("unexpected %s = %q", disallowed, got)
		}
	}
}

func TestListVersionsRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakeVersionsClient{getVersions: func(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
		t.Fatal("ListVersions() made a provider request")
		return nil, nil
	}}
	for _, input := range []ListVersionsInput{
		{},
		{AppID: "."},
		{AppID: "app?cursor=escape"},
		{AppID: "app-1", Platforms: []string{"ios"}},
		{AppID: "app-1", Platforms: []string{"IOS\u202e"}},
		{AppID: "app-1", VersionStrings: []string{strings.Repeat("x", maxOperationVersionTextLength+1)}},
		{AppID: "app-1", VersionStrings: []string{"1.2.3\x1b[31m"}},
		{AppID: "app-1", VersionStrings: []string{"1.2.3\u202esecret"}},
		{AppID: "app-1", States: []string{"nope"}},
		{AppID: "app-1", States: []string{"READY_FOR_SALE", "READY_FOR_DISTRIBUTION"}},
		{AppID: "app-1", Platforms: repeatedVersionStrings(maxOperationVersionFilterValues + 1)},
		{AppID: "app-1", Limit: 201},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/apps/app-2/appStoreVersions?cursor=next"},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/apps/app-1/appStoreVersions?cursor=next", Limit: 1},
	} {
		if _, err := ListVersions(context.Background(), client, input); err == nil {
			t.Fatalf("ListVersions(%#v) error = nil", input)
		}
	}
}

func repeatedVersionStrings(count int) []string {
	values := make([]string, count)
	for index := range values {
		values[index] = "IOS"
	}
	return values
}

func TestListVersionsRejectsTypedNilClient(t *testing.T) {
	var client *fakeVersionsClient
	if _, err := ListVersions(context.Background(), client, ListVersionsInput{AppID: "app-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ListVersions() error = %v, want required client", err)
	}
}

func TestValidateVersionsNextURL(t *testing.T) {
	tests := []struct {
		name    string
		nextURL string
		wantErr bool
	}{
		{"exact ASC collection", "https://api.appstoreconnect.apple.com/v1/apps/app-1/appStoreVersions?filter%5Bplatform%5D=IOS&filter%5BversionString%5D=1.2.3&filter%5BappVersionState%5D=READY_FOR_REVIEW%2CREADY_FOR_DISTRIBUTION&limit=10&cursor=next", false},
		{"relative exact ASC collection", "/v1/apps/app-1/appStoreVersions?filter%5BappStoreState%5D=READY_FOR_SALE&cursor=next", false},
		{"other host", "https://attacker.example/v1/apps/app-1/appStoreVersions?cursor=next", true},
		{"userinfo", "https://user@api.appstoreconnect.apple.com/v1/apps/app-1/appStoreVersions?cursor=next", true},
		{"fragment", "https://api.appstoreconnect.apple.com/v1/apps/app-1/appStoreVersions?cursor=next#fragment", true},
		{"wrong app path", "/v1/apps/app-2/appStoreVersions?cursor=next", true},
		{"encoded path", "/v1/apps/%61pp-1/appStoreVersions?cursor=next", true},
		{"missing cursor", "/v1/apps/app-1/appStoreVersions?limit=10", true},
		{"unapproved include", "/v1/apps/app-1/appStoreVersions?include=app&cursor=next", true},
		{"duplicate cursor", "/v1/apps/app-1/appStoreVersions?cursor=one&cursor=two", true},
		{"invalid limit", "/v1/apps/app-1/appStoreVersions?limit=201&cursor=next", true},
		{"mixed state filters", "/v1/apps/app-1/appStoreVersions?filter%5BappStoreState%5D=READY_FOR_SALE&filter%5BappVersionState%5D=READY_FOR_DISTRIBUTION&cursor=next", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateVersionsNextURL(test.nextURL, "app-1")
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateVersionsNextURL(%q) error = %v, wantErr %v", test.nextURL, err, test.wantErr)
			}
		})
	}
}

func TestListVersionsPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeVersionsClient{getVersions: func(gotCtx context.Context, _ string, _ ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
		if gotCtx != ctx {
			t.Fatal("operation replaced the request context")
		}
		return nil, gotCtx.Err()
	}}

	_, err := ListVersions(ctx, client, ListVersionsInput{AppID: "app-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListVersions() error = %v", err)
	}
}

func TestViewVersionUsesAppIncludeAndExactOwnershipProof(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requestURL = request.URL
		return jsonResponse(`{"data":{"type":"appStoreVersions","id":"version-1","attributes":{"versionString":"1.2.3","platform":"IOS"},"relationships":{"app":{"data":{"type":"apps","id":"app-1"}}}},"included":[{"type":"apps","id":"app-1","attributes":{"name":"APP_CANARY"}}]}`), nil
	})

	response, err := ViewVersion(context.Background(), client, ViewVersionInput{AppID: "app-1", VersionID: "version-1"})
	if err != nil {
		t.Fatalf("ViewVersion() error = %v", err)
	}
	if response.Data.ID != "version-1" {
		t.Fatalf("ViewVersion() response = %#v", response)
	}
	if requestURL == nil || requestURL.Path != "/v1/appStoreVersions/version-1" || requestURL.Query().Get("include") != "app" {
		t.Fatalf("request URL = %v", requestURL)
	}
}

func TestViewVersionRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakeVersionsClient{getVersion: func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
		t.Fatal("ViewVersion() made a provider request")
		return nil, nil
	}}
	for _, input := range []ViewVersionInput{
		{}, {AppID: ".", VersionID: "version-1"}, {AppID: "app-1", VersionID: "."}, {AppID: "app-1", VersionID: ".."}, {AppID: "app-1", VersionID: "version?cursor=escape"},
	} {
		if _, err := ViewVersion(context.Background(), client, input); err == nil {
			t.Fatalf("ViewVersion(%#v) error = nil", input)
		}
	}
}

func TestViewVersionRejectsTypedNilClient(t *testing.T) {
	var client *fakeVersionsClient
	if _, err := ViewVersion(context.Background(), client, ViewVersionInput{AppID: "app-1", VersionID: "version-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ViewVersion() error = %v, want required client", err)
	}
}

func TestViewVersionFailsClosedOnMalformedOwnershipProof(t *testing.T) {
	valid := &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{
		Type:          asc.ResourceTypeAppStoreVersions,
		ID:            "version-1",
		Relationships: []byte(`{"app":{"data":{"type":"apps","id":"app-1"}}}`),
	}}
	tests := []struct {
		name     string
		response *asc.AppStoreVersionResponse
	}{
		{"missing response", nil},
		{"wrong version type", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeApps, ID: "version-1", Relationships: valid.Data.Relationships}}},
		{"unexpected version ID", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version-2", Relationships: valid.Data.Relationships}}},
		{"missing relationship", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version-1"}}},
		{"wrong relationship type", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version-1", Relationships: []byte(`{"app":{"data":{"type":"builds","id":"app-1"}}}`)}}},
		{"malformed relationship ID", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version-1", Relationships: []byte(`{"app":{"data":{"type":"apps","id":"app?canary"}}}`)}}},
		{"wrong owner", &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{Type: asc.ResourceTypeAppStoreVersions, ID: "version-1", Relationships: []byte(`{"app":{"data":{"type":"apps","id":"app-2"}}}`)}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client := &fakeVersionsClient{getVersion: func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
				return test.response, nil
			}}
			if _, err := ViewVersion(context.Background(), client, ViewVersionInput{AppID: "app-1", VersionID: "version-1"}); err == nil {
				t.Fatal("ViewVersion() error = nil")
			}
		})
	}
}

func TestViewVersionPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeVersionsClient{getVersion: func(gotCtx context.Context, _ string, _ ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
		if gotCtx != ctx {
			t.Fatal("operation replaced the request context")
		}
		return nil, gotCtx.Err()
	}}

	_, err := ViewVersion(ctx, client, ViewVersionInput{AppID: "app-1", VersionID: "version-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ViewVersion() error = %v", err)
	}
}
