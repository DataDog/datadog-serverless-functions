// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package handler

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/filterer"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/model"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/sdkclient/mocks"
	"github.com/DataDog/datadog-serverless-functions/aws/logs_monitoring_go/internal/testutil"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const (
	testCloudTrailKey       = "601427279990_CloudTrail_us-east-1_20210503T0000Z_QrttGEk4ZcBTLwj5.json.gz"
	testCloudTrailDigestKey = "601427279990_CloudTrail-Digest_us-east-1_20210503T0000Z_digest.json.gz"
	testVpcFlowLogsKey      = "AWSLogs/123456789012/vpcflowlogs/us-east-1/2024/01/01/log.log.gz"
	testWAFKey              = "AWSLogs/123456779121/WAFLogs/us-east-1/webacl/aws-waf-logs-example.log.gz"

	testCloudTrailDigestBody = `{` +
		`"awsAccountId":"601427279990",` +
		`"digestStartTime":"2021-05-03T00:00:00Z",` +
		`"digestEndTime":"2021-05-03T01:00:00Z",` +
		`"digestS3Bucket":"trail-bucket",` +
		`"digestS3Object":"AWSLogs/601427279990/CloudTrail-Digest/us-east-1/2021/05/03/601427279990_CloudTrail-Digest_us-east-1_20210503T0000Z_digest.json.gz",` +
		`"digestPublicKeyFingerprint":"1234567890abcdef",` +
		`"digestSignatureAlgorithm":"SHA256withRSA",` +
		`"newestEventTime":"2021-05-03T00:59:58Z",` +
		`"oldestEventTime":"2021-05-03T00:00:02Z",` +
		`"previousDigestSignature":"abcdef1234567890",` +
		`"logFiles":[{` +
		`"s3Bucket":"trail-bucket",` +
		`"s3Object":"AWSLogs/601427279990/CloudTrail/us-east-1/2021/05/03/601427279990_CloudTrail_us-east-1_20210503T0000Z_QrttGEk4ZcBTLwj5.json.gz",` +
		`"hashValue":"9bb6196fc6b84d6f075a56548feca262bd99ba3c2de41b618e5b6e22c1fc71f6",` +
		`"hashAlgorithm":"SHA-256",` +
		`"newestEventTime":"2021-05-03T00:52:27Z",` +
		`"oldestEventTime":"2021-05-03T00:42:27Z"` +
		`}]` +
		`}`
)

