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

type fakeBuildsClient struct {
	getBuilds func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error)
}

func (f *fakeBuildsClient) GetBuilds(ctx context.Context, appID string, opts ...asc.BuildsOption) (*asc.BuildsResponse, error) {
	return f.getBuilds(ctx, appID, opts...)
}

func TestListBuildsBuildsTypedRequest(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(req *http.Request) (*http.Response, error) {
		requestURL = req.URL
		return jsonResponse(`{"data":[{"type":"builds","id":"build-1","attributes":{"version":"42","processingState":"VALID"}}],"links":{}}`), nil
	})

	result, err := ListBuilds(context.Background(), client, ListBuildsInput{
		AppID:            "app-1",
		BuildNumber:      "42",
		ProcessingStates: []string{"VALID", "PROCESSING"},
		Sort:             "-uploadedDate",
		ExcludeExpired:   true,
		Limit:            10,
	})
	if err != nil {
		t.Fatalf("ListBuilds() error: %v", err)
	}
	if len(result.Data) != 1 || result.Data[0].ID != "build-1" {
		t.Fatalf("ListBuilds() data = %#v", result.Data)
	}
	if requestURL == nil || requestURL.Path != "/v1/builds" {
		t.Fatalf("request URL = %v", requestURL)
	}
	query := requestURL.Query()
	for key, want := range map[string]string{
		"filter[app]":             "app-1",
		"filter[version]":         "42",
		"filter[processingState]": "VALID,PROCESSING",
		"filter[expired]":         "false",
		"sort":                    "-uploadedDate",
		"limit":                   "10",
	} {
		if got := query.Get(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestListBuildsRejectsInvalidInputBeforeRequest(t *testing.T) {
	client := &fakeBuildsClient{getBuilds: func(context.Context, string, ...asc.BuildsOption) (*asc.BuildsResponse, error) {
		t.Fatal("ListBuilds() made a request")
		return nil, nil
	}}
	for _, input := range []ListBuildsInput{
		{},
		{AppID: "."},
		{AppID: ".."},
		{AppID: "app?cursor=escape"},
		{AppID: "app-1", BuildNumber: strings.Repeat("x", maxOperationBuildTextLength+1)},
		{AppID: "app-1", BuildNumber: "42\x1b[31m"},
		{AppID: "app-1", BuildNumber: "42\u202esecret"},
		{AppID: "app-1", ProcessingStates: []string{"valid"}},
		{AppID: "app-1", Sort: "createdDate"},
		{AppID: "app-1", Limit: 201},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/builds?filter[app]=other&cursor=next"},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/builds?filter[app]=app-1&cursor=next", Sort: "version"},
	} {
		if _, err := ListBuilds(context.Background(), client, input); err == nil {
			t.Fatalf("ListBuilds(%#v) error = nil", input)
		}
	}
}

func TestListBuildsRejectsTypedNilClient(t *testing.T) {
	var client *fakeBuildsClient
	if _, err := ListBuilds(context.Background(), client, ListBuildsInput{AppID: "app-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ListBuilds() error = %v, want required client", err)
	}
}

func TestValidateBuildsNextURL(t *testing.T) {
	tests := []struct {
		name    string
		nextURL string
		wantErr bool
	}{
		{"app collection", "https://api.appstoreconnect.apple.com/v1/apps/app-1/builds?cursor=next", false},
		{"top level collection", "/v1/builds?filter%5Bapp%5D=app-1&filter%5Bversion%5D=42&filter%5BprocessingState%5D=VALID%2CPROCESSING&filter%5Bexpired%5D=false&sort=-uploadedDate&limit=10&cursor=next", false},
		{"other host", "https://attacker.example/v1/apps/app-1/builds?cursor=next", true},
		{"userinfo", "https://user@api.appstoreconnect.apple.com/v1/apps/app-1/builds?cursor=next", true},
		{"fragment", "https://api.appstoreconnect.apple.com/v1/apps/app-1/builds?cursor=next#fragment", true},
		{"wrong app path", "/v1/apps/app-2/builds?cursor=next", true},
		{"encoded path", "/v1/apps/%61pp-1/builds?cursor=next", true},
		{"missing global app", "/v1/builds?cursor=next", true},
		{"wrong global app", "/v1/builds?filter%5Bapp%5D=app-2&cursor=next", true},
		{"unapproved include", "/v1/builds?filter%5Bapp%5D=app-1&include=app&cursor=next", true},
		{"duplicate app", "/v1/builds?filter%5Bapp%5D=app-1&filter%5Bapp%5D=app-1&cursor=next", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateBuildsNextURL(test.nextURL, "app-1")
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateBuildsNextURL(%q) error = %v, wantErr %v", test.nextURL, err, test.wantErr)
			}
		})
	}
}

func TestListBuildsPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeBuildsClient{getBuilds: func(gotCtx context.Context, _ string, _ ...asc.BuildsOption) (*asc.BuildsResponse, error) {
		if gotCtx != ctx {
			t.Fatal("operation replaced the request context")
		}
		return nil, gotCtx.Err()
	}}

	_, err := ListBuilds(ctx, client, ListBuildsInput{AppID: "app-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListBuilds() error = %v", err)
	}
}
