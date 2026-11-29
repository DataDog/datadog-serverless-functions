// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package forwarder

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/batcher"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/concurrent"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/httpclient"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/storage"
	"golang.org/x/sync/errgroup"
)

const (
	retryHeader              = "DD-RETRY-TAG"
	evpOriginHeader          = "DD-EVP-ORIGIN"
	evpOriginVersionHeader   = "DD-EVP-ORIGIN-VERSION"
	evpOriginHeaderValue     = "aws_forwarder"
	stepFunctionsTraceHeader = "DD-STEP-FUNCTIONS-TRACE-ENABLED"
)

const (
	maxLogSize         = 900_000   // 900KB
	maxBatchSize       = 4_500_000 // 4.5MB
	maxLogsPerBatch    = 1000
	maxBatchesInMemory = 12
	retryReserve       = 10 * time.Second
	timeout            = 10 * time.Second
	concurrency        = 20
)

type Delivery int

const (
	ToIntake Delivery = iota
	ToStorage
)

type Forwarder struct {
	client  *http.Client
	url     string
	header  http.Header
	storage storage.Storage
	batcher *batcher.Batcher
}

type Option func(*Forwarder)

func WithStorage(s storage.Storage) Option {
	return func(f *Forwarder) {
		f.storage = s
	}
}

func WithStepFunctionsTrace() Option {
	return func(f *Forwarder) {
		f.header.Add(stepFunctionsTraceHeader, "true")
	}
}

func New(client *http.Client, url, version string, opts ...Option) (*Forwarder, error) {
	if client == nil {
		return nil, errors.New("http client is required")
	}
	if url == "" {
		return nil, errors.New("intake url is required")
	}

	b, err := batcher.New(maxLogSize, maxBatchSize, maxLogsPerBatch)
	if err != nil {
		return nil, fmt.Errorf("batcher: %w", err)
	}

	f := &Forwarder{
		client: client,
		url:    url,
		header: http.Header{
			evpOriginHeader:        []string{evpOriginHeaderValue},
			evpOriginVersionHeader: []string{version},
			"Content-Type":         []string{"application/json"},
		},
		batcher: b,
	}

	for _, opt := range opts {
		opt(f)
	}

	return f, nil
}

func (f *Forwarder) Start(
	ctx context.Context,
	in <-chan jsontext.Value,
	storageTag string,
	delivery Delivery,
) error {
	if delivery == ToStorage && f.storage == nil {
		return storage.ErrNoConfigured
	}

	eg, ctx := errgroup.WithContext(ctx)
	eg.SetLimit(1 + concurrency)

	batches := make(chan jsontext.Value, maxBatchesInMemory)
	eg.Go(func() error {
		defer close(batches)
		if err := f.batcher.Start(ctx, in, batches); err != nil {
			return fmt.Errorf("batch: %w", err)
		}
		return nil
	})

	var (
		sendErr  firstError
		storeErr firstError
		stored   atomic.Bool
	)

	for range concurrency {
		eg.Go(func() error {
			for {
				batch, ok, _ := concurrent.SafeReader(ctx, batches)
				if !ok {
					return nil
				}

				if delivery == ToIntake && sendErr.load() == nil {
					err := f.send(ctx, batch, storageTag, false)
					if err == nil {
						continue
					}

					sendErr.set(err)

					if isPermanent(err) {
						continue
					}
				}

				if err := f.tryStore(ctx, storage.Batch{Data: batch, StorageTag: storageTag}); err != nil {
					storeErr.set(fmt.Errorf("store: %w", err))
					continue
				}
				if f.storage != nil {
					stored.Store(true)
				}
			}
		})
	}

	if err := eg.Wait(); err != nil {
		return errors.Join(err, sendErr.load(), storeErr.load())
	}

	send, store := sendErr.load(), storeErr.load()
	if send == nil && store == nil {
		return nil
	}

	return &SendError{
		Err:       errors.Join(send, store),
		Stored:    store == nil && stored.Load(),
		Permanent: isPermanent(send),
	}
}

func (f *Forwarder) Retry(ctx context.Context) error {
	if f.storage == nil {
		return nil
	}

	eg, ctx := errgroup.WithContext(ctx)
	eg.SetLimit(1 + concurrency)

	var (
		drainErr firstError
		stop     atomic.Bool
	)

	batches := make(chan storage.Batch)
	eg.Go(func() error {
		defer close(batches)

		deadline, hasDeadline := ctx.Deadline()
		for batch, err := range f.storage.Fetch(ctx) {
			if err != nil {
				return fmt.Errorf("fetch: %w", err)
			}

			if stop.Load() {
				return nil
			}

			if hasDeadline && time.Until(deadline) < retryReserve {
				slog.WarnContext(ctx, "retry drain stopped, not enough time left in the invocation",
					slog.Duration("remaining", time.Until(deadline)),
				)

				return nil
			}

			if err := concurrent.SafeSender(ctx, batches, batch); err != nil {
				return nil
			}
		}

		return nil
	})

	for range concurrency {
		eg.Go(func() error {
			for {
				batch, ok, _ := concurrent.SafeReader(ctx, batches)
				if !ok {
					return nil
				}

				if stop.Load() {
					continue
				}

				err := f.send(ctx, batch.Data, batch.StorageTag, true)
				if err != nil && !isPermanent(err) {
					drainErr.set(fmt.Errorf("send: %w", err))
					stop.Store(true)

					continue
				}

				if err != nil {
					slog.ErrorContext(ctx, "stored batch dropped, rejected by the intake",
						slog.String("key", batch.DeleteKey),
						slog.Int("batch_bytes", len(batch.Data)),
						slog.Any("error", err),
					)
				}

				if err := f.storage.Delete(ctx, batch); err != nil {
					drainErr.set(fmt.Errorf("delete: %w", err))
				}
			}
		})
	}

	if err := eg.Wait(); err != nil {
		return errors.Join(err, drainErr.load())
	}

	return drainErr.load()
}

func (f *Forwarder) tryStore(ctx context.Context, batch storage.Batch) error {
	if f.storage == nil {
		return nil
	}
	return f.storage.Store(ctx, batch)
}

func (f *Forwarder) send(ctx context.Context, payload jsontext.Value, storageTag string, retry bool) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.url, bytes.NewReader(payload))
	if err != nil {
		return err
	}

	header := f.header.Clone()
	if storageTag != "" {
		header[storageTagHeader] = []string{storageTag}
	}
	if retry {
		header[retryHeader] = []string{"true"}
	}
	req.Header = header

	resp, err := f.client.Do(req)
	if err != nil {
		return fmt.Errorf("intake: %w", err)
	}
	defer httpclient.DrainClose(resp)

	if resp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(resp.Body)
		return &intakeError{status: resp.StatusCode, body: string(body)}
	}

	return nil
}
