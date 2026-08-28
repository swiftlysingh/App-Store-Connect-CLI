package operations

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

type fakeAppsClient struct {
	getApps           func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error)
	getAppWithOptions func(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error)
}

func (f *fakeAppsClient) GetApps(ctx context.Context, opts ...asc.AppsOption) (*asc.AppsResponse, error) {
	return f.getApps(ctx, opts...)
}

func (f *fakeAppsClient) GetAppWithOptions(ctx context.Context, id string, opts ...asc.AppOption) (*asc.AppResponse, error) {
	return f.getAppWithOptions(ctx, id, opts...)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newOperationTestClient(t *testing.T, roundTrip roundTripFunc) *asc.Client {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate private key: %v", err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal private key: %v", err)
	}
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded})

	client, err := asc.NewClientFromPEMWithHTTPClient("KEY123", "issuer", string(privateKey), &http.Client{Transport: roundTrip, Timeout: time.Second})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return client
}

func jsonResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestListAppsBuildsTypedRequest(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(req *http.Request) (*http.Response, error) {
		requestURL = req.URL
		return jsonResponse(`{"data":[{"type":"apps","id":"app-1","attributes":{"name":"One","bundleId":"com.example.one","sku":"ONE"}}],"links":{}}`), nil
	})

	result, err := ListApps(context.Background(), client, ListAppsInput{
		BundleIDs:     []string{"com.example.one"},
		Sort:          "name",
		Limit:         10,
		AppInfoFields: []string{"kidsAgeBand"},
	})
	if err != nil {
		t.Fatalf("ListApps() error: %v", err)
	}
	if len(result.Data) != 1 || result.Data[0].ID != "app-1" {
		t.Fatalf("ListApps() data = %#v", result.Data)
	}
	if requestURL == nil || requestURL.Path != "/v1/apps" {
		t.Fatalf("request URL = %v", requestURL)
	}
	query := requestURL.Query()
	if got := query.Get("filter[bundleId]"); got != "com.example.one" {
		t.Fatalf("filter[bundleId] = %q", got)
	}
	if got := query.Get("sort"); got != "name" {
		t.Fatalf("sort = %q", got)
	}
	if got := query.Get("limit"); got != "10" {
		t.Fatalf("limit = %q", got)
	}
	if got := query.Get("fields[appInfos]"); got != "kidsAgeBand" {
		t.Fatalf("fields[appInfos] = %q", got)
	}
	if got := query.Get("include"); got != "appInfos" {
		t.Fatalf("include = %q", got)
	}
}

func TestListAppsBuildsScopedIDFilter(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(req *http.Request) (*http.Response, error) {
		requestURL = req.URL
		return jsonResponse(`{"data":[],"links":{}}`), nil
	})

	if _, err := ListApps(context.Background(), client, ListAppsInput{IDs: []string{"app-1", "app-2"}, Limit: 1}); err != nil {
		t.Fatalf("ListApps() error = %v", err)
	}
	if requestURL == nil {
		t.Fatal("ListApps() did not make a request")
	}
	if got := requestURL.Query().Get("filter[id]"); got != "app-1,app-2" {
		t.Fatalf("filter[id] = %q, want scoped IDs", got)
	}
}

func TestListAppsRejectsUnsafeScopedIDBeforeRequest(t *testing.T) {
	client := &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
		t.Fatal("ListApps() made a request for an unsafe ID")
		return nil, nil
	}}
	for _, id := range []string{"app?cursor=escape", "app\n1", "app,1"} {
		t.Run(id, func(t *testing.T) {
			if _, err := ListApps(context.Background(), client, ListAppsInput{IDs: []string{id}, Limit: 1}); err == nil {
				t.Fatal("ListApps() error = nil")
			}
		})
	}
}

func TestListAppsRejectsNextURLWithFilters(t *testing.T) {
	client := &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}}

	_, err := ListApps(context.Background(), client, ListAppsInput{
		NextURL:   "https://api.appstoreconnect.apple.com/v1/apps?cursor=next",
		BundleIDs: []string{"com.example.one"},
	})
	if err == nil || !strings.Contains(err.Error(), "next_url cannot be combined with bundle_ids") {
		t.Fatalf("ListApps() error = %v", err)
	}
}

func TestListAppsRejectsNextURLForAnotherEndpoint(t *testing.T) {
	client := &fakeAppsClient{getApps: func(context.Context, ...asc.AppsOption) (*asc.AppsResponse, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}}

	_, err := ListApps(context.Background(), client, ListAppsInput{
		NextURL: "https://api.appstoreconnect.apple.com/v1/users?cursor=next",
	})
	if err == nil || !strings.Contains(err.Error(), "next_url must identify /v1/apps") {
		t.Fatalf("ListApps() error = %v", err)
	}
}

