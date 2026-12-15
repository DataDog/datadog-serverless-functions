// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"context"
	"encoding/json/jsontext"
	"iter"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
)

type snsHandler struct {
	baseHandler
}

func (h *snsHandler) Handle(ctx context.Context, awsevent jsontext.Value) iter.Seq2[model.Log, error] {
	return func(yield func(model.Log, error) bool) {
		message := string(awsevent)
		if h.filterer.ShouldExclude(message) {
			return
		}

		l := h.log.Clone()
		l.SetMessage(message)
		l.SetSource(sourceSNS)
		if !yield(l, nil) {
			return
		}
	}
}
