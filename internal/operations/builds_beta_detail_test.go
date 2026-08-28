package operations

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

type fakeBuildBetaDetailClient struct {
	getBuildApp        func(context.Context, string) (*asc.AppResponse, error)
	getBuildBetaDetail func(context.Context, string) (*asc.BuildBetaDetailResponse, error)
}

func (f *fakeBuildBetaDetailClient) GetBuildApp(ctx context.Context, buildID string) (*asc.AppResponse, error) {
	return f.getBuildApp(ctx, buildID)
}

func (f *fakeBuildBetaDetailClient) GetBuildBuildBetaDetail(ctx context.Context, buildID string) (*asc.BuildBetaDetailResponse, error) {
	return f.getBuildBetaDetail(ctx, buildID)
}

func TestGetBuildBetaDetailUsesAppProofBeforeDetail(t *testing.T) {
	calls := make([]string, 0, 2)
	client := &fakeBuildBetaDetailClient{
		getBuildApp: func(ctx context.Context, buildID string) (*asc.AppResponse, error) {
			if ctx != context.Background() || buildID != "build-1" {
				t.Fatalf("GetBuildApp(ctx, %q)", buildID)
			}
			calls = append(calls, "app")
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-1"}}, nil
		},
		getBuildBetaDetail: func(ctx context.Context, buildID string) (*asc.BuildBetaDetailResponse, error) {
			if ctx != context.Background() || buildID != "build-1" {
				t.Fatalf("GetBuildBuildBetaDetail(ctx, %q)", buildID)
			}
			calls = append(calls, "detail")
			return &asc.BuildBetaDetailResponse{Data: asc.Resource[asc.BuildBetaDetailAttributes]{
				Type: asc.ResourceTypeBuildBetaDetails,
				ID:   "detail-1",
				Attributes: asc.BuildBetaDetailAttributes{
					AutoNotifyEnabled:  true,
					InternalBuildState: "PROCESSING",
					ExternalBuildState: "READY_FOR_TESTING",
				},
			}}, nil
		},
	}

	response, err := GetBuildBetaDetail(context.Background(), client, BuildBetaDetailInput{AppID: "app-1", BuildID: "build-1"})
	if err != nil {
		t.Fatalf("GetBuildBetaDetail() error: %v", err)
	}
	if response == nil || response.Data.ID != "detail-1" || !response.Data.Attributes.AutoNotifyEnabled {
		t.Fatalf("GetBuildBetaDetail() response = %#v", response)
	}
	if got, want := strings.Join(calls, ","), "app,detail"; got != want {
		t.Fatalf("provider calls = %q, want %q", got, want)
	}
}

func TestGetBuildBetaDetailRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakeBuildBetaDetailClient{
		getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
			t.Fatal("GetBuildBetaDetail() called GetBuildApp")
			return nil, nil
		},
		getBuildBetaDetail: func(context.Context, string) (*asc.BuildBetaDetailResponse, error) {
			t.Fatal("GetBuildBetaDetail() called GetBuildBuildBetaDetail")
			return nil, nil
		},
	}
	for _, input := range []BuildBetaDetailInput{
		{}, {AppID: ".", BuildID: "build-1"}, {AppID: "app-1", BuildID: "."}, {AppID: "app-1", BuildID: ".."}, {AppID: "app-1", BuildID: "build?cursor=escape"},
	} {
		if _, err := GetBuildBetaDetail(context.Background(), client, input); err == nil {
			t.Fatalf("GetBuildBetaDetail(%#v) error = nil", input)
		}
	}
}

func TestGetBuildBetaDetailRejectsTypedNilClient(t *testing.T) {
	var client *fakeBuildBetaDetailClient
	if _, err := GetBuildBetaDetail(context.Background(), client, BuildBetaDetailInput{AppID: "app-1", BuildID: "build-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("GetBuildBetaDetail() error = %v, want required client", err)
	}
}

func TestGetBuildBetaDetailFailsClosedWhenRelatedAppDoesNotMatch(t *testing.T) {
	client := &fakeBuildBetaDetailClient{
		getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-2"}}, nil
		},
		getBuildBetaDetail: func(context.Context, string) (*asc.BuildBetaDetailResponse, error) {
			t.Fatal("GetBuildBetaDetail() called detail lookup after an app mismatch")
			return nil, nil
		},
	}
	if _, err := GetBuildBetaDetail(context.Background(), client, BuildBetaDetailInput{AppID: "app-1", BuildID: "build-1"}); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Fatalf("GetBuildBetaDetail() error = %v, want app mismatch", err)
	}
}

func TestGetBuildBetaDetailFailsClosedOnMalformedProviderResponses(t *testing.T) {
	validApp := &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-1"}}
	tests := []struct {
		name            string
		app             *asc.AppResponse
		detail          *asc.BuildBetaDetailResponse
		wantDetailCalls int
	}{
		{name: "nil related app"},
		{name: "wrong related app type", app: &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeBuilds, ID: "app-1"}}},
		{name: "invalid related app ID", app: &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app?invalid"}}},
		{name: "nil detail", app: validApp, wantDetailCalls: 1},
		{name: "wrong detail type", app: validApp, detail: &asc.BuildBetaDetailResponse{Data: asc.Resource[asc.BuildBetaDetailAttributes]{Type: asc.ResourceTypeBuilds, ID: "detail-1"}}, wantDetailCalls: 1},
		{name: "invalid detail ID", app: validApp, detail: &asc.BuildBetaDetailResponse{Data: asc.Resource[asc.BuildBetaDetailAttributes]{Type: asc.ResourceTypeBuildBetaDetails, ID: "detail?invalid"}}, wantDetailCalls: 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			detailCalls := 0
			client := &fakeBuildBetaDetailClient{
				getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
					return test.app, nil
				},
				getBuildBetaDetail: func(context.Context, string) (*asc.BuildBetaDetailResponse, error) {
					detailCalls++
					return test.detail, nil
				},
			}

			if _, err := GetBuildBetaDetail(context.Background(), client, BuildBetaDetailInput{AppID: "app-1", BuildID: "build-1"}); err == nil {
				t.Fatal("GetBuildBetaDetail() error = nil")
			}
			if detailCalls != test.wantDetailCalls {
				t.Fatalf("GetBuildBuildBetaDetail() calls = %d, want %d", detailCalls, test.wantDetailCalls)
			}
		})
	}
}

func TestGetBuildBetaDetailPropagatesCancellationToRelatedAppLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeBuildBetaDetailClient{
		getBuildApp: func(gotCtx context.Context, _ string) (*asc.AppResponse, error) {
			if gotCtx != ctx {
				t.Fatal("GetBuildBetaDetail() replaced the request context")
			}
			return nil, gotCtx.Err()
		},
		getBuildBetaDetail: func(context.Context, string) (*asc.BuildBetaDetailResponse, error) {
			t.Fatal("GetBuildBetaDetail() called detail lookup after cancelled related app lookup")
			return nil, nil
		},
	}
	_, err := GetBuildBetaDetail(ctx, client, BuildBetaDetailInput{AppID: "app-1", BuildID: "build-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetBuildBetaDetail() error = %v", err)
	}
}
