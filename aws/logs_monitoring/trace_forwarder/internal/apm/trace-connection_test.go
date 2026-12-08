/*
 * Unless explicitly stated otherwise all files in this repository are licensed
 * under the Apache License Version 2.0.
 *
 * This product includes software developed at Datadog (https://www.datadoghq.com/).
 * Copyright 2021 Datadog, Inc.
 */
package apm

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewTLSConfigFollowsPolicy(t *testing.T) {
	cfg := newTLSConfig(false)
	assert.Equal(t, uint16(tls.VersionTLS12), cfg.MinVersion)
	assert.False(t, cfg.InsecureSkipVerify)
	assert.True(t, newTLSConfig(true).InsecureSkipVerify)

	// Exactly the policy's TLS 1.2 allow-list: nothing forbidden added, nothing allowed dropped.
	policy := []uint16{
		tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
		tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
	}
	assert.ElementsMatch(t, policy, cfg.CipherSuites)
}

// A server that only accepts a removed suite (ECDHE with CBC, still in Go's
// default list) must be refused.
func TestNewClientRefusesRemovedSuites(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		MaxVersion:   tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA},
	}
	srv.StartTLS()
	defer srv.Close()

	// Control: a client with Go's default suites does connect, so the refusal
	// below comes from the policy list and not from the test server.
	def := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := def.Get(srv.URL)
	if assert.NoError(t, err) {
		resp.Body.Close()
	}

	// The refusal must be the TLS handshake (no shared cipher suite), not some other error.
	_, err = NewClient(true).Get(srv.URL)
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), "handshake failure")
	}
}

// A server that offers a policy suite still works.
func TestNewClientConnectsWithPolicySuites(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		MaxVersion:   tls.VersionTLS12,
		CipherSuites: []uint16{tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256},
	}
	srv.StartTLS()
	defer srv.Close()

	resp, err := NewClient(true).Get(srv.URL)
	if assert.NoError(t, err) {
		resp.Body.Close()
		assert.Equal(t, uint16(tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256), resp.TLS.CipherSuite)
	}
}
