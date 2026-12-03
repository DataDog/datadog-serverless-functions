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
	"github.com/aws/aws-lambda-go/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCloudwatchHandler_Handle(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := map[string]struct {
		event jsontext.Value
	}{
		"invalid JSON": {
			event: jsontext.Value(`not json`),
		},
		"invalid base64": {
			event: jsontext.Value(`{"awslogs":{"data":"!!!not-base64!!!"}}`),
		},
		"invalid gzip": {
			event: testutil.MustCloudwatchEvent(t, []byte("not gzip")),
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			handler := &cloudwatchHandler{}

			var gotErr error
			for _, err := range handler.Handle(ctx, tc.event) {
				gotErr = err
				break
			}

			require.Error(t, gotErr)
		})
	}
}

func TestCloudwatchHandler_handleCloudwatchData(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		log  model.Log
		data events.CloudwatchLogsData
		want []model.Log
	}{
		"control message": {
			data: events.CloudwatchLogsData{
				MessageType: "CONTROL_MESSAGE",
				LogGroup:    "/aws/lambda/test",
				LogStream:   "stream",
			},
		},
		"single log": {
			data: events.CloudwatchLogsData{
				MessageType: "DATA_MESSAGE",
				Owner:       "601427279990",
				LogGroup:    "/aws/lambda/testing-datadog",
				LogStream:   "2024/10/10/[$LATEST]20bddfd5a2dc4c6b97ac02800eae90d0",
				LogEvents: []events.CloudwatchLogsLogEvent{
					{ID: "ev1", Timestamp: 1583425836114, Message: "hello"},
				},
			},
			want: []model.Log{
				{
					Message:   "hello",
					Source:    "lambda",
					Service:   "testing-datadog",
					Host:      "function:testing-datadog",
					Tags:      model.Tags{"functionname:testing-datadog", "env:none", "service:testing-datadog"},
					ID:        "ev1",
					Timestamp: 1583425836114,
					Lambda:    model.LambdaLog{ARN: "function:testing-datadog"},
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{
							LogGroup:  "/aws/lambda/testing-datadog",
							LogStream: "2024/10/10/[$LATEST]20bddfd5a2dc4c6b97ac02800eae90d0",
							Owner:     "601427279990",
						},
					},
				},
			},
		},
		"multiple log events": {
			data: events.CloudwatchLogsData{
				MessageType: "DATA_MESSAGE",
				Owner:       "111111111111",
				LogGroup:    "/aws/lambda/fn",
				LogStream:   "stream",
				LogEvents: []events.CloudwatchLogsLogEvent{
					{ID: "a1", Timestamp: 1000, Message: "first"},
					{ID: "a2", Timestamp: 2000, Message: "second"},
				},
			},
			want: []model.Log{
				{
					Message: "first", Source: "lambda",
					Service: "fn",
					Host:    "function:fn",
					Tags:    model.Tags{"functionname:fn", "env:none", "service:fn"},
					ID:      "a1", Timestamp: 1000,
					Lambda: model.LambdaLog{ARN: "function:fn"},
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{LogGroup: "/aws/lambda/fn", LogStream: "stream", Owner: "111111111111"},
					},
				},
				{
					Message: "second", Source: "lambda",
					Service: "fn",
					Host:    "function:fn",
					Tags:    model.Tags{"functionname:fn", "env:none", "service:fn"},
					ID:      "a2", Timestamp: 2000,
					Lambda: model.LambdaLog{ARN: "function:fn"},
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{LogGroup: "/aws/lambda/fn", LogStream: "stream", Owner: "111111111111"},
					},
				},
			},
		},
		"cloudtrail with ec2 host": {
			data: events.CloudwatchLogsData{
				MessageType: "DATA_MESSAGE",
				Owner:       "601427279990",
				LogGroup:    "cloudtrail-logs",
				LogStream:   "601427279990_CloudTrail_us-east-1",
				LogEvents: []events.CloudwatchLogsLogEvent{
					{
						ID:        "ct1",
						Timestamp: 1620000000000,
						Message:   `{"eventName":"DescribeTable","userIdentity":{"arn":"arn:aws:sts::601427279990:assumed-role/MyRole/i-08014e4f62ccf762d"}}`,
					},
				},
			},
			want: []model.Log{
				{
					Message:   `{"eventName":"DescribeTable","userIdentity":{"arn":"arn:aws:sts::601427279990:assumed-role/MyRole/i-08014e4f62ccf762d"}}`,
					Source:    "cloudtrail",
					Service:   "cloudtrail",
					Host:      "i-08014e4f62ccf762d",
					ID:        "ct1",
					Timestamp: 1620000000000,
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{
							LogGroup:  "cloudtrail-logs",
							LogStream: "601427279990_CloudTrail_us-east-1",
							Owner:     "601427279990",
						},
					},
				},
			},
		},
		"cloudtrail without ec2 host": {
			data: events.CloudwatchLogsData{
				MessageType: "DATA_MESSAGE",
				Owner:       "601427279990",
				LogGroup:    "cloudtrail-logs",
				LogStream:   "601427279990_CloudTrail_us-east-1",
				LogEvents: []events.CloudwatchLogsLogEvent{
					{
						ID:        "ct2",
						Timestamp: 1620000000000,
						Message:   `{"eventName":"DescribeTable","userIdentity":{"arn":"arn:aws:iam::601427279990:user/admin"}}`,
					},
				},
			},
			want: []model.Log{
				{
					Message:   `{"eventName":"DescribeTable","userIdentity":{"arn":"arn:aws:iam::601427279990:user/admin"}}`,
					Source:    "cloudtrail",
					Service:   "cloudtrail",
					ID:        "ct2",
					Timestamp: 1620000000000,
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{
							LogGroup:  "cloudtrail-logs",
							LogStream: "601427279990_CloudTrail_us-east-1",
							Owner:     "601427279990",
						},
					},
				},
			},
		},
		"base overrides source, service and tags": {
			log: model.Log{Service: "custom-service", Source: "custom-source", Tags: model.Tags{"env:prod", "team:infra"}},
			data: events.CloudwatchLogsData{
				MessageType: "DATA_MESSAGE",
				Owner:       "111111111111",
				LogGroup:    "/aws/lambda/fn",
				LogStream:   "stream",
				LogEvents: []events.CloudwatchLogsLogEvent{
					{ID: "ev1", Timestamp: 1000, Message: "hello"},
				},
			},
			want: []model.Log{
				{
					Message: "hello", Source: "custom-source",
					Service: "custom-service",
					Tags:    model.Tags{"env:prod", "team:infra"},
					Host:    "/aws/lambda/fn", ID: "ev1", Timestamp: 1000,
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{LogGroup: "/aws/lambda/fn", LogStream: "stream", Owner: "111111111111"},
					},
				},
			},
		},
		"lambda keeps configured env and skips env:none": {
			log: model.Log{Tags: model.Tags{"env:prod"}},
			data: events.CloudwatchLogsData{
				MessageType: "DATA_MESSAGE",
				Owner:       "111111111111",
				LogGroup:    "/aws/lambda/fn",
				LogStream:   "stream",
				LogEvents: []events.CloudwatchLogsLogEvent{
					{ID: "ev1", Timestamp: 1000, Message: "hello"},
				},
			},
			want: []model.Log{
				{
					Message: "hello", Source: "lambda",
					Service: "fn",
					Host:    "function:fn",
					Tags:    model.Tags{"env:prod", "functionname:fn", "service:fn"},
					ID:      "ev1", Timestamp: 1000,
					Lambda: model.LambdaLog{ARN: "function:fn"},
					Origin: model.Origin{
						Cloudwatch: model.CloudwatchOrigin{LogGroup: "/aws/lambda/fn", LogStream: "stream", Owner: "111111111111"},
					},
				},
			},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			handler := &cloudwatchHandler{baseHandler: baseHandler{log: tc.log}}

			var got []model.Log
			for entry, err := range handler.handleCloudwatchData(tc.data) {
				require.NoError(t, err)
				got = append(got, entry)
			}

			require.Equal(t, tc.want, got)
		})
	}
}

