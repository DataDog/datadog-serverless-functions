// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package model

import (
	"cmp"
	"slices"
)

const (
	sourceCategory = "aws"

	TagsJSONKey = "ddtags"
)

type Source string

type Log struct {
	Host           string    `json:"host,omitzero"`
	ID             string    `json:"id,omitzero"`
	Timestamp      int64     `json:"timestamp,omitzero"`
	Message        string    `json:"message,omitzero"`
	Service        string    `json:"service,omitzero"`
	Source         Source    `json:"ddsource"`
	SourceCategory string    `json:"ddsourcecategory"`
	Tags           Tags      `json:"ddtags"`
	Origin         Origin    `json:"aws"`
	Lambda         LambdaLog `json:"lambda,omitzero"`
}

func NewLog(rawTags, source, forwarderName, forwarderVersion string) Log {
	l := Log{SourceCategory: sourceCategory}
	service, tags := parseTags(rawTags)
	if source != "" {
		tags.Add(SourceOverriddenKey, "true")
		l.Source = Source(source)
	}
	tags.Add(ForwarderNameKey, forwarderName)
	tags.Add(ForwarderVersionKey, forwarderVersion)
	l.Service = service
	l.Tags = slices.Clip(tags)
	return l
}

func (l *Log) Clone() Log {
	out := *l
	out.Tags = slices.Clip(out.Tags)
	return out
}

func (l *Log) SetHost(host string) {
	l.Host = host
}

func (l *Log) SetID(id string) {
	l.ID = id
}

func (l *Log) SetTimestamp(timestamp int64) {
	l.Timestamp = timestamp
}

func (l *Log) SetMessage(content string) {
	tags, service, message := maybeExtract(content)
	l.Message = message
	if len(tags) > 0 {
		l.Tags = slices.Concat(tags, l.Tags)
	}
	l.Service = cmp.Or(service, l.Service)
}

func (l *Log) SetSource(source Source) {
	l.Source = cmp.Or(l.Source, source)
}

func (l *Log) SetService(service string) {
	l.Service = cmp.Or(l.Service, service, string(l.Source))
}

func (l *Log) SetLambdaOrigin(arn, version string) {
	l.Origin.LambdaOrigin = LambdaOrigin{ARN: arn, Version: version}
}

func (l *Log) SetCloudwatchOrigin(logGroup, logStream, owner string) {
	l.Origin.Cloudwatch = CloudwatchOrigin{LogGroup: logGroup, LogStream: logStream, Owner: owner}
	l.Origin.S3 = S3Origin{}
}

func (l *Log) SetS3Origin(bucket, key string) {
	l.Origin.S3 = S3Origin{Bucket: bucket, Key: key}
	l.Origin.Cloudwatch = CloudwatchOrigin{}
}
