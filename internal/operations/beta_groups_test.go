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

type fakeBetaGroupsClient struct {
	getGroups   func(context.Context, string, ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error)
	getGroup    func(context.Context, string) (*asc.BetaGroupResponse, error)
	getGroupApp func(context.Context, string) (*asc.AppResponse, error)
}

func (f *fakeBetaGroupsClient) GetBetaGroups(ctx context.Context, appID string, options ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error) {
	return f.getGroups(ctx, appID, options...)
}

func (f *fakeBetaGroupsClient) GetBetaGroup(ctx context.Context, groupID string) (*asc.BetaGroupResponse, error) {
	return f.getGroup(ctx, groupID)
}

func (f *fakeBetaGroupsClient) GetBetaGroupApp(ctx context.Context, groupID string) (*asc.AppResponse, error) {
	return f.getGroupApp(ctx, groupID)
}

func TestListBetaGroupsUsesExactAppCollection(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requestURL = request.URL
		return jsonResponse(`{"data":[{"type":"betaGroups","id":"group-1","attributes":{"name":"Internal"}}],"links":{}}`), nil
	})

	response, err := ListBetaGroups(context.Background(), client, ListBetaGroupsInput{AppID: "app-1", Limit: 10})
	if err != nil {
		t.Fatalf("ListBetaGroups() error = %v", err)
	}
	if len(response.Data) != 1 || response.Data[0].ID != "group-1" {
		t.Fatalf("ListBetaGroups() data = %#v", response.Data)
	}
	if requestURL == nil || requestURL.Path != "/v1/apps/app-1/betaGroups" || requestURL.Query().Get("limit") != "10" {
		t.Fatalf("request URL = %v", requestURL)
	}
	for _, disallowed := range []string{"filter[app]", "filter[isInternalGroup]", "filter[name]", "include", "fields[betaGroups]", "sort"} {
		if got := requestURL.Query().Get(disallowed); got != "" {
			t.Fatalf("unexpected %s = %q", disallowed, got)
		}
	}
}

func TestListBetaGroupsRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakeBetaGroupsClient{getGroups: func(context.Context, string, ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error) {
		t.Fatal("ListBetaGroups() made a provider request")
		return nil, nil
	}}
	for _, input := range []ListBetaGroupsInput{
		{},
		{AppID: "."},
		{AppID: "app?cursor=escape"},
		{AppID: "app-1", Limit: 201},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/apps/app-2/betaGroups?cursor=next"},
		{AppID: "app-1", NextURL: "https://api.appstoreconnect.apple.com/v1/apps/app-1/betaGroups?cursor=next", Limit: 1},
	} {
		if _, err := ListBetaGroups(context.Background(), client, input); err == nil {
			t.Fatalf("ListBetaGroups(%#v) error = nil", input)
		}
	}
}

func TestValidateBetaGroupsNextURL(t *testing.T) {
	for _, test := range []struct {
		name    string
		nextURL string
		wantErr bool
	}{
		{"exact ASC collection", "https://api.appstoreconnect.apple.com/v1/apps/app-1/betaGroups?limit=10&cursor=next", false},
		{"relative exact ASC collection", "/v1/apps/app-1/betaGroups?cursor=next", false},
		{"other host", "https://attacker.example/v1/apps/app-1/betaGroups?cursor=next", true},
		{"userinfo", "https://user@api.appstoreconnect.apple.com/v1/apps/app-1/betaGroups?cursor=next", true},
		{"fragment", "https://api.appstoreconnect.apple.com/v1/apps/app-1/betaGroups?cursor=next#fragment", true},
		{"wrong app path", "/v1/apps/app-2/betaGroups?cursor=next", true},
		{"encoded path", "/v1/apps/%61pp-1/betaGroups?cursor=next", true},
		{"missing cursor", "/v1/apps/app-1/betaGroups?limit=10", true},
		{"unapproved filter", "/v1/apps/app-1/betaGroups?filter%5Bname%5D=secret&cursor=next", true},
		{"duplicate cursor", "/v1/apps/app-1/betaGroups?cursor=one&cursor=two", true},
		{"invalid limit", "/v1/apps/app-1/betaGroups?limit=201&cursor=next", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateBetaGroupsNextURL(test.nextURL, "app-1")
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateBetaGroupsNextURL(%q) error = %v, wantErr %v", test.nextURL, err, test.wantErr)
			}
		})
	}
}

