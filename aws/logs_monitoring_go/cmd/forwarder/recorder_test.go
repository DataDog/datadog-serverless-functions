// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package main

import (
	"encoding/json/jsontext"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

var nonDeterministicHeaders = []string{
	"Content-Length",
	"Accept-Encoding",
	"Dd-Evp-Origin-Version",
}

type recordedRequest struct {
	Headers map[string]string `json:"headers"`
	Body    jsontext.Value    `json:"body"`
}

type recorder struct {
	*httptest.Server
	request recordedRequest
}

func newRecorder(t *testing.T) *recorder {
	t.Helper()

	rec := &recorder{}
	rec.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)

		headers := make(map[string]string)
		for key, vals := range r.Header {
			if slices.Contains(nonDeterministicHeaders, key) {
				headers[key] = ""
				continue
			}

			headers[key] = vals[0]
		}

		rec.request = recordedRequest{Headers: headers, Body: body}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(rec.Close)

	return rec
}