func TestValidateAppsNextURL(t *testing.T) {
	tests := []struct {
		name    string
		nextURL string
		wantErr bool
	}{
		{"absolute ASC URL", "https://api.appstoreconnect.apple.com/v1/apps?cursor=next", false},
		{"absolute path", "/v1/apps?cursor=next", false},
		{"other host", "https://attacker.example/v1/apps?cursor=next", true},
		{"other endpoint", "https://api.appstoreconnect.apple.com/v1/users?cursor=next", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := ValidateAppsNextURL(test.nextURL)
			if (err != nil) != test.wantErr {
				t.Fatalf("ValidateAppsNextURL(%q) error = %v, wantErr %v", test.nextURL, err, test.wantErr)
			}
		})
	}
}

func TestListAppsPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeAppsClient{getApps: func(gotCtx context.Context, _ ...asc.AppsOption) (*asc.AppsResponse, error) {
		if gotCtx != ctx {
			t.Fatal("operation replaced the request context")
		}
		return nil, gotCtx.Err()
	}}

	_, err := ListApps(ctx, client, ListAppsInput{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListApps() error = %v", err)
	}
}

func TestListAppsPaginatesWithoutCLIState(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	client := newOperationTestClient(t, func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		requests = append(requests, req.URL.String())
		requestNumber := len(requests)
		mu.Unlock()

		if requestNumber == 1 {
			return jsonResponse(`{"data":[{"type":"apps","id":"app-1","attributes":{"name":"One","bundleId":"com.example.one","sku":"ONE"}}],"links":{"next":"https://api.appstoreconnect.apple.com/v1/apps?cursor=next"}}`), nil
		}
		return jsonResponse(`{"data":[{"type":"apps","id":"app-2","attributes":{"name":"Two","bundleId":"com.example.two","sku":"TWO"}}],"links":{}}`), nil
	})

	result, err := ListApps(context.Background(), client, ListAppsInput{Paginate: true})
	if err != nil {
		t.Fatalf("ListApps() error: %v", err)
	}
	if len(result.Data) != 2 {
		t.Fatalf("ListApps() returned %d apps", len(result.Data))
	}
	if result.Links.Next != "" {
		t.Fatalf("ListApps() next link = %q", result.Links.Next)
	}
	if len(requests) != 2 || !strings.Contains(requests[1], "cursor=next") {
		t.Fatalf("requests = %#v", requests)
	}
}

func TestListAppsRejectsProviderNextURLForAnotherEndpoint(t *testing.T) {
	requests := 0
	client := newOperationTestClient(t, func(req *http.Request) (*http.Response, error) {
		requests++
		return jsonResponse(`{"data":[],"links":{"next":"https://api.appstoreconnect.apple.com/v1/users?cursor=next"}}`), nil
	})

	_, err := ListApps(context.Background(), client, ListAppsInput{Paginate: true})
	if err == nil || !strings.Contains(err.Error(), "next_url must identify /v1/apps") {
		t.Fatalf("ListApps() error = %v", err)
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
}

func TestViewAppBuildsTypedRequest(t *testing.T) {
	var requestURL *url.URL
	client := newOperationTestClient(t, func(req *http.Request) (*http.Response, error) {
		requestURL = req.URL
		return jsonResponse(`{"data":{"type":"apps","id":"app-1","attributes":{"name":"One","bundleId":"com.example.one","sku":"ONE"}},"links":{}}`), nil
	})

	result, err := ViewApp(context.Background(), client, ViewAppInput{
		ID:                      " app-1 ",
		SubscriptionGroupFields: []string{"versions"},
	})
	if err != nil {
		t.Fatalf("ViewApp() error: %v", err)
	}
	if result.Data.ID != "app-1" {
		t.Fatalf("ViewApp() data = %#v", result.Data)
	}
	if requestURL == nil || requestURL.Path != "/v1/apps/app-1" {
		t.Fatalf("request URL = %v", requestURL)
	}
	if got := requestURL.Query().Get("include"); got != "subscriptionGroups" {
		t.Fatalf("include = %q", got)
	}
}

func TestViewAppRequiresID(t *testing.T) {
	client := &fakeAppsClient{getAppWithOptions: func(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}}

	_, err := ViewApp(context.Background(), client, ViewAppInput{})
	if err == nil || !strings.Contains(err.Error(), "id is required") {
		t.Fatalf("ViewApp() error = %v", err)
	}
}

func TestViewAppRejectsUnsafeID(t *testing.T) {
	client := &fakeAppsClient{getAppWithOptions: func(context.Context, string, ...asc.AppOption) (*asc.AppResponse, error) {
		t.Fatal("unexpected request")
		return nil, nil
	}}

	_, err := ViewApp(context.Background(), client, ViewAppInput{ID: "app-1/builds"})
	if err == nil || !strings.Contains(err.Error(), "single path segment") {
		t.Fatalf("ViewApp() error = %v", err)
	}
}
