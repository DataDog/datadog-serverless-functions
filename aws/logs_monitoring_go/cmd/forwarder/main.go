// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package main

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/apikey"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/config"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/filterer"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/forwarder"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/handler"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/httpclient"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/pipeline"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/scrubber"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/sdkclient"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/storage"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-lambda-go/lambdacontext"
)

const (
	initTimeout       = 8 * time.Second
	validatePath      = "/api/v1/validate"
	delegatedAuthPath = "/api/v2/intake-key"
)

var Version = "6.0.0-dev"

func main() {
	initLogger(os.Stderr, os.Getenv(config.EnvLogLevel))

	cfg, err := config.Load()
	if err != nil {
		slog.Error("config load", slog.Any("error", err))
		os.Exit(1)
	}
	slog.Debug("configuration loaded", slog.Any("config", cfg))

	ctx, cancel := context.WithTimeout(context.Background(), initTimeout)
	defer cancel()

	httpclient.Configure(cfg.InsecureSkipVerify)

	apiKeySource, err := newAPIKeySource(cfg)
	if err != nil {
		slog.Error("new API key source", slog.Any("error", err))
		os.Exit(1)
	}
	apiKey, err := apiKeySource.Get(ctx)
	if err != nil {
		slog.Error("get API key", slog.Any("error", err))
		os.Exit(1)
	}

	if err = apiKey.Validate(ctx, newAuthenticatedClient(apiKeySource), cfg.APIURL+validatePath); err != nil {
		if !cfg.StoreOnFail {
			slog.Error("no failed event storage set, validate API key", slog.Any("error", err))
			os.Exit(1)
		}
		slog.Error("validate API key", slog.Any("error", err))
	}

	s3Client, err := sdkclient.GetS3()
	if err != nil {
		slog.Error("s3 client", slog.Any("error", err))
		os.Exit(1)
	}

	var lambdaClient sdkclient.Lambda
	if cfg.AdditionalTargets != nil {
		if lambdaClient, err = sdkclient.GetLambda(); err != nil {
			slog.Error("lambda client", slog.Any("error", err))
			os.Exit(1)
		}
	}

	var opts []forwarder.Option
	if cfg.StoreOnFail {
		store, err := newStorage(&cfg)
		if err != nil {
			slog.Error("new storage", slog.Any("error", err))
			os.Exit(1)
		}
		opts = append(opts, forwarder.WithStorage(store))
	}
	if cfg.StepFunctionsTraceEnabled {
		opts = append(opts, forwarder.WithStepFunctionsTrace())
	}

	fwd, err := forwarder.New(newLogIntakeClient(apiKeySource, cfg.CompressionLevel), cfg.IntakeURL, Version, opts...)
	if err != nil {
		slog.Error("new forwarder", slog.Any("error", err))
		os.Exit(1)
	}

	p := pipeline.New(
		newHandlerConfig(&cfg, lambdacontext.FunctionName),
		scrubber.New(cfg.ScrubbingRegex, cfg.ScrubbingReplacement, cfg.ScrubIP, cfg.ScrubEmail),
		filterer.New(cfg.FilterInclude, cfg.FilterExclude),
		fwd,
		s3Client,
	)

	lambda.Start(handleRequest(p, lambdaClient, cfg.AdditionalTargets))
}

func newStorage(cfg *config.Config) (storage.Storage, error) {
	if cfg.SQSQueueURL != "" {
		sqsClient, err := sdkclient.GetSQS()
		if err != nil {
			return nil, fmt.Errorf("sqs client: %w", err)
		}
		return storage.NewSQS(sqsClient, cfg.SQSQueueURL), nil
	}

	if cfg.S3BucketName != "" {
		s3Client, err := sdkclient.GetS3()
		if err != nil {
			return nil, fmt.Errorf("s3 client: %w", err)
		}
		return storage.NewS3(s3Client, cfg.S3BucketName, lambdacontext.FunctionName), nil
	}

	return nil, nil
}

func handleRequest(p pipeline.Pipeline, lambdaClient sdkclient.Lambda, targets []string) func(ctx context.Context, awsevent jsontext.Value) (any, error) {
	return func(ctx context.Context, awsevent jsontext.Value) (any, error) {
		slog.DebugContext(ctx, "invocation start", slog.String("event", string(awsevent)))

		var wg sync.WaitGroup

		var invokeErr error
		if targets != nil {
			wg.Go(func() {
				invokeErr = sdkclient.InvokeTargets(ctx, lambdaClient, targets, awsevent)
			})
		}

		result, pipelineErr := p.Start(ctx, lambdaOrigin(ctx), awsevent)

		wg.Wait()

		if !result.SQSBatch {
			return nil, errors.Join(invokeErr, pipelineErr)
		}

		if invokeErr != nil {
			slog.ErrorContext(ctx, "SQS batch response kept over invoke targets failure", slog.Any("error", invokeErr))
		}

		return sqsResponse(result.Unprocessed), pipelineErr
	}
}

