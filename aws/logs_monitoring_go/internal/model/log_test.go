// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLog_CloneTagsAppendedToOneCloneDoNotAffectAnother(t *testing.T) {
	t.Parallel()

	base := NewLog()
	base.Tags = Tags{"env:prod"}

	first := base.Clone()
	first.Tags.Add(FunctionNameKey, "one")

	second := base.Clone()
	second.Tags.Add(FunctionNameKey, "two")

	require.Equal(t, Tags{"env:prod", "functionname:one"}, first.Tags)
	require.Equal(t, Tags{"env:prod", "functionname:two"}, second.Tags)
}

func TestLog_SetMessageExtractsTagsAndServiceFromDdtags(t *testing.T) {
	t.Parallel()

	l := NewLog()
	l.Tags = Tags{"team:infra"}
	l.Service = "fallback"

	l.SetMessage(`{"msg":"hello","ddtags":"service:my-app,env:prod"}`)

	require.Equal(t, `{"msg":"hello"}`, l.Message)
	require.Equal(t, "my-app", l.Service)
	require.Equal(t, Tags{"env:prod", "team:infra"}, l.Tags)
}

func TestLog_SetMessageKeepsExistingServiceWhenMessageHasNone(t *testing.T) {
	t.Parallel()

	l := NewLog()
	l.Service = "fallback"

	l.SetMessage("plain text")

	require.Equal(t, "fallback", l.Service)
}

func TestLog_SetCloudwatchOriginClearsAnyExistingS3Origin(t *testing.T) {
	t.Parallel()

	l := NewLog()
	l.SetS3Origin("bucket", "key")

	l.SetCloudwatchOrigin("logGroup", "logStream", "owner")

	require.Equal(t, CloudwatchOrigin{LogGroup: "logGroup", LogStream: "logStream", Owner: "owner"}, l.Origin.Cloudwatch)
	require.Equal(t, S3Origin{}, l.Origin.S3)
}

func TestLog_SetS3OriginClearsAnyExistingCloudwatchOrigin(t *testing.T) {
	t.Parallel()

	l := NewLog()
	l.SetCloudwatchOrigin("logGroup", "logStream", "owner")

	l.SetS3Origin("bucket", "key")

	require.Equal(t, S3Origin{Bucket: "bucket", Key: "key"}, l.Origin.S3)
	require.Equal(t, CloudwatchOrigin{}, l.Origin.Cloudwatch)
}
