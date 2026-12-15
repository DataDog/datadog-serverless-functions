// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package httpclient

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/http"
	"time"
)

const (
	maxAttempts   = 4
	baseBackoff   = time.Second
	backoffJitter = 0.10
)

type RoundTripperFunc func(*http.Request) (*http.Response, error)

func (f RoundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func NewRetryer(next http.RoundTripper) RoundTripperFunc {
	return func(req *http.Request) (*http.Response, error) {
		var resp *http.Response
		var err error

		for attempt := range maxAttempts {
			if attempt > 0 && req.GetBody != nil {
				req.Body, err = req.GetBody()
				if err != nil {
					return nil, fmt.Errorf("get body: %w", err)
				}
			}

			resp, err = next.RoundTrip(req)
			if err != nil {
				if attempt < maxAttempts-1 {
					backoff(req.Context(), attempt)
				}
				continue
			}

			if retryable(resp.StatusCode) && attempt < maxAttempts-1 {
				DrainClose(resp)
				backoff(req.Context(), attempt)
				continue
			}

			return resp, nil
		}

		return resp, err
	}
}

func retryable(statusCode int) bool {
	switch statusCode {
	case http.StatusTooManyRequests,
		http.StatusRequestTimeout,
		http.StatusInternalServerError,
		http.StatusGatewayTimeout,
		http.StatusServiceUnavailable:
		return true
	default:
		return false
	}
}

func backoff(ctx context.Context, attempt int) {
	select {
	case <-ctx.Done():
		return
	default:
	}

	duration := time.Duration(1<<attempt) * baseBackoff
	jitter := float64(duration) * backoffJitter * (2*rand.Float64() - 1)
	duration += time.Duration(jitter)

	select {
	case <-time.After(duration):
	case <-ctx.Done():
	}
}
