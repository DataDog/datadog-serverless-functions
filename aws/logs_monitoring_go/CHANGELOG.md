# Changelog

All notable changes to this project will be documented in this file.

## [6.0.0]

### Added
- FIPS-compliant builds.
- SQS-triggered invocations support partial batch retries. Include `ReportBatchItemFailures` in the event source mapping’s `FunctionResponseTypes` so Lambda retries the failed or unprocessed messages reported by the Forwarder.
- Log batches are now retried based on the HTTP code received by the intake.
- `AdditionalLayerArns` and `FailedEventsRetentionInDays` in the CloudFormation template.

### Changed
- `DD_MULTILINE_LOG_REGEX_PATTERN` stops falling back to a single-line log message whenever the regular expression does not match the beginning of the message.
- Configuration and non-recoverable intake errors, such as log batches not reaching Datadog, are now raised to the Lambda runtime. This requires the Forwarder to be configured with an [EventInvokeConfig](https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-lambda-eventinvokeconfig.html) with `MaximumRetryAttempts`
- Regex matching now uses the [RE2 engine](https://github.com/google/re2/wiki/syntax).
- The CloudFormation template now enables S3 failed-event retry storage by default.
- Log scrubbing previously ran on full payload and now only runs on log messages, preserving the Datadog Agent behavior and preventing log payload corruption.
- Failed-event storage uses a new S3 key format
  `failed_events/{accountId}/{region}/{forwarderName}/{YYYY/MM/DD/HHMMSS}_{awsRequestID}_{uuid}.json` previously
  `failed_events/{function_arn_sha}/{logs|metrics|traces}/{time}`.
- `DD_ADDITIONAL_TARGET_LAMBDAS` entries are now validated as Lambda function ARNs at startup.
- `aws.dd_forwarder.logs_forwarded` is now computed on the Datadog backend instead of self-emitted by the Forwarder.
- `DdScheduleRetryInterval` now uses minutes instead of hours.

### Fixed
- Improve the `ddtags` JSON key extraction within a message by gating it behind a check (raised as bottleneck during benchmarking).

### Removed
- Forwarding Lambda enhanced and custom metrics, along with traces.
- Environment variables:
  - `DD_API_KEY`
  - `DD_USE_COMPRESSION`
  - `DD_USE_VPC`
  - `DD_FORWARD_LOG`
  - `DD_MAX_WORKERS`
  - `DD_TAGS_CACHE_TTL_SECONDS`
  - `DD_FETCH_S3_TAGS`
  - `DD_FETCH_LOG_GROUP_TAGS`
  - `DD_FETCH_LAMBDA_TAGS`
  - `DD_FETCH_STEP_FUNCTIONS_TAGS`
  - `DD_ENRICH_S3_TAGS`
  - `DD_ENRICH_CLOUDWATCH_TAGS`
  - `DD_TRACE_INTAKE_URL`
  - `DD_TRACE_ENABLED`
  - `DD_ENHANCED_METRICS`
- Self-emitted metrics:
  - `aws.dd_forwarder.logs_failed`
  - `aws.dd_forwarder.metrics_forwarded`
  - `aws.dd_forwarder.metrics_failed`
  - `aws.dd_forwarder.traces_forwarded`
  - `aws.dd_forwarder.incoming_events`

[6.0.0]: https://github.com/DataDog/datadog-serverless-functions/releases/tag/aws-dd-forwarder-6.0.0
