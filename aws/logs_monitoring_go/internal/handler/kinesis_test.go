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

func TestKinesisHandler_Handle(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := map[string]struct {
		event   jsontext.Value
		want    []model.Log
		wantErr bool
	}{
		"invalid JSON": {
			event:   jsontext.Value(`not json`),
			wantErr: true,
		},
		"no records": {
			event: jsontext.Value(`{"Records":[]}`),
		},
		"single record": {
			event: testutil.MustKinesisEvent(t, testutil.MustGzipJSON(t, map[string]any{
				"messageType": "DATA_MESSAGE",
				"logGroup":    "/aws/lambda/fn",
				"logStream":   "stream",
				"logEvents":   []map[string]any{{"id": "1", "timestamp": 1000, "message": "hello"}},
			})),
			want: []model.Log{
				{
					Message: "hello", Source: "lambda", Service: "fn",
					Host: "function:fn",
					Tags: model.Tags{"functionname:fn", "env:none", "service:fn"},
					ID:   "1", Timestamp: 1000,
					Lambda: model.LambdaLog{ARN: "function:fn"},
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{LogGroup: "/aws/lambda/fn", LogStream: "stream"},
					},
				},
			},
		},
		"multiple records": {
			event: testutil.MustKinesisEvent(t,
				testutil.MustGzipJSON(t, map[string]any{
					"messageType": "DATA_MESSAGE",
					"logGroup":    "/aws/lambda/fn-a",
					"logStream":   "stream",
					"logEvents":   []map[string]any{{"id": "1", "timestamp": 1000, "message": "a"}},
				}),
				testutil.MustGzipJSON(t, map[string]any{
					"messageType": "DATA_MESSAGE",
					"logGroup":    "/aws/lambda/fn-b",
					"logStream":   "stream",
					"logEvents":   []map[string]any{{"id": "2", "timestamp": 2000, "message": "b"}},
				}),
			),
			want: []model.Log{
				{
					Message: "a", Source: "lambda", Service: "fn-a",
					Host: "function:fn-a",
					Tags: model.Tags{"functionname:fn-a", "env:none", "service:fn-a"},
					ID:   "1", Timestamp: 1000,
					Lambda: model.LambdaLog{ARN: "function:fn-a"},
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{LogGroup: "/aws/lambda/fn-a", LogStream: "stream"},
					},
				},
				{
					Message: "b", Source: "lambda", Service: "fn-b",
					Host: "function:fn-b",
					Tags: model.Tags{"functionname:fn-b", "env:none", "service:fn-b"},
					ID:   "2", Timestamp: 2000,
					Lambda: model.LambdaLog{ARN: "function:fn-b"},
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{LogGroup: "/aws/lambda/fn-b", LogStream: "stream"},
					},
				},
			},
		},
		"bad record is skipped": {
			event: testutil.MustKinesisEvent(t,
				[]byte("not valid gzip"),
				testutil.MustGzipJSON(t, map[string]any{
					"messageType": "DATA_MESSAGE",
					"logGroup":    "/aws/lambda/good",
					"logStream":   "stream",
					"logEvents":   []map[string]any{{"id": "1", "timestamp": 1000, "message": "ok"}},
				}),
			),
			want: []model.Log{
				{
					Message: "ok", Source: "lambda", Service: "good",
					Host: "function:good",
					Tags: model.Tags{"functionname:good", "env:none", "service:good"},
					ID:   "1", Timestamp: 1000,
					Lambda: model.LambdaLog{ARN: "function:good"},
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{LogGroup: "/aws/lambda/good", LogStream: "stream"},
					},
				},
			},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			handler := &kinesisHandler{}

			var got []model.Log
			var gotErr error
			for entry, err := range handler.Handle(ctx, tc.event) {
				if err != nil {
					gotErr = err
					break
				}
				got = append(got, entry)
			}

			if tc.wantErr {
				require.Error(t, gotErr)
				return
			}
			require.NoError(t, gotErr)
			require.Equal(t, tc.want, got)
		})
	}
}
