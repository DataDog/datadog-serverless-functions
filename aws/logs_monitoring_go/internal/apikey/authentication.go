// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package apikey

import "net/http"

const authenticationHeader = "DD-API-KEY"

type AuthRoundTripper struct {
	Next http.RoundTripper

	Source APIKeySource
}

func (rt *AuthRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	key, err := rt.Source.Get(req.Context())
	if err != nil {
		return nil, err
	}

	req2 := new(http.Request)
	*req2 = *req
	req2.Header = req.Header.Clone()
	req2.Header.Set(authenticationHeader, string(key))

	resp, err := rt.Next.RoundTrip(req2)
	if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
		if i, ok := rt.Source.(Invalidator); ok {
			i.Invalidate()
			// TODO: get API key from source, update header and retry again
		}
	}

	return resp, err
}
