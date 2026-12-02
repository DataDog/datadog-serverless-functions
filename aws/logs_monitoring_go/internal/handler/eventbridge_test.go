// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"encoding/json/jsontext"
	"regexp"
	"testing"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/filterer"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/stretchr/testify/require"
)

func TestEventBridgeHandler_Handle(t *testing.T) {
	t.Parallel()

	scheduledEvent := jsontext.Value(`{"version":"0","id":"abc","detail-type":"Scheduled Event","source":"aws.events","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{}}`)

	tests := map[string]struct {
		event    jsontext.Value
		log      model.Log
		filterer *filterer.Filterer
		want     []model.Log
		wantErr  bool
	}{
		"no base source source and service default from source": {
			event: scheduledEvent,
			want:  []model.Log{{Message: string(scheduledEvent), Source: "events", Service: "events"}},
		},
		"ec2 event": {
			event: jsontext.Value(`{"version":"0","id":"abc","detail-type":"EC2 Instance State-change Notification","source":"aws.ec2","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{"instance-id":"i-123","state":"running"}}`),
			want: []model.Log{{
				Message: `{"version":"0","id":"abc","detail-type":"EC2 Instance State-change Notification","source":"aws.ec2","account":"123456789012","time":"1970-01-01T00:00:00Z","region":"us-east-1","resources":[],"detail":{"instance-id":"i-123","state":"running"}}`,
				Source:  "ec2", Service: "ec2",
			}},
		},
		"base source set source and service are preserved": {
			event: scheduledEvent,
			log:   model.Log{Source: "custom-source", Service: "custom-service"},
			want:  []model.Log{{Message: string(scheduledEvent), Source: "custom-source", Service: "custom-service"}},
		},
		"base source set without service defaults service to custom source": {
			event: scheduledEvent,
			log:   model.Log{Source: "custom-source"},
			want:  []model.Log{{Message: string(scheduledEvent), Source: "custom-source", Service: "custom-source"}},
		},
		"excluded message yields no entries": {
			event:    scheduledEvent,
			filterer: filterer.New(nil, regexp.MustCompile(".*")),
		},
		"securityhub no findings falls back": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail":{}}`),
			want: []model.Log{{
				Message: `{"source":"aws.securityhub","detail":{}}`,
				Source:  sourceSecurityHub, Service: string(sourceSecurityHub),
			}},
		},
		"securityhub with findings": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail":{"findings":[{"id":"f1","Resources":[]}]}}`),
			want: []model.Log{{
				Message: `{"detail":{"finding":{"id":"f1","resources":{}}},"source":"aws.securityhub"}`,
				Source:  sourceSecurityHub, Service: string(sourceSecurityHub),
			}},
		},
		"invalid JSON": {
			event:   jsontext.Value(`not json`),
			wantErr: true,
		},
		"source not found": {
			event:   jsontext.Value(`{"detail":{}}`),
			wantErr: true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			handler := &eventBridgeHandler{baseHandler: baseHandler{log: tc.log, filterer: tc.filterer}}

			var got []model.Log
			var gotErr error
			for entry, err := range handler.Handle(t.Context(), tc.event) {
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

func TestEventBridgeSource(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		event   jsontext.Value
		want    model.Source
		wantErr bool
	}{
		"dotted source extracts second segment": {
			event: jsontext.Value(`{"source":"aws.events"}`),
			want:  "events",
		},
		"ec2 source": {
			event: jsontext.Value(`{"source":"aws.ec2"}`),
			want:  "ec2",
		},
		"undotted source falls back to cloudwatch": {
			event: jsontext.Value(`{"source":"custom"}`),
			want:  sourceCloudWatch,
		},
		"missing source errors": {
			event:   jsontext.Value(`{"detail":{}}`),
			wantErr: true,
		},
		"invalid JSON errors": {
			event:   jsontext.Value(`not json`),
			wantErr: true,
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			got, err := eventBridgeSource(tc.event)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestEventBridgeHandler_eventBridge(t *testing.T) {
	t.Parallel()

	event := jsontext.Value(`{"source":"aws.events","detail":{}}`)

	handler := &eventBridgeHandler{}

	var got []string
	for message, err := range handler.eventBridge(event) {
		require.NoError(t, err)
		got = append(got, message)
	}

	require.Equal(t, []string{string(event)}, got)
}

func TestEventBridgeHandler_securityHub(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		event jsontext.Value
		want  []string
	}{
		"no findings falls back to the raw event": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail":{}}`),
			want:  []string{`{"source":"aws.securityhub","detail":{}}`},
		},
		"one finding": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail-type":"Security Hub Findings - Imported","detail":{"findings":[{"myattribute":"somevalue","Resources":[{"Region":"us-east-1","Type":"AwsEc2SecurityGroup"}]}]}}`),
			want:  []string{`{"source":"aws.securityhub","detail-type":"Security Hub Findings - Imported","detail":{"finding":{"myattribute":"somevalue","resources":{"AwsEc2SecurityGroup":{"Region":"us-east-1"}}}}}`},
		},
		"multiple findings": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail":{"findings":[{"id":"f1","Resources":[{"Type":"AwsEc2SecurityGroup","Region":"us-east-1"}]},{"id":"f2","Resources":[{"Type":"AwsIamRole","Region":"us-west-2"}]}]}}`),
			want: []string{
				`{"source":"aws.securityhub","detail":{"finding":{"id":"f1","resources":{"AwsEc2SecurityGroup":{"Region":"us-east-1"}}}}}`,
				`{"source":"aws.securityhub","detail":{"finding":{"id":"f2","resources":{"AwsIamRole":{"Region":"us-west-2"}}}}}`,
			},
		},
		"v2 findings imported": {
			event: jsontext.Value(`{"source":"aws.securityhub","detail-type":"Findings Imported V2","detail":{"findings":[{"metadata":{"uid":"f1"},"resources":[{"cloud_partition":"aws","provider":"AWS","region":"us-east-1","type":"AWS::EC2::SecurityGroup","uid":"sg-clouds-8699","vpc_uid":"vpc-clouds-8699"}]}]}}`),
			want:  []string{`{"source":"aws.securityhub","detail-type":"Findings Imported V2","detail":{"finding":{"metadata":{"uid":"f1"},"resources":[{"cloud_partition":"aws","provider":"AWS","region":"us-east-1","type":"AWS::EC2::SecurityGroup","uid":"sg-clouds-8699","vpc_uid":"vpc-clouds-8699"}]}}}`},
		},
	}

	handler := &eventBridgeHandler{}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			var got []string
			for message, err := range handler.securityHub(tc.event) {
				require.NoError(t, err)
				got = append(got, message)
			}

			require.Len(t, got, len(tc.want))
			for i := range tc.want {
				require.JSONEq(t, tc.want[i], got[i])
			}
		})
	}
}
