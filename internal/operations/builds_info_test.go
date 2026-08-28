package operations

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rudrankriyam/App-Store-Connect-CLI/internal/asc"
)

type fakeBuildInfoClient struct {
	getBuild    func(context.Context, string) (*asc.BuildResponse, error)
	getBuildApp func(context.Context, string) (*asc.AppResponse, error)
}

func (f *fakeBuildInfoClient) GetBuild(ctx context.Context, buildID string) (*asc.BuildResponse, error) {
	return f.getBuild(ctx, buildID)
}

func (f *fakeBuildInfoClient) GetBuildApp(ctx context.Context, buildID string) (*asc.AppResponse, error) {
	return f.getBuildApp(ctx, buildID)
}

func TestGetBuildInfoUsesTypedAppProofBeforeBuild(t *testing.T) {
	calls := make([]string, 0, 2)
	client := &fakeBuildInfoClient{
		getBuildApp: func(ctx context.Context, buildID string) (*asc.AppResponse, error) {
			if ctx != context.Background() || buildID != "build-1" {
				t.Fatalf("GetBuildApp(ctx, %q)", buildID)
			}
			calls = append(calls, "app")
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-1"}}, nil
		},
		getBuild: func(ctx context.Context, buildID string) (*asc.BuildResponse, error) {
			if ctx != context.Background() || buildID != "build-1" {
				t.Fatalf("GetBuild(ctx, %q)", buildID)
			}
			calls = append(calls, "build")
			return &asc.BuildResponse{Data: asc.Resource[asc.BuildAttributes]{Type: asc.ResourceTypeBuilds, ID: "build-1", Attributes: asc.BuildAttributes{Version: "42"}}}, nil
		},
	}

	response, err := GetBuildInfo(context.Background(), client, BuildInfoInput{AppID: "app-1", BuildID: "build-1"})
	if err != nil {
		t.Fatalf("GetBuildInfo() error: %v", err)
	}
	if response == nil || response.Data.ID != "build-1" || response.Data.Attributes.Version != "42" {
		t.Fatalf("GetBuildInfo() response = %#v", response)
	}
	if got, want := strings.Join(calls, ","), "app,build"; got != want {
		t.Fatalf("provider calls = %q, want %q", got, want)
	}
}

func TestGetBuildInfoRejectsInvalidInputBeforeProvider(t *testing.T) {
	client := &fakeBuildInfoClient{
		getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
			t.Fatal("GetBuildInfo() called GetBuildApp")
			return nil, nil
		},
		getBuild: func(context.Context, string) (*asc.BuildResponse, error) {
			t.Fatal("GetBuildInfo() called GetBuild")
			return nil, nil
		},
	}
	for _, input := range []BuildInfoInput{
		{}, {AppID: ".", BuildID: "build-1"}, {AppID: "app-1", BuildID: "."}, {AppID: "app-1", BuildID: ".."}, {AppID: "app-1", BuildID: "build?cursor=escape"},
	} {
		if _, err := GetBuildInfo(context.Background(), client, input); err == nil {
			t.Fatalf("GetBuildInfo(%#v) error = nil", input)
		}
	}
}

func TestGetBuildInfoRejectsTypedNilClient(t *testing.T) {
	var client *fakeBuildInfoClient
	if _, err := GetBuildInfo(context.Background(), client, BuildInfoInput{AppID: "app-1", BuildID: "build-1"}); err == nil || !strings.Contains(err.Error(), "client is required") {
		t.Fatalf("GetBuildInfo() error = %v, want required client", err)
	}
}

func TestGetBuildInfoFailsClosedWhenRelatedAppDoesNotMatch(t *testing.T) {
	client := &fakeBuildInfoClient{
		getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
			return &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-2"}}, nil
		},
		getBuild: func(context.Context, string) (*asc.BuildResponse, error) {
			t.Fatal("GetBuildInfo() called GetBuild after an app mismatch")
			return nil, nil
		},
	}
	if _, err := GetBuildInfo(context.Background(), client, BuildInfoInput{AppID: "app-1", BuildID: "build-1"}); err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Fatalf("GetBuildInfo() error = %v, want app mismatch", err)
	}
}

func TestGetBuildInfoFailsClosedOnMalformedProviderResponses(t *testing.T) {
	validApp := &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app-1"}}
	tests := []struct {
		name           string
		app            *asc.AppResponse
		build          *asc.BuildResponse
		wantBuildCalls int
	}{
		{name: "nil related app"},
		{name: "wrong related app type", app: &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeBuilds, ID: "app-1"}}},
		{name: "invalid related app ID", app: &asc.AppResponse{Data: asc.Resource[asc.AppAttributes]{Type: asc.ResourceTypeApps, ID: "app?invalid"}}},
		{name: "nil build", app: validApp, wantBuildCalls: 1},
		{name: "wrong build type", app: validApp, build: &asc.BuildResponse{Data: asc.Resource[asc.BuildAttributes]{Type: asc.ResourceTypeApps, ID: "build-1"}}, wantBuildCalls: 1},
		{name: "unexpected build ID", app: validApp, build: &asc.BuildResponse{Data: asc.Resource[asc.BuildAttributes]{Type: asc.ResourceTypeBuilds, ID: "build-2"}}, wantBuildCalls: 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			buildCalls := 0
			client := &fakeBuildInfoClient{
				getBuildApp: func(context.Context, string) (*asc.AppResponse, error) {
					return test.app, nil
				},
				getBuild: func(context.Context, string) (*asc.BuildResponse, error) {
					buildCalls++
					return test.build, nil
				},
			}

			if _, err := GetBuildInfo(context.Background(), client, BuildInfoInput{AppID: "app-1", BuildID: "build-1"}); err == nil {
				t.Fatal("GetBuildInfo() error = nil")
			}
			if buildCalls != test.wantBuildCalls {
				t.Fatalf("GetBuild() calls = %d, want %d", buildCalls, test.wantBuildCalls)
			}
		})
	}
}

func TestGetBuildInfoPropagatesCancellationToRelatedAppLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &fakeBuildInfoClient{
		getBuildApp: func(gotCtx context.Context, _ string) (*asc.AppResponse, error) {
			if gotCtx != ctx {
				t.Fatal("GetBuildInfo() replaced the request context")
			}
			return nil, gotCtx.Err()
		},
		getBuild: func(context.Context, string) (*asc.BuildResponse, error) {
			t.Fatal("GetBuildInfo() called GetBuild after cancelled related app lookup")
			return nil, nil
		},
	}
	_, err := GetBuildInfo(ctx, client, BuildInfoInput{AppID: "app-1", BuildID: "build-1"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetBuildInfo() error = %v", err)
	}
}
