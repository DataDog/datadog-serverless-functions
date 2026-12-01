// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLog_Clone(t *testing.T) {
	t.Parallel()

	l := Log{Tags: Tags{"env:prod"}}
	l1 := l.Clone()
	l1.Tags.Add(FunctionNameKey, "one")
	l2 := l.Clone()
	l2.Tags.Add(FunctionNameKey, "two")

	require.Equal(t, Tags{"env:prod", "functionname:one"}, l1.Tags)
	require.Equal(t, Tags{"env:prod", "functionname:two"}, l2.Tags)
}

func TestLog_SetMessage(t *testing.T) {
	t.Parallel()

	t.Run("message with ddtags merges tags and sets service", func(t *testing.T) {
		t.Parallel()

		l := Log{Tags: Tags{"team:infra"}, Service: "fallback"}
		l.SetMessage(`{"msg":"hello","ddtags":"service:my-app,env:prod"}`)

		require.Equal(t, `{"msg":"hello"}`, l.Message)
		require.Equal(t, "my-app", l.Service)
		require.Equal(t, Tags{"env:prod", "team:infra"}, l.Tags)
	})

	t.Run("message without ddtags keeps existing service", func(t *testing.T) {
		t.Parallel()

		l := Log{Service: "fallback"}
		l.SetMessage("plain text")

		require.Equal(t, "fallback", l.Service)
		require.Equal(t, "plain text", l.Message)
	})
}

func TestLog_SetSource(t *testing.T) {
	t.Parallel()

	t.Run("empty source is set", func(t *testing.T) {
		t.Parallel()

		l := Log{}
		l.SetSource("lambda")

		require.Equal(t, Source("lambda"), l.Source)
	})

	t.Run("existing source is kept", func(t *testing.T) {
		t.Parallel()

		l := Log{Source: "s3"}
		l.SetSource("lambda")

		require.Equal(t, Source("s3"), l.Source)
	})
}

func TestLog_SetService(t *testing.T) {
	t.Parallel()

	t.Run("empty service is set", func(t *testing.T) {
		t.Parallel()

		l := Log{}
		l.SetService("my-app")

		require.Equal(t, "my-app", l.Service)
	})

	t.Run("existing service is kept", func(t *testing.T) {
		t.Parallel()

		l := Log{Service: "my-app"}
		l.SetService("other-app")

		require.Equal(t, "my-app", l.Service)
	})

	t.Run("falls back to source when no service given", func(t *testing.T) {
		t.Parallel()

		l := Log{Source: "lambda"}
		l.SetService("")

		require.Equal(t, "lambda", l.Service)
	})
}

func TestLog_SetLambdaOrigin(t *testing.T) {
	t.Parallel()

	l := Log{}
	l.SetLambdaOrigin("arn:aws:lambda:us-east-1:123456789012:function", "42")

	require.Equal(t, LambdaOrigin{ARN: "arn:aws:lambda:us-east-1:123456789012:function", Version: "42"}, l.Origin.LambdaOrigin)
}

func TestLog_SetCloudwatchOrigin(t *testing.T) {
	t.Parallel()

	l := Log{}
	l.SetS3Origin("bucket", "key")
	l.SetCloudwatchOrigin("logGroup", "logStream", "owner")

	require.Equal(t, CloudwatchOrigin{LogGroup: "logGroup", LogStream: "logStream", Owner: "owner"}, l.Origin.Cloudwatch)
	require.Zero(t, l.Origin.S3)
}

func TestLog_SetS3Origin(t *testing.T) {
	t.Parallel()

	l := Log{}
	l.SetCloudwatchOrigin("logGroup", "logStream", "owner")
	l.SetS3Origin("bucket", "key")

	require.Equal(t, S3Origin{Bucket: "bucket", Key: "key"}, l.Origin.S3)
	require.Zero(t, l.Origin.Cloudwatch)
}
