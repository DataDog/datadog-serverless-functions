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
	"regexp"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/concurrent"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/filterer"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/parser"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/scrubber"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/sdkclient"
)

type Processor struct {
	Log      model.Log
	Scrubber *scrubber.Scrubber
	Filterer *filterer.Filterer
	Options  Options

	handler Handler
}
type Options struct {
	S3Client            sdkclient.S3
	S3MultilineLogRegex *regexp.Regexp
}

func (p *Processor) SetHandlerFrom(ct parser.ContentType) error {
	base := baseHandler{log: p.Log, filterer: p.Filterer}
	var handler Handler
	switch ct {
	case parser.ContentTypeCloudwatchLogs:
		handler = &cloudwatchHandler{baseHandler: base}
	case parser.ContentTypeS3:
		handler = &s3Handler{baseHandler: base, client: p.Options.S3Client, multiline: p.Options.S3MultilineLogRegex}
	case parser.ContentTypeKinesis:
		handler = &kinesisHandler{baseHandler: base}
	case parser.ContentTypeEventBridge:
		handler = &eventBridgeHandler{baseHandler: base}
	case parser.ContentTypeSNS:
		handler = &snsHandler{baseHandler: base}
	default:
		return errors.New("unsupported content type")
	}
	p.handler = handler
	return nil
}

func (p *Processor) Run(ctx context.Context, awsevent jsontext.Value, out chan<- jsontext.Value) error {
	if p.handler == nil {
		return errors.New("handler not set")
	}

	for log, err := range p.handler.Handle(ctx, awsevent) {
		if err != nil {
			return fmt.Errorf("handle: %w", err)
		}

		log.Message = p.Scrubber.Apply(log.Message)

		logJson, err := json.Marshal(log)
		if err != nil {
			return fmt.Errorf("marshal: %w", err)
		}
		if err := concurrent.SafeSender(ctx, out, logJson); err != nil {
			return err
		}
	}
	return nil
}