func newHandlerConfig(cfg *config.Config, functionName string) handler.Config {
	service, tags := model.ParseTags(cfg.Tags)

	if cfg.Source != "" {
		tags.Add(model.SourceOverriddenKey, "true")
	}
	tags.Add(model.ForwarderNameKey, strings.ToLower(functionName))
	tags.Add(model.ForwarderVersionKey, Version)

	base := model.NewLog()
	base.Service = service
	base.Source = handler.CustomSource(cfg.Source)
	base.Tags = slices.Clip(tags)

	return handler.Config{
		Base:                base,
		S3MultilineLogRegex: cfg.S3MultilineLogRegex,
	}
}

func sqsResponse(unprocessed []string) events.SQSEventResponse {
	var response events.SQSEventResponse
	for _, messageID := range unprocessed {
		response.BatchItemFailures = append(response.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: messageID})
	}

	return response
}

func lambdaOrigin(ctx context.Context) model.LambdaOrigin {
	var origin model.LambdaOrigin

	if lambdacontext.FunctionVersion != "$LATEST" {
		origin.Version = lambdacontext.FunctionVersion
	}

	if lc, ok := lambdacontext.FromContext(ctx); ok {
		origin.ARN = lc.InvokedFunctionArn
	}

	return origin
}

func newAPIKeySource(cfg config.Config) (apikey.APIKeySource, error) {
	staticAPIKeySource, sAPIKeyErr := newStaticAPIKeySource(cfg)
	ephemeralAPIKeySource, eAPIKeyErr := newEphemeralAPIKeySource(cfg)

	if sAPIKeyErr == nil && eAPIKeyErr == nil {
		return apikey.MultiAPIKeySource{Primary: ephemeralAPIKeySource, Secondary: staticAPIKeySource}, nil
	}
	if sAPIKeyErr == nil {
		return staticAPIKeySource, nil
	}
	if eAPIKeyErr == nil {
		return ephemeralAPIKeySource, nil
	}

	return nil, errors.Join(sAPIKeyErr, eAPIKeyErr)
}

func newStaticAPIKeySource(cfg config.Config) (apikey.APIKeySource, error) {
	var source apikey.APIKeySource

	switch {
	case cfg.APIKeySecretARN != "":
		client, err := sdkclient.GetSecretsManager()
		if err != nil {
			return nil, fmt.Errorf("secrets manager client: %w", err)
		}
		source = &apikey.SecretsManagerAPIKeySource{Client: client, ARN: cfg.APIKeySecretARN}

	case cfg.APIKeySSMName != "":
		client, err := sdkclient.GetSSM()
		if err != nil {
			return nil, fmt.Errorf("ssm client: %w", err)
		}
		source = &apikey.SSMAPIKeySource{Client: client, Name: cfg.APIKeySSMName}

	case cfg.APIKeyKMSKey != "":
		client, err := sdkclient.GetKMS()
		if err != nil {
			return nil, fmt.Errorf("kms client: %w", err)
		}
		source = &apikey.KMSAPIKeySource{Client: client, Ciphertext: cfg.APIKeyKMSKey}

	default:
		return nil, errors.New("no static API key source configured")
	}

	return &apikey.StaticAPIKeySource{Source: source}, nil
}

func newEphemeralAPIKeySource(cfg config.Config) (apikey.APIKeySource, error) {
	switch {
	case cfg.OrgUUID != "":
		awsCfg, err := sdkclient.AWSConfig()
		if err != nil {
			return nil, fmt.Errorf("aws config: %w", err)
		}

		exchangeClient := newDelegationClient()

		source := apikey.NewWorkloadIdentityFederationAPIKeySource(awsCfg.Region, cfg.OrgUUID, cfg.APIURL+delegatedAuthPath, exchangeClient, awsCfg.Credentials)
		return apikey.NewEphemeralAPIKeySource(source, cfg.DelegatedAuthRefreshInterval), nil

	default:
		return nil, errors.New("no ephemeral API key source configured")
	}
}

func newAuthenticatedClient(source apikey.APIKeySource) *http.Client {
	return &http.Client{
		Transport: &apikey.Authentifyer{
			Source: source,
			Next:   httpclient.NewRetryer(httpclient.Transport()),
		},
	}
}

func newLogIntakeClient(source apikey.APIKeySource, compressionLevel int) *http.Client {
	return &http.Client{
		Transport: httpclient.NewGzipper(compressionLevel, &apikey.Authentifyer{
			Source: source,
			Next:   httpclient.NewRetryer(httpclient.Transport()),
		}),
	}
}

func newDelegationClient() *http.Client {
	return &http.Client{Transport: httpclient.NewRetryer(httpclient.Transport())}
}
