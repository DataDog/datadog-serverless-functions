// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package httpclient

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGzipper_RoundTrip(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		body             io.Reader
		compressionLevel int
		wantBypass       bool
		wantPayload      string
	}{
		"compresses and sets headers": {
			body:             strings.NewReader("hello gzip world"),
			compressionLevel: gzip.DefaultCompression,
			wantPayload:      "hello gzip world",
		},
		"bypasses on no compression": {
			body:             strings.NewReader("untouched"),
			compressionLevel: gzip.NoCompression,
			wantBypass:       true,
		},
		"nil body passes through": {
			body:             nil,
			compressionLevel: gzip.DefaultCompression,
			wantBypass:       true,
		},
		"body without GetBody passes through": {
			body:             io.NopCloser(strings.NewReader("untouched")),
			compressionLevel: gzip.DefaultCompression,
			wantBypass:       true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var got *http.Request
			next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				got = req
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
			})

			rt := NewGzipper(tc.compressionLevel, next)

			method := http.MethodPost
			if tc.body == nil {
				method = http.MethodGet
			}
			req, err := http.NewRequest(method, "http://test", tc.body)
			require.NoError(t, err)

			_, err = rt.RoundTrip(req)
			require.NoError(t, err)

			if tc.wantBypass {
				assert.Same(t, req, got)
				assert.Empty(t, got.Header.Get("Content-Encoding"))
				return
			}

			assert.Equal(t, "gzip", got.Header.Get("Content-Encoding"))

			compressed, err := io.ReadAll(got.Body)
			require.NoError(t, err)
			assert.Equal(t, int64(len(compressed)), got.ContentLength)

			gr, err := gzip.NewReader(bytes.NewReader(compressed))
			require.NoError(t, err)
			decompressed, err := io.ReadAll(gr)
			require.NoError(t, err)
			assert.Equal(t, tc.wantPayload, string(decompressed))
		})
	}

	t.Run("GetBody replays the original payload, not just the same bytes twice", func(t *testing.T) {
		t.Parallel()

		var got *http.Request
		next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			got = req
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
		})

		rt := NewGzipper(gzip.DefaultCompression, next)

		req, err := http.NewRequest(http.MethodPost, "http://test", strings.NewReader("retry me"))
		require.NoError(t, err)

		_, err = rt.RoundTrip(req)
		require.NoError(t, err)

		for i := range 2 {
			body, err := got.GetBody()
			require.NoError(t, err, "GetBody call %d", i)

			gr, err := gzip.NewReader(body)
			require.NoError(t, err, "gzip.NewReader call %d", i)
			decompressed, err := io.ReadAll(gr)
			require.NoError(t, err, "ReadAll call %d", i)

			assert.Equal(t, "retry me", string(decompressed), "GetBody call %d", i)
		}
	})

	t.Run("pooled buffer does not leak content between calls", func(t *testing.T) {
		t.Parallel()

		var got *http.Request
		next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			got = req
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
		})

		rt := NewGzipper(gzip.DefaultCompression, next)

		for _, payload := range []string{"first payload", "second payload"} {
			req, err := http.NewRequest(http.MethodPost, "http://test", strings.NewReader(payload))
			require.NoError(t, err)

			_, err = rt.RoundTrip(req)
			require.NoError(t, err, payload)

			gr, err := gzip.NewReader(got.Body)
			require.NoError(t, err, payload)
			decompressed, err := io.ReadAll(gr)
			require.NoError(t, err, payload)

			assert.Equal(t, payload, string(decompressed))
		}
	})

	t.Run("GetBody error prevents next roundtripper", func(t *testing.T) {
		t.Parallel()

		called := false
		next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
		})

		rt := NewGzipper(gzip.DefaultCompression, next)

		req, err := http.NewRequest(http.MethodPost, "http://test", io.NopCloser(strings.NewReader("")))
		require.NoError(t, err)
		req.GetBody = func() (io.ReadCloser, error) { return nil, errors.New("") }

		_, err = rt.RoundTrip(req)
		require.Error(t, err)
		assert.False(t, called)
	})

	t.Run("compress error prevents next roundtripper", func(t *testing.T) {
		t.Parallel()

		called := false
		next := RoundTripperFunc(func(req *http.Request) (*http.Response, error) {
			called = true
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
		})

		rt := NewGzipper(gzip.DefaultCompression, next)

		req, err := http.NewRequest(http.MethodPost, "http://test", io.NopCloser(strings.NewReader("")))
		require.NoError(t, err)
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(iotest.ErrReader(errors.New(""))), nil
		}

		_, err = rt.RoundTrip(req)
		require.Error(t, err)
		assert.False(t, called)
	})
}
