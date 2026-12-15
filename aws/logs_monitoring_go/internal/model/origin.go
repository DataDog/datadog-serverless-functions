// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package model

type Origin struct {
	LambdaOrigin
	Cloudwatch CloudwatchOrigin `json:"awslogs,omitzero"`
	S3         S3Origin         `json:"s3,omitzero"`
}

type LambdaOrigin struct {
	ARN     string `json:"invoked_function_arn"`
	Version string `json:"function_version,omitzero"`
}

type CloudwatchOrigin struct {
	LogGroup  string `json:"logGroup"`
	LogStream string `json:"logStream"`
	Owner     string `json:"owner"`
}

type S3Origin struct {
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
}
