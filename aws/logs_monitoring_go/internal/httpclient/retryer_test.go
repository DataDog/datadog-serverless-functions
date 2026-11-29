// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package httpclient

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRetryer(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		retriableCalls int
		finalStatus    int
		wantCalls      int
	}{
		"one success": {
			finalStatus: http.StatusAccepted,
			wantCalls:   1,
		},
		"two retriable, one success": {
			retriableCalls: 2,
			finalStatus:    http.StatusAccepted,
			wantCalls:      3,
		},
		"all retries exhausted": {
			retriableCalls: maxAttempts,
			finalStatus:    http.StatusAccepted,
			wantCalls:      maxAttempts,
		},
		"non-retryable error": {
			finalStatus: http.StatusUnauthorized,
			wantCalls:   1,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://test", io.NopCloser(strings.NewReader("")))
				require.NoError(t, err)

				var callCount int
				next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
					status := tc.finalStatus
					if callCount < tc.retriableCalls {
						status = http.StatusServiceUnavailable
					}
					callCount++
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
				})

				r := NewRetryer(next)
				_, err = r.RoundTrip(req)

				assert.Equal(t, tc.wantCalls, callCount)
				assert.NoError(t, err)
			})
		})
	}
}

func TestRetryable(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		statusCode int
		want       bool
	}{
		"too many requests":     {statusCode: http.StatusTooManyRequests, want: true},
		"request timeout":       {statusCode: http.StatusRequestTimeout, want: true},
		"internal server error": {statusCode: http.StatusInternalServerError, want: true},
		"gateway timeout":       {statusCode: http.StatusGatewayTimeout, want: true},
		"service unavailable":   {statusCode: http.StatusServiceUnavailable, want: true},
		"ok":                    {statusCode: http.StatusOK, want: false},
		"unauthorized":          {statusCode: http.StatusUnauthorized, want: false},
		"not found":             {statusCode: http.StatusNotFound, want: false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tc.want, retryable(tc.statusCode))
		})
	}
}
