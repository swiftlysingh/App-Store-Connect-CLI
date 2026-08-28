package asc

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestNewClientFromPEMWithTimeoutAndResponseBodyLimits(t *testing.T) {
	client, err := NewClientFromPEMWithTimeoutAndResponseBodyLimits(
		"KEY123",
		"ISS456",
		mustGenerateECDSAPEM(t),
		time.Second,
		8,
		4,
	)
	if err != nil {
		t.Fatalf("NewClientFromPEMWithTimeoutAndResponseBodyLimits() error = %v", err)
	}
	if client.maxResponseBodyBytes != 8 || client.maxErrorResponseBodyBytes != 4 {
		t.Fatalf("response body limits = (%d, %d), want (8, 4)", client.maxResponseBodyBytes, client.maxErrorResponseBodyBytes)
	}

	pemBytes := []byte(mustGenerateECDSAPEM(t))
	byteClient, err := NewClientFromPEMBytesWithTimeoutAndResponseBodyLimits("KEY123", "ISS456", pemBytes, time.Second, 8, 4)
	if err != nil {
		t.Fatalf("NewClientFromPEMBytesWithTimeoutAndResponseBodyLimits() error = %v", err)
	}
	if byteClient.maxResponseBodyBytes != 8 || byteClient.maxErrorResponseBodyBytes != 4 {
		t.Fatalf("byte response body limits = (%d, %d), want (8, 4)", byteClient.maxResponseBodyBytes, byteClient.maxErrorResponseBodyBytes)
	}

	unbounded, err := NewClientFromPEMWithTimeout("KEY123", "ISS456", mustGenerateECDSAPEM(t), time.Second)
	if err != nil {
		t.Fatalf("NewClientFromPEMWithTimeout() error = %v", err)
	}
	if unbounded.maxResponseBodyBytes != 0 || unbounded.maxErrorResponseBodyBytes != 0 {
		t.Fatalf("default response body limits = (%d, %d), want (0, 0)", unbounded.maxResponseBodyBytes, unbounded.maxErrorResponseBodyBytes)
	}

	for _, limits := range [][2]int64{{0, 1}, {1, 0}, {-1, 1}, {1, -1}} {
		if _, err := NewClientFromPEMWithTimeoutAndResponseBodyLimits("KEY123", "ISS456", "not-read", time.Second, limits[0], limits[1]); err == nil {
			t.Fatalf("NewClientFromPEMWithTimeoutAndResponseBodyLimits(%d, %d) error = nil", limits[0], limits[1])
		}
	}
}

func TestWithRetriesDisabledMakesOneRequest(t *testing.T) {
	client, err := NewClientFromPEMWithTimeoutAndResponseBodyLimits(
		"KEY123",
		"ISS456",
		mustGenerateECDSAPEM(t),
		time.Second,
		8,
		4,
	)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	requests := 0
	client.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		return &http.Response{
			StatusCode:    http.StatusInternalServerError,
			ContentLength: 2,
			Body:          io.NopCloser(strings.NewReader("{}")),
		}, nil
	})}

	if _, err := client.GetApps(WithRetriesDisabled(context.Background())); err == nil {
		t.Fatal("GetApps() error = nil for provider failure")
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want retries disabled", requests)
	}
}

func TestClientResponseBodyLimitsRejectDeclaredSizeBeforeRead(t *testing.T) {
	for _, test := range []struct {
		name       string
		statusCode int
		successCap int64
		errorCap   int64
	}{
		{name: "success", statusCode: http.StatusOK, successCap: 4, errorCap: 2},
		{name: "error", statusCode: http.StatusBadRequest, successCap: 8, errorCap: 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := &trackingReadCloser{Reader: strings.NewReader("12345")}
			client := newResponseBodyLimitedTestClient(t, test.successCap, test.errorCap, &http.Response{
				StatusCode:    test.statusCode,
				ContentLength: 5,
				Body:          body,
			})

			_, err := client.doOnce(context.Background(), http.MethodGet, "/v1/apps", nil)
			if !errors.Is(err, ErrResponseBodyTooLarge) {
				t.Fatalf("doOnce() error = %v, want ErrResponseBodyTooLarge", err)
			}
			if body.reads != 0 {
				t.Fatalf("response body reads = %d, want 0", body.reads)
			}
		})
	}
}

func TestClientResponseBodyLimitsRejectUndeclaredSize(t *testing.T) {
	for _, test := range []struct {
		name       string
		statusCode int
		successCap int64
		errorCap   int64
		body       string
		wantRead   int
	}{
		{name: "success", statusCode: http.StatusOK, successCap: 4, errorCap: 2, body: "12345", wantRead: 5},
		{name: "error", statusCode: http.StatusBadRequest, successCap: 8, errorCap: 2, body: "123", wantRead: 3},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := &trackingReadCloser{Reader: strings.NewReader(test.body)}
			client := newResponseBodyLimitedTestClient(t, test.successCap, test.errorCap, &http.Response{
				StatusCode:    test.statusCode,
				ContentLength: -1,
				Body:          body,
			})

			_, err := client.doOnce(context.Background(), http.MethodGet, "/v1/apps", nil)
			if !errors.Is(err, ErrResponseBodyTooLarge) {
				t.Fatalf("doOnce() error = %v, want ErrResponseBodyTooLarge", err)
			}
			if body.bytesRead != test.wantRead {
				t.Fatalf("response body bytes read = %d, want %d", body.bytesRead, test.wantRead)
			}
		})
	}
}

func newResponseBodyLimitedTestClient(t *testing.T, successCap, errorCap int64, response *http.Response) *Client {
	t.Helper()
	client, err := NewClientFromPEMWithTimeoutAndResponseBodyLimits(
		"KEY123",
		"ISS456",
		mustGenerateECDSAPEM(t),
		time.Second,
		successCap,
		errorCap,
	)
	if err != nil {
		t.Fatalf("new bounded client: %v", err)
	}
	client.httpClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response, nil
	})}
	return client
}

type trackingReadCloser struct {
	io.Reader
	reads     int
	bytesRead int
}

func (r *trackingReadCloser) Read(values []byte) (int, error) {
	r.reads++
	count, err := r.Reader.Read(values)
	r.bytesRead += count
	return count, err
}

func (r *trackingReadCloser) Close() error { return nil }