func TestViewBetaGroupUsesAppProofBeforeDetail(t *testing.T) {
	requests := make([]string, 0, 2)
	client := newOperationTestClient(t, func(request *http.Request) (*http.Response, error) {
		requests = append(requests, request.URL.Path)
		switch request.URL.Path {
		case "/v1/betaGroups/group-1/app":
			return jsonResponse(`{"data":{"type":"apps","id":"app-1","attributes":{"name":"APP_CANARY"}}}`), nil
		case "/v1/betaGroups/group-1":
			return jsonResponse(`{"data":{"type":"betaGroups","id":"group-1","attributes":{"name":"Internal"}}}`), nil
		default:
			return jsonResponse(`{"error":"unexpected"}`), nil
		}
	})

	response, err := ViewBetaGroup(context.Background(), client, ViewBetaGroupInput{AppID: "app-1", GroupID: "group-1"})
	if err != nil {
		t.Fatalf("ViewBetaGroup() error = %v", err)
	}
	if response.Data.ID != "group-1" {
		t.Fatalf("ViewBetaGroup() response = %#v", response)
	}
	if got, want := strings.Join(requests, ","), "/v1/betaGroups/group-1/app,/v1/betaGroups/group-1"; got != want {
		t.Fatalf("provider request order = %q, want %q", got, want)
	}
}

func TestViewBetaGroupFailsClosedOnOwnershipOrDetailMismatch(t *testing.T) {
	validApp := &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-1"}}
	validGroup := &asc.BetaGroupResponse{Data: asc.Resource[asc.BetaGroupAttributes]{Type: asc.ResourceTypeBetaGroups, ID: "group-1"}}
	for _, test := range []struct {
		name  string
		app   *asc.AppResponse
		group *asc.BetaGroupResponse
	}{
		{"missing app", nil, validGroup},
		{"wrong app type", &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeBuilds, ID: "app-1"}}, validGroup},
		{"wrong app ID", &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-2"}}, validGroup},
		{"missing detail", validApp, nil},
		{"wrong detail type", validApp, &asc.BetaGroupResponse{Data: asc.Resource[asc.BetaGroupAttributes]{Type: asc.ResourceTypeBuilds, ID: "group-1"}}},
		{"wrong detail ID", validApp, &asc.BetaGroupResponse{Data: asc.Resource[asc.BetaGroupAttributes]{Type: asc.ResourceTypeBetaGroups, ID: "group-2"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &fakeBetaGroupsClient{
				getGroupApp: func(context.Context, string) (*asc.AppResponse, error) { return test.app, nil },
				getGroup:    func(context.Context, string) (*asc.BetaGroupResponse, error) { return test.group, nil },
			}
			if _, err := ViewBetaGroup(context.Background(), client, ViewBetaGroupInput{AppID: "app-1", GroupID: "group-1"}); err == nil {
				t.Fatal("ViewBetaGroup() error = nil")
			}
		})
	}
}

func TestBetaGroupOperationsPropagateCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeBetaGroupsClient{getGroups: func(gotCtx context.Context, _ string, _ ...asc.BetaGroupsOption) (*asc.BetaGroupsResponse, error) {
		if gotCtx != ctx {
			t.Fatal("operation replaced the request context")
		}
		return nil, gotCtx.Err()
	}}
	_, err := ListBetaGroups(ctx, client, ListBetaGroupsInput{AppID: "app-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListBetaGroups() error = %v", err)
	}
}

func TestBetaGroupOperationsRejectTypedNilClients(t *testing.T) {
	var client *fakeBetaGroupsClient
	if _, err := ListBetaGroups(context.Background(), client, ListBetaGroupsInput{AppID: "app-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ListBetaGroups() error = %v", err)
	}
	if _, err := ViewBetaGroup(context.Background(), client, ViewBetaGroupInput{AppID: "app-1", GroupID: "group-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("ViewBetaGroup() error = %v", err)
	}
}
