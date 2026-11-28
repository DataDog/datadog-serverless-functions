// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package httpclient

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	dialTimeout        = 1 * time.Second
	dialKeepAlive      = 60 * time.Second
	handshakeTimeout   = 2 * time.Second
	RequestTimeout     = 7 * time.Second
	DefaultMaxAttempts = 3
	MaxConcurrency     = 20
)

var (
	transportOnce sync.Once
	transport     *http.Transport
)

func Configure(insecureSkipVerify bool) {
	transportOnce.Do(func() {
		transport = http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSHandshakeTimeout = handshakeTimeout
		transport.MaxIdleConnsPerHost = MaxConcurrency
		transport.DialContext = (&net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: dialKeepAlive,
		}).DialContext
		transport.TLSClientConfig.InsecureSkipVerify = insecureSkipVerify
	})
}

func Transport() *http.Transport {
	if transport == nil {
		panic("httpclient: Configure must be called before Transport")
	}
	return transport
}

func DrainClose(resp *http.Response) {
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		slog.Warn("draining response body", slog.Any("error", err))
	}
	if err := resp.Body.Close(); err != nil {
		slog.Warn("closing response body", slog.Any("error", err))
	}
}
