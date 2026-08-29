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

type fakeVersionLocalizationsClient struct {
	getVersions      func(context.Context, string, ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error)
	getVersion       func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error)
	getLocalizations func(context.Context, string, ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error)
}

func (c *fakeVersionLocalizationsClient) GetAppStoreVersions(ctx context.Context, appID string, options ...asc.AppStoreVersionsOption) (*asc.AppStoreVersionsResponse, error) {
	if c.getVersions == nil {
		return &asc.AppStoreVersionsResponse{}, nil
	}
	return c.getVersions(ctx, appID, options...)
}

func (c *fakeVersionLocalizationsClient) GetAppStoreVersion(ctx context.Context, versionID string, options ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
	if c.getVersion == nil {
		return &asc.AppStoreVersionResponse{}, nil
	}
	return c.getVersion(ctx, versionID, options...)
}

func (c *fakeVersionLocalizationsClient) GetAppStoreVersionLocalizations(ctx context.Context, versionID string, options ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error) {
	if c.getLocalizations == nil {
		return &asc.AppStoreVersionLocalizationsResponse{}, nil
	}
	return c.getLocalizations(ctx, versionID, options...)
}

func TestListVersionLocalizationsProvesVersionOwnershipBeforeExactListRequest(t *testing.T) {
	var requests []*url.URL
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL)
		switch len(requests) {
		case 1:
			return jsonResponse(`{"data":{"type":"appStoreVersions","id":"version_1","attributes":{},"relationships":{"app":{"data":{"type":"apps","id":"app_1"}}}}}`), nil
		case 2:
			return jsonResponse(`{"data":[{"type":"appStoreVersionLocalizations","id":"localization_1","attributes":{"locale":"en-US","description":"Description"}}]}`), nil
		default:
			t.Fatalf("unexpected request %s", request.URL)
			return nil, nil
		}
	})

	response, err := ListVersionLocalizations(context.Background(), client, ListVersionLocalizationsInput{
		AppID: "app_1", VersionID: "version_1", Limit: 25,
	})
	if err != nil {
		t.Fatalf("ListVersionLocalizations() error = %v", err)
	}
	if len(response.Data) != 1 || response.Data[0].ID != "localization_1" {
		t.Fatalf("response = %#v", response)
	}
	if len(requests) != 2 || requests[0].Path != "/v1/appStoreVersions/version_1" || requests[0].Query().Get("include") != "app" || requests[1].Path != "/v1/appStoreVersions/version_1/appStoreVersionLocalizations" || requests[1].Query().Get("limit") != "25" {
		t.Fatalf("requests = %#v", requests)
	}
}

func TestListVersionLocalizationsRejectsWrongVersionOwnerBeforeList(t *testing.T) {
	listCalled := false
	client := &fakeVersionLocalizationsClient{
		getVersion: func(context.Context, string, ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
			return &asc.AppStoreVersionResponse{Data: asc.Resource[asc.AppStoreVersionAttributes]{
				Type: asc.ResourceTypeAppStoreVersions, ID: "version_1",
				Relationships: []byte(`{"app":{"data":{"type":"apps","id":"app_2"}}}`),
			}}, nil
		},
		getLocalizations: func(context.Context, string, ...asc.AppStoreVersionLocalizationsOption) (*asc.AppStoreVersionLocalizationsResponse, error) {
			listCalled = true
			return nil, nil
		},
	}
	if _, err := ListVersionLocalizations(context.Background(), client, ListVersionLocalizationsInput{AppID: "app_1", VersionID: "version_1"}); err == nil {
		t.Fatal("ListVersionLocalizations() error = nil")
	}
	if listCalled {
		t.Fatal("localization list called after ownership mismatch")
	}
}

func TestValidateVersionLocalizationsNextURL(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{"absolute", "https://api.appstoreconnect.apple.com/v1/appStoreVersions/version_1/appStoreVersionLocalizations?limit=25&cursor=next", false},
		{"path", "/v1/appStoreVersions/version_1/appStoreVersionLocalizations?cursor=next", false},
		{"other host", "https://attacker.example/v1/appStoreVersions/version_1/appStoreVersionLocalizations?cursor=next", true},
		{"other version", "/v1/appStoreVersions/version_2/appStoreVersionLocalizations?cursor=next", true},
		{"userinfo", "https://user@api.appstoreconnect.apple.com/v1/appStoreVersions/version_1/appStoreVersionLocalizations?cursor=next", true},
		{"fragment", "/v1/appStoreVersions/version_1/appStoreVersionLocalizations?cursor=next#secret", true},
		{"missing cursor", "/v1/appStoreVersions/version_1/appStoreVersionLocalizations?limit=25", true},
		{"duplicate cursor", "/v1/appStoreVersions/version_1/appStoreVersionLocalizations?cursor=one&cursor=two", true},
		{"unknown query", "/v1/appStoreVersions/version_1/appStoreVersionLocalizations?include=appStoreVersion&cursor=next", true},
		{"bad limit", "/v1/appStoreVersions/version_1/appStoreVersionLocalizations?limit=201&cursor=next", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateVersionLocalizationsNextURL(test.value, "version_1")
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateVersionLocalizationsNextURL(%q) error = %v, wantErr %v", test.value, err, test.wantErr)
			}
		})
	}
}

func TestListVersionLocalizationsValidatesBeforeProviderAndPropagatesCancellation(t *testing.T) {
	called := false
	client := &fakeVersionLocalizationsClient{
		getVersion: func(ctx context.Context, _ string, _ ...asc.AppStoreVersionOption) (*asc.AppStoreVersionResponse, error) {
			called = true
			return nil, ctx.Err()
		},
	}
	for _, input := range []ListVersionLocalizationsInput{
		{}, {AppID: ".", VersionID: "version_1"}, {AppID: "app_1", VersionID: ".."}, {AppID: "app_1", VersionID: "version_1", Limit: 201},
	} {
		if _, err := ListVersionLocalizations(context.Background(), client, input); err == nil {
			t.Fatalf("ListVersionLocalizations(%#v) error = nil", input)
		}
	}
	if called {
		t.Fatal("provider called for invalid input")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ListVersionLocalizations(ctx, client, ListVersionLocalizationsInput{AppID: "app_1", VersionID: "version_1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListVersionLocalizations() error = %v", err)
	}
}

func TestListVersionLocalizationsRejectsTypedNilClient(t *testing.T) {
	var client *fakeVersionLocalizationsClient
	_, err := ListVersionLocalizations(context.Background(), client, ListVersionLocalizationsInput{AppID: "app_1", VersionID: "version_1"})
	if err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ListVersionLocalizations() error = %v", err)
	}
}

func TestIsSafeVersionLocalizationTextCountsCharacters(t *testing.T) {
	if !IsSafeVersionLocalizationText(strings.Repeat("界", 4000), 4000) {
		t.Fatal("valid multibyte localization text was rejected")
	}
	if IsSafeVersionLocalizationText(strings.Repeat("界", 4001), 4000) {
		t.Fatal("overlong localization text was accepted")
	}
}
