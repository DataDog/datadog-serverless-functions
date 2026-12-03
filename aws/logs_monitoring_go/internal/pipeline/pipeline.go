// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package pipeline

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"log/slog"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/forwarder"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/handler"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/parser"
	"golang.org/x/sync/errgroup"
)

type Result struct {
	SQSBatch    bool
	Unprocessed []string
}

type Pipeline struct {
	Processor *handler.Processor
	Forwarder *forwarder.Forwarder
}

func (p Pipeline) Start(ctx context.Context, awsevent jsontext.Value) (Result, error) {
	if parser.IsSQS(awsevent) {
		events, err := parser.SQS(awsevent)
		if err != nil {
			return Result{}, err
		}

		return p.startSQS(ctx, events), nil
	}

	event, err := parser.Parse(awsevent)
	if err != nil {
		return Result{}, fmt.Errorf("parse: %w", err)
	}

	if event.ContentType == parser.ContentTypeRetry {
		return Result{}, p.Forwarder.Retry(ctx)
	}

	return Result{}, p.run(ctx, event, forwarder.ToIntake)
}

func (p Pipeline) startSQS(ctx context.Context, events []parser.SQSEvent) Result {
	result := Result{SQSBatch: true}

	requeue := func(unprocessed ...parser.SQSEvent) {
		for _, event := range unprocessed {
			result.Unprocessed = append(result.Unprocessed, event.MessageID)
		}
	}

	delivery := forwarder.ToIntake
	for i, event := range events {
		err := event.Err
		if err == nil {
			err = p.run(ctx, event.Event, delivery)
		}
		if err == nil {
			continue
		}

		var sendErr *forwarder.SendError
		if !errors.As(err, &sendErr) {
			slog.ErrorContext(ctx, "SQS message failed",
				slog.String("message_id", event.MessageID),
				slog.Any("error", err),
			)
			requeue(event)

			continue
		}

		if sendErr.Permanent {
			slog.ErrorContext(ctx, "SQS message dropped, rejected by the intake",
				slog.String("message_id", event.MessageID),
				slog.Any("error", err),
			)

			continue
		}

		if !sendErr.Stored {
			slog.ErrorContext(ctx, "SQS batch stopped, messages were not durably kept",
				slog.String("message_id", event.MessageID),
				slog.Int("messages_returned", len(events[i:])),
				slog.Any("error", err),
			)
			requeue(events[i:]...)

			break
		}

		slog.ErrorContext(ctx, "intake unreachable, remaining messages routed to storage",
			slog.String("message_id", event.MessageID),
			slog.Int("messages_stored", len(events[i+1:])),
			slog.Any("error", err),
		)
		delivery = forwarder.ToStorage
	}

	return result
}

func (p Pipeline) run(ctx context.Context, event parser.Event, delivery forwarder.Delivery) error {
	eg, ctx := errgroup.WithContext(ctx)

	logsCh := make(chan jsontext.Value)
	eg.Go(func() error {
		defer close(logsCh)
		if err := p.Processor.SetHandlerFrom(event.ContentType); err != nil {
			return fmt.Errorf("set handler: %w", err)
		}
		if err := p.Processor.Run(ctx, event.Payload, logsCh); err != nil {
			return err
		}
		return nil
	})
	eg.Go(func() error {
		if err := p.Forwarder.Start(ctx, logsCh, forwarder.StorageTag(event.ContentType), delivery); err != nil {
			return fmt.Errorf("forwarder start: %w", err)
		}
		return nil
	})

	return eg.Wait()
}
