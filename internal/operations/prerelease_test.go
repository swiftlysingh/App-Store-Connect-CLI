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

type fakePreReleaseClient struct {
	getAppVersions func(context.Context, string, ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error)
	getVersion     func(context.Context, string) (*asc.PreReleaseVersionResponse, error)
	getVersionApp  func(context.Context, string) (*asc.AppResponse, error)
	getBuilds      func(context.Context, string, ...asc.PreReleaseVersionBuildsOption) (*asc.BuildsResponse, error)
}

func (f *fakePreReleaseClient) GetAppPreReleaseVersions(ctx context.Context, appID string, options ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error) {
	return f.getAppVersions(ctx, appID, options...)
}

func (f *fakePreReleaseClient) GetPreReleaseVersion(ctx context.Context, versionID string) (*asc.PreReleaseVersionResponse, error) {
	return f.getVersion(ctx, versionID)
}

func (f *fakePreReleaseClient) GetPreReleaseVersionApp(ctx context.Context, versionID string) (*asc.AppResponse, error) {
	return f.getVersionApp(ctx, versionID)
}

func (f *fakePreReleaseClient) GetPreReleaseVersionBuilds(ctx context.Context, versionID string, options ...asc.PreReleaseVersionBuildsOption) (*asc.BuildsResponse, error) {
	return f.getBuilds(ctx, versionID, options...)
}

func TestListPreReleaseVersionsUsesExactAppCollection(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requestURL = request.URL
		return jsonResponse(`{"data":[{"type":"preReleaseVersions","id":"pre-release-1","attributes":{"version":"1.2.3","platform":"IOS"}}],"links":{}}`), nil
	})

	response, err := ListPreReleaseVersions(context.Background(), client, ListPreReleaseVersionsInput{AppID: "app-1", Limit: 10})
	if err != nil {
		t.Fatalf("ListPreReleaseVersions() error = %v", err)
	}
	if len(response.Data) != 1 || response.Data[0].ID != "pre-release-1" {
		t.Fatalf("ListPreReleaseVersions() data = %#v", response.Data)
	}
	if requestURL == nil || requestURL.Path != "/v1/apps/app-1/preReleaseVersions" || requestURL.Query().Get("limit") != "10" {
		t.Fatalf("request URL = %v", requestURL)
	}
	for _, disallowed := range []string{"filter[app]", "filter[platform]", "filter[version]", "include", "fields[preReleaseVersions]", "sort"} {
		if got := requestURL.Query().Get(disallowed); got != "" {
			t.Fatalf("unexpected %s = %q", disallowed, got)
		}
	}
}

func TestListPreReleaseVersionsRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakePreReleaseClient{getAppVersions: func(context.Context, string, ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error) {
		t.Fatal("ListPreReleaseVersions() made a provider request")
		return nil, nil
	}}
	for _, input := range []ListPreReleaseVersionsInput{
		{},
		{AppID: "."},
		{AppID: "app?cursor=escape"},
		{AppID: "app-1", Limit: 201},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/apps/app-2/preReleaseVersions?cursor=next"},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/apps/app-1/preReleaseVersions?cursor=next", Limit: 1},
	} {
		if _, err := ListPreReleaseVersions(context.Background(), client, input); err == nil {
			t.Fatalf("ListPreReleaseVersions(%#v) error = nil", input)
		}
	}
}

func TestValidatePreReleaseVersionsNextURL(t *testing.T) {
	for _, test := range []struct {
		name    string
		nextURL string
		wantErr bool
	}{
		{"exact ASC collection", "https://api.appstoreconnect.apple.com/v1/apps/app-1/preReleaseVersions?limit=10&cursor=next", false},
		{"relative exact ASC collection", "/v1/apps/app-1/preReleaseVersions?cursor=next", false},
		{"other host", "https://attacker.example/v1/apps/app-1/preReleaseVersions?cursor=next", true},
		{"userinfo", "https://user@api.appstoreconnect.apple.com/v1/apps/app-1/preReleaseVersions?cursor=next", true},
		{"fragment", "https://api.appstoreconnect.apple.com/v1/apps/app-1/preReleaseVersions?cursor=next#fragment", true},
		{"wrong app path", "/v1/apps/app-2/preReleaseVersions?cursor=next", true},
		{"encoded path", "/v1/apps/%61pp-1/preReleaseVersions?cursor=next", true},
		{"missing cursor", "/v1/apps/app-1/preReleaseVersions?limit=10", true},
		{"unapproved filter", "/v1/apps/app-1/preReleaseVersions?filter%5Bplatform%5D=IOS&cursor=next", true},
		{"duplicate cursor", "/v1/apps/app-1/preReleaseVersions?cursor=one&cursor=two", true},
		{"invalid limit", "/v1/apps/app-1/preReleaseVersions?limit=201&cursor=next", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidatePreReleaseVersionsNextURL(test.nextURL, "app-1")
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidatePreReleaseVersionsNextURL(%q) error = %v, wantErr %v", test.nextURL, err, test.wantErr)
			}
		})
	}
}

