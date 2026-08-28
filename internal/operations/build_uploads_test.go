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

type fakeBuildUploadsClient struct {
	getUploads  func(context.Context, string, ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error)
	getLinkages func(context.Context, string, ...asc.LinkagesOption) (*asc.LinkagesResponse, error)
	getUpload   func(context.Context, string) (*asc.BuildUploadResponse, error)
}

func (f *fakeBuildUploadsClient) GetBuildUploads(ctx context.Context, appID string, options ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
	return f.getUploads(ctx, appID, options...)
}

func (f *fakeBuildUploadsClient) GetAppBuildUploadsRelationships(ctx context.Context, appID string, options ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
	return f.getLinkages(ctx, appID, options...)
}

func (f *fakeBuildUploadsClient) GetBuildUpload(ctx context.Context, uploadID string) (*asc.BuildUploadResponse, error) {
	return f.getUpload(ctx, uploadID)
}

func TestListBuildUploadsBuildsBoundedTypedRequest(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requestURL = request.URL
		return jsonResponse(`{"data":[{"type":"buildUploads","id":"upload-1","attributes":{"cfBundleShortVersionString":"1.2.3","cfBundleVersion":"42","platform":"IOS","state":{"state":"PROCESSING"}}}],"links":{}}`), nil
	})

	response, err := ListBuildUploads(context.Background(), client, ListBuildUploadsInput{
		AppID:                 "app-1",
		CFBundleShortVersions: []string{"1.2.3", "2.0"},
		CFBundleVersions:      []string{"42", "43"},
		Platforms:             []string{"IOS", "MAC_OS"},
		States:                []string{"AWAITING_UPLOAD", "PROCESSING"},
		Sort:                  "-uploadedDate",
		Limit:                 10,
	})
	if err != nil {
		t.Fatalf("ListBuildUploads() error = %v", err)
	}
	if len(response.Data) != 1 || response.Data[0].ID != "upload-1" {
		t.Fatalf("ListBuildUploads() data = %#v", response.Data)
	}
	if requestURL == nil || requestURL.Path != "/v1/apps/app-1/buildUploads" {
		t.Fatalf("request URL = %v", requestURL)
	}
	query := requestURL.Query()
	for key, want := range map[string]string{
		"filter[cfBundleShortVersionString]": "1.2.3,2.0",
		"filter[cfBundleVersion]":            "42,43",
		"filter[platform]":                   "IOS,MAC_OS",
		"filter[state]":                      "AWAITING_UPLOAD,PROCESSING",
		"sort":                               "-uploadedDate",
		"limit":                              "10",
	} {
		if got := query.Get(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
	for _, disallowed := range []string{"include", "fields[buildUploads]", "fields[builds]", "fields[buildUploadFiles]"} {
		if got := query.Get(disallowed); got != "" {
			t.Fatalf("unexpected %s = %q", disallowed, got)
		}
	}
}

func TestListBuildUploadsRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakeBuildUploadsClient{getUploads: func(context.Context, string, ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
		t.Fatal("ListBuildUploads() made a provider request")
		return nil, nil
	}}
	for _, input := range []ListBuildUploadsInput{
		{},
		{AppID: "."},
		{AppID: "app?cursor=escape"},
		{AppID: "app-1", CFBundleShortVersions: []string{"1.2.3\x1b[31m"}},
		{AppID: "app-1", CFBundleShortVersions: []string{"1.2.3,2.0"}},
		{AppID: "app-1", CFBundleShortVersions: []string{"1.2.3", "1.2.3"}},
		{AppID: "app-1", CFBundleVersions: []string{"42\u202esecret"}},
		{AppID: "app-1", Platforms: []string{"ios"}},
		{AppID: "app-1", States: []string{"uploaded"}},
		{AppID: "app-1", Sort: "createdDate"},
		{AppID: "app-1", Limit: 201},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/apps/app-2/buildUploads?cursor=next"},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/apps/app-1/buildUploads?cursor=next", Sort: "uploadedDate"},
	} {
		if _, err := ListBuildUploads(context.Background(), client, input); err == nil {
			t.Fatalf("ListBuildUploads(%#v) error = nil", input)
		}
	}
}

func TestListBuildUploadsRejectsTypedNilClient(t *testing.T) {
	var client *fakeBuildUploadsClient
	if _, err := ListBuildUploads(context.Background(), client, ListBuildUploadsInput{AppID: "app-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ListBuildUploads() error = %v, want required client", err)
	}
}