func TestS3Handler_process(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		mockSetup func(m *mocks.MockS3)
		log       model.Log
		filterer  *filterer.Filterer
		multiline *regexp.Regexp
		bucket    string
		key       string
		want      []model.Log
		wantErr   bool
	}{
		"single line": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("line1"))}, nil)
			},
			bucket: "b", key: "k",
			want: []model.Log{wantS3Entry("line1", sourceS3, "b", "k", "", nil)},
		},
		"multiple lines": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("line1\nline2\nline3"))}, nil)
			},
			bucket: "b", key: "k",
			want: []model.Log{
				wantS3Entry("line1", sourceS3, "b", "k", "", nil),
				wantS3Entry("line2", sourceS3, "b", "k", "", nil),
				wantS3Entry("line3", sourceS3, "b", "k", "", nil),
			},
		},
		"empty file": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(""))}, nil)
			},
			bucket: "b", key: "k",
		},
		"s3 error": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(nil, errors.New("access denied"))
			},
			bucket: "b", key: "k",
			wantErr: true,
		},
		"ddtags extraction": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(`{"ddtags":"env:prod,service:myapp","msg":"hello"}`))}, nil)
			},
			bucket: "b", key: "k",
			want: []model.Log{{
				Message: `{"msg":"hello"}`,
				Source:  sourceS3,
				Service: "myapp",
				Tags:    model.Tags{"env:prod"},
				Origin:  model.Origin{S3: model.S3Origin{Bucket: "b", Key: "k"}},
			}},
		},
		"invalid utf8 stripped": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("hello\x80world"))}, nil)
			},
			bucket: "b", key: "k",
			want: []model.Log{wantS3Entry("helloworld", sourceS3, "b", "k", "", nil)},
		},
		"multiline groups continuation lines": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("2024-01-15 ERROR NullPointer\n    at com.foo.Bar\n2024-01-15 INFO started"))}, nil)
			},
			multiline: regexp.MustCompile(`\d{4}-\d{2}-\d{2}`),
			bucket:    "b", key: "k",
			want: []model.Log{
				wantS3Entry("2024-01-15 ERROR NullPointer\n    at com.foo.Bar\n", sourceS3, "b", "k", "", nil),
				wantS3Entry("2024-01-15 INFO started", sourceS3, "b", "k", "", nil),
			},
		},
		"multiline flushes at eof": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("2024-01-15 ERROR\n    stacktrace"))}, nil)
			},
			multiline: regexp.MustCompile(`\d{4}-\d{2}-\d{2}`),
			bucket:    "b", key: "k",
			want: []model.Log{wantS3Entry("2024-01-15 ERROR\n    stacktrace", sourceS3, "b", "k", "", nil)},
		},
		"custom tags passed through": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader("line1"))}, nil)
			},
			log:    model.Log{Tags: model.Tags{"env:prod", "team:aws"}},
			bucket: "b", key: "k",
			want: []model.Log{wantS3Entry("line1", sourceS3, "b", "k", "", model.Tags{"env:prod", "team:aws"})},
		},
		"cloudtrail with ec2 host": {
			mockSetup: func(m *mocks.MockS3) {
				data := testutil.MustGzipJSON(t, map[string]any{
					"Records": []any{
						map[string]any{
							"eventName":    "DescribeTable",
							"userIdentity": map[string]any{"arn": "arn:aws:sts::601427279990:assumed-role/MyRole/i-08014e4f62ccf762d"},
						},
					},
				})
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil)
			},
			bucket: "trail-bucket", key: testCloudTrailKey,
			want: []model.Log{wantS3Entry(
				`{"eventName":"DescribeTable","userIdentity":{"arn":"arn:aws:sts::601427279990:assumed-role/MyRole/i-08014e4f62ccf762d"}}`,
				sourceCloudTrail, "trail-bucket", testCloudTrailKey, "i-08014e4f62ccf762d", nil,
			)},
		},
		"cloudtrail without ec2 host": {
			mockSetup: func(m *mocks.MockS3) {
				data := testutil.MustGzipJSON(t, map[string]any{
					"Records": []any{
						map[string]any{
							"eventName":    "DescribeTable",
							"userIdentity": map[string]any{"arn": "arn:aws:iam::601427279990:user/admin"},
						},
					},
				})
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil)
			},
			bucket: "trail-bucket", key: testCloudTrailKey,
			want: []model.Log{wantS3Entry(
				`{"eventName":"DescribeTable","userIdentity":{"arn":"arn:aws:iam::601427279990:user/admin"}}`,
				sourceCloudTrail, "trail-bucket", testCloudTrailKey, "", nil,
			)},
		},
		"cloudtrail digest file sent as-is": {
			mockSetup: func(m *mocks.MockS3) {
				data := testutil.MustGzip(t, []byte(testCloudTrailDigestBody))
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil)
			},
			bucket: "trail-bucket", key: testCloudTrailDigestKey,
			want: []model.Log{wantS3Entry(
				testCloudTrailDigestBody,
				sourceCloudTrail, "trail-bucket", testCloudTrailDigestKey, "", nil,
			)},
		},
		"vpc flow logs skips header line": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(
						"version account-id interface-id srcaddr dstaddr srcport dstport protocol\n" +
							"2 123456789012 eni-abc123 10.0.0.1 10.0.0.2 443 49152 6\n" +
							"2 123456789012 eni-abc123 10.0.0.2 10.0.0.1 49152 443 6",
					))}, nil)
			},
			bucket: "vpc-bucket", key: testVpcFlowLogsKey,
			want: []model.Log{
				wantS3Entry("2 123456789012 eni-abc123 10.0.0.1 10.0.0.2 443 49152 6", sourceVPC, "vpc-bucket", testVpcFlowLogsKey, "", nil),
				wantS3Entry("2 123456789012 eni-abc123 10.0.0.2 10.0.0.1 49152 443 6", sourceVPC, "vpc-bucket", testVpcFlowLogsKey, "", nil),
			},
		},
		"waf single line": {
			mockSetup: func(m *mocks.MockS3) {
				data := testutil.MustGzip(t, []byte(`{"httpRequest":{"headers":[{"name":"Host","value":"example.com"}]}}`))
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil)
			},
			bucket: "waf-bucket", key: testWAFKey,
			want: []model.Log{wantS3Entry(`{"httpRequest":{"headers":{"Host":"example.com"}}}`, sourceWAF, "waf-bucket", testWAFKey, "", nil)},
		},
		"waf multiple lines": {
			mockSetup: func(m *mocks.MockS3) {
				lines := `{"httpRequest":{"headers":[{"name":"h1","value":"v1"}]}}` + "\n" +
					`{"httpRequest":{"headers":[{"name":"h2","value":"v2"}]}}`
				data := testutil.MustGzip(t, []byte(lines))
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil)
			},
			bucket: "waf-bucket", key: testWAFKey,
			want: []model.Log{
				wantS3Entry(`{"httpRequest":{"headers":{"h1":"v1"}}}`, sourceWAF, "waf-bucket", testWAFKey, "", nil),
				wantS3Entry(`{"httpRequest":{"headers":{"h2":"v2"}}}`, sourceWAF, "waf-bucket", testWAFKey, "", nil),
			},
		},
		"waf does not apply multiline regex": {
			mockSetup: func(m *mocks.MockS3) {
				lines := `{"action":"ALLOW"}` + "\n" + `{"action":"BLOCK"}`
				data := testutil.MustGzip(t, []byte(lines))
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil)
			},
			multiline: regexp.MustCompile(`\{`),
			bucket:    "waf-bucket", key: testWAFKey,
			want: []model.Log{
				wantS3Entry(`{"action":"ALLOW"}`, sourceWAF, "waf-bucket", testWAFKey, "", nil),
				wantS3Entry(`{"action":"BLOCK"}`, sourceWAF, "waf-bucket", testWAFKey, "", nil),
			},
		},
		"waf non-gzipped": {
			mockSetup: func(m *mocks.MockS3) {
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(`{"httpRequest":{"headers":[{"name":"Host","value":"example.com"}]}}`))}, nil)
			},
			bucket: "waf-bucket", key: testWAFKey,
			want: []model.Log{wantS3Entry(`{"httpRequest":{"headers":{"Host":"example.com"}}}`, sourceWAF, "waf-bucket", testWAFKey, "", nil)},
		},
		"waf exclude at match": {
			mockSetup: func(m *mocks.MockS3) {
				lines := `{"action":"ALLOW","httpRequest":{}}` + "\n" + `{"action":"BLOCK","httpRequest":{}}`
				data := testutil.MustGzip(t, []byte(lines))
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil)
			},
			filterer: filterer.New(nil, regexp.MustCompile(`"action":"BLOCK"`)),
			bucket:   "waf-bucket", key: testWAFKey,
			want: []model.Log{wantS3Entry(`{"action":"ALLOW","httpRequest":{}}`, sourceWAF, "waf-bucket", testWAFKey, "", nil)},
		},
		"waf include at match": {
			mockSetup: func(m *mocks.MockS3) {
				lines := `{"action":"ALLOW","httpRequest":{}}` + "\n" + `{"action":"BLOCK","httpRequest":{}}`
				data := testutil.MustGzip(t, []byte(lines))
				m.EXPECT().GetObject(gomock.Any(), gomock.Any()).
					Return(&s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(data))}, nil)
			},
			filterer: filterer.New(regexp.MustCompile(`"action":"ALLOW"`), nil),
			bucket:   "waf-bucket", key: testWAFKey,
			want: []model.Log{wantS3Entry(`{"action":"ALLOW","httpRequest":{}}`, sourceWAF, "waf-bucket", testWAFKey, "", nil)},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			mock := mocks.NewMockS3(ctrl)
			tc.mockSetup(mock)

			handler := &s3Handler{
				baseHandler: baseHandler{log: tc.log, filterer: tc.filterer},
				client:      mock,
				multiline:   tc.multiline,
			}

			var got []model.Log
			var gotErr error
			for entry, err := range handler.process(t.Context(), tc.bucket, tc.key) {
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

func wantS3Entry(message string, source model.Source, bucket, key, host string, tags model.Tags) model.Log {
	return model.Log{
		Message: message,
		Source:  source,
		Service: string(source),
		Host:    host,
		Tags:    tags,
		Origin:  model.Origin{S3: model.S3Origin{Bucket: bucket, Key: key}},
	}
}