func TestViewPreReleaseVersionUsesAppProofBeforeDetail(t *testing.T) {
	requests := make([]string, 0, 2)
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.Path)
		switch request.URL.Path {
		case "/v1/preReleaseVersions/pre-release-1/app":
			return jsonResponse(`{"data":{"type":"apps","id":"app-1","attributes":{"name":"APP_CANARY"}}}`), nil
		case "/v1/preReleaseVersions/pre-release-1":
			return jsonResponse(`{"data":{"type":"preReleaseVersions","id":"pre-release-1","attributes":{"version":"1.2.3","platform":"IOS"}}}`), nil
		default:
			return jsonResponse(`{"error":"unexpected"}`), nil
		}
	})

	response, err := ViewPreReleaseVersion(context.Background(), client, ViewPreReleaseVersionInput{AppID: "app-1", PreReleaseVersionID: "pre-release-1"})
	if err != nil {
		t.Fatalf("ViewPreReleaseVersion() error = %v", err)
	}
	if response.Data.ID != "pre-release-1" {
		t.Fatalf("ViewPreReleaseVersion() response = %#v", response)
	}
	if got, want := strings.Join(requests, ","), "/v1/preReleaseVersions/pre-release-1/app,/v1/preReleaseVersions/pre-release-1"; got != want {
		t.Fatalf("provider request order = %q, want %q", got, want)
	}
}

func TestViewPreReleaseVersionFailsClosedOnOwnershipOrDetailMismatch(t *testing.T) {
	validApp := &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-1"}}
	validVersion := &asc.PreReleaseVersionResponse{Data: asc.Resource[asc.PreReleaseVersionAttributes]{Type: asc.ResourceTypePreReleaseVersions, ID: "pre-release-1"}}
	for _, test := range []struct {
		name    string
		app     *asc.AppResponse
		version *asc.PreReleaseVersionResponse
	}{
		{"missing app", nil, validVersion},
		{"wrong app type", &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeBuilds, ID: "app-1"}}, validVersion},
		{"wrong app ID", &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-2"}}, validVersion},
		{"missing detail", validApp, nil},
		{"wrong detail type", validApp, &asc.PreReleaseVersionResponse{Data: asc.Resource[asc.PreReleaseVersionAttributes]{Type: asc.ResourceTypeBuilds, ID: "pre-release-1"}}},
		{"wrong detail ID", validApp, &asc.PreReleaseVersionResponse{Data: asc.Resource[asc.PreReleaseVersionAttributes]{Type: asc.ResourceTypePreReleaseVersions, ID: "pre-release-2"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &fakePreReleaseClient{
				getVersionApp: func(context.Context, string) (*asc.AppResponse, error) { return test.app, nil },
				getVersion:    func(context.Context, string) (*asc.PreReleaseVersionResponse, error) { return test.version, nil },
			}
			if _, err := ViewPreReleaseVersion(context.Background(), client, ViewPreReleaseVersionInput{AppID: "app-1", PreReleaseVersionID: "pre-release-1"}); err == nil {
				t.Fatal("ViewPreReleaseVersion() error = nil")
			}
		})
	}
}

func TestListPreReleaseVersionBuildsProvesAppThenUsesExactCollection(t *testing.T) {
	requests := make([]*url.URL, 0, 2)
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL)
		switch request.URL.Path {
		case "/v1/preReleaseVersions/pre-release-1/app":
			return jsonResponse(`{"data":{"type":"apps","id":"app-1"}}`), nil
		case "/v1/preReleaseVersions/pre-release-1/builds":
			return jsonResponse(`{"data":[{"type":"builds","id":"build-1","attributes":{"version":"42"}}],"links":{}}`), nil
		default:
			return jsonResponse(`{"error":"unexpected"}`), nil
		}
	})

	response, err := ListPreReleaseVersionBuilds(context.Background(), client, ListPreReleaseVersionBuildsInput{AppID: "app-1", PreReleaseVersionID: "pre-release-1", Limit: 10})
	if err != nil {
		t.Fatalf("ListPreReleaseVersionBuilds() error = %v", err)
	}
	if len(response.Data) != 1 || response.Data[0].ID != "build-1" {
		t.Fatalf("ListPreReleaseVersionBuilds() data = %#v", response.Data)
	}
	if len(requests) != 2 || requests[0].Path != "/v1/preReleaseVersions/pre-release-1/app" || requests[1].Path != "/v1/preReleaseVersions/pre-release-1/builds" || requests[1].Query().Get("limit") != "10" {
		t.Fatalf("provider requests = %#v", requests)
	}
}

func TestListPreReleaseVersionBuildsRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakePreReleaseClient{getVersionApp: func(context.Context, string) (*asc.AppResponse, error) {
		t.Fatal("ListPreReleaseVersionBuilds() made an ownership request")
		return nil, nil
	}}
	for _, input := range []ListPreReleaseVersionBuildsInput{
		{},
		{AppID: "app-1"},
		{AppID: "app-1", PreReleaseVersionID: "../escape"},
		{AppID: "app-1", PreReleaseVersionID: "pre-release-1", Limit: 201},
		{AppID: "app-1", PreReleaseVersionID: "pre-release-1", NextURL: "https://api.appstoreconnect.apple.com/v1/preReleaseVersions/pre-release-2/builds?cursor=next"},
		{AppID: "app-1", PreReleaseVersionID: "pre-release-1", NextURL: "https://api.appstoreconnect.apple.com/v1/preReleaseVersions/pre-release-1/builds?cursor=next", Limit: 1},
	} {
		if _, err := ListPreReleaseVersionBuilds(context.Background(), client, input); err == nil {
			t.Fatalf("ListPreReleaseVersionBuilds(%#v) error = nil", input)
		}
	}
}

func TestValidatePreReleaseVersionBuildsNextURL(t *testing.T) {
	for _, test := range []struct {
		name    string
		nextURL string
		wantErr bool
	}{
		{"exact ASC collection", "https://api.appstoreconnect.apple.com/v1/preReleaseVersions/pre-release-1/builds?limit=10&cursor=next", false},
		{"relative exact ASC collection", "/v1/preReleaseVersions/pre-release-1/builds?cursor=next", false},
		{"other host", "https://attacker.example/v1/preReleaseVersions/pre-release-1/builds?cursor=next", true},
		{"userinfo", "https://user@api.appstoreconnect.apple.com/v1/preReleaseVersions/pre-release-1/builds?cursor=next", true},
		{"fragment", "https://api.appstoreconnect.apple.com/v1/preReleaseVersions/pre-release-1/builds?cursor=next#fragment", true},
		{"wrong version path", "/v1/preReleaseVersions/pre-release-2/builds?cursor=next", true},
		{"encoded path", "/v1/preReleaseVersions/%70re-release-1/builds?cursor=next", true},
		{"missing cursor", "/v1/preReleaseVersions/pre-release-1/builds?limit=10", true},
		{"unapproved filter", "/v1/preReleaseVersions/pre-release-1/builds?filter%5Bplatform%5D=IOS&cursor=next", true},
		{"duplicate cursor", "/v1/preReleaseVersions/pre-release-1/builds?cursor=one&cursor=two", true},
		{"invalid limit", "/v1/preReleaseVersions/pre-release-1/builds?limit=201&cursor=next", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidatePreReleaseVersionBuildsNextURL(test.nextURL, "pre-release-1")
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidatePreReleaseVersionBuildsNextURL(%q) error = %v, wantErr %v", test.nextURL, err, test.wantErr)
			}
		})
	}
}

func TestPreReleaseOperationsPropagateCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakePreReleaseClient{getAppVersions: func(gotCtx context.Context, _ string, _ ...asc.AppPreReleaseVersionsOption) (*asc.PreReleaseVersionsResponse, error) {
		if gotCtx != ctx {
			t.Fatal("operation replaced the request context")
		}
		return nil, gotCtx.Err()
	}}
	_, err := ListPreReleaseVersions(ctx, client, ListPreReleaseVersionsInput{AppID: "app-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListPreReleaseVersions() error = %v", err)
	}
}

func TestPreReleaseOperationsRejectTypedNilClients(t *testing.T) {
	var client *fakePreReleaseClient
	if _, err := ListPreReleaseVersions(context.Background(), client, ListPreReleaseVersionsInput{AppID: "app-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ListPreReleaseVersions() error = %v", err)
	}
	if _, err := ViewPreReleaseVersion(context.Background(), client, ViewPreReleaseVersionInput{AppID: "app-1", PreReleaseVersionID: "pre-release-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ViewPreReleaseVersion() error = %v", err)
	}
	if _, err := ListPreReleaseVersionBuilds(context.Background(), client, ListPreReleaseVersionBuildsInput{AppID: "app-1", PreReleaseVersionID: "pre-release-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ListPreReleaseVersionBuilds() error = %v", err)
	}
}