func TestValidateBuildUploadsNextURL(t *testing.T) {
	for _, test := range []struct {
		name    string
		nextURL string
		wantErr bool
	}{
		{"exact ASC collection", "https://api.appstoreconnect.apple.com/v1/apps/app-1/buildUploads?filter%5BcfBundleShortVersionString%5D=1.2.3%2C2.0&filter%5BcfBundleVersion%5D=42%2C43&filter%5Bplatform%5D=IOS%2CMAC_OS&filter%5Bstate%5D=AWAITING_UPLOAD%2CPROCESSING&sort=-uploadedDate&limit=10&cursor=next", false},
		{"relative exact ASC collection", "/v1/apps/app-1/buildUploads?cursor=next", false},
		{"other host", "https://attacker.example/v1/apps/app-1/buildUploads?cursor=next", true},
		{"HTTP scheme", "http://api.appstoreconnect.apple.com/v1/apps/app-1/buildUploads?cursor=next", true},
		{"protocol relative", "//api.appstoreconnect.apple.com/v1/apps/app-1/buildUploads?cursor=next", true},
		{"userinfo", "https://user@api.appstoreconnect.apple.com/v1/apps/app-1/buildUploads?cursor=next", true},
		{"fragment", "https://api.appstoreconnect.apple.com/v1/apps/app-1/buildUploads?cursor=next#fragment", true},
		{"opaque URL", "https:api.appstoreconnect.apple.com/v1/apps/app-1/buildUploads?cursor=next", true},
		{"wrong app path", "/v1/apps/app-2/buildUploads?cursor=next", true},
		{"encoded path", "/v1/apps/%61pp-1/buildUploads?cursor=next", true},
		{"missing cursor", "/v1/apps/app-1/buildUploads?limit=10", true},
		{"unsafe cursor", "/v1/apps/app-1/buildUploads?cursor=next%0Avalue", true},
		{"unapproved include", "/v1/apps/app-1/buildUploads?include=build&cursor=next", true},
		{"duplicate cursor", "/v1/apps/app-1/buildUploads?cursor=one&cursor=two", true},
		{"duplicate platform", "/v1/apps/app-1/buildUploads?filter%5Bplatform%5D=IOS%2CIOS&cursor=next", true},
		{"invalid platform", "/v1/apps/app-1/buildUploads?filter%5Bplatform%5D=ios&cursor=next", true},
		{"invalid state", "/v1/apps/app-1/buildUploads?filter%5Bstate%5D=uploaded&cursor=next", true},
		{"invalid limit", "/v1/apps/app-1/buildUploads?limit=201&cursor=next", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateBuildUploadsNextURL(test.nextURL, "app-1")
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateBuildUploadsNextURL(%q) error = %v, wantErr %v", test.nextURL, err, test.wantErr)
			}
		})
	}
}

func TestListBuildUploadsPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeBuildUploadsClient{getUploads: func(gotCtx context.Context, _ string, _ ...asc.BuildUploadsOption) (*asc.BuildUploadsResponse, error) {
		if gotCtx != ctx {
			t.Fatal("operation replaced the request context")
		}
		return nil, gotCtx.Err()
	}}

	_, err := ListBuildUploads(ctx, client, ListBuildUploadsInput{AppID: "app-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListBuildUploads() error = %v", err)
	}
}

func TestViewBuildUploadUsesBoundedAppMembershipProofBeforeDetail(t *testing.T) {
	requests := make([]string, 0, 2)
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.RequestURI())
		switch request.URL.Path {
		case "/v1/apps/app-1/relationships/buildUploads":
			if got := request.URL.Query().Get("limit"); got != "200" {
				t.Fatalf("relationship limit = %q, want 200", got)
			}
			return jsonResponse(`{"data":[{"type":"buildUploads","id":"upload-1"}],"links":{}}`), nil
		case "/v1/buildUploads/upload-1":
			return jsonResponse(`{"data":{"type":"buildUploads","id":"upload-1","attributes":{"cfBundleShortVersionString":"1.2.3","cfBundleVersion":"42","platform":"IOS","state":{"state":"COMPLETE"}}}}`), nil
		default:
			return jsonResponse(`{"error":"unexpected"}`), nil
		}
	})

	response, err := ViewBuildUpload(context.Background(), client, ViewBuildUploadInput{AppID: "app-1", UploadID: "upload-1"})
	if err != nil {
		t.Fatalf("ViewBuildUpload() error = %v", err)
	}
	if response.Data.ID != "upload-1" {
		t.Fatalf("ViewBuildUpload() response = %#v", response)
	}
	if got, want := strings.Join(requests, ","), "/v1/apps/app-1/relationships/buildUploads?limit=200,/v1/buildUploads/upload-1"; got != want {
		t.Fatalf("provider request order = %q, want %q", got, want)
	}
}

func TestViewBuildUploadRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakeBuildUploadsClient{getLinkages: func(context.Context, string, ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
		t.Fatal("ViewBuildUpload() made a provider request")
		return nil, nil
	}}
	for _, input := range []ViewBuildUploadInput{
		{}, {AppID: ".", UploadID: "upload-1"}, {AppID: "app-1", UploadID: "."}, {AppID: "app-1", UploadID: ".."}, {AppID: "app-1", UploadID: "upload?cursor=escape"},
	} {
		if _, err := ViewBuildUpload(context.Background(), client, input); err == nil {
			t.Fatalf("ViewBuildUpload(%#v) error = nil", input)
		}
	}
}

func TestViewBuildUploadRejectsTypedNilClient(t *testing.T) {
	var client *fakeBuildUploadsClient
	if _, err := ViewBuildUpload(context.Background(), client, ViewBuildUploadInput{AppID: "app-1", UploadID: "upload-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ViewBuildUpload() error = %v, want required client", err)
	}
}

func TestViewBuildUploadFailsClosedOnMembershipOrDetailMismatch(t *testing.T) {
	validMembership := &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuildUploads, ID: "upload-1"}}}
	validUpload := &asc.BuildUploadResponse{Data: asc.Resource[asc.BuildUploadAttributes]{Type: asc.ResourceTypeBuildUploads, ID: "upload-1"}}
	for _, test := range []struct {
		name       string
		membership *asc.LinkagesResponse
		upload     *asc.BuildUploadResponse
	}{
		{"missing membership", nil, validUpload},
		{"wrong membership type", &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuilds, ID: "upload-1"}}}, validUpload},
		{"malformed membership ID", &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuildUploads, ID: "upload?canary"}}}, validUpload},
		{"different membership ID", &asc.LinkagesResponse{Data: []asc.ResourceData{{Type: asc.ResourceTypeBuildUploads, ID: "upload-2"}}}, validUpload},
		{"missing detail", validMembership, nil},
		{"wrong detail type", validMembership, &asc.BuildUploadResponse{Data: asc.Resource[asc.BuildUploadAttributes]{Type: asc.ResourceTypeBuilds, ID: "upload-1"}}},
		{"wrong detail ID", validMembership, &asc.BuildUploadResponse{Data: asc.Resource[asc.BuildUploadAttributes]{Type: asc.ResourceTypeBuildUploads, ID: "upload-2"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			detailCalls := 0
			client := &fakeBuildUploadsClient{
				getLinkages: func(context.Context, string, ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
					return test.membership, nil
				},
				getUpload: func(context.Context, string) (*asc.BuildUploadResponse, error) {
					detailCalls++
					return test.upload, nil
				},
			}
			if _, err := ViewBuildUpload(context.Background(), client, ViewBuildUploadInput{AppID: "app-1", UploadID: "upload-1"}); err == nil {
				t.Fatal("ViewBuildUpload() error = nil")
			}
			if test.membership == nil || len(test.membership.Data) != 1 || test.membership.Data[0].Type != asc.ResourceTypeBuildUploads || test.membership.Data[0].ID != "upload-1" {
				if detailCalls != 0 {
					t.Fatalf("detail calls = %d, want 0 after failed membership", detailCalls)
				}
			}
		})
	}
}

func TestViewBuildUploadPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeBuildUploadsClient{getLinkages: func(gotCtx context.Context, _ string, _ ...asc.LinkagesOption) (*asc.LinkagesResponse, error) {
		if gotCtx != ctx {
			t.Fatal("operation replaced the request context")
		}
		return nil, gotCtx.Err()
	}}

	_, err := ViewBuildUpload(ctx, client, ViewBuildUploadInput{AppID: "app-1", UploadID: "upload-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ViewBuildUpload() error = %v", err)
	}
}
