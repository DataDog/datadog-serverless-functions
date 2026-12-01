// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"regexp"
	"testing"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/filterer"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventBridgeHandler_Handle(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := map[string]struct {
		event    jsontext.Value
		cfg      *Config
		filterer *filterer.Filterer
		want     []model.Log
		wantErr  bool
	}{
		"scheduled event": {
			event: jsontext.Value(`{"version":"0","id":"abc","detail-type":"Scheduled Event","source":"aws.events","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{}}`),
			cfg:   &Config{Base: testutil.NewBase("", "", nil)},
			want: []model.Log{
				{
					Message:        `{"version":"0","id":"abc","detail-type":"Scheduled Event","source":"aws.events","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{}}`,
					Source:         "events",
					SourceCategory: "aws",
					Service:        "events",
					Origin:         model.Origin{LambdaOrigin: testutil.LambdaOrigin()},
				},
			},
		},
		"ec2 event": {
			event: jsontext.Value(`{"version":"0","id":"abc","detail-type":"EC2 Instance State-change Notification","source":"aws.ec2","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{"instance-id":"i-123","state":"running"}}`),
			cfg:   &Config{Base: testutil.NewBase("", "", nil)},
			want: []model.Log{
				{
					Message:        `{"version":"0","id":"abc","detail-type":"EC2 Instance State-change Notification","source":"aws.ec2","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{"instance-id":"i-123","state":"running"}}`,
					Source:         "ec2",
					SourceCategory: "aws",
					Service:        "ec2",
					Origin:         model.Origin{LambdaOrigin: testutil.LambdaOrigin()},
				},
			},
		},
		"custom source override": {
			event: jsontext.Value(`{"version":"0","id":"abc","detail-type":"Scheduled Event","source":"aws.events","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{}}`),
			cfg:   &Config{Base: testutil.NewBase("", "custom-source", nil)},
			want: []model.Log{
				{
					Message:        `{"version":"0","id":"abc","detail-type":"Scheduled Event","source":"aws.events","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{}}`,
					Source:         "custom-source",
					SourceCategory: "aws",
					Service:        "custom-source",
					Origin:         model.Origin{LambdaOrigin: testutil.LambdaOrigin()},
				},
			},
		},
		"invalid JSON": {
			event:   jsontext.Value(`not json`),
			cfg:     &Config{Base: testutil.NewBase("", "", nil)},
			wantErr: true,
		},
		"securityhub no findings falls back": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail":{}}`),
			cfg:   &Config{Base: testutil.NewBase("", "", nil)},
			want: []model.Log{
				{
					Message:        `{"source":"aws.securityhub","detail":{}}`,
					Source:         sourceSecurityHub,
					SourceCategory: "aws",
					Service:        string(sourceSecurityHub),
					Origin:         model.Origin{LambdaOrigin: testutil.LambdaOrigin()},
				},
			},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			handler := &eventBridgeHandler{baseHandler: newBase(tc.cfg, nil, tc.filterer)}
			out := make(chan jsontext.Value, len(tc.want))

			err := handler.Handle(ctx, tc.event, out)
			close(out)

			if tc.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)

			got := testutil.Drain(t, out)

			testutil.AssertJSONEntries(t, tc.want, got)
		})
	}
}

func TestEventBridgeHandler_SecurityHub(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	tests := map[string]struct {
		event    jsontext.Value
		cfg      *Config
		filterer *filterer.Filterer
		want     []string
	}{
		"one finding": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail-type":"Security Hub Findings - Imported","detail":{"findings":[{"myattribute":"somevalue","Resources":[{"Region":"us-east-1","Type":"AwsEc2SecurityGroup"}]}]}}`),
			cfg:   &Config{Base: testutil.NewBase("", "", nil)},
			want:  []string{`{"source":"aws.securityhub","detail-type":"Security Hub Findings - Imported","detail":{"finding":{"myattribute":"somevalue","resources":{"AwsEc2SecurityGroup":{"Region":"us-east-1"}}}}}`},
		},
		"multiple findings": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail":{"findings":[{"id":"f1","Resources":[{"Type":"AwsEc2SecurityGroup","Region":"us-east-1"}]},{"id":"f2","Resources":[{"Type":"AwsIamRole","Region":"us-west-2"}]}]}}`),
			cfg:   &Config{Base: testutil.NewBase("", "", nil)},
			want: []string{
				`{"source":"aws.securityhub","detail":{"finding":{"id":"f1","resources":{"AwsEc2SecurityGroup":{"Region":"us-east-1"}}}}}`,
				`{"source":"aws.securityhub","detail":{"finding":{"id":"f2","resources":{"AwsIamRole":{"Region":"us-west-2"}}}}}`,
			},
		},
		"v2 findings imported": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail-type":"Findings Imported V2","detail":{"findings":[{"metadata":{"uid":"f1"},"resources":[{"cloud_partition":"aws","provider":"AWS","region":"us-east-1","type":"AWS::EC2::SecurityGroup","uid":"sg-clouds-8699","vpc_uid":"vpc-clouds-8699"}]}]}}`),
			cfg:   &Config{Base: testutil.NewBase("", "", nil)},
			want:  []string{`{"source":"aws.securityhub","detail-type":"Findings Imported V2","detail":{"finding":{"metadata":{"uid":"f1"},"resources":[{"cloud_partition":"aws","provider":"AWS","region":"us-east-1","type":"AWS::EC2::SecurityGroup","uid":"sg-clouds-8699","vpc_uid":"vpc-clouds-8699"}]}}}`},
		},
		"with filtering": {
			event:    jsontext.Value(`{"source":"aws.securityhub","detail":{"findings":[{"id":"keep","Resources":[]},{"id":"drop","Resources":[]}]}}`),
			cfg:      &Config{Base: testutil.NewBase("", "", nil)},
			filterer: filterer.New(nil, regexp.MustCompile(`"id":"drop"`)),
			want:     []string{`{"source":"aws.securityhub","detail":{"finding":{"id":"keep","resources":{}}}}`},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			handler := &eventBridgeHandler{baseHandler: newBase(tc.cfg, nil, tc.filterer)}
			out := make(chan jsontext.Value, len(tc.want))

			err := handler.Handle(ctx, tc.event, out)
			close(out)

			require.NoError(t, err)

			got := testutil.Drain(t, out)

			require.Len(t, got, len(tc.want))
			for i := range tc.want {
				var entry model.Log
				require.NoError(t, json.Unmarshal(got[i], &entry))
				assert.JSONEq(t, tc.want[i], entry.Message)
			}
		})
	}
}
