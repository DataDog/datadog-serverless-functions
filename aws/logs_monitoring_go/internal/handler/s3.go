// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"regexp"
	"strings"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/sdkclient"
	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	s3KeyKinesis     = "amazon_kinesis"
	s3KeyVpcFlowLogs = "vpcflowlogs"
	s3KeyWAF1        = "aws-waf-logs"
	s3KeyWAF2        = "waflogs"
)

var gzipMagic = []byte{0x1f, 0x8b}

type s3Handler struct {
	baseHandler
	client    sdkclient.S3
	multiline *regexp.Regexp
}

func (h *s3Handler) Handle(ctx context.Context, awsevent jsontext.Value) iter.Seq2[model.Log, error] {
	return func(yield func(model.Log, error) bool) {
		var e events.S3Event
		if err := json.Unmarshal(awsevent, &e); err != nil {
			yield(model.Log{}, fmt.Errorf("unmarshal: %w", err))
			return
		}

		for _, r := range e.Records {
			for entry, err := range h.process(ctx, r.S3.Bucket.Name, r.S3.Object.URLDecodedKey) {
				if !yield(entry, err) {
					return
				}
				if err != nil {
					return
				}
			}
		}
	}
}

func (h *s3Handler) process(ctx context.Context, bucket, key string) iter.Seq2[model.Log, error] {
	return func(yield func(model.Log, error) bool) {
		out, err := h.client.GetObject(ctx, &s3.GetObjectInput{
			Bucket: &bucket,
			Key:    &key,
		})
		if err != nil {
			yield(model.Log{}, err)
			return
		}
		defer func() {
			if err := out.Body.Close(); err != nil {
				slog.Warn("close body", slog.Any("error", err))
			}
		}()

		reader, close, err := maybeGunzip(out.Body)
		if err != nil {
			yield(model.Log{}, err)
			return
		}
		defer func() {
			if err := close(); err != nil {
				slog.Warn("close gzip body", slog.Any("error", err))
			}
		}()

		source := s3Source(key)
		var messages iter.Seq2[string, error]
		switch source {
		case sourceCloudTrail:
			if strings.Contains(key, cloudTrailDigestPattern) {
				messages = scan(reader, nil)
				break
			}
			messages = CloudTrail(reader)
		case sourceWAF:
			messages = WAF(reader)
		case sourceVPC:
			messages = skipFirst(scan(reader, h.multiline))
		default:
			messages = scan(reader, h.multiline)
		}

		clone := h.log.Clone()
		clone.SetSource(source)
		clone.SetService(string(source))
		clone.SetS3Origin(bucket, key)

		for message, err := range messages {
			if err != nil {
				yield(model.Log{}, fmt.Errorf("source %s: %w", source, err))
				return
			}
			if h.filterer.ShouldExclude(message) {
				continue
			}

			l := clone
			if source == sourceCloudTrail {
				l.Host = cloudtrailHost(message)
			}
			l.SetMessage(message)

			if !yield(l, nil) {
				return
			}
		}
	}
}

func s3Source(key string) model.Source {
	if strings.Contains(key, s3KeyWAF1) || strings.Contains(key, s3KeyWAF2) {
		return sourceWAF
	}
	if strings.Contains(key, s3KeyKinesis) {
		return sourceKinesis
	}
	if strings.Contains(key, s3KeyVpcFlowLogs) {
		return sourceVPC
	}
	if cloudTrailRegexp.Match([]byte(key)) {
		return sourceCloudTrail
	}
	return sourceS3
}

func skipFirst(seq iter.Seq2[string, error]) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		skipped := false
		for message, err := range seq {
			if !skipped {
				skipped = true
				if err == nil {
					continue
				}
			}
			if !yield(message, err) {
				return
			}
		}
	}
}

func maybeGunzip(r io.Reader) (io.Reader, func() error, error) {
	buf := bufio.NewReaderSize(r, len(gzipMagic))
	header, err := buf.Peek(len(gzipMagic))
	if err != nil || !bytes.Equal(header, gzipMagic) {
		return buf, func() error { return nil }, nil
	}
	gz, err := gzip.NewReader(buf)
	if err != nil {
		return nil, nil, fmt.Errorf("gzip: %w", err)
	}
	return gz, func() error { return gz.Close() }, nil
}
