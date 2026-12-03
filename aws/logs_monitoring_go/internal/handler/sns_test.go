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

func TestSNSHandler_Handle(t *testing.T) {
	t.Parallel()

	snsEvent := jsontext.Value(`{"EventSource":"aws:sns","Sns":{"Type":"Notification","Message":"hello world","TopicArn":"arn:aws:sns:us-east-1:123456789012:my-topic"}}`)

	tests := map[string]struct {
		log      model.Log
		filterer *filterer.Filterer
		want     []model.Log
	}{
		"no base source source defaults to sns": {
			want: []model.Log{{Message: string(snsEvent), Source: sourceSNS}},
		},
		"base source set source is preserved": {
			log:  model.Log{Source: "custom-source"},
			want: []model.Log{{Message: string(snsEvent), Source: "custom-source"}},
		},
		"base service set service is preserved": {
			log:  model.Log{Service: "my-svc"},
			want: []model.Log{{Message: string(snsEvent), Source: sourceSNS, Service: "my-svc"}},
		},
		"excluded message yields no entries": {
			filterer: filterer.New(nil, regexp.MustCompile(".*")),
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := &snsHandler{baseHandler: baseHandler{log: tc.log, filterer: tc.filterer}}

			var got []model.Log
			for entry, err := range h.Handle(t.Context(), snsEvent) {
				require.NoError(t, err)
				got = append(got, entry)
			}

			require.Equal(t, tc.want, got)
		})
	}
}
