// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package httpclient

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
)

var bufferPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

type GzipRoundTripper struct {
	Next http.RoundTripper

	pool sync.Pool
}

func NewGzipRoundTripper(level int, next http.RoundTripper) http.RoundTripper {
	if level == gzip.NoCompression {
		return next
	}

	return &GzipRoundTripper{
		Next: next,
		pool: sync.Pool{
			New: func() any {
				w, _ := gzip.NewWriterLevel(nil, level)
				return w
			},
		},
	}
}

func (rt *GzipRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body == nil || req.GetBody == nil {
		return rt.Next.RoundTrip(req)
	}

	body, err := req.GetBody()
	if err != nil {
		return nil, fmt.Errorf("get body: %w", err)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if err := body.Close(); err != nil {
		slog.Warn("close body", slog.Any("error", err))
	}
	compressed, err := rt.compress(data)
	if err != nil {
		return nil, fmt.Errorf("compress: %w", err)
	}

	req2 := new(http.Request)
	*req2 = *req
	req2.Header = req.Header.Clone()
	req2.Header.Set("Content-Encoding", "gzip")
	req2.Body = io.NopCloser(bytes.NewReader(compressed))
	req2.ContentLength = int64(len(compressed))
	req2.GetBody = func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(compressed)), nil
	}

	return rt.Next.RoundTrip(req2)
}

func (rt *GzipRoundTripper) compress(data []byte) ([]byte, error) {
	buf := bufferPool.Get().(*bytes.Buffer)
	gz := rt.pool.Get().(*gzip.Writer)
	defer bufferPool.Put(buf)
	defer rt.pool.Put(gz)

	buf.Reset()
	gz.Reset(buf)

	if _, err := gz.Write(data); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}

	return bytes.Clone(buf.Bytes()), nil
}
