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
	dialTimeout      = 5 * time.Second
	dialKeepAlive    = time.Minute
	handshakeTimeout = 5 * time.Second
	idleConnsPerHost = 20
)

var (
	transportOnce sync.Once
	transport     *http.Transport
)

func Configure(insecureSkipVerify bool) {
	transportOnce.Do(func() {
		transport = http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSHandshakeTimeout = handshakeTimeout
		transport.MaxIdleConnsPerHost = idleConnsPerHost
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
