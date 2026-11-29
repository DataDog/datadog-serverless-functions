// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package httpclient

import (
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGzipRoundTripper_Compresses(t *testing.T) {
	t.Parallel()

	const payload = "hello gzip world"

	var got *http.Request
	next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		got = req
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})

	rt := NewGzipRoundTripper(gzip.DefaultCompression, next)

	req, err := http.NewRequest(http.MethodPost, "http://test", strings.NewReader(payload))
	require.NoError(t, err)

	_, err = rt.RoundTrip(req)
	require.NoError(t, err)

	assert.Equal(t, "gzip", got.Header.Get("Content-Encoding"))

	gr, err := gzip.NewReader(got.Body)
	require.NoError(t, err)
	decompressed, err := io.ReadAll(gr)
	require.NoError(t, err)
	assert.Equal(t, payload, string(decompressed))
}

func TestGzipRoundTripper_GetBodyReplaysSameBytes(t *testing.T) {
	t.Parallel()

	var got *http.Request
	next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		got = req
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})

	rt := NewGzipRoundTripper(gzip.DefaultCompression, next)

	req, err := http.NewRequest(http.MethodPost, "http://test", strings.NewReader("retry me"))
	require.NoError(t, err)

	_, err = rt.RoundTrip(req)
	require.NoError(t, err)

	first, err := got.GetBody()
	require.NoError(t, err)
	firstBytes, err := io.ReadAll(first)
	require.NoError(t, err)

	second, err := got.GetBody()
	require.NoError(t, err)
	secondBytes, err := io.ReadAll(second)
	require.NoError(t, err)

	assert.Equal(t, firstBytes, secondBytes)
	assert.NotEmpty(t, firstBytes)
}

func TestNewGzipRoundTripper_BypassesOnNoCompression(t *testing.T) {
	t.Parallel()

	var got *http.Request
	next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		got = req
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})

	rt := NewGzipRoundTripper(gzip.NoCompression, next)

	const payload = "untouched"
	req, err := http.NewRequest(http.MethodPost, "http://test", strings.NewReader(payload))
	require.NoError(t, err)

	_, err = rt.RoundTrip(req)
	require.NoError(t, err)

	assert.Empty(t, got.Header.Get("Content-Encoding"))

	body, err := io.ReadAll(got.Body)
	require.NoError(t, err)
	assert.Equal(t, payload, string(body))
}

func TestGzipRoundTripper_NilBodyPassesThrough(t *testing.T) {
	t.Parallel()

	var got *http.Request
	next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		got = req
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})

	rt := NewGzipRoundTripper(gzip.DefaultCompression, next)

	req, err := http.NewRequest(http.MethodGet, "http://test", nil)
	require.NoError(t, err)

	_, err = rt.RoundTrip(req)
	require.NoError(t, err)

	assert.Same(t, req, got)
	assert.Empty(t, got.Header.Get("Content-Encoding"))
}
