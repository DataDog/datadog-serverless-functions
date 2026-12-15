// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"iter"
	"strings"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
)

type eventBridgeHandler struct {
	baseHandler
}

func (h *eventBridgeHandler) Handle(ctx context.Context, awsevent jsontext.Value) iter.Seq2[model.Log, error] {
	return func(yield func(model.Log, error) bool) {
		source, err := eventBridgeSource(awsevent)
		if err != nil {
			yield(model.Log{}, err)
			return
		}

		clone := h.log.Clone()
		clone.SetSource(source)
		clone.SetService(string(clone.Source))

		var messages iter.Seq2[string, error]
		switch source {
		case sourceSecurityHub:
			messages = h.securityHub(awsevent)
		default:
			messages = h.eventBridge(awsevent)
		}

		for message, err := range messages {
			if err != nil {
				yield(model.Log{}, err)
				return
			}
			if h.filterer.ShouldExclude(message) {
				continue
			}

			l := clone
			l.SetMessage(message)
			if !yield(l, nil) {
				return
			}
		}
	}
}

func (h *eventBridgeHandler) eventBridge(event jsontext.Value) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		yield(string(event), nil)
	}
}

func (h *eventBridgeHandler) securityHub(event jsontext.Value) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		messages := separateFindings(event)
		if len(messages) == 0 {
			for message, err := range h.eventBridge(event) {
				if !yield(message, err) {
					return
				}
			}
			return
		}

		for _, message := range messages {
			if !yield(message, nil) {
				return
			}
		}
	}
}

func eventBridgeSource(event jsontext.Value) (model.Source, error) {
	var s struct {
		Source string `json:"source"`
	}

	if err := json.Unmarshal(event, &s); err != nil {
		return "", fmt.Errorf("unmarshal: %w", err)
	}

	if s.Source == "" {
		return "", errors.New("eventbridge source not found")
	}

	_, source, found := strings.Cut(s.Source, ".")
	if found {
		return model.Source(source), nil
	}
	return sourceCloudWatch, nil
}