func TestCloudwatchSource(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		logGroup  string
		logStream string
		want      model.Source
	}{
		"cloudtrail via log stream":               {logGroup: "/aws/something", logStream: "123_CloudTrail_us-east-1", want: "cloudtrail"},
		"cloudtrail via log group":                {logGroup: "_cloudtrail_logs", logStream: "stream", want: "cloudtrail"},
		"cloudtrail via contains":                 {logGroup: "my-cloudtrail-group", logStream: "stream", want: "cloudtrail"},
		"kinesis":                                 {logGroup: "/aws/kinesis/my-stream", logStream: "stream", want: "kinesis"},
		"lambda":                                  {logGroup: "/aws/lambda/my-function", logStream: "stream", want: "lambda"},
		"sns":                                     {logGroup: "sns/us-east-1/123/topic", logStream: "stream", want: "sns"},
		"lambda log stream with $LATEST":          {logGroup: "my-custom-group", logStream: "2023/11/06/my-lambda-function-name[$LATEST]13e304cba4b9446eb7ef082a00038990", want: "lambda"},
		"lambda log stream with version":          {logGroup: "my-custom-group", logStream: "2023/11/06/my-lambda-function-name[version2023_11]13e304cba4b9446eb7ef082a00038990", want: "lambda"},
		"lambda log stream without function name": {logGroup: "my-custom-group", logStream: "2023/11/04/[$LATEST]4426346c2cdf4c54a74d3bd2b929fc44", want: "cloudwatch"},
		"fallback cloudwatch":                     {logGroup: "/aws/rds/cluster", logStream: "stream", want: "cloudwatch"},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, cloudWatchSource(tc.logGroup, tc.logStream))
		})
	}
}
