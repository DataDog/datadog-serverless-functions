// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"encoding/json/jsontext"
	"testing"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/testutil"
	"github.com/stretchr/testify/require"
)

func TestSNSHandler_Handle(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	snsEvent := jsontext.Value(`{"EventSource":"aws:sns","Sns":{"Type":"Notification","Message":"hello world","TopicArn":"arn:aws:sns:us-east-1:123456789012:my-topic"}}`)

	tests := map[string]struct {
		event jsontext.Value
		cfg   *Config
		want  []model.Log
	}{
		"basic event": {
			event: snsEvent,
			cfg:   &Config{Base: model.NewLog()},
			want: []model.Log{
				{
					Message:        string(snsEvent),
					Source:         "sns",
					SourceCategory: "aws",
					Origin:         model.Origin{LambdaOrigin: testutil.LambdaOrigin()},
				},
			},
		},
		"custom source override": {
			event: snsEvent,
			cfg:   &Config{Base: testutil.NewBase("", "custom-source", nil)},
			want: []model.Log{
				{
					Message:        string(snsEvent),
					Source:         "custom-source",
					SourceCategory: "aws",
					Origin:         model.Origin{LambdaOrigin: testutil.LambdaOrigin()},
				},
			},
		},
		"custom service override": {
			event: snsEvent,
			cfg:   &Config{Base: testutil.NewBase("my-svc", "", nil)},
			want: []model.Log{
				{
					Message:        string(snsEvent),
					Source:         "sns",
					SourceCategory: "aws",
					Service:        "my-svc",
					Origin:         model.Origin{LambdaOrigin: testutil.LambdaOrigin()},
				},
			},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			handler := &snsHandler{baseHandler: newBase(tc.cfg, testutil.LambdaOrigin(), nil, nil)}
			out := make(chan jsontext.Value, len(tc.want))

			err := handler.Handle(ctx, tc.event, out)
			close(out)

			require.NoError(t, err)

			got := testutil.Drain(t, out)

			testutil.AssertJSONEntries(t, tc.want, got)
		})
	}
}
