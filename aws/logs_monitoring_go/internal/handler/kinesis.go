// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"iter"
	"log/slog"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/aws/aws-lambda-go/events"
)

type kinesisHandler struct {
	baseHandler
}

func (h *kinesisHandler) Handle(ctx context.Context, awsevent jsontext.Value) iter.Seq2[model.Log, error] {
	return func(yield func(model.Log, error) bool) {
		var e events.KinesisEvent
		if err := json.Unmarshal(awsevent, &e); err != nil {
			yield(model.Log{}, fmt.Errorf("unmarshal: %w", err))
			return
		}

		h2 := cloudwatchHandler{baseHandler: h.baseHandler}
		for _, record := range e.Records {
			data, err := decompressCloudwatchLogs(record.Kinesis.Data)
			if err != nil {
				slog.WarnContext(ctx, "kinesis record", slog.Any("error", err))
				continue
			}

			for l, err := range h2.handleCloudwatchData(data) {
				if err != nil {
					slog.WarnContext(ctx, "kinesis record", slog.Any("error", err))
					break
				}
				if !yield(l, nil) {
					return
				}
			}
		}
	}
}
