/*
 * Unless explicitly stated otherwise all files in this repository are licensed
 * under the Apache License Version 2.0.
 *
 * This product includes software developed at Datadog (https://www.datadoghq.com/).
 * Copyright 2026 Datadog, Inc.
 */
package apm

import (
	"crypto/tls"
	"net/http"
	"time"
)

// NewClient returns an HTTP client with the forwarder's existing TLS options.
func NewClient(insecureSkipVerify bool) *http.Client {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: insecureSkipVerify,
			// Preserve the Go 1.12 minimum while adding TLS 1.3 through the
			// toolchain upgrade. A client can connect through a customer's TLS
			// proxy, so the intake's modern policy alone is not compatibility proof.
			MinVersion: tls.VersionTLS10,
			// These are precisely Go 1.12's default TLS <= 1.2 suites, excluding
			// its default-off RC4 and CBC-SHA256 suites. Go 1.27 no longer has
			// the tlsrsakex/tls3des GODEBUG compatibility switches. Keep the old
			// offers until a separately reviewed removal has usage evidence.
			// TLS 1.3 suites and key exchange remain managed by crypto/tls.
			CipherSuites: []uint16{
				tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
				tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
				tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
				tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA,
				tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
				tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
				tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
				tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
				tls.TLS_RSA_WITH_AES_128_CBC_SHA,
				tls.TLS_RSA_WITH_AES_256_CBC_SHA,
				tls.TLS_ECDHE_RSA_WITH_3DES_EDE_CBC_SHA,
				tls.TLS_RSA_WITH_3DES_EDE_CBC_SHA,
			},
		},
		Proxy: http.ProxyFromEnvironment,
	}
	return &http.Client{Timeout: 5 * time.Second, Transport: transport}
}
