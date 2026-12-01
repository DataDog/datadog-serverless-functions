// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
)

type snsHandler struct {
	baseHandler
}

func (h *snsHandler) Handle(ctx context.Context, event jsontext.Value, out chan<- jsontext.Value) error {
	message := string(event)
	if h.filterer.ShouldExclude(message) {
		return nil
	}

	entry := h.base
	entry.SetMessage(message)
	entry.Source = cmp.Or(entry.Source, sourceSNS)
	entry.Origin.LambdaOrigin = h.origin

	return h.emit(ctx, out, entry)
}
