// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"iter"
	"log/slog"
	"regexp"
	"slices"
	"strings"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/aws/aws-lambda-go/events"
)

const (
	logGroupCloudTrail  = "_cloudtrail_"
	logGroupKinesis     = "/aws/kinesis"
	logGroupLambda      = "/aws/lambda"
	logGroupSNS         = "sns/"
	logStreamCloudTrail = "_CloudTrail_"
)

// Custom log groups use the log stream format: YYYY/MM/DD/<function_name>[<function_version>][<execution_environment_GUID>]
var lambdaLogStreamRegex = regexp.MustCompile(
	`^\d{4}/[01]\d/[0-3]\d/([\w.-]{1,75})\[(?:\$LATEST|[\w-]{1,129})\][0-9a-f]{32}$`,
)

type cloudwatchHandler struct {
	baseHandler
}

func (h *cloudwatchHandler) Handle(ctx context.Context, awsevent jsontext.Value) iter.Seq2[model.Log, error] {
	return func(yield func(model.Log, error) bool) {
		var e events.CloudwatchLogsEvent
		if err := json.Unmarshal(awsevent, &e); err != nil {
			yield(model.Log{}, fmt.Errorf("unmarshal: %w", err))
			return
		}

		decoded, err := base64.StdEncoding.DecodeString(e.AWSLogs.Data)
		if err != nil {
			yield(model.Log{}, fmt.Errorf("base64 decode: %w", err))
			return
		}

		data, err := decompressCloudwatchLogs(decoded)
		if err != nil {
			yield(model.Log{}, err)
			return
		}

		for l, err := range h.handleCloudwatchData(data) {
			if !yield(l, err) {
				return
			}
			if err != nil {
				return
			}
		}
	}
}

func decompressCloudwatchLogs(data []byte) (events.CloudwatchLogsData, error) {
	zr, err := gzip.NewReader(bytes.NewBuffer(data))
	if err != nil {
		return events.CloudwatchLogsData{}, fmt.Errorf("gzip reader: %w", err)
	}
	defer func() {
		if err := zr.Close(); err != nil {
			slog.Warn("close gzip reader", slog.Any("error", err))
		}
	}()

	var d events.CloudwatchLogsData
	if err := json.UnmarshalRead(zr, &d); err != nil {
		return events.CloudwatchLogsData{}, fmt.Errorf("unmarshal read: %w", err)
	}
	return d, nil
}

func (h *cloudwatchHandler) handleCloudwatchData(data events.CloudwatchLogsData) iter.Seq2[model.Log, error] {
	return func(yield func(model.Log, error) bool) {
		if data.MessageType == "CONTROL_MESSAGE" {
			return
		}

		clone := h.log.Clone()
		clone.SetSource(cloudWatchSource(strings.ToLower(data.LogGroup), data.LogStream))
		clone.SetHost(data.LogGroup)
		clone.SetCloudwatchOrigin(data.LogGroup, data.LogStream, data.Owner)

		if clone.Source == sourceLambda {
			enrichLambdaLog(&clone, clone.Origin.ARN, data.LogGroup, data.LogStream)
			if !clone.Tags.Has(model.EnvKey) {
				clone.Tags.Add(model.EnvKey, "none")
				clone.Tags = slices.Clip(clone.Tags)
			}
		}

		for _, le := range data.LogEvents {
			if h.filterer.ShouldExclude(le.Message) {
				continue
			}

			l := clone
			l.SetMessage(le.Message)
			l.SetID(le.ID)
			l.SetTimestamp(le.Timestamp)
			l.SetService(string(l.Source))

			if l.Source == sourceCloudTrail {
				l.SetHost(cloudtrailHost(l.Message))
			}

			if l.Lambda.ARN != "" && !l.Tags.Has(model.ServiceKey) {
				l.Tags.Add(model.ServiceKey, l.Service)
			}

			if !yield(l, nil) {
				return
			}
		}
	}
}

func cloudWatchSource(logGroup, logStream string) model.Source {
	if strings.Contains(logStream, logStreamCloudTrail) {
		return sourceCloudTrail
	}
	if strings.HasPrefix(logGroup, logGroupCloudTrail) {
		return sourceCloudTrail
	}
	if strings.HasPrefix(logGroup, logGroupKinesis) {
		return sourceKinesis
	}
	if strings.HasPrefix(logGroup, logGroupLambda) || lambdaLogStreamRegex.MatchString(logStream) {
		return sourceLambda
	}
	if strings.HasPrefix(logGroup, logGroupSNS) {
		return sourceSNS
	}
	if strings.Contains(logGroup, string(sourceCloudTrail)) {
		return sourceCloudTrail
	}
	return sourceCloudWatch
}
